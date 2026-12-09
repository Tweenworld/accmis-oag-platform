package httptransport

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math/rand/v2"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"accmis-oag-platform/core-go/internal/vaultpb"
	"github.com/danielgtaylor/huma/v2"
	"github.com/danielgtaylor/huma/v2/adapters/humachi"
	"github.com/go-chi/chi/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"google.golang.org/grpc"
)

// fakeVault implements only the RPCs these routes call; any other call panics on the nil interface.
type fakeVault struct {
	vaultpb.SovereignVaultServiceClient
	down          bool
	tokenSerial   string
	tokenValid    bool
	tokenValidity map[string]bool
	verifyCalls   int
	scrubCalls    int
	lastScrub     *vaultpb.ScrubAggregateMetricsRequest
}

func (f *fakeVault) VerifyCoGSQRToken(_ context.Context, in *vaultpb.VerifyCoGSQRTokenRequest, _ ...grpc.CallOption) (*vaultpb.VerifyCoGSQRTokenResponse, error) {
	f.verifyCalls++
	if f.down {
		return nil, errors.New("vault unreachable")
	}
	valid := f.tokenValid
	if v, ok := f.tokenValidity[in.GetQrCborBase45Token()]; ok {
		valid = v
	}
	return &vaultpb.VerifyCoGSQRTokenResponse{CryptographicSignatureValid: valid, CertificateSerial: f.tokenSerial}, nil
}

// ScrubAggregateMetrics mimics the Rust scrubber's contract: k>=5 suppression of cells.
func (f *fakeVault) ScrubAggregateMetrics(_ context.Context, in *vaultpb.ScrubAggregateMetricsRequest, _ ...grpc.CallOption) (*vaultpb.ScrubAggregateMetricsResponse, error) {
	f.scrubCalls++
	f.lastScrub = in
	if f.down {
		return nil, errors.New("vault unreachable")
	}
	k := int64(max(in.GetKAnonymityThreshold(), 5))
	suppressed := int32(0)
	counties := make([]map[string]any, 0, len(in.GetCountyCells()))
	for _, c := range in.GetCountyCells() {
		hide := c.GetComplaintCount() < k
		cell := map[string]any{"county_code": c.GetCountyCode(), "suppressed": hide, "complaint_count": nil}
		if hide {
			suppressed++
		} else {
			cell["complaint_count"] = c.GetComplaintCount()
		}
		counties = append(counties, cell)
	}
	payload, _ := json.Marshal(map[string]any{
		"snapshot_timestamp_utc": in.GetSnapshotTimestampUtc(),
		"scalar_kpis":            in.GetScalarKpis(),
		"county_cells":           counties,
		"soppec_cells":           []any{},
	})
	return &vaultpb.ScrubAggregateMetricsResponse{ScrubbedJsonPayload: payload, SuppressedCellsCount: suppressed}, nil
}

func publicTestPool(t *testing.T) *pgxpool.Pool {
	t.Helper()
	dsn := os.Getenv("ACCMIS_TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("ACCMIS_TEST_DATABASE_URL not set")
	}
	pool, err := pgxpool.New(t.Context(), dsn)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	return pool
}

func get(router http.Handler, path string) (int, map[string]any) {
	w := httptest.NewRecorder()
	router.ServeHTTP(w, httptest.NewRequest(http.MethodGet, path, nil))
	var body map[string]any
	_ = json.Unmarshal(w.Body.Bytes(), &body)
	return w.Code, body
}

func TestPublicVerifyIntegration(t *testing.T) {
	pool := publicTestPool(t)
	ctx := t.Context()
	year := 2090 + rand.IntN(9)
	base := rand.IntN(80000) + 1000
	serial := func(i int) string { return fmt.Sprintf("COGS-DEMO-%d-%05d", year, base+i) }
	roll := func(i int) string { return fmt.Sprintf("P.105/%d/%02d", 90000+base%9000+i, 26) }

	// Synthetic fixtures: one advocate per verdict.
	type fixture struct {
		status, lsk string
		expires     string
		sanction    bool
	}
	fixtures := []fixture{
		{"APPROVED", "ACTIVE", "NOW() + INTERVAL '30 days'", false}, // valid
		{"APPROVED", "ACTIVE", "NOW() - INTERVAL '1 day'", false},   // expired
		{"APPROVED", "ACTIVE", "NOW() + INTERVAL '30 days'", true},  // sanctioned
		{"REVOKED", "ACTIVE", "NOW() + INTERVAL '30 days'", false},  // not_valid
	}
	for i, f := range fixtures {
		var advocateID string
		if err := pool.QueryRow(ctx, `INSERT INTO advocates (p105_roll_number, full_name, registered_email, registered_phone, lsk_practising_status, is_demo)
			VALUES ($1, $2, 'synthetic@example.invalid', '+254700000000', $3, true) RETURNING advocate_id::text`,
			roll(i), fmt.Sprintf("Synthetic Advocate %d", i), f.lsk).Scan(&advocateID); err != nil {
			t.Fatal(err)
		}
		if _, err := pool.Exec(ctx, `INSERT INTO cogs_requests (advocate_id, certificate_serial, ecitizen_payment_ref, status, issued_at, expires_at, is_demo)
			VALUES ($1, $2, $3, $4, NOW() - INTERVAL '60 days', `+f.expires+`, true)`,
			advocateID, serial(i), "SYNTH-"+serial(i), f.status); err != nil {
			t.Fatal(err)
		}
		if f.sanction {
			if _, err := pool.Exec(ctx, `INSERT INTO advocate_sanctions (advocate_id, dtc_case_number, sanction_type, effective_from)
				VALUES ($1, $2, 'SUSPENSION', CURRENT_DATE - 1)`, advocateID, "DTC-SYNTH-"+serial(i)); err != nil {
				t.Fatal(err)
			}
		}
	}

	vault := &fakeVault{tokenValid: true, tokenSerial: serial(0)}
	router := chi.NewMux()
	RegisterPublicVerifyRoutes(humachi.New(router, huma.DefaultConfig("test", "1")), pool, vault)

	for i, want := range []string{VerdictValid, VerdictExpired, VerdictSanctioned, VerdictNotValid} {
		code, body := get(router, "/api/v1/public/cogs/verify?serial="+serial(i))
		if code != http.StatusOK || body["verdict"] != want {
			t.Errorf("serial %d: got %d %v, want 200 %s", i, code, body["verdict"], want)
		}
		if body["is_demo"] != true {
			t.Errorf("serial %d: demo row not flagged", i)
		}
		if body["ed25519"] != SignatureNotChecked || body["mldsa65"] != SignatureNotChecked {
			t.Errorf("serial %d: unsigned row must report not_checked, got %v/%v", i, body["ed25519"], body["mldsa65"])
		}
		if _, leaked := body["rationale"]; leaked {
			t.Errorf("serial %d: rationale must not be public", i)
		}
	}

	if code, body := get(router, "/api/v1/public/cogs/verify?serial="+serial(99)); code != http.StatusOK || body["verdict"] != VerdictNotFound {
		t.Errorf("unknown serial: got %d %v, want not_found", code, body["verdict"])
	}

	code, body := get(router, "/api/v1/public/cogs/verify?token=SYNTHETIC-TOKEN")
	if code != http.StatusOK || body["verdict"] != VerdictValid || body["ed25519"] != SignatureVerified || body["mldsa65"] != SignatureVerified {
		t.Errorf("valid token: got %d %v", code, body)
	}

	vault.tokenValid = false
	if _, body := get(router, "/api/v1/public/cogs/verify?token=SYNTHETIC-TOKEN"); body["ed25519"] != SignatureFailed {
		t.Errorf("bad signature must be reported as failed, got %v", body["ed25519"])
	}

	vault.down = true
	code, body = get(router, "/api/v1/public/cogs/verify?token=SYNTHETIC-TOKEN")
	if code != http.StatusServiceUnavailable || body["verdict"] != VerdictUnavailable || body["retryable"] != true || body["ed25519"] != SignatureUnknown {
		t.Errorf("vault outage: got %d %v, want 503 unavailable retryable unknown", code, body)
	}

	brokenRouter := chi.NewMux()
	RegisterPublicVerifyRoutes(humachi.New(brokenRouter, huma.DefaultConfig("test", "1")), nil, nil)
	if code, body := get(brokenRouter, "/api/v1/public/cogs/verify?serial="+serial(0)); code != http.StatusServiceUnavailable || body["verdict"] != VerdictUnavailable {
		t.Errorf("database outage: got %d %v, want 503 unavailable", code, body)
	}
}

func TestPublicVerifySignatureStates(t *testing.T) {
	pool := publicTestPool(t)
	ctx := t.Context()
	year := 2080 + rand.IntN(9)
	base := rand.IntN(70000) + 1000
	serial := func(i int) string { return fmt.Sprintf("COGS-DEMO-%d-%05d", year, base+i) }
	roll := func(i int) string { return fmt.Sprintf("P.105/%d/%02d", 80000+base%9000+i, 26) }

	insert := func(i int, signed bool, token string) {
		var advocateID string
		if err := pool.QueryRow(ctx, `INSERT INTO advocates (p105_roll_number, full_name, registered_email, registered_phone, lsk_practising_status, is_demo)
			VALUES ($1, $2, 'synthetic@example.invalid', '+254700000000', 'ACTIVE', true) RETURNING advocate_id::text`,
			roll(i), fmt.Sprintf("Synthetic Signature State %d", i)).Scan(&advocateID); err != nil {
			t.Fatal(err)
		}
		var signature any
		if signed {
			signature = "deadbeef"
		}
		var storedToken any
		if token != "" {
			storedToken = token
		}
		if _, err := pool.Exec(ctx, `INSERT INTO cogs_requests (
				advocate_id, certificate_serial, ecitizen_payment_ref, status,
				issued_at, expires_at, qr_cbor_signature_hex, qr_cbor_base45_token, is_demo
			) VALUES ($1, $2, $3, 'APPROVED', NOW() - INTERVAL '1 day', NOW() + INTERVAL '30 days', $4, $5, true)`,
			advocateID, serial(i), "SYNTH-SIG-"+serial(i), signature, storedToken); err != nil {
			t.Fatal(err)
		}
	}

	insert(0, false, "")               // unsigned register row
	insert(1, true, "STORED-GOOD")     // signed, the vault accepts it
	insert(2, true, "STORED-TAMPERED") // signed, one stored byte flipped => vault rejects

	vault := &fakeVault{tokenValidity: map[string]bool{"STORED-GOOD": true, "STORED-TAMPERED": false}}
	router := chi.NewMux()
	RegisterPublicVerifyRoutes(humachi.New(router, huma.DefaultConfig("test", "1")), pool, vault)

	// 1. Unsigned serial: register status, both signatures not_checked, no vault call.
	code, body := get(router, "/api/v1/public/cogs/verify?serial="+serial(0))
	if code != http.StatusOK || body["verdict"] != VerdictValid ||
		body["ed25519"] != SignatureNotChecked || body["mldsa65"] != SignatureNotChecked {
		t.Fatalf("unsigned serial: got %d %v, want 200 valid not_checked", code, body)
	}
	if vault.verifyCalls != 0 {
		t.Fatalf("unsigned serial called the vault %d time(s), want 0", vault.verifyCalls)
	}

	// 2. Signed serial: the vault is consulted and reports both signatures verified.
	code, body = get(router, "/api/v1/public/cogs/verify?serial="+serial(1))
	if code != http.StatusOK || body["verdict"] != VerdictValid ||
		body["ed25519"] != SignatureVerified || body["mldsa65"] != SignatureVerified {
		t.Fatalf("signed serial: got %d %v, want 200 verified/verified", code, body)
	}
	if vault.verifyCalls != 1 {
		t.Fatalf("signed serial used %d vault call(s), want 1", vault.verifyCalls)
	}

	// 3. Tampered stored signature: failed, and the verdict is never "valid".
	code, body = get(router, "/api/v1/public/cogs/verify?serial="+serial(2))
	if code != http.StatusOK || body["verdict"] != VerdictNotValid ||
		body["ed25519"] != SignatureFailed || body["mldsa65"] != SignatureFailed {
		t.Fatalf("tampered serial: got %d %v, want 200 not_valid failed/failed", code, body)
	}

	// 4. Vault down: a signed row is 503 unavailable (never a verdict); an unsigned row still works.
	vault.down = true
	code, body = get(router, "/api/v1/public/cogs/verify?serial="+serial(1))
	if code != http.StatusServiceUnavailable || body["verdict"] != VerdictUnavailable ||
		body["retryable"] != true || body["ed25519"] != SignatureUnknown {
		t.Fatalf("signed serial with vault down: got %d %v, want 503 unavailable retryable unknown", code, body)
	}
	code, body = get(router, "/api/v1/public/cogs/verify?serial="+serial(0))
	if code != http.StatusOK || body["verdict"] != VerdictValid ||
		body["ed25519"] != SignatureNotChecked || body["mldsa65"] != SignatureNotChecked {
		t.Fatalf("unsigned serial with vault down: got %d %v, want 200 not_checked", code, body)
	}

	// 5. No vault client at all: unsigned works, signed is unavailable, token form is unavailable.
	noVaultRouter := chi.NewMux()
	RegisterPublicVerifyRoutes(humachi.New(noVaultRouter, huma.DefaultConfig("test", "1")), pool, nil)
	if code, body := get(noVaultRouter, "/api/v1/public/cogs/verify?serial="+serial(0)); code != http.StatusOK || body["ed25519"] != SignatureNotChecked {
		t.Fatalf("unsigned serial without vault client: got %d %v, want 200 not_checked", code, body)
	}
	if code, body := get(noVaultRouter, "/api/v1/public/cogs/verify?serial="+serial(1)); code != http.StatusServiceUnavailable || body["verdict"] != VerdictUnavailable {
		t.Fatalf("signed serial without vault client: got %d %v, want 503 unavailable", code, body)
	}
	if code, body := get(noVaultRouter, "/api/v1/public/cogs/verify?token=STORED-GOOD"); code != http.StatusServiceUnavailable {
		t.Fatalf("token without vault client: got %d %v, want 503", code, body)
	}
}

func TestExecutiveScorecardIntegration(t *testing.T) {
	pool := publicTestPool(t)
	ctx := t.Context()

	// County 46 gets exactly one complaint: below k=5, so it must be suppressed.
	if _, err := pool.Exec(ctx, `INSERT INTO kenya_counties (county_code, county_name, office_region_id)
		VALUES (46, 'Synthetic small county', 'NAIROBI_HQ') ON CONFLICT DO NOTHING`); err != nil {
		t.Fatal(err)
	}
	var existing int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM complaints WHERE county_code = 46`).Scan(&existing); err != nil {
		t.Fatal(err)
	}
	if existing == 0 {
		var helpFormID string
		if err := pool.QueryRow(ctx, `INSERT INTO help_forms (intake_channel, complainant_id_hash, complainant_pii_enc, narrative_text, county_code, is_demo)
			VALUES ('ECITIZEN', repeat('d', 64), ''::bytea, 'synthetic small-cell narrative', 46, true) RETURNING help_form_id::text`).Scan(&helpFormID); err != nil {
			t.Fatal(err)
		}
		if _, err := pool.Exec(ctx, `INSERT INTO complaints (acc_ref_number, help_form_id, incident_date, county_code, is_demo)
			VALUES (format('ACC/2098/%s', lpad((floor(random()*99999))::int::text, 5, '0')), $1, CURRENT_DATE, 46, true)`, helpFormID); err != nil {
			t.Fatal(err)
		}
	}

	vault := &fakeVault{}
	router := chi.NewMux()
	RegisterExecutiveRoutes(humachi.New(router, huma.DefaultConfig("test", "1")), pool, vault, false)

	code, body := get(router, "/api/v1/executive/scorecard")
	if code != http.StatusOK {
		t.Fatalf("scorecard: %d %v", code, body)
	}
	if vault.scrubCalls != 1 || vault.lastScrub.GetKAnonymityThreshold() < 5 {
		t.Fatalf("scorecard did not go through the scrubber with k>=5")
	}
	if body["as_of"] == nil || body["as_of"] == "" {
		t.Fatal("as_of missing")
	}

	cells, _ := body["county_cells"].([]any)
	found := false
	for _, c := range cells {
		cell := c.(map[string]any)
		if cell["county_code"] == float64(46) {
			found = true
			if cell["suppressed"] != true || cell["complaint_count"] != nil {
				t.Fatalf("county 46 has 1 complaint but was not suppressed: %v", cell)
			}
		}
	}
	if !found {
		t.Fatal("county 46 missing from scrubbed response")
	}
	if strings.Contains(fmt.Sprint(body), "ACC/") {
		t.Fatal("scorecard leaked a complaint reference")
	}

	vault.down = true
	if code, _ := get(router, "/api/v1/executive/scorecard"); code != http.StatusServiceUnavailable {
		t.Fatalf("scrubber failure returned %d, want 503 (never unscrubbed data)", code)
	}
}
