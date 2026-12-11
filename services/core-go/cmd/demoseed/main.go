// Command demoseed signs the demonstration Certificate of Good Standing through
// the real Rust vault and stores the resulting QR token in the register.
//
// It exists so the public verifier can be demonstrated end to end against a
// genuinely signed certificate instead of a fabricated signature. It is
// deliberately narrow:
//
//   - it refuses to run unless DEMO_MODE=true and ENV is not production;
//   - it only touches the row whose serial is COGS-DEMO-VALID-001 and is_demo = true;
//   - it is idempotent: if the row already carries a token, the token is verified
//     rather than re-signed, and a token that does not verify is an error;
//   - it never prints the token, the private key or any personal data.
//
// Usage (inside the data network, or with the vault reachable):
//
//	DEMO_MODE=true ENV=demo go run ./cmd/demoseed
package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"strings"
	"time"

	appconfig "accmis-oag-platform/core-go/internal/config"
	"accmis-oag-platform/core-go/internal/vaultconn"
	"accmis-oag-platform/core-go/internal/vaultpb"
	"github.com/jackc/pgx/v5/pgxpool"
)

// DemoSignedSerial is the single register row this command may sign. The other
// demo certificates stay unsigned on purpose (expired, sanctioned, unsigned).
const DemoSignedSerial = "COGS-DEMO-VALID-001"

func envOr(key, fallback string) string {
	if value := os.Getenv(key); value != "" {
		return value
	}
	return fallback
}

// demoEnvironment refuses production and any run without the explicit demo flag.
func demoEnvironment(getenv func(string) string) error {
	if getenv == nil {
		return errors.New("environment reader is nil")
	}
	if !appconfig.Truthy(getenv("DEMO_MODE")) {
		return errors.New("DEMO_MODE=true is required; demo signing refuses to guess")
	}
	if appconfig.IsProduction(getenv("ENV")) {
		return errors.New("refusing to sign demo certificates with ENV=production")
	}
	return appconfig.EnforceDemoGuards(getenv("ENV"), getenv)
}

type demoCertificate struct {
	CogsID       string
	Serial       string
	FullName     string
	P105         string
	LawFirmName  string
	ApprovedBy   string
	IssuedAt     time.Time
	ExpiresAt    time.Time
	SignatureHex *string
	StoredToken  *string
	PDFWormKey   *string
}

func loadCertificate(ctx context.Context, pool *pgxpool.Pool, serial string) (demoCertificate, error) {
	var cert demoCertificate
	err := pool.QueryRow(ctx, `
		SELECT c.cogs_id::text,
		       c.certificate_serial,
		       a.full_name,
		       a.p105_roll_number,
		       COALESCE(a.law_firm_name, ''),
		       COALESCE(so.full_name, 'Commission Demo'),
		       c.issued_at,
		       c.expires_at,
		       c.qr_cbor_signature_hex,
		       c.qr_cbor_base45_token,
		       c.signed_pdf_worm_key
		FROM cogs_requests c
		JOIN advocates a ON a.advocate_id = c.advocate_id
		LEFT JOIN staff_officers so ON so.officer_id = c.decided_by_counsel_id
		WHERE c.certificate_serial = $1
		  AND c.is_demo
		  AND c.status = 'APPROVED'`, serial).
		Scan(
			&cert.CogsID, &cert.Serial, &cert.FullName, &cert.P105, &cert.LawFirmName,
			&cert.ApprovedBy, &cert.IssuedAt, &cert.ExpiresAt,
			&cert.SignatureHex, &cert.StoredToken, &cert.PDFWormKey,
		)
	if err != nil {
		return cert, fmt.Errorf("load demo certificate %s (run `make seed-demo` first): %w", serial, err)
	}
	return cert, nil
}

func verifyToken(ctx context.Context, client vaultpb.SovereignVaultServiceClient, token, wantSerial string) (*vaultpb.VerifyCoGSQRTokenResponse, error) {
	vctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	res, err := client.VerifyCoGSQRToken(vctx, &vaultpb.VerifyCoGSQRTokenRequest{QrCborBase45Token: token})
	if err != nil {
		return nil, fmt.Errorf("vault token verification: %w", err)
	}
	if res == nil || !res.GetCryptographicSignatureValid() {
		return res, errors.New("vault rejected the CoGS token signature")
	}
	if got := strings.ToUpper(strings.TrimSpace(res.GetCertificateSerial())); got != wantSerial {
		return res, fmt.Errorf("token serial %q does not match register serial %q", got, wantSerial)
	}
	return res, nil
}

func run(ctx context.Context, logger *slog.Logger, getenv func(string) string) error {
	if err := demoEnvironment(getenv); err != nil {
		return err
	}

	dbURL := strings.TrimSpace(getenv("DATABASE_URL"))
	if dbURL == "" {
		return errors.New("DATABASE_URL is required")
	}
	pool, err := pgxpool.New(ctx, dbURL)
	if err != nil {
		return fmt.Errorf("connect postgres: %w", err)
	}
	defer pool.Close()

	cert, err := loadCertificate(ctx, pool, DemoSignedSerial)
	if err != nil {
		return err
	}
	logger.Info("demo certificate loaded", "serial", cert.Serial, "is_demo", true)

	conn, err := vaultconn.DialFromEnv(envOr("RUST_VAULT_GRPC_ADDR", "crypto-vault-rust:50051"))
	if err != nil {
		return fmt.Errorf("dial vault: %w", err)
	}
	defer func() { _ = conn.Close() }()
	client := vaultpb.NewSovereignVaultServiceClient(conn)

	alreadySigned := cert.SignatureHex != nil && strings.TrimSpace(*cert.SignatureHex) != ""
	storedToken := ""
	if cert.StoredToken != nil {
		storedToken = strings.TrimSpace(*cert.StoredToken)
	}

	if alreadySigned {
		if storedToken == "" {
			return errors.New("certificate carries a signature but no stored token: refusing to overwrite an unknown state")
		}
		if _, err := verifyToken(ctx, client, storedToken, cert.Serial); err != nil {
			return fmt.Errorf("existing demo certificate does not verify (possible tamper): %w", err)
		}
		logger.Info("demo certificate already signed and verified; nothing to do", "serial", cert.Serial)
		return nil
	}

	sctx, cancel := context.WithTimeout(ctx, 60*time.Second)
	defer cancel()
	signed, err := client.SignCoGSCertificate(sctx, &vaultpb.SignCoGSCertificateRequest{
		CogsId:                cert.CogsID,
		CertificateSerial:     cert.Serial,
		AdvocateFullName:      cert.FullName,
		P105RollNumber:        cert.P105,
		LawFirmName:           cert.LawFirmName,
		IssuedAtUtc:           cert.IssuedAt.UTC().Format(time.RFC3339),
		ExpiresAtUtc:          cert.ExpiresAt.UTC().Format(time.RFC3339),
		ApprovedByCounselName: cert.ApprovedBy,
	})
	if err != nil {
		return fmt.Errorf("sign CoGS certificate: %w", err)
	}
	if err := checkSignedResponse(signed); err != nil {
		return err
	}

	// Prove the stored artefact verifies before writing anything to the register.
	if _, err := verifyToken(ctx, client, signed.GetQrCborBase45Token(), cert.Serial); err != nil {
		return fmt.Errorf("freshly signed token failed verification: %w", err)
	}

	tag, err := pool.Exec(ctx, `
		UPDATE cogs_requests
		SET qr_cbor_signature_hex = $2,
		    qr_cbor_base45_token = $3,
		    signed_pdf_worm_key = $4
		WHERE cogs_id = $1
		  AND is_demo
		  AND (qr_cbor_signature_hex IS NULL OR qr_cbor_signature_hex = '')`,
		cert.CogsID, signed.GetQrCborSignatureHex(), signed.GetQrCborBase45Token(), signed.GetSignedPdfWormKey())
	if err != nil {
		return fmt.Errorf("store signed demo certificate: %w", err)
	}
	if tag.RowsAffected() != 1 {
		return errors.New("demo certificate changed while signing; re-run to verify the stored state")
	}

	logger.Info("demo certificate signed and verified",
		"serial", cert.Serial,
		"pdf_sha256", signed.GetPdfSha256Digest(),
		"worm_key", signed.GetSignedPdfWormKey(),
		"token_chars", len(signed.GetQrCborBase45Token()),
	)
	return nil
}

func checkSignedResponse(signed *vaultpb.SignCoGSCertificateResponse) error {
	if signed == nil {
		return errors.New("vault returned an empty signing response")
	}
	if strings.TrimSpace(signed.GetQrCborBase45Token()) == "" {
		return errors.New("vault returned no QR token")
	}
	if strings.TrimSpace(signed.GetQrCborSignatureHex()) == "" {
		return errors.New("vault returned no ML-DSA signature")
	}
	if strings.TrimSpace(signed.GetSignedPdfWormKey()) == "" {
		return errors.New("vault returned no WORM key for the signed certificate")
	}
	return nil
}

func main() {
	logger := slog.New(slog.NewTextHandler(os.Stdout, &slog.HandlerOptions{Level: slog.LevelInfo}))
	if err := run(context.Background(), logger, os.Getenv); err != nil {
		logger.Error("demoseed failed", "err", err)
		os.Exit(1)
	}
}
