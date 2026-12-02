package httptransport

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"accmis-oag-platform/core-go/internal/db"
	"accmis-oag-platform/core-go/internal/db/sqlcgen"
	"accmis-oag-platform/core-go/internal/domain"
	"github.com/danielgtaylor/huma/v2"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/shopspring/decimal"
)

func stripLeadingHonorific(q string) string {
	trimmed := strings.TrimSpace(q)
	lower := strings.ToLower(trimmed)
	for _, prefix := range []string{"wakili ", "advocate "} {
		if strings.HasPrefix(lower, prefix) {
			return strings.TrimSpace(trimmed[len(prefix):])
		}
	}
	return trimmed
}

func RegisterRoutes(api huma.API, pool *pgxpool.Pool) {
	// 1. Executive Zero-PII Quarterly Scorecard (R01)
	huma.Register(api, huma.Operation{
		OperationID: "get-executive-scorecard",
		Method:      http.MethodGet,
		Path:        "/api/v1/executive/scorecard",
		Summary:     "Zero-PII 14-KPI Quarterly Scorecard",
	}, func(ctx context.Context, _ *struct{}) (*struct {
		Body struct {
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
		}
	}, error) {
		row, err := sqlcgen.New(pool).GetQuarterlyAccScorecard(ctx)
		if err != nil {
			return nil, huma.Error500InternalServerError("failed to query quarterly scorecard", err)
		}
		out := &struct {
			Body struct {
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
			}
		}{}
		out.Body.ActiveRunningFiles = row.ActiveRunningFiles
		out.Body.WalkinCounterLogs = row.WalkinCounterLogs
		out.Body.TotalRegisteredComplaints = row.TotalRegisteredComplaints
		out.Body.CogsRequestsReceived = row.CogsRequestsReceived
		out.Body.CogsApprovedCount = row.CogsApprovedCount
		out.Body.CogsDeniedCount = row.CogsDeniedCount
		out.Body.IhadrReferredCount = row.IhadrReferredCount
		out.Body.IhadrSettledCount = row.IhadrSettledCount
		out.Body.IhadrEscalatedCount = row.IhadrEscalatedCount
		out.Body.TotalRecoveredKES = row.TotalRecoveredKes.StringFixed(2)
		out.Body.DtFilingsCount = row.DtFilingsCount
		out.Body.DtTotalDispositions = row.DtTotalDispositions
		out.Body.ActiveSuspensionsCount = row.ActiveSuspensionsCount
		out.Body.ActiveStrikeoffsCount = row.ActiveStrikeoffsCount
		out.Body.OutreachEventsCount = row.OutreachEventsCount
		out.Body.OutreachStudentsReached = row.OutreachStudentsReached
		return out, nil
	})

	// 2. Bilingual Fuzzy Advocate Search (R36)
	huma.Register(api, huma.Operation{
		OperationID: "search-advocates-fuzzy",
		Method:      http.MethodGet,
		Path:        "/api/v1/public/advocates/search",
		Summary:     "Trigram fuzzy search across advocate names, firms, towns, and buildings",
	}, func(ctx context.Context, in *struct {
		Q string `query:"q" minLength:"2" required:"true"`
	}) (*struct {
		Body []sqlcgen.SearchAdvocatesFuzzyRow
	}, error) {
		normalized := stripLeadingHonorific(in.Q)
		if len(normalized) < 2 {
			return nil, huma.Error400BadRequest("search query too short after honorific normalization")
		}
		var rows []sqlcgen.SearchAdvocatesFuzzyRow
		err := pgx.BeginTxFunc(ctx, pool, pgx.TxOptions{AccessMode: pgx.ReadOnly}, func(tx pgx.Tx) error {
			if _, err := tx.Exec(ctx, "SET LOCAL pg_trgm.word_similarity_threshold = 0.30"); err != nil {
				return err
			}
			var qErr error
			rows, qErr = sqlcgen.New(tx).SearchAdvocatesFuzzy(ctx, normalized)
			return qErr
		})
		if err != nil {
			return nil, huma.Error500InternalServerError("fuzzy advocate search failed", err)
		}
		return &struct{ Body []sqlcgen.SearchAdvocatesFuzzyRow }{Body: rows}, nil
	})

	// 3. Omnichannel Complaint Intake with Pre-Write Rate Guard & Crisis Guard (R13, R44)
	huma.Register(api, huma.Operation{
		OperationID:   "submit-help-form-intake",
		Method:        http.MethodPost,
		Path:          "/api/v1/complaints/intake",
		DefaultStatus: http.StatusCreated,
		Summary:       "Stage Help Form with Crisis Guard (1199/999) and 24h rate limit",
	}, func(ctx context.Context, in *struct {
		Body struct {
			IntakeChannel     string `json:"intake_channel" required:"true"`
			OfficeRegionID    string `json:"office_region_id"`
			CountyCode        int32  `json:"county_code" minimum:"1" maximum:"47" required:"true"`
			ComplainantIDHash string `json:"complainant_id_hash" minLength:"64" maxLength:"64" required:"true"`
			NarrativeText     string `json:"narrative_text" required:"true"`
			NarrativeLanguage string `json:"narrative_language" default:"en"`
		}
	}) (*struct {
		Body struct {
			HelpFormID       string                    `json:"help_form_id"`
			CrisisFlag       domain.CrisisClassification `json:"crisis_flag"`
			HelplineNumber   string                    `json:"helpline_number,omitempty"`
			EmergencyMessage string                    `json:"emergency_message,omitempty"`
		}
	}, error) {
		q := sqlcgen.New(pool)
		recent, err := q.CountRecentHelpFormsByIdentity(ctx, in.Body.ComplainantIDHash)
		if err != nil {
			return nil, huma.Error500InternalServerError("rate-limit check failed", err)
		}
		if recent >= domain.MaxDailyIntakePerCitizen {
			return nil, huma.Error429TooManyRequests("ERR_DAILY_INTAKE_LIMIT_EXCEEDED: maximum 3 submissions per 24 hours")
		}

		crisis := domain.EvaluateNarrativeCrisis(in.Body.NarrativeText)
		region := in.Body.OfficeRegionID
		if strings.TrimSpace(region) == "" {
			region = "NAIROBI_HQ"
		}
		lang := in.Body.NarrativeLanguage
		if strings.TrimSpace(lang) == "" {
			lang = "en"
		}

		hf, err := q.CreateHelpForm(ctx, sqlcgen.CreateHelpFormParams{
			IntakeChannel:     in.Body.IntakeChannel,
			OfficeRegionID:    region,
			CountyCode:        pgtype.Int4{Int32: in.Body.CountyCode, Valid: true},
			ComplainantIDHash: in.Body.ComplainantIDHash,
			ComplainantPiiEnc: []byte("kms-envelope-pending"),
			CrisisFlag:        string(crisis.Flag),
			NarrativeText:     in.Body.NarrativeText,
			NarrativeLanguage: lang,
		})
		if err != nil {
			return nil, huma.Error500InternalServerError("failed to persist help form", err)
		}

		res := &struct {
			Body struct {
				HelpFormID       string                      `json:"help_form_id"`
				CrisisFlag       domain.CrisisClassification `json:"crisis_flag"`
				HelplineNumber   string                      `json:"helpline_number,omitempty"`
				EmergencyMessage string                      `json:"emergency_message,omitempty"`
			}
		}{}
		res.Body.HelpFormID = hf.HelpFormID.String()
		res.Body.CrisisFlag = crisis.Flag
		res.Body.HelplineNumber = crisis.HelplineNumber
		res.Body.EmergencyMessage = crisis.EmergencyMessage
		return res, nil
	})

	// 4. Constitution Art. 47 CoGS Adjudication (R08, R09, R21)
	huma.Register(api, huma.Operation{
		OperationID:   "apply-cogs",
		Method:        http.MethodPost,
		Path:          "/api/v1/cogs/apply",
		DefaultStatus: http.StatusAccepted,
		Summary:       "Evaluate 4-factor Art. 47 CoGS clearance",
	}, func(ctx context.Context, in *struct {
		Body struct {
			AdvocateID         string `json:"advocate_id" format:"uuid" required:"true"`
			EcitizenPaymentRef string `json:"ecitizen_payment_ref" required:"true"`
		}
	}) (*struct {
		Body struct {
			CoGSID            string            `json:"cogs_id"`
			Status            domain.CoGSStatus `json:"status"`
			CertificateSerial string            `json:"certificate_serial,omitempty"`
			DenialReasonCode  string            `json:"denial_reason_code,omitempty"`
			Rationale         string            `json:"rationale"`
		}
	}, error) {
		advUUID, err := uuid.Parse(in.Body.AdvocateID)
		if err != nil {
			return nil, huma.Error400BadRequest("invalid advocate_id UUID")
		}
		q := sqlcgen.New(pool)
		facts, err := q.GetAdvocateCoGSClearanceFacts(ctx, advUUID)
		if err != nil {
			if errors.Is(err, pgx.ErrNoRows) {
				return nil, huma.Error404NotFound("advocate not found")
			}
			return nil, huma.Error500InternalServerError("failed to evaluate CoGS clearance", err)
		}

		decision := domain.AdjudicateCoGS(facts)
		var serial pgtype.Text
		var denial pgtype.Text
		var issuedAt, expiresAt *time.Time
		now := time.Now().UTC()

		if decision.Status == domain.CoGSApproved {
			sum := sha256.Sum256([]byte(advUUID.String() + "|" + in.Body.EcitizenPaymentRef))
			num := (uint32(sum[0])<<16 | uint32(sum[1])<<8 | uint32(sum[2])) % 100000
			s := fmt.Sprintf("COGS-%d-%05d", now.Year(), num)
			serial = pgtype.Text{String: s, Valid: true}
			issuedAt = &now
			exp := now.Add(90 * 24 * time.Hour)
			expiresAt = &exp
		} else if decision.DenialReasonCode != "" {
			denial = pgtype.Text{String: decision.DenialReasonCode, Valid: true}
		}

		rec, err := q.InsertCoGSRequest(ctx, sqlcgen.InsertCoGSRequestParams{
			AdvocateID:         advUUID,
			CertificateSerial:  serial,
			EcitizenPaymentRef: in.Body.EcitizenPaymentRef,
			Status:             string(decision.Status),
			DenialReasonCode:   denial,
			IssuedAt:           issuedAt,
			ExpiresAt:          expiresAt,
		})
		if err != nil {
			return nil, huma.Error500InternalServerError("failed to store CoGS request", err)
		}

		res := &struct {
			Body struct {
				CoGSID            string            `json:"cogs_id"`
				Status            domain.CoGSStatus `json:"status"`
				CertificateSerial string            `json:"certificate_serial,omitempty"`
				DenialReasonCode  string            `json:"denial_reason_code,omitempty"`
				Rationale         string            `json:"rationale"`
			}
		}{}
		res.Body.CoGSID = rec.CogsID.String()
		res.Body.Status = decision.Status
		res.Body.CertificateSerial = serial.String
		res.Body.DenialReasonCode = denial.String
		res.Body.Rationale = decision.Rationale
		return res, nil
	})

	// 5. IHADR "Without Prejudice" Mediation Notes — Kernel FORCE RLS (R06)
	huma.Register(api, huma.Operation{
		OperationID:   "post-ihadr-note",
		Method:        http.MethodPost,
		Path:          "/api/v1/workbench/complaints/{complaintId}/ihadr-notes",
		DefaultStatus: http.StatusCreated,
		Summary:       "Record Without Prejudice IHADR mediation note (Kernel RLS enforced)",
	}, func(ctx context.Context, in *struct {
		ComplaintID string `path:"complaintId" format:"uuid"`
		ActorSub    string `header:"X-Actor-Sub" required:"true"`
		ActorRole   string `header:"X-Actor-Role" required:"true"`
		Body        struct {
			MediatorOfficerID    string `json:"mediator_officer_id" format:"uuid" required:"true"`
			SettlementOfferKES   string `json:"settlement_offer_kes,omitempty"`
			SessionOutcome       string `json:"session_outcome" default:"IN_PROGRESS"`
			NotesCiphertextHex   string `json:"notes_ciphertext_hex" required:"true"`
		}
	}) (*struct {
		Body struct {
			NoteID string `json:"note_id"`
		}
	}, error) {
		cid, err := uuid.Parse(in.ComplaintID)
		if err != nil {
			return nil, huma.Error400BadRequest("invalid complaintId")
		}
		medID, err := uuid.Parse(in.Body.MediatorOfficerID)
		if err != nil {
			return nil, huma.Error400BadRequest("invalid mediator_officer_id")
		}
		encBytes, err := hex.DecodeString(in.Body.NotesCiphertextHex)
		if err != nil {
			return nil, huma.Error400BadRequest("invalid notes_ciphertext_hex")
		}

		var offer decimal.NullDecimal
		if strings.TrimSpace(in.Body.SettlementOfferKES) != "" {
			d, dErr := decimal.NewFromString(in.Body.SettlementOfferKES)
			if dErr != nil {
				return nil, huma.Error400BadRequest("invalid decimal settlement_offer_kes")
			}
			offer = decimal.NullDecimal{Decimal: d, Valid: true}
		}

		var noteID string
		err = db.WithRLSContext(ctx, pool, db.ActorClaims{
			Subject: in.ActorSub,
			Role:    in.ActorRole,
		}, func(tx pgx.Tx) error {
			note, qErr := sqlcgen.New(tx).InsertIHADRMediationNote(ctx, sqlcgen.InsertIHADRMediationNoteParams{
				ComplaintID:              cid,
				MediatorOfficerID:        medID,
				WithoutPrejudiceNotesEnc: encBytes,
				SettlementOfferKes:       offer,
				SessionOutcome:           in.Body.SessionOutcome,
			})
			if qErr != nil {
				return qErr
			}
			noteID = note.NoteID.String()
			return nil
		})
		if err != nil {
			var pgErr *pgconn.PgError
			if (errors.As(err, &pgErr) && pgErr.Code == "42501") || strings.Contains(err.Error(), "row-level security") {
				return nil, huma.Error403Forbidden("ERR_IHADR_RLS_FIREWALL: only MEDIATOR role may write without-prejudice notes")
			}
			return nil, huma.Error500InternalServerError("failed to insert IHADR note", err)
		}

		return &struct{ Body struct{ NoteID string `json:"note_id"` } }{
			Body: struct{ NoteID string `json:"note_id"` }{NoteID: noteID},
		}, nil
	})

	// 6. Feature-Phone *xxx# USSD Callback (R37)
	huma.Register(api, huma.Operation{
		OperationID: "ussd-callback",
		Method:      http.MethodPost,
		Path:        "/api/v1/integrations/ussd/callback",
		Summary:     "Feature-phone *xxx# USSD status callback",
	}, func(ctx context.Context, in *struct {
		Body struct {
			SessionID   string `json:"sessionId" required:"true"`
			PhoneNumber string `json:"phoneNumber" required:"true"`
			Text        string `json:"text"`
		}
	}) (*struct {
		Body string
	}, error) {
		parsed := domain.ParseUSSDSession(in.Body.Text)
		if parsed.Action == domain.USSDActionLookupCase {
			c, err := sqlcgen.New(pool).GetComplaintByAccRef(ctx, parsed.AccRef)
			if err != nil {
				if errors.Is(err, pgx.ErrNoRows) {
					return &struct{ Body string }{Body: fmt.Sprintf("END Reference %s not found in ACCMIS.", parsed.AccRef)}, nil
				}
				return nil, huma.Error500InternalServerError("failed to look up complaint", err)
			}
			return &struct{ Body string }{Body: fmt.Sprintf("END %s Status: %s", c.AccRefNumber, c.CurrentState)}, nil
		}
		return &struct{ Body string }{Body: parsed.ReplyText}, nil
	})
}
