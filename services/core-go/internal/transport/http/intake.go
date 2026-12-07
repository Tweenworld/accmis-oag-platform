package httptransport

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"time"

	"accmis-oag-platform/core-go/internal/db/sqlcgen"
	"accmis-oag-platform/core-go/internal/domain"
	"accmis-oag-platform/core-go/internal/identity"
	"accmis-oag-platform/core-go/internal/ratelimit"
	"accmis-oag-platform/core-go/internal/scorecard"
	"github.com/danielgtaylor/huma/v2"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/shopspring/decimal"
)

const (
	intakeMaxNarrativeRunes = 20000
	// One complaint per idempotency key; the key is reused by the client on retry.
	idempotencyKeyHeader = "X-Idempotency-Key"
)

type intakeCrisisBody struct {
	Flag     string `json:"flag"`
	Helpline string `json:"helpline"`
	Emergency string `json:"emergency"`
	Message  string `json:"message,omitempty"`
}

type intakeResponseBody struct {
	HelpFormID        string            `json:"help_form_id"`
	ComplaintID       string            `json:"complaint_id,omitempty"`
	AccRefNumber      string            `json:"acc_ref_number,omitempty"`
	TrackingReference string            `json:"tracking_reference,omitempty"`
	TrackingCode      string            `json:"tracking_code,omitempty"`
	Section53DueAt    string            `json:"section53_due_at,omitempty"`
	RegistrationState string            `json:"registration_state"`
	CrisisFlag        string            `json:"crisis_flag"`
	HelplineNumber    string            `json:"helpline_number,omitempty"`
	EmergencyMessage  string            `json:"emergency_message,omitempty"`
	Crisis            *intakeCrisisBody `json:"crisis,omitempty"`
}

type intakeAllegationInput struct {
	SoppecCode      string `json:"soppec_code" enum:"WITHHOLDING_FUNDS,FAILURE_TO_ACCOUNT,FAILURE_RENDER_SERVICES,FAILURE_INFORM_CLIENTS,LACK_OF_INTEGRITY,OVERCHARGING,WITHOUT_INSTRUCTIONS,WITHHOLDING_DOCUMENTS,BREACH_UNDERTAKING,NO_PRACTISING_CERT,DISHONOURED_CHEQUE,NO_ACC_RESPONSE,CONFLICT_OF_INTEREST"`
	ClaimedCurrency string `json:"claimed_currency,omitempty" maxLength:"3" default:"KES"`
	ClaimedAmount   string `json:"claimed_amount,omitempty" doc:"Exact decimal string, e.g. 15000.00"`
}

// RegisterIntakeRoutes mounts the single intake endpoint used by the public wizard and the
// walk-in counter. Channel and submitted_by_sub are derived solely from verified token claims;
// any client-supplied intake_channel is ignored.
func RegisterIntakeRoutes(
	api huma.API,
	pool *pgxpool.Pool,
	hasher *identity.ComplainantHasher,
	tracker *identity.TrackingCodeDeriver,
	auth ActorAuth,
) {
	byClient := ratelimit.New(10, 24*time.Hour)

	huma.Register(api, huma.Operation{
		OperationID:   "submit-help-form-intake",
		Middlewares:   huma.Middlewares{auth.optionalActor(api)},
		Method:        http.MethodPost,
		Path:          "/api/v1/complaints/intake",
		DefaultStatus: http.StatusCreated,
		Summary:       "Register a complaint (public or walk-in) with idempotency, crisis guard and outbox",
	}, func(ctx context.Context, in *struct {
		IdempotencyKey string `header:"X-Idempotency-Key" minLength:"8" maxLength:"200" required:"true"`
		XForwardedFor  string `header:"X-Forwarded-For"`
		XRealIP        string `header:"X-Real-Ip"`
		Body           struct {
			IntakeChannel        string                  `json:"intake_channel,omitempty" doc:"Ignored; channel is derived from verified token claims"`
			OfficeRegionID       string                  `json:"office_region_id,omitempty" maxLength:"32"`
			CountyCode           int32                   `json:"county_code" minimum:"1" maximum:"47" required:"true"`
			ComplainantID        string                  `json:"complainant_id,omitempty" maxLength:"32" doc:"National ID / passport; hashed server-side with HMAC, never stored"`
			NarrativeText        string                  `json:"narrative_text" required:"true" maxLength:"20000"`
			NarrativeLanguage    string                  `json:"narrative_language,omitempty" enum:"en,sw,sheng,ksl" default:"en"`
			IncidentDate         string                  `json:"incident_date,omitempty" format:"date"`
			RespondentAdvocateID string                  `json:"respondent_advocate_id,omitempty" format:"uuid"`
			CapturedAt           string                  `json:"captured_at,omitempty" doc:"Unverified client claim for offline capture timestamp (RFC 3339)"`
			CapturedByClaimed    string                  `json:"captured_by_claimed,omitempty" maxLength:"160" doc:"Unverified client claim for offline capture actor"`
			Allegations          []intakeAllegationInput `json:"allegations,omitempty" maxItems:"13"`
		}
	}) (*struct {
		Status int
		Body   intakeResponseBody
	}, error) {
		if pool == nil || hasher == nil || tracker == nil {
			return nil, huma.Error503ServiceUnavailable("intake is not configured")
		}
		if strings.TrimSpace(in.Body.NarrativeText) == "" {
			return nil, huma.Error400BadRequest("narrative_text is required")
		}
		if len([]rune(in.Body.NarrativeText)) > intakeMaxNarrativeRunes {
			return nil, huma.Error400BadRequest("narrative_text exceeds the 20000 character limit")
		}
		if !byClient.Allow(clientKey(in.XForwardedFor, in.XRealIP)) {
			return nil, huma.Error429TooManyRequests("intake rate limit exceeded")
		}

		region := strings.TrimSpace(in.Body.OfficeRegionID)
		if region == "" {
			region = "NAIROBI_HQ"
		}
		language := strings.TrimSpace(in.Body.NarrativeLanguage)
		if language == "" {
			language = "en"
		}
		currency := "KES"
		amounts := make([]decimal.Decimal, len(in.Body.Allegations))
		for i, allegation := range in.Body.Allegations {
			if c := strings.ToUpper(strings.TrimSpace(allegation.ClaimedCurrency)); c != "" {
				currency = c
			}
			if raw := strings.TrimSpace(allegation.ClaimedAmount); raw != "" {
				parsed, err := decimal.NewFromString(raw)
				if err != nil || parsed.IsNegative() {
					return nil, huma.Error400BadRequest("claimed_amount must be a non-negative decimal string")
				}
				amounts[i] = parsed
			}
		}

		var capturedAt *time.Time
		if raw := strings.TrimSpace(in.Body.CapturedAt); raw != "" {
			parsed, err := time.Parse(time.RFC3339, raw)
			if err != nil {
				return nil, huma.Error400BadRequest("captured_at must be RFC 3339")
			}
			t := parsed.UTC()
			capturedAt = &t
		}
		var capturedByClaimed pgtype.Text
		if raw := strings.TrimSpace(in.Body.CapturedByClaimed); raw != "" {
			capturedByClaimed = pgtype.Text{String: raw, Valid: true}
		}

		actor := actorFromContext(ctx)
		derivedChannel := "PUBLIC_WEB"
		var submittedBySub pgtype.Text
		actorKey := "anonymous"
		if strings.TrimSpace(actor.Subject) != "" {
			submittedBySub = pgtype.Text{String: actor.Subject, Valid: true}
			actorKey = actor.Subject
			if actor.Role == "CLERK" {
				derivedChannel = "WALK_IN"
			}
		}

		crisis := domain.EvaluateNarrativeCrisis(in.Body.NarrativeText)
		digest, pepperVersion := hasher.Hash(in.Body.ComplainantID)

		requestJSON, err := json.Marshal(in.Body)
		if err != nil {
			return nil, internalError("encode intake request", err)
		}
		requestSum := sha256.Sum256(requestJSON)
		requestHash := hex.EncodeToString(requestSum[:])

		var response intakeResponseBody
		responseStatus := http.StatusCreated

		err = pgx.BeginTxFunc(ctx, pool, pgx.TxOptions{}, func(tx pgx.Tx) error {
			// Bounded lock timeout (<= 5s) so concurrent duplicate-key waiters fail fast with 409 + Retry-After.
			if _, err := tx.Exec(ctx, "SET LOCAL lock_timeout = '5000ms'"); err != nil {
				return dbError("set intake lock timeout", err)
			}
			q := sqlcgen.New(tx)

			claim, claimErr := q.TryClaimIdempotencyKey(ctx, sqlcgen.TryClaimIdempotencyKeyParams{
				ActorSub:      actorKey,
				Key:           in.IdempotencyKey,
				RequestSha256: requestHash,
			})
			switch {
			case claimErr == nil:
				_ = claim // claimed; continue with the write
			case errors.Is(claimErr, pgx.ErrNoRows):
				existing, err := q.GetIdempotencyKey(ctx, sqlcgen.GetIdempotencyKeyParams{
					ActorSub: actorKey,
					Key:      in.IdempotencyKey,
				})
				if err != nil {
					return internalError("read idempotency key", err)
				}
				if existing.RequestSha256 != requestHash {
					return huma.Error422UnprocessableEntity("idempotency key reused with a different request body")
				}
				if existing.Status != "COMPLETED" {
					return huma.ErrorWithHeaders(
						huma.Error409Conflict("an identical request is still in progress"),
						http.Header{"Retry-After": {"2"}},
					)
				}
				if err := json.Unmarshal(existing.ResponseJson, &response); err != nil {
					return internalError("decode stored idempotent response", err)
				}
				if cid, parseErr := uuid.Parse(response.ComplaintID); parseErr == nil {
					response.TrackingCode = tracker.Code(cid)
				}
				if existing.ResponseStatus.Valid {
					responseStatus = int(existing.ResponseStatus.Int32)
				}
				return nil
			default:
				var pgErr *pgconn.PgError
				if errors.As(claimErr, &pgErr) && pgErr.Code == "55P03" {
					return huma.ErrorWithHeaders(
						huma.Error409Conflict("idempotency lock timeout; retry shortly"),
						http.Header{"Retry-After": {"2"}},
					)
				}
				return internalError("claim idempotency key", claimErr)
			}

			recent, err := q.CountRecentHelpFormsByIdentity(ctx, digest)
			if err != nil {
				return internalError("count recent intake", err)
			}
			if recent >= domain.MaxDailyIntakePerCitizen {
				return huma.Error429TooManyRequests("daily intake limit exceeded")
			}

			helpForm, err := q.CreateHelpForm(ctx, sqlcgen.CreateHelpFormParams{
				IntakeChannel:               derivedChannel,
				OfficeRegionID:              region,
				CountyCode:                  pgtype.Int4{Int32: in.Body.CountyCode, Valid: true},
				ComplainantIDHash:           digest,
				// No PII is collected on this path; the envelope is intentionally empty
				// rather than a placeholder string that could be mistaken for ciphertext.
				ComplainantPiiEnc:           []byte{},
				CrisisFlag:                  string(crisis.Flag),
				NarrativeText:               in.Body.NarrativeText,
				NarrativeLanguage:           language,
				ComplainantPepperKeyVersion: pepperVersion,
				IsDemo:                      false,
				SubmittedBySub:              submittedBySub,
				CapturedAt:                  capturedAt,
				CapturedByClaimed:           capturedByClaimed,
			})
			if err != nil {
				return dbError("create help form", err)
			}

			var incidentDate pgtype.Date
			if raw := strings.TrimSpace(in.Body.IncidentDate); raw != "" {
				parsed, err := time.Parse("2006-01-02", raw)
				if err != nil {
					return huma.Error400BadRequest("incident_date must be YYYY-MM-DD")
				}
				incidentDate = pgtype.Date{Time: parsed, Valid: true}
			}

			var advocate uuid.NullUUID
			if raw := strings.TrimSpace(in.Body.RespondentAdvocateID); raw != "" {
				parsed, err := uuid.Parse(raw)
				if err != nil {
					return huma.Error400BadRequest("respondent_advocate_id must be a UUID")
				}
				advocate = uuid.NullUUID{UUID: parsed, Valid: true}
			}

			accRef, err := q.NextAccRefNumber(ctx, int32(time.Now().UTC().Year()))
			if err != nil {
				return dbError("allocate registration reference", err)
			}

			complaint, err := q.RegisterComplaintFromHelpForm(ctx, sqlcgen.RegisterComplaintFromHelpFormParams{
				AccRefNumber:            accRef,
				HelpFormID:              helpForm.HelpFormID,
				PrimaryAdvocateID:       advocate,
				OfficeRegionID:          region,
				CountyCode:              pgtype.Int4{Int32: in.Body.CountyCode, Valid: true},
				CurrentState:            "REGISTERED",
				SecurityTier:            "STANDARD",
				EthicalWallPanelSubs:    []string{},
				IncidentDate:            incidentDate,
				IncidentAgeYears:        decimal.Zero,
				IsHighDistressCase:      crisis.Flag != domain.CrisisNone,
				IsDemo:                  false,
				TrackingKeyVersion:      tracker.Version(),
			})
			if err != nil {
				return dbError("register complaint", err)
			}

			if err := q.MarkHelpFormConverted(ctx, helpForm.HelpFormID); err != nil {
				return dbError("mark help form converted", err)
			}

			for i, allegation := range in.Body.Allegations {
				c := currency
				if raw := strings.ToUpper(strings.TrimSpace(allegation.ClaimedCurrency)); raw != "" {
					c = raw
				}
				if _, err := q.InsertComplaintAllegation(ctx, sqlcgen.InsertComplaintAllegationParams{
					ComplaintID:   complaint.ComplaintID,
					CountNumber:   int32(i + 1),
					SoppecCode:    allegation.SoppecCode,
					ClaimedCurrency: c,
					ClaimedAmount: amounts[i],
					IsDemo:        false,
				}); err != nil {
					return dbError("insert complaint allegation", err)
				}
			}

			dueAt := ""
			if complaint.S53ResponseDeadlineAt != nil {
				dueAt = complaint.S53ResponseDeadlineAt.UTC().Format(time.RFC3339)
			}

			actorSub, actorRole := actorKey, "CITIZEN"
			if actor.Role != "" {
				actorRole = actor.Role
			}
			if err := appendAuditEntry(ctx, tx, actorSub, actorRole, "INTAKE_REGISTERED", "complaints", complaint.ComplaintID, map[string]any{
				"acc_ref_number": accRef,
				"intake_channel": derivedChannel,
				"crisis_flag":    string(crisis.Flag),
			}); err != nil {
				return err
			}

			payload, err := json.Marshal(map[string]string{
				"complaint_id":      complaint.ComplaintID.String(),
				"acc_ref_number":    accRef,
				"section53_due_at":  dueAt,
			})
			if err != nil {
				return internalError("encode outbox payload", err)
			}
			if _, err := q.InsertOutboxEvent(ctx, sqlcgen.InsertOutboxEventParams{
				AggregateID: complaint.ComplaintID,
				Kind:        "SECTION53_WORKFLOW",
				PayloadJson: payload,
			}); err != nil {
				return dbError("insert outbox event", err)
			}

			trackingCode := tracker.Code(complaint.ComplaintID)
			response = intakeResponseBody{
				HelpFormID:        helpForm.HelpFormID.String(),
				ComplaintID:       complaint.ComplaintID.String(),
				AccRefNumber:      accRef,
				TrackingReference: accRef,
				TrackingCode:      trackingCode,
				Section53DueAt:    dueAt,
				RegistrationState: "PENDING_DEADLINE_WORKFLOW",
				CrisisFlag:        string(crisis.Flag),
				HelplineNumber:    crisis.HelplineNumber,
				EmergencyMessage:  crisis.EmergencyMessage,
			}
			if crisis.Flag != domain.CrisisNone {
				response.Crisis = &intakeCrisisBody{
					Flag:      string(crisis.Flag),
					Helpline:  "1199",
					Emergency: "999",
					Message:   crisis.EmergencyMessage,
				}
			}

			// Never store the plaintext tracking_code in idempotency_keys; it is derived on read.
			storedResponse := response
			storedResponse.TrackingCode = ""
			encoded, err := json.Marshal(storedResponse)
			if err != nil {
				return internalError("encode intake response", err)
			}
			if _, err := q.CompleteIdempotencyKey(ctx, sqlcgen.CompleteIdempotencyKeyParams{
				ActorSub:       actorKey,
				Key:            in.IdempotencyKey,
				ResponseStatus: int32(http.StatusCreated),
				ResponseJson:   encoded,
			}); err != nil {
				return dbError("complete idempotency key", err)
			}
			return nil
		})
		if err != nil {
			return nil, err
		}

		if responseStatus == http.StatusCreated {
			// Debounced refresh after a real commit; a replay must not trigger a second one.
			scorecard.Notify()
		}

		return &struct {
			Status int
			Body   intakeResponseBody
		}{Status: responseStatus, Body: response}, nil
	})
}

// appendAuditEntry serialises the chain with an advisory lock and hashes a versioned
// canonical encoding (a delimited join would be ambiguous).
func appendAuditEntry(ctx context.Context, tx pgx.Tx, actorSub, actorRole, action, table string, resourceID uuid.UUID, diff map[string]any) error {
	if _, err := tx.Exec(ctx, "SELECT pg_advisory_xact_lock(hashtext('audit_merkle_log'))"); err != nil {
		return dbError("lock audit chain", err)
	}
	q := sqlcgen.New(tx)
	prev := strings.Repeat("0", 64)
	last, err := q.GetLastAuditEntryHash(ctx)
	if err == nil {
		prev = last
	} else if !errors.Is(err, pgx.ErrNoRows) {
		return dbError("read audit chain head", err)
	}

	occurredAt := time.Now().UTC()
	diffJSON, err := json.Marshal(diff)
	if err != nil {
		return internalError("encode audit diff", err)
	}
	diffSum := sha256.Sum256(diffJSON)

	type canonicalEntry struct {
		Version       int    `json:"version"`
		ActorSub      string `json:"actor_sub"`
		ActorRole     string `json:"actor_role"`
		Action        string `json:"action"`
		ResourceTable string `json:"resource_table"`
		ResourceID    string `json:"resource_id"`
		DiffSHA256    string `json:"diff_sha256"`
		PrevHash      string `json:"prev_hash"`
		OccurredAt    string `json:"occurred_at"`
	}
	canonical, err := json.Marshal(canonicalEntry{
		Version:       2,
		ActorSub:      actorSub,
		ActorRole:     actorRole,
		Action:        action,
		ResourceTable: table,
		ResourceID:    resourceID.String(),
		DiffSHA256:    hex.EncodeToString(diffSum[:]),
		PrevHash:      prev,
		OccurredAt:    occurredAt.Format(time.RFC3339Nano),
	})
	if err != nil {
		return internalError("encode audit canonical entry", err)
	}
	sum := sha256.Sum256(canonical)

	if _, err := q.AppendAuditMerkleEntry(ctx, sqlcgen.AppendAuditMerkleEntryParams{
		ActorSub:      actorSub,
		ActorRole:     actorRole,
		ActionType:    action,
		ResourceTable: table,
		ResourceID:    resourceID,
		DiffPayload:   diffJSON,
		PrevEntryHash: prev,
		EntryHash:     hex.EncodeToString(sum[:]),
		OccurredAt:    occurredAt,
	}); err != nil {
		return dbError("append audit entry", err)
	}
	return nil
}
