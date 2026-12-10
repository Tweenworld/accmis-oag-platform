package httptransport

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"

	"accmis-oag-platform/core-go/internal/db"
	"accmis-oag-platform/core-go/internal/db/sqlcgen"
	"accmis-oag-platform/core-go/internal/domain"
	"accmis-oag-platform/core-go/internal/vaultpb"
	"github.com/danielgtaylor/huma/v2"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/shopspring/decimal"
	"google.golang.org/grpc"
)

// whistleblowerRedactor is the single vault call the advocate case view needs.
// vaultpb.SovereignVaultServiceClient satisfies it.
type whistleblowerRedactor interface {
	RedactWhistleblower(ctx context.Context, in *vaultpb.RedactWhistleblowerRequest, opts ...grpc.CallOption) (*vaultpb.RedactWhistleblowerResponse, error)
}

const (
	narrativeRedacted    = "REDACTED"
	narrativeNotRequired = "NOT_REQUIRED"
	narrativeWithheld    = "WITHHELD"

	advocateRedactionTimeout = 5 * time.Second
	advocateReplyMaxText     = 20000
)

var (
	inftokenPattern     = regexp.MustCompile(`^INF-\d{4}-\d{3}$`)
	exhibitLabelPattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9 ._/-]{0,63}$`)
)

type advocateCaseSummary struct {
	ComplaintID    string `json:"complaint_id"`
	AccRefNumber   string `json:"acc_ref_number"`
	CurrentState   string `json:"current_state"`
	ServedAt       string `json:"served_at"`
	Section53DueAt string `json:"section53_due_at,omitempty"`
	IsDemo         bool   `json:"is_demo"`
}

type advocateCaseCount struct {
	AllegationID    string `json:"allegation_id"`
	CountNumber     int32  `json:"count_number"`
	SoppecCode      string `json:"soppec_code"`
	ClaimedCurrency string `json:"claimed_currency"`
	ClaimedAmount   string `json:"claimed_amount"`
}

type advocateNarrative struct {
	Status           string `json:"status" enum:"REDACTED,NOT_REQUIRED,WITHHELD"`
	Text             string `json:"text,omitempty"`
	ReplacementCount int32  `json:"replacement_count,omitempty"`
	WithheldReason   string `json:"withheld_reason,omitempty"`
}

type safeHarborMonthsRange struct {
	MinMonths     int32  `json:"min_months"`
	MaxMonths     int32  `json:"max_months"`
	SettingStatus string `json:"setting_status"`
}

type advocateCaseDetail struct {
	ComplaintID         string                `json:"complaint_id"`
	AccRefNumber        string                `json:"acc_ref_number"`
	CurrentState        string                `json:"current_state"`
	ServedAt            string                `json:"served_at"`
	Section53DueAt      string                `json:"section53_due_at,omitempty"`
	ServerTime          string                `json:"server_time"`
	IsPastDue           bool                  `json:"is_past_due"`
	Counts              []advocateCaseCount   `json:"counts"`
	AllegedPrincipalKES string                `json:"alleged_principal_kes"`
	HasNonKESCounts     bool                  `json:"has_non_kes_counts"`
	Narrative           advocateNarrative     `json:"narrative"`
	LatestReplyVersion  int32                 `json:"latest_reply_version"`
	SafeHarborMonths    safeHarborMonthsRange `json:"safe_harbor_months"`
	IsDemo              bool                  `json:"is_demo"`
}

type advocateReplyCountInput struct {
	AllegationID  string   `json:"allegation_id" format:"uuid" required:"true"`
	PleaPosture   string   `json:"respondent_plea_posture" required:"true" enum:"ADMIT_AND_PROPOSE_SETTLEMENT,DENY_WITH_SUBSTANTIVE_DEFENCE,PLEAD_FEE_DISPUTE_TAXATION,PRELIMINARY_OBJECTION"`
	ReplyText     string   `json:"respondent_reply_text" required:"true" minLength:"1" maxLength:"20000"`
	ExhibitLabels []string `json:"exhibit_labels,omitempty" maxItems:"20"`
}

type advocateSafeHarborInput struct {
	TotalKES          string   `json:"total_kes" required:"true" maxLength:"32" doc:"Decimal string; more than two decimal places is rejected, never rounded"`
	Months            int32    `json:"months" required:"true"`
	ClientScheduleKES []string `json:"client_schedule_kes,omitempty" maxItems:"120" doc:"Optional; compared with the server-computed schedule and rejected on any difference"`
}

type advocateReplyBody struct {
	Counts     []advocateReplyCountInput `json:"counts" required:"true" minItems:"1" maxItems:"13"`
	SafeHarbor *advocateSafeHarborInput  `json:"safe_harbor,omitempty"`
}

type advocateSafeHarborResult struct {
	ProposalID                       string   `json:"proposal_id"`
	Status                           string   `json:"status"`
	TotalKES                         string   `json:"total_kes"`
	Months                           int32    `json:"months"`
	ScheduleKES                      []string `json:"schedule_kes"`
	AllegedPrincipalKES              string   `json:"alleged_principal_kes"`
	TotalDiffersFromAllegedPrincipal bool     `json:"total_differs_from_alleged_principal"`
}

type advocateReplyResponse struct {
	ReplyID        string                    `json:"reply_id"`
	ComplaintID    string                    `json:"complaint_id"`
	Version        int32                     `json:"version"`
	IsLate         bool                      `json:"is_late"`
	SubmittedAt    string                    `json:"submitted_at"`
	Section53DueAt string                    `json:"section53_due_at,omitempty"`
	SafeHarbor     *advocateSafeHarborResult `json:"safe_harbor,omitempty"`
}

// advocateActor returns the verified ADVOCATE actor or a 403. The roll number comes only from
// the verified token claim; the request never supplies it.
func advocateActor(ctx context.Context) (db.ActorClaims, error) {
	actor := actorFromContext(ctx)
	if actor.Role != "ADVOCATE" {
		return actor, huma.Error403Forbidden("ADVOCATE role required")
	}
	if strings.TrimSpace(actor.P105RollNumber) == "" {
		return actor, huma.Error403Forbidden("token carries no verified p105_roll_number claim")
	}
	return actor, nil
}

func formatOptionalTime(t *time.Time) string {
	if t == nil {
		return ""
	}
	return t.UTC().Format(time.RFC3339)
}

// allegedPrincipal sums KES counts only; other currencies are flagged, not converted.
func allegedPrincipal(rows []sqlcgen.ListAdvocateCaseAllegationsRow) (decimal.Decimal, bool) {
	total := decimal.Zero
	nonKES := false
	for _, row := range rows {
		if strings.EqualFold(strings.TrimSpace(row.ClaimedCurrency), "KES") {
			total = total.Add(row.ClaimedAmount)
		} else {
			nonKES = true
		}
	}
	return total, nonKES
}

// redactNarrative never returns unredacted text when redaction is required. Redaction is
// required whenever the intake is whistleblower-protected or any redaction term is registered.
func redactNarrative(ctx context.Context, redactor whistleblowerRedactor, narrative string, protected bool, token string, terms []string) advocateNarrative {
	if !protected && len(terms) == 0 {
		return advocateNarrative{Status: narrativeNotRequired, Text: narrative}
	}
	if !inftokenPattern.MatchString(token) {
		return advocateNarrative{Status: narrativeWithheld, WithheldReason: "WHISTLEBLOWER_TOKEN_MISSING"}
	}
	if redactor == nil {
		return advocateNarrative{Status: narrativeWithheld, WithheldReason: "REDACTION_UNAVAILABLE"}
	}
	callCtx, cancel := context.WithTimeout(ctx, advocateRedactionTimeout)
	defer cancel()
	resp, err := redactor.RedactWhistleblower(callCtx, &vaultpb.RedactWhistleblowerRequest{
		WhistleblowerToken: token,
		RawText:            narrative,
		SensitiveTerms:     terms,
	})
	if err != nil || resp == nil {
		if err != nil {
			logger.Warn("whistleblower redaction unavailable; narrative withheld", "err", err)
		}
		return advocateNarrative{Status: narrativeWithheld, WithheldReason: "REDACTION_UNAVAILABLE"}
	}
	// Defence in depth: if any registered term survives, withhold rather than leak.
	lowered := strings.ToLower(resp.GetRedactedText())
	for _, term := range terms {
		words := strings.Fields(strings.ToLower(term))
		if len(words) > 0 && strings.Contains(lowered, strings.Join(words, " ")) {
			logger.Error("redacted narrative still contains a registered term; narrative withheld")
			return advocateNarrative{Status: narrativeWithheld, WithheldReason: "REDACTION_INCOMPLETE"}
		}
	}
	return advocateNarrative{
		Status:           narrativeRedacted,
		Text:             resp.GetRedactedText(),
		ReplacementCount: resp.GetReplacementCount(),
	}
}

// RegisterAdvocateReplyRoutes serves the respondent advocate's case view and reply (Slice 3b).
// Cases are addressed by complaint UUID; the ACC reference number never appears in a path.
func RegisterAdvocateReplyRoutes(api huma.API, pool *pgxpool.Pool, redactor whistleblowerRedactor, auth ActorAuth) {
	huma.Register(api, huma.Operation{
		OperationID: "list-advocate-cases",
		Security:    actorSecurity(),
		Middlewares: huma.Middlewares{auth.requireActor(api, true)},
		Method:      http.MethodGet,
		Path:        "/api/v1/advocate/cases",
		Summary:     "List complaints served on the calling advocate (Section 53 service recorded)",
	}, func(ctx context.Context, _ *struct{}) (*struct {
		CacheControl string `header:"Cache-Control"`
		Body         struct {
			Cases []advocateCaseSummary `json:"cases"`
		}
	}, error) {
		if pool == nil {
			return nil, huma.Error503ServiceUnavailable("database unavailable")
		}
		actor, err := advocateActor(ctx)
		if err != nil {
			return nil, err
		}
		out := &struct {
			CacheControl string `header:"Cache-Control"`
			Body         struct {
				Cases []advocateCaseSummary `json:"cases"`
			}
		}{CacheControl: "no-store"}
		out.Body.Cases = []advocateCaseSummary{}
		err = db.WithRLSContext(ctx, pool, actor, func(tx pgx.Tx) error {
			rows, qErr := sqlcgen.New(tx).ListAdvocateServedCases(ctx, actor.P105RollNumber)
			if qErr != nil {
				return dbError("list advocate cases", qErr)
			}
			for _, row := range rows {
				out.Body.Cases = append(out.Body.Cases, advocateCaseSummary{
					ComplaintID:    row.ComplaintID.String(),
					AccRefNumber:   row.AccRefNumber,
					CurrentState:   row.CurrentState,
					ServedAt:       formatOptionalTime(row.S53NoticeServedAt),
					Section53DueAt: formatOptionalTime(row.S53ResponseDeadlineAt),
					IsDemo:         row.IsDemo,
				})
			}
			return nil
		})
		if err != nil {
			return nil, err
		}
		return out, nil
	})

	huma.Register(api, huma.Operation{
		OperationID: "get-advocate-case",
		Security:    actorSecurity(),
		Middlewares: huma.Middlewares{auth.requireActor(api, true)},
		Method:      http.MethodGet,
		Path:        "/api/v1/advocate/cases/{complaintId}",
		Summary:     "Respondent advocate view of one served complaint (counts, alleged principal, due date, redacted narrative)",
	}, func(ctx context.Context, in *struct {
		ComplaintID string `path:"complaintId" format:"uuid"`
	}) (*struct {
		CacheControl string `header:"Cache-Control"`
		Body         advocateCaseDetail
	}, error) {
		if pool == nil {
			return nil, huma.Error503ServiceUnavailable("database unavailable")
		}
		actor, err := advocateActor(ctx)
		if err != nil {
			return nil, err
		}
		cid, err := uuid.Parse(in.ComplaintID)
		if err != nil {
			return nil, huma.Error404NotFound("case not found")
		}

		var (
			row      sqlcgen.GetAdvocateCaseRow
			counts   []sqlcgen.ListAdvocateCaseAllegationsRow
			terms    []string
			latest   sqlcgen.GetLatestAdvocateReplyRow
			monthsRg sqlcgen.GetSafeHarborMonthsRangeRow
		)
		err = db.WithRLSContext(ctx, pool, actor, func(tx pgx.Tx) error {
			q := sqlcgen.New(tx)
			var qErr error
			row, qErr = q.GetAdvocateCase(ctx, sqlcgen.GetAdvocateCaseParams{ComplaintID: cid, P105RollNumber: actor.P105RollNumber})
			if qErr != nil {
				if errors.Is(qErr, pgx.ErrNoRows) {
					// Another advocate's case, an unserved case and a missing case are indistinguishable.
					return huma.Error404NotFound("case not found")
				}
				return dbError("load advocate case", qErr)
			}
			if counts, qErr = q.ListAdvocateCaseAllegations(ctx, cid); qErr != nil {
				return dbError("load advocate case counts", qErr)
			}
			if terms, qErr = q.ListRedactionTermsForComplaint(ctx, cid); qErr != nil {
				return dbError("load redaction terms", qErr)
			}
			if latest, qErr = q.GetLatestAdvocateReply(ctx, cid); qErr != nil {
				return dbError("load latest advocate reply", qErr)
			}
			if monthsRg, qErr = q.GetSafeHarborMonthsRange(ctx); qErr != nil {
				return dbError("load safe-harbour months range", qErr)
			}
			return nil
		})
		if err != nil {
			return nil, err
		}

		now := time.Now().UTC()
		principal, nonKES := allegedPrincipal(counts)
		detail := advocateCaseDetail{
			ComplaintID:         row.ComplaintID.String(),
			AccRefNumber:        row.AccRefNumber,
			CurrentState:        row.CurrentState,
			ServedAt:            formatOptionalTime(row.S53NoticeServedAt),
			Section53DueAt:      formatOptionalTime(row.S53ResponseDeadlineAt),
			ServerTime:          now.Format(time.RFC3339),
			IsPastDue:           row.S53ResponseDeadlineAt != nil && now.After(row.S53ResponseDeadlineAt.UTC()),
			Counts:              make([]advocateCaseCount, 0, len(counts)),
			AllegedPrincipalKES: domain.FormatKES(principal),
			HasNonKESCounts:     nonKES,
			Narrative: redactNarrative(ctx, redactor, row.NarrativeText, row.IsWhistleblowerProtected,
				row.WhistleblowerToken.String, terms),
			LatestReplyVersion: latest.LatestVersion,
			SafeHarborMonths: safeHarborMonthsRange{
				MinMonths:     monthsRg.MinMonths,
				MaxMonths:     monthsRg.MaxMonths,
				SettingStatus: monthsRg.SettingStatus,
			},
			IsDemo: row.IsDemo,
		}
		for _, c := range counts {
			detail.Counts = append(detail.Counts, advocateCaseCount{
				AllegationID:    c.AllegationID.String(),
				CountNumber:     c.CountNumber,
				SoppecCode:      c.SoppecCode,
				ClaimedCurrency: strings.TrimSpace(c.ClaimedCurrency),
				ClaimedAmount:   domain.FormatKES(c.ClaimedAmount),
			})
		}
		return &struct {
			CacheControl string `header:"Cache-Control"`
			Body         advocateCaseDetail
		}{CacheControl: "no-store", Body: detail}, nil
	})

	huma.Register(api, huma.Operation{
		OperationID:   "submit-advocate-reply",
		Security:      actorSecurity(),
		Middlewares:   huma.Middlewares{auth.requireActor(api, true)},
		Method:        http.MethodPost,
		Path:          "/api/v1/advocate/cases/{complaintId}/reply",
		DefaultStatus: http.StatusCreated,
		Summary:       "Submit a count-by-count reply (new append-only version) with an optional safe-harbour proposal",
	}, func(ctx context.Context, in *struct {
		ComplaintID    string `path:"complaintId" format:"uuid"`
		IdempotencyKey string `header:"X-Idempotency-Key" minLength:"8" maxLength:"200" required:"true"`
		Body           advocateReplyBody
	}) (*struct {
		Status int
		Body   advocateReplyResponse
	}, error) {
		if pool == nil {
			return nil, huma.Error503ServiceUnavailable("database unavailable")
		}
		actor, err := advocateActor(ctx)
		if err != nil {
			return nil, err
		}
		cid, err := uuid.Parse(in.ComplaintID)
		if err != nil {
			return nil, huma.Error404NotFound("case not found")
		}

		// Request-only validation first; nothing here depends on the database.
		seen := make(map[uuid.UUID]bool, len(in.Body.Counts))
		for i, count := range in.Body.Counts {
			aid, pErr := uuid.Parse(count.AllegationID)
			if pErr != nil {
				return nil, huma.Error422UnprocessableEntity("counts[].allegation_id must be a UUID")
			}
			if seen[aid] {
				return nil, huma.Error422UnprocessableEntity("each count may be answered only once per reply")
			}
			seen[aid] = true
			text := strings.TrimSpace(count.ReplyText)
			if text == "" || utf8.RuneCountInString(text) > advocateReplyMaxText {
				return nil, huma.Error422UnprocessableEntity("respondent_reply_text must be 1..20000 characters")
			}
			for _, label := range count.ExhibitLabels {
				if !exhibitLabelPattern.MatchString(strings.TrimSpace(label)) {
					return nil, huma.Error422UnprocessableEntity("exhibit_labels entries must be 1..64 letters, digits, space, . _ / -")
				}
			}
			in.Body.Counts[i].ReplyText = text
		}

		var total decimal.Decimal
		if sh := in.Body.SafeHarbor; sh != nil {
			parsed, pErr := domain.ParseStrictKES(sh.TotalKES)
			switch {
			case errors.Is(pErr, domain.ErrAmountPrecision):
				return nil, huma.Error422UnprocessableEntity("ERR_AMOUNT_PRECISION: total_kes has more than two decimal places; amounts are not rounded")
			case pErr != nil:
				return nil, huma.Error422UnprocessableEntity("ERR_AMOUNT_FORMAT: total_kes must be a decimal string such as 150000.00")
			case !parsed.GreaterThan(decimal.Zero):
				return nil, huma.Error422UnprocessableEntity("total_kes must be greater than zero")
			}
			total = parsed
		}

		requestJSON, err := json.Marshal(struct {
			ComplaintID string            `json:"complaint_id"`
			Body        advocateReplyBody `json:"body"`
		}{cid.String(), in.Body})
		if err != nil {
			return nil, internalError("encode advocate reply request", err)
		}
		requestSum := sha256.Sum256(requestJSON)
		requestHash := hex.EncodeToString(requestSum[:])

		var response advocateReplyResponse
		responseStatus := http.StatusCreated
		err = db.WithRLSContext(ctx, pool, actor, func(tx pgx.Tx) error {
			if _, err := tx.Exec(ctx, "SET LOCAL lock_timeout = '5000ms'"); err != nil {
				return dbError("set reply lock timeout", err)
			}
			q := sqlcgen.New(tx)

			_, claimErr := q.TryClaimIdempotencyKey(ctx, sqlcgen.TryClaimIdempotencyKeyParams{
				ActorSub:      actor.Subject,
				Key:           in.IdempotencyKey,
				RequestSha256: requestHash,
			})
			switch {
			case claimErr == nil:
			case errors.Is(claimErr, pgx.ErrNoRows):
				existing, gErr := q.GetIdempotencyKey(ctx, sqlcgen.GetIdempotencyKeyParams{ActorSub: actor.Subject, Key: in.IdempotencyKey})
				if gErr != nil {
					return internalError("read idempotency key", gErr)
				}
				if existing.RequestSha256 != requestHash {
					return huma.Error422UnprocessableEntity("idempotency key reused with a different request body")
				}
				if existing.Status != "COMPLETED" {
					return huma.ErrorWithHeaders(huma.Error409Conflict("an identical request is still in progress"), http.Header{"Retry-After": {"2"}})
				}
				if uErr := json.Unmarshal(existing.ResponseJson, &response); uErr != nil {
					return internalError("decode stored idempotent response", uErr)
				}
				if existing.ResponseStatus.Valid {
					responseStatus = int(existing.ResponseStatus.Int32)
				}
				return nil
			default:
				var pgErr *pgconn.PgError
				if errors.As(claimErr, &pgErr) && pgErr.Code == "55P03" {
					return huma.ErrorWithHeaders(huma.Error409Conflict("idempotency lock timeout; retry shortly"), http.Header{"Retry-After": {"2"}})
				}
				return internalError("claim idempotency key", claimErr)
			}

			row, qErr := q.GetAdvocateCase(ctx, sqlcgen.GetAdvocateCaseParams{ComplaintID: cid, P105RollNumber: actor.P105RollNumber})
			if qErr != nil {
				if errors.Is(qErr, pgx.ErrNoRows) {
					return huma.Error404NotFound("case not found")
				}
				return dbError("load advocate case", qErr)
			}
			allegations, qErr := q.ListAdvocateCaseAllegations(ctx, cid)
			if qErr != nil {
				return dbError("load advocate case counts", qErr)
			}
			known := make(map[uuid.UUID]int32, len(allegations))
			for _, a := range allegations {
				known[a.AllegationID] = a.CountNumber
			}
			for aid := range seen {
				if _, ok := known[aid]; !ok {
					return huma.Error422UnprocessableEntity("counts[].allegation_id does not belong to this case")
				}
			}
			if len(seen) != len(known) {
				return huma.Error422UnprocessableEntity("every count on the case must be answered")
			}
			principal, _ := allegedPrincipal(allegations)

			var schedule []decimal.Decimal
			if sh := in.Body.SafeHarbor; sh != nil {
				rg, rErr := q.GetSafeHarborMonthsRange(ctx)
				if rErr != nil {
					return dbError("load safe-harbour months range", rErr)
				}
				var sErr error
				schedule, sErr = domain.GenerateSafeHarborScheduleInRange(total, int(sh.Months), int(rg.MinMonths), int(rg.MaxMonths))
				if sErr != nil {
					return huma.Error422UnprocessableEntity(sErr.Error())
				}
				if len(sh.ClientScheduleKES) > 0 && !domain.SchedulesEqual(schedule, sh.ClientScheduleKES) {
					return huma.Error422UnprocessableEntity("ERR_SCHEDULE_MISMATCH: client schedule differs from the server schedule " +
						strings.Join(formatSchedule(schedule), ","))
				}
			}

			type storedCount struct {
				AllegationID  string   `json:"allegation_id"`
				CountNumber   int32    `json:"count_number"`
				PleaPosture   string   `json:"respondent_plea_posture"`
				ReplyText     string   `json:"respondent_reply_text"`
				ExhibitLabels []string `json:"exhibit_labels"`
			}
			stored := struct {
				Counts     []storedCount  `json:"counts"`
				SafeHarbor map[string]any `json:"safe_harbor,omitempty"`
			}{Counts: make([]storedCount, 0, len(in.Body.Counts))}
			for _, c := range in.Body.Counts {
				aid, _ := uuid.Parse(c.AllegationID)
				labels := make([]string, 0, len(c.ExhibitLabels))
				for _, l := range c.ExhibitLabels {
					labels = append(labels, strings.TrimSpace(l))
				}
				stored.Counts = append(stored.Counts, storedCount{
					AllegationID:  aid.String(),
					CountNumber:   known[aid],
					PleaPosture:   c.PleaPosture,
					ReplyText:     c.ReplyText,
					ExhibitLabels: labels,
				})
			}
			if in.Body.SafeHarbor != nil {
				stored.SafeHarbor = map[string]any{
					"total_kes":    domain.FormatKES(total),
					"months":       in.Body.SafeHarbor.Months,
					"schedule_kes": formatSchedule(schedule),
				}
			}
			payload, mErr := json.Marshal(stored)
			if mErr != nil {
				return internalError("encode reply payload", mErr)
			}

			reply, iErr := q.InsertAdvocateReply(ctx, sqlcgen.InsertAdvocateReplyParams{
				ComplaintID:      cid,
				AdvocateSub:      actor.Subject,
				P105RollNumber:   actor.P105RollNumber,
				ReplyPayloadJson: payload,
			})
			if iErr != nil {
				return dbError("insert advocate reply", iErr)
			}

			response = advocateReplyResponse{
				ReplyID:        reply.ReplyID.String(),
				ComplaintID:    cid.String(),
				Version:        reply.Version,
				IsLate:         reply.IsLate,
				SubmittedAt:    reply.SubmittedAt.UTC().Format(time.RFC3339),
				Section53DueAt: formatOptionalTime(row.S53ResponseDeadlineAt),
			}
			auditDiff := map[string]any{
				"complaint_id": cid.String(),
				"version":      reply.Version,
				"is_late":      reply.IsLate,
				"count_ids":    countIDs(stored.Counts, func(c storedCount) string { return c.AllegationID }),
			}

			if sh := in.Body.SafeHarbor; sh != nil {
				scheduleJSON, sjErr := json.Marshal(formatSchedule(schedule))
				if sjErr != nil {
					return internalError("encode safe-harbour schedule", sjErr)
				}
				proposal, pErr := q.InsertSafeHarborProposal(ctx, sqlcgen.InsertSafeHarborProposalParams{
					ReplyID:        reply.ReplyID,
					ComplaintID:    cid,
					AdvocateSub:    actor.Subject,
					P105RollNumber: actor.P105RollNumber,
					TotalKes:       total,
					Months:         sh.Months,
					ScheduleJson:   scheduleJSON,
				})
				if pErr != nil {
					return dbError("insert safe-harbour proposal", pErr)
				}
				response.SafeHarbor = &advocateSafeHarborResult{
					ProposalID:                       proposal.ProposalID.String(),
					Status:                           proposal.Status,
					TotalKES:                         domain.FormatKES(total),
					Months:                           sh.Months,
					ScheduleKES:                      formatSchedule(schedule),
					AllegedPrincipalKES:              domain.FormatKES(principal),
					TotalDiffersFromAllegedPrincipal: !total.Equal(principal),
				}
				auditDiff["safe_harbor_proposal_id"] = proposal.ProposalID.String()
				auditDiff["safe_harbor_total_kes"] = domain.FormatKES(total)
				auditDiff["safe_harbor_months"] = sh.Months
			}

			if aErr := appendAuditEntry(ctx, tx, actor.Subject, actor.Role, "ADVOCATE_REPLY_SUBMITTED", "advocate_replies", reply.ReplyID, auditDiff); aErr != nil {
				return aErr
			}

			encoded, eErr := json.Marshal(response)
			if eErr != nil {
				return internalError("encode reply response", eErr)
			}
			if _, cErr := q.CompleteIdempotencyKey(ctx, sqlcgen.CompleteIdempotencyKeyParams{
				ActorSub:       actor.Subject,
				Key:            in.IdempotencyKey,
				ResponseStatus: int32(http.StatusCreated),
				ResponseJson:   encoded,
			}); cErr != nil {
				return dbError("complete idempotency key", cErr)
			}
			return nil
		})
		if err != nil {
			return nil, err
		}
		return &struct {
			Status int
			Body   advocateReplyResponse
		}{Status: responseStatus, Body: response}, nil
	})
}

func formatSchedule(schedule []decimal.Decimal) []string {
	out := make([]string, 0, len(schedule))
	for _, amount := range schedule {
		out = append(out, domain.FormatKES(amount))
	}
	return out
}

func countIDs[T any](items []T, id func(T) string) []string {
	out := make([]string, 0, len(items))
	for _, item := range items {
		out = append(out, id(item))
	}
	return out
}
