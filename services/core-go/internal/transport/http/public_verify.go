package httptransport

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"time"

	"accmis-oag-platform/core-go/internal/db/sqlcgen"
	"accmis-oag-platform/core-go/internal/ratelimit"
	"accmis-oag-platform/core-go/internal/vaultpb"
	"github.com/danielgtaylor/huma/v2"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// Public CoGS verdicts (R08). "unavailable" is deliberately distinct from "not_valid":
// an outage must never be reported as a disciplinary finding.
const (
	VerdictValid       = "valid"
	VerdictExpired     = "expired"
	VerdictSanctioned  = "sanctioned"
	VerdictNotValid    = "not_valid"
	VerdictNotFound    = "not_found"
	VerdictUnavailable = "unavailable"
)

// Signature check results. A boolean would turn "no signature on file" and vault
// downtime into "false", so four states are used:
//   - not_checked: nothing is signed on file, so no check was attempted;
//   - unknown:     a check was attempted and could not be decided;
//   - verified / failed: the vault decided the signature.
const (
	SignatureVerified   = "verified"
	SignatureFailed     = "failed"
	SignatureUnknown    = "unknown"
	SignatureNotChecked = "not_checked"
)

var eastAfricaTime = time.FixedZone("EAT", 3*60*60)

// cogsVerifyBody is the public-safe projection. The full Art. 47 rationale is never
// returned here: counsel decides what a public page may disclose.
type cogsVerifyBody struct {
	Verdict    string `json:"verdict"`
	Serial     string `json:"serial,omitempty"`
	Advocate   string `json:"advocate_name,omitempty"`
	RollNumber string `json:"roll_number,omitempty"`
	ExpiresAt  string `json:"expires_at,omitempty"`
	CheckedAt  string `json:"checked_at"`
	Ed25519    string `json:"ed25519"`
	MLDSA65    string `json:"mldsa65"`
	IsDemo     bool   `json:"is_demo"`
	StatusText string `json:"status_text"`
	Retryable  bool   `json:"retryable,omitempty"`
}

// verifyOutput carries the HTTP status separately from the body. Huma writes Status
// verbatim, so every path sets it: 200 for a verdict, 503 for an outage.
type verifyOutput struct {
	Status int
	Body   cogsVerifyBody
}

func publicStatusText(verdict string) string {
	switch verdict {
	case VerdictValid:
		return "Certificate of Good Standing is valid."
	case VerdictExpired:
		return "Certificate of Good Standing has expired."
	case VerdictSanctioned:
		return "The advocate is not currently in good standing."
	case VerdictNotValid:
		return "This certificate is not valid."
	case VerdictNotFound:
		return "No certificate matches that reference."
	default:
		return "Verification is temporarily unavailable. Please try again."
	}
}

// RegisterPublicVerifyRoutes mounts the single public CoGS verifier endpoint.
// A separate registration keeps the existing route table (and its tests) unchanged.
func RegisterPublicVerifyRoutes(api huma.API, pool *pgxpool.Pool, vault vaultpb.SovereignVaultServiceClient) {
	byClient := ratelimit.New(60, time.Minute)
	bySerial := ratelimit.New(20, time.Minute)
	resolver := clientIPResolverFromEnv()

	huma.Register(api, huma.Operation{
		OperationID: "verify-cogs-public",
		Middlewares: huma.Middlewares{resolver.Middleware},
		Method:      http.MethodGet,
		Path:        "/api/v1/public/cogs/verify",
		Summary:     "Public Certificate of Good Standing verification (serial or QR token)",
	}, func(ctx context.Context, in *struct {
		Serial string `query:"serial" maxLength:"32" doc:"e.g. COGS-2026-00097"`
		Token  string `query:"token" maxLength:"4096" doc:"CBOR Base45 QR token"`
	}) (*verifyOutput, error) {
		key := clientKey(ctx)
		checkedAt := time.Now().In(eastAfricaTime).Format(time.RFC3339)

		// unavailable never carries a verdict: an outage must not read as "not valid".
		// retryable is false when no retry can help (a signed row with no stored token).
		unavailable := func(retryable bool) (*verifyOutput, error) {
			return &verifyOutput{
				Status: http.StatusServiceUnavailable,
				Body: cogsVerifyBody{
					Verdict:    VerdictUnavailable,
					CheckedAt:  checkedAt,
					Ed25519:    SignatureUnknown,
					MLDSA65:    SignatureUnknown,
					StatusText: publicStatusText(VerdictUnavailable),
					Retryable:  retryable,
				},
			}, nil
		}
		verdictOnly := func(verdict, ed25519, mldsa65 string) (*verifyOutput, error) {
			return &verifyOutput{Status: http.StatusOK, Body: cogsVerifyBody{
				Verdict:    verdict,
				CheckedAt:  checkedAt,
				Ed25519:    ed25519,
				MLDSA65:    mldsa65,
				StatusText: publicStatusText(verdict),
			}}, nil
		}

		if !byClient.Allow(key) {
			return nil, huma.Error429TooManyRequests("verification rate limit exceeded")
		}

		serial := strings.ToUpper(strings.TrimSpace(in.Serial))
		token := strings.TrimSpace(in.Token)
		if (serial == "") == (token == "") {
			return nil, huma.Error400BadRequest("provide exactly one of serial or token")
		}

		ed25519, mldsa65 := SignatureUnknown, SignatureUnknown
		fromToken := token != ""

		if fromToken {
			if vault == nil {
				return unavailable(true)
			}
			if !bySerial.Allow("token:" + key) {
				return nil, huma.Error429TooManyRequests("verification rate limit exceeded")
			}
			vctx, cancel := context.WithTimeout(ctx, 5*time.Second)
			defer cancel()
			res, err := vault.VerifyCoGSQRToken(vctx, &vaultpb.VerifyCoGSQRTokenRequest{QrCborBase45Token: token})
			if err != nil || res == nil {
				logger.Warn("public CoGS token verification unavailable", "err", err)
				return unavailable(true)
			}
			if !res.GetCryptographicSignatureValid() {
				// The token itself is untrusted: do not use its serial to look up the register.
				return verdictOnly(VerdictNotValid, SignatureFailed, SignatureFailed)
			}
			ed25519, mldsa65 = SignatureVerified, SignatureVerified
			serial = strings.ToUpper(strings.TrimSpace(res.GetCertificateSerial()))
			if serial == "" {
				return verdictOnly(VerdictNotValid, ed25519, mldsa65)
			}
		}

		if !bySerial.Allow("serial:" + serial) {
			return nil, huma.Error429TooManyRequests("verification rate limit exceeded")
		}
		if pool == nil {
			return unavailable(true)
		}
		row, err := sqlcgen.New(pool).GetCoGSVerificationBySerial(ctx, serial)
		if err != nil {
			if errors.Is(err, pgx.ErrNoRows) {
				verdict := VerdictNotFound
				if fromToken {
					verdict = VerdictNotValid
				}
				return verdictOnly(verdict, ed25519, mldsa65)
			}
			logger.Error("public CoGS lookup failed", "err", err)
			return unavailable(true)
		}

		// A serial lookup on a signed row must be checked by the vault, exactly like a
		// token lookup. An unsigned row never calls the vault: it reports the register
		// status with both signatures not_checked and keeps working during an outage.
		signed := strings.TrimSpace(row.QrCborSignatureHex.String) != "" ||
			strings.TrimSpace(row.QrCborBase45Token.String) != ""
		if !fromToken && signed {
			storedToken := strings.TrimSpace(row.QrCborBase45Token.String)
			if storedToken == "" {
				// Signed data exists but the token needed to verify it is missing: fail closed.
				logger.Error("signed CoGS row has no stored QR token", "cogs_id", row.CogsID.String())
				return unavailable(false)
			}
			if vault == nil {
				return unavailable(true)
			}
			vctx, cancel := context.WithTimeout(ctx, 5*time.Second)
			defer cancel()
			res, err := vault.VerifyCoGSQRToken(vctx, &vaultpb.VerifyCoGSQRTokenRequest{QrCborBase45Token: storedToken})
			if err != nil || res == nil {
				logger.Warn("public CoGS serial verification unavailable", "err", err)
				return unavailable(true)
			}
			if !res.GetCryptographicSignatureValid() {
				return verdictOnly(VerdictNotValid, SignatureFailed, SignatureFailed)
			}
			ed25519, mldsa65 = SignatureVerified, SignatureVerified
		} else if !fromToken {
			ed25519, mldsa65 = SignatureNotChecked, SignatureNotChecked
		}

		body := cogsVerifyBody{
			Serial:     row.CertificateSerial.String,
			Advocate:   row.FullName,
			RollNumber: row.P105RollNumber,
			CheckedAt:  checkedAt,
			Ed25519:    ed25519,
			MLDSA65:    mldsa65,
			IsDemo:     row.IsDemo,
		}
		if row.ExpiresAt != nil {
			body.ExpiresAt = row.ExpiresAt.UTC().Format(time.RFC3339)
		}

		switch {
		case row.Status != "APPROVED":
			body.Verdict = VerdictNotValid
		case row.HasEnforcedSanction || row.LskPractisingStatus != "ACTIVE":
			body.Verdict = VerdictSanctioned
		case row.ExpiresAt == nil || !row.ExpiresAt.After(time.Now().UTC()):
			body.Verdict = VerdictExpired
		default:
			body.Verdict = VerdictValid
		}
		body.StatusText = publicStatusText(body.Verdict)
		return &verifyOutput{Status: http.StatusOK, Body: body}, nil
	})
}
