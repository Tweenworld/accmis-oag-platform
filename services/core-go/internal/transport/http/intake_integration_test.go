package httptransport

import (
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"accmis-oag-platform/core-go/internal/identity"
	"github.com/danielgtaylor/huma/v2"
	"github.com/danielgtaylor/huma/v2/adapters/humachi"
	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
)

// Runs only when ACCMIS_TEST_DATABASE_URL points at a disposable database with
// migrations 001-006 applied and county 47 present. It connects as accmis_app_user.
func intakeTestRouter(t *testing.T) (*chi.Mux, *pgxpool.Pool) {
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
	hasher, err := identity.NewComplainantHasher("integration-test-pepper-0001", 1)
	if err != nil {
		t.Fatal(err)
	}
	router := chi.NewMux()
	api := humachi.New(router, huma.DefaultConfig("test", "1"))
	tracker, err := identity.NewTrackingCodeDeriver(identity.DevTrackingCodeKey, 1)
	if err != nil {
		t.Fatal(err)
	}
	RegisterIntakeRoutes(api, pool, hasher, tracker, ActorAuth{})
	return router, pool
}

func postIntake(router http.Handler, key, body, ip string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodPost, "/api/v1/complaints/intake", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Idempotency-Key", key)
	// The TCP peer is the client. The forwarding header is present but must be
	// ignored: TRUSTED_PROXY_CIDRS is unset, so nothing in front of us is trusted.
	req.RemoteAddr = net.JoinHostPort(ip, "40123")
	req.Header.Set("X-Forwarded-For", "203.0.113.250")
	w := httptest.NewRecorder()
	router.ServeHTTP(w, req)
	return w
}

func TestIntakeIntegration(t *testing.T) {
	router, pool := intakeTestRouter(t)
	ctx := t.Context()

	t.Run("stores complaint, audit entry and outbox row; replays identically", func(t *testing.T) {
		key := "it-" + uuid.NewString()
		// A fresh synthetic ID each run: the same ID is limited to 3 forms per 24h (R44).
		nationalID := fmt.Sprintf("%08d", time.Now().UnixNano()%100000000)
		body := `{"intake_channel":"ECITIZEN","county_code":47,"narrative_text":"Advocate kept my land sale proceeds","complainant_id":"` + nationalID + `","allegations":[{"soppec_code":"WITHHOLDING_FUNDS","claimed_amount":"150000.00"}]}`
		first := postIntake(router, key, body, "198.51.100.1")
		if first.Code != http.StatusCreated {
			t.Fatalf("first submit: %d %s", first.Code, first.Body)
		}
		var got intakeResponseBody
		if err := json.Unmarshal(first.Body.Bytes(), &got); err != nil {
			t.Fatal(err)
		}
		if got.ComplaintID == "" || !strings.HasPrefix(got.AccRefNumber, "ACC/") || got.RegistrationState != "PENDING_DEADLINE_WORKFLOW" {
			t.Fatalf("unexpected response: %+v", got)
		}
		if got.Section53DueAt != "" {
			t.Fatalf("deadline must be empty before notice service, got %q", got.Section53DueAt)
		}

		var outboxRows, auditRows, allegationRows int
		var claimed string
		if err := pool.QueryRow(ctx, `SELECT count(*) FROM outbox WHERE aggregate_id = $1 AND kind = 'SECTION53_WORKFLOW' AND published_at IS NULL`, got.ComplaintID).Scan(&outboxRows); err != nil {
			t.Fatal(err)
		}
		if err := pool.QueryRow(ctx, `SELECT count(*) FROM audit_merkle_log WHERE resource_id = $1 AND action_type = 'INTAKE_REGISTERED'`, got.ComplaintID).Scan(&auditRows); err != nil {
			t.Fatal(err)
		}
		if err := pool.QueryRow(ctx, `SELECT count(*), max(claimed_amount)::text FROM complaint_allegations WHERE complaint_id = $1`, got.ComplaintID).Scan(&allegationRows, &claimed); err != nil {
			t.Fatal(err)
		}
		if outboxRows != 1 || auditRows != 1 || allegationRows != 1 || claimed != "150000.00" {
			t.Fatalf("outbox=%d audit=%d allegations=%d claimed=%s; want 1/1/1/150000.00", outboxRows, auditRows, allegationRows, claimed)
		}

		var storedHash string
		if err := pool.QueryRow(ctx, `SELECT hf.complainant_id_hash FROM complaints c JOIN help_forms hf USING (help_form_id) WHERE c.complaint_id = $1`, got.ComplaintID).Scan(&storedHash); err != nil {
			t.Fatal(err)
		}
		if strings.Contains(storedHash, nationalID) || len(storedHash) != 64 {
			t.Fatalf("identifier stored in a reversible form: %q", storedHash)
		}

		replay := postIntake(router, key, body, "198.51.100.1")
		if replay.Code != http.StatusCreated || replay.Body.String() != first.Body.String() {
			t.Fatalf("replay must return the stored response: %d %s", replay.Code, replay.Body)
		}
		var complaints int
		if err := pool.QueryRow(ctx, `SELECT count(*) FROM complaints WHERE complaint_id = $1`, got.ComplaintID).Scan(&complaints); err != nil {
			t.Fatal(err)
		}
		if complaints != 1 {
			t.Fatalf("replay created %d complaints", complaints)
		}
	})

	t.Run("same key with a different body is 422", func(t *testing.T) {
		key := "it-" + uuid.NewString()
		if w := postIntake(router, key, `{"intake_channel":"ECITIZEN","county_code":47,"narrative_text":"first body"}`, "198.51.100.2"); w.Code != http.StatusCreated {
			t.Fatalf("setup: %d %s", w.Code, w.Body)
		}
		if w := postIntake(router, key, `{"intake_channel":"ECITIZEN","county_code":47,"narrative_text":"different body"}`, "198.51.100.2"); w.Code != http.StatusUnprocessableEntity {
			t.Fatalf("got %d, want 422: %s", w.Code, w.Body)
		}
	})

	t.Run("concurrent duplicates create exactly one complaint", func(t *testing.T) {
		key := "it-" + uuid.NewString()
		body := `{"intake_channel":"WALK_IN","county_code":47,"narrative_text":"concurrent flush from two tabs"}`
		const n = 6
		var wg sync.WaitGroup
		codes := make([]int, n)
		bodies := make([]string, n)
		for i := range n {
			wg.Add(1)
			go func(i int) {
				defer wg.Done()
				w := postIntake(router, key, body, "198.51.100.3")
				codes[i], bodies[i] = w.Code, w.Body.String()
			}(i)
		}
		wg.Wait()
		for i := range n {
			// An in-flight duplicate waits on the key's row lock and then replays the stored
			// response, so 409 is never needed in practice; it remains a valid outcome.
			if codes[i] != http.StatusCreated && codes[i] != http.StatusConflict {
				t.Fatalf("request %d: %d %s", i, codes[i], bodies[i])
			}
		}
		var count int
		if err := pool.QueryRow(ctx, `SELECT count(*) FROM idempotency_keys k JOIN complaints c ON c.complaint_id::text = k.response_json->>'complaint_id' WHERE k.key = $1`, key).Scan(&count); err != nil {
			t.Fatal(err)
		}
		if count != 1 {
			t.Fatalf("concurrent duplicates produced %d complaints", count)
		}
	})

	t.Run("crisis submission is stored and flagged, with helplines", func(t *testing.T) {
		w := postIntake(router, "it-"+uuid.NewString(), `{"intake_channel":"ECITIZEN","county_code":47,"narrative_text":"I want to die, the advocate took everything"}`, "198.51.100.4")
		if w.Code != http.StatusCreated {
			t.Fatalf("crisis submission must be stored: %d %s", w.Code, w.Body)
		}
		var got intakeResponseBody
		if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil {
			t.Fatal(err)
		}
		if got.Crisis == nil || got.Crisis.Helpline != "1199" || got.Crisis.Emergency != "999" || got.ComplaintID == "" {
			t.Fatalf("crisis response incomplete: %+v", got)
		}
		var flag string
		var distress bool
		if err := pool.QueryRow(ctx, `SELECT hf.crisis_flag, c.is_high_distress_case FROM complaints c JOIN help_forms hf USING (help_form_id) WHERE c.complaint_id = $1`, got.ComplaintID).Scan(&flag, &distress); err != nil {
			t.Fatal(err)
		}
		if flag == "NONE" || !distress {
			t.Fatalf("crisis not flagged for human follow-up: flag=%s distress=%v", flag, distress)
		}
	})
}
