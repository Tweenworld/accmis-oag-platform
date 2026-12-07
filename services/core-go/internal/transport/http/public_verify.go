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

// Signature check results are tri-state; a boolean would turn vault downtime into "false".
const (
	SignatureVerified = "verified"
	SignatureFailed   = "failed"
	SignatureUnknown  = "unknown"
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

func clientKey(forwardedFor, realIP string) string {
	if forwarded := strings.TrimSpace(forwardedFor); forwarded != "" {
		first := strings.TrimSpace(strings.Split(forwarded, ",")[0])
		if first != "" {
			return first
		}
	}
	if ip := strings.TrimSpace(realIP); ip != "" {
		return ip
	}
	// Kong always sets one of the headers above. The shared bucket only exists so a direct
	// connection cannot bypass the limit entirely.
	return "unattributed"
}

// RegisterPublicVerifyRoutes mounts the single public CoGS verifier endpoint.
// A separate registration keeps the existing route table (and its tests) unchanged.
func RegisterPublicVerifyRoutes(api huma.API, pool *pgxpool.Pool, vault vaultpb.SovereignVaultServiceClient) {
	byClient := ratelimit.New(60, time.Minute)
	bySerial := ratelimit.New(20, time.Minute)

	huma.Register(api, huma.Operation{
		OperationID: "verify-cogs-public",
		Method:      http.MethodGet,
		Path:        "/api/v1/public/cogs/verify",
		Summary:     "Public Certificate of Good Standing verification (serial or QR token)",
	}, func(ctx context.Context, in *struct {
		Serial        string `query:"serial" maxLength:"32" doc:"e.g. COGS-2026-00097"`
		Token         string `query:"token" maxLength:"4096" doc:"CBOR Base45 QR token"`
		XForwardedFor string `header:"X-Forwarded-For"`
		XRealIP       string `header:"X-Real-Ip"`
	}) (*verifyOutput, error) {
		key := clientKey(in.XForwardedFor, in.XRealIP)
		checkedAt := time.Now().In(eastAfricaTime).Format(time.RFC3339)
		unavailable := func() (*verifyOutput, error) {
			return &verifyOutput{
				Status: http.StatusServiceUnavailable,
				Body: cogsVerifyBody{
					Verdict:    VerdictUnavailable,
					CheckedAt:  checkedAt,
					Ed25519:    SignatureUnknown,
					MLDSA65:    SignatureUnknown,
					StatusText: publicStatusText(VerdictUnavailable),
					Retryable:  true,
				},
			}, nil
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
				return unavailable()
			}
			if !bySerial.Allow("token:" + key) {
				return nil, huma.Error429TooManyRequests("verification rate limit exceeded")
			}
			vctx, cancel := context.WithTimeout(ctx, 5*time.Second)
			defer cancel()
			res, err := vault.VerifyCoGSQRToken(vctx, &vaultpb.VerifyCoGSQRTokenRequest{QrCborBase45Token: token})
			if err != nil || res == nil {
				logger.Warn("public CoGS token verification unavailable", "err", err)
				return unavailable()
			}
			if !res.GetCryptographicSignatureValid() {
				ed25519, mldsa65 = SignatureFailed, SignatureFailed
			} else {
				ed25519, mldsa65 = SignatureVerified, SignatureVerified
			}
			serial = strings.ToUpper(strings.TrimSpace(res.GetCertificateSerial()))
			if serial == "" {
				return &verifyOutput{Status: http.StatusOK, Body: cogsVerifyBody{
					Verdict: VerdictNotValid, CheckedAt: checkedAt,
					Ed25519: ed25519, MLDSA65: mldsa65,
					StatusText: publicStatusText(VerdictNotValid),
				}}, nil
			}
		}

		if !bySerial.Allow("serial:" + serial) {
			return nil, huma.Error429TooManyRequests("verification rate limit exceeded")
		}
		if pool == nil {
			return unavailable()
		}
		row, err := sqlcgen.New(pool).GetCoGSVerificationBySerial(ctx, serial)
		if err != nil {
			if errors.Is(err, pgx.ErrNoRows) {
				verdict := VerdictNotFound
				if fromToken {
					verdict = VerdictNotValid
				}
				return &verifyOutput{Status: http.StatusOK, Body: cogsVerifyBody{
					Verdict: verdict, CheckedAt: checkedAt,
					Ed25519: ed25519, MLDSA65: mldsa65,
					StatusText: publicStatusText(verdict),
				}}, nil
			}
			logger.Error("public CoGS lookup failed", "err", err)
			return unavailable()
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
