package httptransport

import (
	"context"
	"encoding/json"
	"fmt"
	"math/rand/v2"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"accmis-oag-platform/core-go/internal/identity"
	"accmis-oag-platform/core-go/internal/vaultpb"
	"github.com/danielgtaylor/huma/v2"
	"github.com/danielgtaylor/huma/v2/adapters/humachi"
	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
	"google.golang.org/grpc"
)

type slice2cScrubVault struct {
	vaultpb.SovereignVaultServiceClient
}

func (v *slice2cScrubVault) ScrubAggregateMetrics(_ context.Context, req *vaultpb.ScrubAggregateMetricsRequest, _ ...grpc.CallOption) (*vaultpb.ScrubAggregateMetricsResponse, error) {
	payload, _ := json.Marshal(map[string]any{
		"snapshot_timestamp_utc": req.GetSnapshotTimestampUtc(),
		"scalar_kpis":            req.GetScalarKpis(),
		"county_cells":           []any{},
		"soppec_cells":           []any{},
	})
	return &vaultpb.ScrubAggregateMetricsResponse{
		ScrubbedJsonPayload:  payload,
		SuppressedCellsCount: 0,
	}, nil
}

func TestScorecardDemoIsolation(t *testing.T) {
	pool := openTestPool(t)

	// Ensure a clean demo complaint exists and both views are refreshed.
	hfID := uuid.New()
	cID := uuid.New()
	ref := fmt.Sprintf("ACC/2098/%05d", rand.IntN(90000)+10000)
	_, err := pool.Exec(t.Context(),
		`INSERT INTO help_forms (help_form_id, intake_channel, complainant_id_hash, complainant_pii_enc, narrative_text, county_code, is_demo)
		 VALUES ($1, 'PUBLIC_WEB', repeat('e', 64), ''::bytea, 'demo scorecard probe', 47, TRUE)`,
		hfID,
	)
	if err != nil {
		t.Fatal(err)
	}
	_, err = pool.Exec(t.Context(),
		`INSERT INTO complaints (complaint_id, acc_ref_number, help_form_id, incident_date, county_code, is_demo)
		 VALUES ($1, $2, $3, DATE '2026-01-01', 47, TRUE)`,
		cID, ref, hfID,
	)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = pool.Exec(context.Background(), `DELETE FROM complaints WHERE complaint_id = $1`, cID)
		_, _ = pool.Exec(context.Background(), `DELETE FROM help_forms WHERE help_form_id = $1`, hfID)
		_, _ = pool.Exec(context.Background(), `SELECT accmis_refresh_quarterly_scorecard()`)
	})
	if _, err := pool.Exec(t.Context(), `SELECT accmis_refresh_quarterly_scorecard()`); err != nil {
		t.Fatal(err)
	}

	vault := &slice2cScrubVault{}
	prodRouter := chi.NewMux()
	RegisterExecutiveRoutes(humachi.New(prodRouter, huma.DefaultConfig("prod", "1")), pool, vault, false)
	demoRouter := chi.NewMux()
	RegisterExecutiveRoutes(humachi.New(demoRouter, huma.DefaultConfig("demo", "1")), pool, vault, true)

	recProd := httptest.NewRecorder()
	prodRouter.ServeHTTP(recProd, httptest.NewRequest(http.MethodGet, "/api/v1/executive/scorecard", nil))
	if recProd.Code != http.StatusOK {
		t.Fatalf("prod scorecard status=%d body=%s", recProd.Code, recProd.Body.String())
	}
	var prodBody scorecardBody
	_ = json.Unmarshal(recProd.Body.Bytes(), &prodBody)
	if prodBody.IncludesDemoData {
		t.Fatalf("production scorecard must set includes_demo_data=false")
	}

	recDemo := httptest.NewRecorder()
	demoRouter.ServeHTTP(recDemo, httptest.NewRequest(http.MethodGet, "/api/v1/executive/scorecard", nil))
	if recDemo.Code != http.StatusOK {
		t.Fatalf("demo scorecard status=%d body=%s", recDemo.Code, recDemo.Body.String())
	}
	var demoBody scorecardBody
	_ = json.Unmarshal(recDemo.Body.Bytes(), &demoBody)
	if !demoBody.IncludesDemoData {
		t.Fatalf("demo scorecard must set includes_demo_data=true when demo rows exist")
	}
	if demoBody.TotalRegisteredComplaints <= prodBody.TotalRegisteredComplaints {
		t.Fatalf("expected demo total_registered_complaints (%d) > prod (%d)", demoBody.TotalRegisteredComplaints, prodBody.TotalRegisteredComplaints)
	}
}

func TestIntakeFailsClosedWhenAccRefSeqExhausted(t *testing.T) {
	pool := openTestPool(t)
	hasher, err := identity.NewComplainantHasher("test-pepper-at-least-16-chars", 1)
	if err != nil {
		t.Fatal(err)
	}
	tracker, err := identity.NewTrackingCodeDeriver("test-tracking-key-at-least-32-bytes-long", 1)
	if err != nil {
		t.Fatal(err)
	}

	adminPool := pool
	if adminDSN := os.Getenv("ACCMIS_TEST_ADMIN_URL"); adminDSN != "" {
		ap, aErr := pgxpool.New(t.Context(), adminDSN)
		if aErr != nil {
			t.Fatal(aErr)
		}
		t.Cleanup(ap.Close)
		adminPool = ap
	}

	var prevVal int64
	var isCalled bool
	if err := adminPool.QueryRow(t.Context(), `SELECT last_value, is_called FROM acc_ref_number_seq`).Scan(&prevVal, &isCalled); err != nil {
		t.Fatal(err)
	}
	if _, err := adminPool.Exec(t.Context(), `SELECT setval('acc_ref_number_seq', 99999, true)`); err != nil {
		t.Skipf("cannot setval acc_ref_number_seq as current role (set ACCMIS_TEST_ADMIN_URL): %v", err)
	}
	t.Cleanup(func() {
		_, _ = adminPool.Exec(context.Background(), `SELECT setval('acc_ref_number_seq', $1, $2)`, prevVal, isCalled)
	})

	router := chi.NewMux()
	api := humachi.New(router, huma.DefaultConfig("seq-test", "1"))
	RegisterIntakeRoutes(api, pool, hasher, tracker, ActorAuth{})

	req := httptest.NewRequest(http.MethodPost, "/api/v1/complaints/intake",
		strings.NewReader(`{"county_code":47,"narrative_text":"Sequence exhaustion probe"}`))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Idempotency-Key", "seq-exhaust-"+uuid.New().String())
	req.Header.Set("X-Real-Ip", "198.51.100.77")
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	if rec.Code == http.StatusCreated {
		t.Fatalf("expected exhausted acc_ref_number_seq to fail intake, got 201")
	}
}
