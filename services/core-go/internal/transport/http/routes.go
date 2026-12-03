package httptransport

import (
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strings"
	"time"
	"unicode/utf8"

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

var logger = slog.Default()

func internalError(msg string, err error) error {
	logger.Error(msg, "err", err)
	return huma.Error500InternalServerError(msg)
}

func dbError(msg string, err error) error {
	logger.Error(msg, "err", err)
	return huma.Error500InternalServerError("internal server error")
}

func stripLeadingHonorific(q string) string {
	trimmed := strings.TrimSpace(q)
	for _, prefix := range []string{"wakili ", "advocate "} {
		if len(trimmed) >= len(prefix) && strings.EqualFold(trimmed[:len(prefix)], prefix) {
			return strings.TrimSpace(trimmed[len(prefix):])
		}
	}
	return trimmed
}

func RegisterRoutes(api huma.API, pool *pgxpool.Pool, auth ActorAuth) {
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
			return nil, dbError("failed to query quarterly scorecard", err)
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
		Body []sqlcgen.SearchAdvocatesFuzzyWithTrigramRow
	}, error) {
		normalized := stripLeadingHonorific(in.Q)
		if utf8.RuneCountInString(normalized) < 2 {
			return nil, huma.Error400BadRequest("search query too short after honorific normalization")
		}
		var rows []sqlcgen.SearchAdvocatesFuzzyWithTrigramRow
		err := pgx.BeginTxFunc(ctx, pool, pgx.TxOptions{AccessMode: pgx.ReadOnly}, func(tx pgx.Tx) error {
			if err := sqlcgen.New(tx).SetLocalSearchThreshold(ctx); err != nil {
				return err
			}
			var qErr error
			rows, qErr = sqlcgen.New(tx).SearchAdvocatesFuzzyWithTrigram(ctx, normalized)
			return qErr
		})
		if err != nil {
			return nil, dbError("fuzzy advocate search failed", err)
		}
		return &struct {
			Body []sqlcgen.SearchAdvocatesFuzzyWithTrigramRow
		}{Body: rows}, nil
	})

	// 3. Omnichannel Complaint Intake with Pre-Write Rate Guard & Crisis Guard (R13, R44)
	huma.Register(api, huma.Operation{
		OperationID:   "submit-help-form-intake",
		Method:        http.MethodPost,
		Path:          "/api/v1/complaints/intake",
		DefaultStatus: http.StatusCreated,
		Summary:       "Stage Help Form with Crisis Guard (1199/999) and 24h rate limit",
	}, func(ctx context.Context, in *struct {
		Authorization string `header:"Authorization"`
		Body          struct {
			IntakeChannel     string `json:"intake_channel" required:"true"`
			OfficeRegionID    string `json:"office_region_id"`
			CountyCode        int32  `json:"county_code" minimum:"1" maximum:"47" required:"true"`
			ComplainantIDHash string `json:"complainant_id_hash" minLength:"64" maxLength:"64" required:"true"`
			NarrativeText     string `json:"narrative_text" required:"true"`
			NarrativeLanguage string `json:"narrative_language" default:"en"`
		}
	}) (*struct {
		Body struct {
			HelpFormID       string                      `json:"help_form_id"`
			CrisisFlag       domain.CrisisClassification `json:"crisis_flag"`
			HelplineNumber   string                      `json:"helpline_number,omitempty"`
			EmergencyMessage string                      `json:"emergency_message,omitempty"`
		}
	}, error) {
		// Q4: Run crisis check FIRST - R13 requires immediate 1199 guidance
		crisis := domain.EvaluateNarrativeCrisis(in.Body.NarrativeText)
		if crisis.Flag != domain.CrisisNone {
			// Return crisis guidance WITHOUT inserting a help form
			return &struct {
				Body struct {
					HelpFormID       string                      `json:"help_form_id"`
					CrisisFlag       domain.CrisisClassification `json:"crisis_flag"`
					HelplineNumber   string                      `json:"helpline_number,omitempty"`
					EmergencyMessage string                      `json:"emergency_message,omitempty"`
				}
			}{
				Body: struct {
					HelpFormID       string                      `json:"help_form_id"`
					CrisisFlag       domain.CrisisClassification `json:"crisis_flag"`
					HelplineNumber   string                      `json:"helpline_number,omitempty"`
					EmergencyMessage string                      `json:"emergency_message,omitempty"`
				}{
					HelpFormID:       "",
					CrisisFlag:       crisis.Flag,
					HelplineNumber:   crisis.HelplineNumber,
					EmergencyMessage: crisis.EmergencyMessage,
				},
			}, nil
		}

		region := in.Body.OfficeRegionID
		if strings.TrimSpace(region) == "" {
			region = "NAIROBI_HQ"
		}
		lang := in.Body.NarrativeLanguage
		if strings.TrimSpace(lang) == "" {
			lang = "en"
		}

		// Only the identity provider can assert the canonical intake identity.
		token, ok := bearerToken(in.Authorization)
		if !ok {
			return nil, huma.Error401Unauthorized("verified intake identity required")
		}
		verified, err := auth.verifier.Verify(ctx, token)
		var identity struct {
			Type string `json:"typ"`
			Hash string `json:"complainant_id_hash"`
		}
		if err != nil || verified.Subject == "" || verified.Claims(&identity) != nil || identity.Type != "Bearer" {
			return nil, huma.Error401Unauthorized("invalid intake assertion")
		}
		rawHash, err := hex.DecodeString(identity.Hash)
		if err != nil || len(rawHash) != 32 {
			return nil, huma.Error403Forbidden("missing verified complainant identity")
		}
		complainantHash := hex.EncodeToString(rawHash)

		// H6: Serialize quota check and insert in single transaction with advisory lock
		var hf *sqlcgen.HelpForm
		err = pgx.BeginTxFunc(ctx, pool, pgx.TxOptions{}, func(tx pgx.Tx) error {
			qtx := sqlcgen.New(tx)

			// Acquire advisory lock for this complainant hash to serialize concurrent requests
			lockKey := int64(0)
			for i, c := range complainantHash {
				lockKey += int64(c) * int64(i+1)
			}
			if _, err := tx.Exec(ctx, "SELECT pg_advisory_xact_lock($1)", lockKey); err != nil {
				return err
			}

			// H6: Check quota inside transaction
			recent, err := qtx.CountRecentHelpFormsByIdentity(ctx, complainantHash)
			if err != nil {
				return err
			}
			if recent >= domain.MaxDailyIntakePerCitizen {
				return huma.Error429TooManyRequests("daily intake limit exceeded", fmt.Errorf("ERR_DAILY_INTAKE_LIMIT_EXCEEDED"))
			}

			// Insert help form
			hfStruct, err := qtx.CreateHelpForm(ctx, sqlcgen.CreateHelpFormParams{
				IntakeChannel:     in.Body.IntakeChannel,
				OfficeRegionID:    region,
				CountyCode:        pgtype.Int4{Int32: in.Body.CountyCode, Valid: true},
				ComplainantIDHash: complainantHash,
				ComplainantPiiEnc: []byte("kms-envelope-pending"),
				CrisisFlag:        string(crisis.Flag),
				NarrativeText:     in.Body.NarrativeText,
				NarrativeLanguage: lang,
			})
			hf = &hfStruct
			return err
		})
		if err != nil {
			// huma errors are already wrapped, pass through
			return nil, err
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
		tx, err := pool.Begin(ctx)
		if err != nil {
			return nil, dbError("begin clearance", err)
		}
		defer tx.Rollback(ctx)
		q := sqlcgen.New(tx)
		if err := q.LockCoGSClearanceInputs(ctx, advUUID); err != nil {
			return nil, dbError("lock clearance inputs", err)
		}
		facts, err := q.GetAdvocateCoGSClearanceFacts(ctx, advUUID)
		if err != nil {
			if errors.Is(err, pgx.ErrNoRows) {
				return nil, huma.Error404NotFound("advocate not found")
			}
			return nil, dbError("failed to evaluate CoGS clearance", err)
		}

		decision := domain.AdjudicateCoGS(facts)
		var denial pgtype.Text
		var issuedAt, expiresAt *time.Time
		now := time.Now().UTC()

		if decision.Status == domain.CoGSApproved {
			issuedAt = &now
			exp := now.Add(90 * 24 * time.Hour)
			expiresAt = &exp
		} else if decision.DenialReasonCode != "" {
			denial = pgtype.Text{String: decision.DenialReasonCode, Valid: true}
		}

		rec, err := q.InsertCoGSRequest(ctx, sqlcgen.InsertCoGSRequestParams{
			AdvocateID:         advUUID,
			EcitizenPaymentRef: in.Body.EcitizenPaymentRef,
			Status:             string(decision.Status),
			DenialReasonCode:   denial,
			IssuedAt:           issuedAt,
			ExpiresAt:          expiresAt,
		})
		if err != nil {
			return nil, dbError("failed to store CoGS request", err)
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
		if err := tx.Commit(ctx); err != nil {
			return nil, dbError("commit clearance", err)
		}
		res.Body.CoGSID = rec.CogsID.String()
		res.Body.Status = decision.Status
		res.Body.CertificateSerial = rec.CertificateSerial.String // Use DB-generated serial
		res.Body.DenialReasonCode = denial.String
		res.Body.Rationale = decision.Rationale
		return res, nil
	})

	// 5. IHADR "Without Prejudice" Mediation Notes — Kernel FORCE RLS (R06)
	huma.Register(api, huma.Operation{
		OperationID:   "post-ihadr-note",
		Security:      actorSecurity(),
		Middlewares:   huma.Middlewares{auth.requireActor(api, true)},
		Method:        http.MethodPost,
		Path:          "/api/v1/workbench/complaints/{complaintId}/ihadr-notes",
		DefaultStatus: http.StatusCreated,
		Summary:       "Record Without Prejudice IHADR mediation note (Kernel RLS enforced)",
	}, func(ctx context.Context, in *struct {
		ComplaintID string `path:"complaintId" format:"uuid"`
		Body        struct {
			MediatorOfficerID  string `json:"mediator_officer_id" format:"uuid" required:"true"`
			SettlementOfferKES string `json:"settlement_offer_kes,omitempty"`
			SessionOutcome     string `json:"session_outcome" default:"IN_PROGRESS"`
			NotesCiphertextHex string `json:"notes_ciphertext_hex" required:"true"`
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
		err = db.WithRLSContext(ctx, pool, actorFromContext(ctx), func(tx pgx.Tx) error {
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
			if errors.Is(err, pgx.ErrNoRows) {
				return nil, huma.Error403Forbidden("mediator must match authenticated officer")
			}
			if errors.Is(err, db.ErrInvalidSecurityRole) {
				return nil, huma.Error403Forbidden("invalid security role", fmt.Errorf("ERR_INVALID_SECURITY_ROLE"))
			}
			if errors.Is(err, db.ErrMissingActorSubject) {
				return nil, huma.Error400BadRequest("missing actor subject", fmt.Errorf("ERR_MISSING_ACTOR_SUBJECT"))
			}
			var pgErr *pgconn.PgError
			if (errors.As(err, &pgErr) && pgErr.Code == "42501") || strings.Contains(err.Error(), "row-level security") {
				return nil, huma.Error403Forbidden("ERR_IHADR_RLS_FIREWALL: only MEDIATOR role may write without-prejudice notes", fmt.Errorf("ERR_IHADR_RLS_FIREWALL"))
			}
			return nil, dbError("failed to insert IHADR note", err)
		}

		return &struct {
			Body struct {
				NoteID string `json:"note_id"`
			}
		}{
			Body: struct {
				NoteID string `json:"note_id"`
			}{NoteID: noteID},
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
				return nil, dbError("failed to look up complaint", err)
			}
			return &struct{ Body string }{Body: fmt.Sprintf("END %s Status: %s", c.AccRefNumber, c.CurrentState)}, nil
		}
		return &struct{ Body string }{Body: parsed.ReplyText}, nil
	})
}
