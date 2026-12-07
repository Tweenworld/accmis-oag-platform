package httptransport

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"sync"
	"time"

	"accmis-oag-platform/core-go/internal/db/sqlcgen"
	"accmis-oag-platform/core-go/internal/identity"
	"accmis-oag-platform/core-go/internal/ratelimit"
	"github.com/danielgtaylor/huma/v2"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

type trackerStageInfo struct {
	Stage    string
	NextStep string
}

func mapComplaintStateToTrackerStage(state string) trackerStageInfo {
	switch strings.ToUpper(strings.TrimSpace(state)) {
	case "STAGED", "LEGACY_STAGED", "REGISTERED":
		return trackerStageInfo{Stage: "RECEIVED", NextStep: "track.next.received"}
	case "PRELIMINARY_INQUIRY", "AWAITING_HC_TAXATION", "AWAITING_SUPERVISOR", "AWAITING_COMMISSION_SITTING":
		return trackerStageInfo{Stage: "PRELIMINARY_INQUIRY", NextStep: "track.next.preliminaryInquiry"}
	case "IHADR_ACTIVE":
		return trackerStageInfo{Stage: "IHADR_MEDIATION", NextStep: "track.next.ihadrMediation"}
	case "TRIBUNAL_PROSECUTION":
		return trackerStageInfo{Stage: "TRIBUNAL_PROSECUTION", NextStep: "track.next.tribunalProsecution"}
	case "CLOSED_NO_PRIMA_FACIE", "CLOSED_RECONCILED", "DT_SETTLED", "DT_CONVICTED", "DT_WITHDRAWN", "DT_ABATED", "DT_ACQUITTED":
		return trackerStageInfo{Stage: "CLOSED", NextStep: "track.next.closed"}
	default:
		return trackerStageInfo{Stage: "RECEIVED", NextStep: "track.next.received"}
	}
}

type failureDelayTracker struct {
	mu      sync.Mutex
	entries map[string]failureEntry
}

type failureEntry struct {
	count int
	until time.Time
}

func newFailureDelayTracker() *failureDelayTracker {
	return &failureDelayTracker{entries: make(map[string]failureEntry)}
}

func (f *failureDelayTracker) recordFailure(key string) time.Duration {
	now := time.Now()
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.entries) > 2048 {
		for k, e := range f.entries {
			if now.After(e.until) {
				delete(f.entries, k)
			}
		}
	}
	e := f.entries[key]
	if now.After(e.until) {
		e.count = 0
	}
	e.count++
	e.until = now.Add(5 * time.Minute)
	f.entries[key] = e
	if e.count <= 1 {
		return 0
	}
	delay := time.Duration(e.count-1) * 75 * time.Millisecond
	if delay > 500*time.Millisecond {
		delay = 500 * time.Millisecond
	}
	return delay
}

func (f *failureDelayTracker) reset(key string) {
	f.mu.Lock()
	delete(f.entries, key)
	f.mu.Unlock()
}

type publicTrackerResponse struct {
	CacheControl string `header:"Cache-Control"`
	Body         struct {
		Stage          string `json:"stage" enum:"RECEIVED,PRELIMINARY_INQUIRY,IHADR_MEDIATION,TRIBUNAL_PROSECUTION,CLOSED"`
		StageEnteredAt string `json:"stage_entered_at"`
		NextStep       string `json:"next_step"`
		IsDemo         bool   `json:"is_demo"`
	}
}

// RegisterPublicTrackerRoutes mounts POST /api/v1/public/complaints/track.
// Both unknown references and wrong codes perform equivalent HMAC work and return
// byte-identical 404 responses with Cache-Control: no-store.
func RegisterPublicTrackerRoutes(api huma.API, pool *pgxpool.Pool, tracker *identity.TrackingCodeDeriver) {
	byIP := ratelimit.New(20, time.Minute)
	failures := newFailureDelayTracker()

	huma.Register(api, huma.Operation{
		OperationID: "track-public-complaint",
		Method:      http.MethodPost,
		Path:        "/api/v1/public/complaints/track",
		Summary:     "Look up minimal public stage of a complaint using reference and tracking code",
	}, func(ctx context.Context, in *struct {
		XForwardedFor string `header:"X-Forwarded-For"`
		XRealIP       string `header:"X-Real-Ip"`
		Body          struct {
			Ref  string `json:"ref" minLength:"3" maxLength:"64" required:"true"`
			Code string `json:"code" minLength:"6" maxLength:"32" required:"true"`
		}
	}) (*publicTrackerResponse, error) {
		if pool == nil || tracker == nil {
			return nil, huma.ErrorWithHeaders(
				huma.Error503ServiceUnavailable("public tracker is unavailable"),
				http.Header{"Cache-Control": {"no-store"}},
			)
		}

		ipKey := clientKey(in.XForwardedFor, in.XRealIP)
		if !byIP.Allow(ipKey) {
			return nil, huma.ErrorWithHeaders(
				huma.Error429TooManyRequests("tracker rate limit exceeded"),
				http.Header{"Cache-Control": {"no-store"}},
			)
		}

		ref := strings.ToUpper(strings.TrimSpace(in.Body.Ref))
		row, err := sqlcgen.New(pool).GetComplaintForPublicTracker(ctx, ref)
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return nil, huma.ErrorWithHeaders(
				dbError("public tracker lookup", err),
				http.Header{"Cache-Control": {"no-store"}},
			)
		}

		// Constant-time verification even when the reference does not exist so both
		// failure paths perform equivalent HMAC work.
		targetID := uuid.Nil
		found := err == nil
		if found {
			targetID = row.ComplaintID
		}
		valid := tracker.Verify(targetID, in.Body.Code)
		if !found || !valid {
			if delay := failures.recordFailure(ipKey); delay > 0 {
				t := time.NewTimer(delay)
				select {
				case <-ctx.Done():
					t.Stop()
				case <-t.C:
				}
			}
			return nil, huma.ErrorWithHeaders(
				huma.Error404NotFound("tracking reference or code is invalid"),
				http.Header{"Cache-Control": {"no-store"}},
			)
		}

		failures.reset(ipKey)
		mapped := mapComplaintStateToTrackerStage(row.CurrentState)
		enteredAt := row.UpdatedAt
		if enteredAt.IsZero() {
			enteredAt = row.CreatedAt
		}

		res := &publicTrackerResponse{CacheControl: "no-store"}
		res.Body.Stage = mapped.Stage
		res.Body.StageEnteredAt = enteredAt.UTC().Format(time.RFC3339)
		res.Body.NextStep = mapped.NextStep
		res.Body.IsDemo = row.IsDemo
		return res, nil
	})
}
