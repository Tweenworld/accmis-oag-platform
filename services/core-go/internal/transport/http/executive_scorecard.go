package httptransport

import (
	"context"
	"encoding/json"
	"net/http"
	"strconv"
	"time"

	"accmis-oag-platform/core-go/internal/db/sqlcgen"
	"accmis-oag-platform/core-go/internal/vaultpb"
	"github.com/danielgtaylor/huma/v2"
	"github.com/jackc/pgx/v5/pgxpool"
)

const scorecardKAnonymityThreshold = 5

type scorecardBody struct {
	// AsOf is the timestamp the scrubbed snapshot was produced (RFC 3339, UTC).
	AsOf string `json:"as_of"`
	// ScrubSuppressedCells counts county/category cells the vault suppressed (count < k).
	ScrubSuppressedCells int64 `json:"scrub_suppressed_cells"`

	ActiveRunningFiles        int64  `json:"active_running_files"`
	WalkinCounterLogs         int64  `json:"walkin_counter_logs"`
	TotalRegisteredComplaints int64  `json:"total_registered_complaints"`
	CogsRequestsReceived      int64  `json:"cogs_requests_received"`
	CogsApprovedCount         int64  `json:"cogs_approved_count"`
	CogsDeniedCount           int64  `json:"cogs_denied_count"`
	IhadrReferredCount        int64  `json:"ihadr_referred_count"`
	IhadrSettledCount         int64  `json:"ihadr_settled_count"`
	IhadrEscalatedCount       int64  `json:"ihadr_escalated_count"`
	TotalRecoveredKES         string `json:"total_recovered_kes"`
	DtFilingsCount            int64  `json:"dt_filings_count"`
	DtTotalDispositions       int64  `json:"dt_total_dispositions"`
	ActiveSuspensionsCount    int64  `json:"active_suspensions_count"`
	ActiveStrikeoffsCount     int64  `json:"active_strikeoffs_count"`
	OutreachEventsCount       int64  `json:"outreach_events_count"`
	OutreachStudentsReached   int64  `json:"outreach_students_reached"`

	// Scrubbed cells exactly as returned by the vault (k >= 5, small cells nulled).
	CountyCells json.RawMessage `json:"county_cells"`
	SoppecCells json.RawMessage `json:"soppec_cells"`
}

// scrubbedPayload mirrors the Rust privacy_scrubber payload subset we consume.
type scrubbedPayload struct {
	SnapshotTimestampUTC string            `json:"snapshot_timestamp_utc"`
	ScalarKPIs           map[string]string `json:"scalar_kpis"`
	CountyCells          json.RawMessage   `json:"county_cells"`
	SoppecCells          json.RawMessage   `json:"soppec_cells"`
}

func requireCount(kpis map[string]string, key string) (int64, bool) {
	raw, ok := kpis[key]
	if !ok {
		return 0, false
	}
	parsed, err := strconv.ParseInt(raw, 10, 64)
	if err != nil || parsed < 0 {
		return 0, false
	}
	return parsed, true
}

func requireKES(kpis map[string]string, key string) (string, bool) {
	raw, ok := kpis[key]
	if !ok {
		return "", false
	}
	// The vault validates the exact `^[0-9]+\.[0-9]{2}$` grammar before returning it.
	if _, err := strconv.ParseFloat(raw, 64); err != nil {
		return "", false
	}
	return raw, true
}

// RegisterExecutiveRoutes serves the scrubbed 14-KPI scorecard. Raw materialised-view
// cells are never returned: an outage of the scrubber is a 503, not unscrubbed data.
func RegisterExecutiveRoutes(api huma.API, pool *pgxpool.Pool, vault vaultpb.SovereignVaultServiceClient) {
	huma.Register(api, huma.Operation{
		OperationID: "get-executive-scorecard",
		Method:      http.MethodGet,
		Path:        "/api/v1/executive/scorecard",
		Summary:     "Zero-PII, k-anonymised 14-KPI quarterly scorecard",
	}, func(ctx context.Context, _ *struct{}) (*struct{ Body scorecardBody }, error) {
		if pool == nil || vault == nil {
			return nil, huma.Error503ServiceUnavailable("scorecard scrubbing is unavailable")
		}
		q := sqlcgen.New(pool)
		row, err := q.GetQuarterlyAccScorecard(ctx)
		if err != nil {
			return nil, dbError("query quarterly scorecard", err)
		}
		counties, err := q.ListCountyCellsForScrub(ctx)
		if err != nil {
			return nil, dbError("query county cells", err)
		}
		soppec, err := q.ListSoppecCellsForScrub(ctx)
		if err != nil {
			return nil, dbError("query soppec cells", err)
		}

		scalars := map[string]string{
			"active_running_files":        strconv.FormatInt(row.ActiveRunningFiles, 10),
			"walkin_counter_logs":         strconv.FormatInt(row.WalkinCounterLogs, 10),
			"total_registered_complaints": strconv.FormatInt(row.TotalRegisteredComplaints, 10),
			"cogs_requests_received":      strconv.FormatInt(row.CogsRequestsReceived, 10),
			"cogs_approved_count":         strconv.FormatInt(row.CogsApprovedCount, 10),
			"cogs_denied_count":           strconv.FormatInt(row.CogsDeniedCount, 10),
			"ihadr_referred_count":        strconv.FormatInt(row.IhadrReferredCount, 10),
			"ihadr_settled_count":         strconv.FormatInt(row.IhadrSettledCount, 10),
			"ihadr_escalated_count":       strconv.FormatInt(row.IhadrEscalatedCount, 10),
			"total_recovered_kes":         row.TotalRecoveredKes.StringFixed(2),
			"dt_filings_count":            strconv.FormatInt(row.DtFilingsCount, 10),
			"dt_total_dispositions":       strconv.FormatInt(row.DtTotalDispositions, 10),
			"active_suspensions_count":    strconv.FormatInt(row.ActiveSuspensionsCount, 10),
			"active_strikeoffs_count":     strconv.FormatInt(row.ActiveStrikeoffsCount, 10),
			"outreach_events_count":       strconv.FormatInt(row.OutreachEventsCount, 10),
			"outreach_students_reached":   strconv.FormatInt(row.OutreachStudentsReached, 10),
		}

		countyCells := make([]*vaultpb.CountyMetricCell, 0, len(counties))
		for _, c := range counties {
			countyCells = append(countyCells, &vaultpb.CountyMetricCell{
				CountyCode:      c.CountyCode,
				CountyName:      c.CountyName,
				OfficeRegionId:  c.OfficeRegionID,
				ComplaintCount:  c.RawComplaintCount,
				TotalRecoveredKes: c.RawRecoveredKes.StringFixed(2),
			})
		}
		soppecCells := make([]*vaultpb.SoppecMetricCell, 0, len(soppec))
		for _, s := range soppec {
			soppecCells = append(soppecCells, &vaultpb.SoppecMetricCell{
				SoppecCode:      s.SoppecCode,
				AllegationCount: s.AllegationCount,
				TotalClaimedKes: s.TotalClaimedKes.StringFixed(2),
			})
		}

		// as_of is when the materialised view was last refreshed, not when this request ran.
		snapshot := row.ComputedAt.UTC().Format(time.RFC3339)
		res, err := vault.ScrubAggregateMetrics(ctx, &vaultpb.ScrubAggregateMetricsRequest{
			TargetSystem:        vaultpb.ExportTargetSystem_EXPORT_TARGET_SYSTEM_OAG_DASHBOARD,
			KAnonymityThreshold: scorecardKAnonymityThreshold,
			SnapshotTimestampUtc: snapshot,
			ScalarKpis:          scalars,
			CountyCells:         countyCells,
			SoppecCells:         soppecCells,
		})
		if err != nil || res == nil {
			logger.Error("scorecard scrubber unavailable", "err", err)
			return nil, huma.Error503ServiceUnavailable("scorecard scrubbing is unavailable")
		}

		var scrubbed scrubbedPayload
		if err := json.Unmarshal(res.GetScrubbedJsonPayload(), &scrubbed); err != nil {
			logger.Error("decode scrubbed scorecard payload", "err", err)
			return nil, huma.Error503ServiceUnavailable("scorecard scrubbing returned an invalid payload")
		}

		body := scorecardBody{
			AsOf:                 scrubbed.SnapshotTimestampUTC,
			ScrubSuppressedCells: int64(res.GetSuppressedCellsCount()),
			CountyCells:          scrubbed.CountyCells,
			SoppecCells:          scrubbed.SoppecCells,
		}
		if body.AsOf == "" {
			body.AsOf = snapshot
		}

		var ok bool
		if body.ActiveRunningFiles, ok = requireCount(scrubbed.ScalarKPIs, "active_running_files"); !ok {
			return nil, huma.Error503ServiceUnavailable("scorecard scrubbing omitted a required KPI")
		}
		if body.WalkinCounterLogs, ok = requireCount(scrubbed.ScalarKPIs, "walkin_counter_logs"); !ok {
			return nil, huma.Error503ServiceUnavailable("scorecard scrubbing omitted a required KPI")
		}
		if body.TotalRegisteredComplaints, ok = requireCount(scrubbed.ScalarKPIs, "total_registered_complaints"); !ok {
			return nil, huma.Error503ServiceUnavailable("scorecard scrubbing omitted a required KPI")
		}
		if body.CogsRequestsReceived, ok = requireCount(scrubbed.ScalarKPIs, "cogs_requests_received"); !ok {
			return nil, huma.Error503ServiceUnavailable("scorecard scrubbing omitted a required KPI")
		}
		if body.CogsApprovedCount, ok = requireCount(scrubbed.ScalarKPIs, "cogs_approved_count"); !ok {
			return nil, huma.Error503ServiceUnavailable("scorecard scrubbing omitted a required KPI")
		}
		if body.CogsDeniedCount, ok = requireCount(scrubbed.ScalarKPIs, "cogs_denied_count"); !ok {
			return nil, huma.Error503ServiceUnavailable("scorecard scrubbing omitted a required KPI")
		}
		if body.IhadrReferredCount, ok = requireCount(scrubbed.ScalarKPIs, "ihadr_referred_count"); !ok {
			return nil, huma.Error503ServiceUnavailable("scorecard scrubbing omitted a required KPI")
		}
		if body.IhadrSettledCount, ok = requireCount(scrubbed.ScalarKPIs, "ihadr_settled_count"); !ok {
			return nil, huma.Error503ServiceUnavailable("scorecard scrubbing omitted a required KPI")
		}
		if body.IhadrEscalatedCount, ok = requireCount(scrubbed.ScalarKPIs, "ihadr_escalated_count"); !ok {
			return nil, huma.Error503ServiceUnavailable("scorecard scrubbing omitted a required KPI")
		}
		if body.TotalRecoveredKES, ok = requireKES(scrubbed.ScalarKPIs, "total_recovered_kes"); !ok {
			return nil, huma.Error503ServiceUnavailable("scorecard scrubbing omitted a required KPI")
		}
		if body.DtFilingsCount, ok = requireCount(scrubbed.ScalarKPIs, "dt_filings_count"); !ok {
			return nil, huma.Error503ServiceUnavailable("scorecard scrubbing omitted a required KPI")
		}
		if body.DtTotalDispositions, ok = requireCount(scrubbed.ScalarKPIs, "dt_total_dispositions"); !ok {
			return nil, huma.Error503ServiceUnavailable("scorecard scrubbing omitted a required KPI")
		}
		if body.ActiveSuspensionsCount, ok = requireCount(scrubbed.ScalarKPIs, "active_suspensions_count"); !ok {
			return nil, huma.Error503ServiceUnavailable("scorecard scrubbing omitted a required KPI")
		}
		if body.ActiveStrikeoffsCount, ok = requireCount(scrubbed.ScalarKPIs, "active_strikeoffs_count"); !ok {
			return nil, huma.Error503ServiceUnavailable("scorecard scrubbing omitted a required KPI")
		}
		if body.OutreachEventsCount, ok = requireCount(scrubbed.ScalarKPIs, "outreach_events_count"); !ok {
			return nil, huma.Error503ServiceUnavailable("scorecard scrubbing omitted a required KPI")
		}
		if body.OutreachStudentsReached, ok = requireCount(scrubbed.ScalarKPIs, "outreach_students_reached"); !ok {
			return nil, huma.Error503ServiceUnavailable("scorecard scrubbing omitted a required KPI")
		}

		return &struct{ Body scorecardBody }{Body: body}, nil
	})
}
