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
	// IncludesDemoData is true only when DEMO_MODE=true and demo rows are included.
	IncludesDemoData bool `json:"includes_demo_data"`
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
// Production mode (demoMode=false) excludes all is_demo rows; demo mode includes them
// and sets includes_demo_data=true when present.
func RegisterExecutiveRoutes(api huma.API, pool *pgxpool.Pool, vault vaultpb.SovereignVaultServiceClient, demoMode bool) {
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
		var (
			computedAt                time.Time
			includesDemo              bool
			activeRunningFiles        int64
			walkinCounterLogs         int64
			totalRegisteredComplaints int64
			cogsRequestsReceived      int64
			cogsApprovedCount         int64
			cogsDeniedCount           int64
			ihadrReferredCount        int64
			ihadrSettledCount         int64
			ihadrEscalatedCount       int64
			totalRecoveredKes         string
			dtFilingsCount            int64
			dtTotalDispositions       int64
			activeSuspensionsCount    int64
			activeStrikeoffsCount     int64
			outreachEventsCount       int64
			outreachStudentsReached   int64
			countyCells               []*vaultpb.CountyMetricCell
			soppecCells               []*vaultpb.SoppecMetricCell
		)

		if demoMode {
			row, err := q.GetQuarterlyAccScorecardDemo(ctx)
			if err != nil {
				return nil, dbError("query demo quarterly scorecard", err)
			}
			counties, err := q.ListCountyCellsForScrubDemo(ctx)
			if err != nil {
				return nil, dbError("query demo county cells", err)
			}
			soppec, err := q.ListSoppecCellsForScrubDemo(ctx)
			if err != nil {
				return nil, dbError("query demo soppec cells", err)
			}
			computedAt = row.ComputedAt
			includesDemo = row.IncludesDemoData.Valid && row.IncludesDemoData.Bool
			activeRunningFiles = row.ActiveRunningFiles
			walkinCounterLogs = row.WalkinCounterLogs
			totalRegisteredComplaints = row.TotalRegisteredComplaints
			cogsRequestsReceived = row.CogsRequestsReceived
			cogsApprovedCount = row.CogsApprovedCount
			cogsDeniedCount = row.CogsDeniedCount
			ihadrReferredCount = row.IhadrReferredCount
			ihadrSettledCount = row.IhadrSettledCount
			ihadrEscalatedCount = row.IhadrEscalatedCount
			totalRecoveredKes = row.TotalRecoveredKes.StringFixed(2)
			dtFilingsCount = row.DtFilingsCount
			dtTotalDispositions = row.DtTotalDispositions
			activeSuspensionsCount = row.ActiveSuspensionsCount
			activeStrikeoffsCount = row.ActiveStrikeoffsCount
			outreachEventsCount = row.OutreachEventsCount
			outreachStudentsReached = row.OutreachStudentsReached
			countyCells = make([]*vaultpb.CountyMetricCell, 0, len(counties))
			for _, c := range counties {
				countyCells = append(countyCells, &vaultpb.CountyMetricCell{
					CountyCode:        c.CountyCode,
					CountyName:        c.CountyName,
					OfficeRegionId:    c.OfficeRegionID,
					ComplaintCount:    c.RawComplaintCount,
					TotalRecoveredKes: c.RawRecoveredKes.StringFixed(2),
				})
			}
			soppecCells = make([]*vaultpb.SoppecMetricCell, 0, len(soppec))
			for _, s := range soppec {
				soppecCells = append(soppecCells, &vaultpb.SoppecMetricCell{
					SoppecCode:      s.SoppecCode,
					AllegationCount: s.AllegationCount,
					TotalClaimedKes: s.TotalClaimedKes.StringFixed(2),
				})
			}
		} else {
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
			computedAt = row.ComputedAt
			includesDemo = false
			activeRunningFiles = row.ActiveRunningFiles
			walkinCounterLogs = row.WalkinCounterLogs
			totalRegisteredComplaints = row.TotalRegisteredComplaints
			cogsRequestsReceived = row.CogsRequestsReceived
			cogsApprovedCount = row.CogsApprovedCount
			cogsDeniedCount = row.CogsDeniedCount
			ihadrReferredCount = row.IhadrReferredCount
			ihadrSettledCount = row.IhadrSettledCount
			ihadrEscalatedCount = row.IhadrEscalatedCount
			totalRecoveredKes = row.TotalRecoveredKes.StringFixed(2)
			dtFilingsCount = row.DtFilingsCount
			dtTotalDispositions = row.DtTotalDispositions
			activeSuspensionsCount = row.ActiveSuspensionsCount
			activeStrikeoffsCount = row.ActiveStrikeoffsCount
			outreachEventsCount = row.OutreachEventsCount
			outreachStudentsReached = row.OutreachStudentsReached
			countyCells = make([]*vaultpb.CountyMetricCell, 0, len(counties))
			for _, c := range counties {
				countyCells = append(countyCells, &vaultpb.CountyMetricCell{
					CountyCode:        c.CountyCode,
					CountyName:        c.CountyName,
					OfficeRegionId:    c.OfficeRegionID,
					ComplaintCount:    c.RawComplaintCount,
					TotalRecoveredKes: c.RawRecoveredKes.StringFixed(2),
				})
			}
			soppecCells = make([]*vaultpb.SoppecMetricCell, 0, len(soppec))
			for _, s := range soppec {
				soppecCells = append(soppecCells, &vaultpb.SoppecMetricCell{
					SoppecCode:      s.SoppecCode,
					AllegationCount: s.AllegationCount,
					TotalClaimedKes: s.TotalClaimedKes.StringFixed(2),
				})
			}
		}

		scalars := map[string]string{
			"active_running_files":        strconv.FormatInt(activeRunningFiles, 10),
			"walkin_counter_logs":         strconv.FormatInt(walkinCounterLogs, 10),
			"total_registered_complaints": strconv.FormatInt(totalRegisteredComplaints, 10),
			"cogs_requests_received":      strconv.FormatInt(cogsRequestsReceived, 10),
			"cogs_approved_count":         strconv.FormatInt(cogsApprovedCount, 10),
			"cogs_denied_count":           strconv.FormatInt(cogsDeniedCount, 10),
			"ihadr_referred_count":        strconv.FormatInt(ihadrReferredCount, 10),
			"ihadr_settled_count":         strconv.FormatInt(ihadrSettledCount, 10),
			"ihadr_escalated_count":       strconv.FormatInt(ihadrEscalatedCount, 10),
			"total_recovered_kes":         totalRecoveredKes,
			"dt_filings_count":            strconv.FormatInt(dtFilingsCount, 10),
			"dt_total_dispositions":       strconv.FormatInt(dtTotalDispositions, 10),
			"active_suspensions_count":    strconv.FormatInt(activeSuspensionsCount, 10),
			"active_strikeoffs_count":     strconv.FormatInt(activeStrikeoffsCount, 10),
			"outreach_events_count":       strconv.FormatInt(outreachEventsCount, 10),
			"outreach_students_reached":   strconv.FormatInt(outreachStudentsReached, 10),
		}

		// as_of is when the materialised view was last refreshed, not when this request ran.
		snapshot := computedAt.UTC().Format(time.RFC3339)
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
			IncludesDemoData:     includesDemo,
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
