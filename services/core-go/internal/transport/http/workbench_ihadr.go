package httptransport

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"slices"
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

const ihadrNoteMaxRunes = 20000

type workbenchCaseItem struct {
	ComplaintID           string `json:"complaint_id"`
	AccRefNumber          string `json:"acc_ref_number"`
	CurrentState          string `json:"current_state"`
	SecurityTier          string `json:"security_tier"`
	OfficeRegionID        string `json:"office_region_id"`
	ServedAt              string `json:"served_at,omitempty"`
	Section53DueAt        string `json:"section53_due_at,omitempty"`
	CoiAttestationSigned  bool   `json:"coi_attestation_signed"`
	RespondentName        string `json:"respondent_name,omitempty"`
	RespondentRollNumber  string `json:"respondent_roll_number,omitempty"`
	IsDemo                bool   `json:"is_demo"`
}

type ihadrNoteItem struct {
	NoteID             string `json:"note_id"`
	ComplaintID        string `json:"complaint_id"`
	MediatorOfficerID  string `json:"mediator_officer_id"`
	SessionDate        string `json:"session_date"`
	SessionOutcome     string `json:"session_outcome"`
	SettlementOfferKES string `json:"settlement_offer_kes,omitempty"`
	NoteText           string `json:"note_text"`
	KeyVersion         string `json:"key_version"`
	CreatedBySub       string `json:"created_by_sub"`
	CreatedAt          string `json:"created_at"`
	IsDemo             bool   `json:"is_demo"`
}

type createIHADRNoteBody struct {
	NoteText           string  `json:"note_text" required:"true" minLength:"1" maxLength:"20000"`
	SessionOutcome     string  `json:"session_outcome" required:"true" enum:"IN_PROGRESS,SETTLED,IMPASSE"`
	SettlementOfferKES *string `json:"settlement_offer_kes,omitempty" maxLength:"32"`
}

func isWorkbenchCaseRole(role string) bool {
	return role == "COUNSEL" || role == "MEDIATOR" || role == "SUPERVISOR"
}

func canReadIHADRNotes(role string) bool {
	return role == "MEDIATOR" || role == "AUDITOR"
}

func canWriteIHADRNotes(role string) bool {
	return role == "MEDIATOR"
}

func requireRoleMiddleware(api huma.API, message string, allowed func(string) bool) func(huma.Context, func(huma.Context)) {
	return func(ctx huma.Context, next func(huma.Context)) {
		actor := actorFromContext(ctx.Context())
		if !allowed(actor.Role) {
			_ = huma.WriteErr(api, ctx, http.StatusForbidden, message)
			return
		}
		next(ctx)
	}
}

// RegisterWorkbenchIHADRRoutes exposes the workbench case list and envelope-encrypted
// IHADR "Without Prejudice" mediation note endpoints (Slice 3c).
func RegisterWorkbenchIHADRRoutes(api huma.API, pool *pgxpool.Pool, wrapper domain.IHADRKeyWrapper, auth ActorAuth) {
	huma.Register(api, huma.Operation{
		OperationID: "list-workbench-cases",
		Security:    actorSecurity(),
		Middlewares: huma.Middlewares{
			auth.requireActor(api, true),
			requireRoleMiddleware(api, "role is not permitted to view workbench cases", isWorkbenchCaseRole),
		},
		Method:      http.MethodGet,
		Path:        "/api/v1/workbench/cases",
		Summary:     "List registered workbench cases (COUNSEL, MEDIATOR, SUPERVISOR; excludes ethical-wall files unless caller is on panel)",
	}, func(ctx context.Context, in *struct {
		Limit int32 `query:"limit" default:"50" minimum:"1" maximum:"200"`
	}) (*struct {
		CacheControl string `header:"Cache-Control"`
		Body         struct {
			Cases []workbenchCaseItem `json:"cases"`
		}
	}, error) {
		if pool == nil {
			return nil, huma.Error503ServiceUnavailable("database unavailable")
		}
		actor := actorFromContext(ctx)
		if !isWorkbenchCaseRole(actor.Role) {
			return nil, huma.Error403Forbidden("role is not permitted to view workbench cases")
		}
		out := &struct {
			CacheControl string `header:"Cache-Control"`
			Body         struct {
				Cases []workbenchCaseItem `json:"cases"`
			}
		}{CacheControl: "no-store"}
		out.Body.Cases = []workbenchCaseItem{}

		err := db.WithRLSContext(ctx, pool, actor, func(tx pgx.Tx) error {
			q := sqlcgen.New(tx)
			if _, oErr := q.GetActiveStaffOfficerBySub(ctx, actor.Subject); oErr != nil {
				if errors.Is(oErr, pgx.ErrNoRows) {
					return huma.Error403Forbidden("caller is not an active staff officer")
				}
				return dbError("lookup staff officer", oErr)
			}
			rows, qErr := q.ListWorkbenchCases(ctx, sqlcgen.ListWorkbenchCasesParams{
				Column1: actor.Subject,
				Limit:   in.Limit,
			})
			if qErr != nil {
				return dbError("list workbench cases", qErr)
			}
			for _, r := range rows {
				out.Body.Cases = append(out.Body.Cases, workbenchCaseItem{
					ComplaintID:          r.ComplaintID.String(),
					AccRefNumber:         r.AccRefNumber,
					CurrentState:         r.CurrentState,
					SecurityTier:         r.SecurityTier,
					OfficeRegionID:       r.OfficeRegionID,
					ServedAt:             formatOptionalTime(r.S53NoticeServedAt),
					Section53DueAt:       formatOptionalTime(r.S53ResponseDeadlineAt),
					CoiAttestationSigned: r.CoiAttestationSignedAt != nil,
					RespondentName:       r.RespondentName,
					RespondentRollNumber: r.RespondentRollNumber,
					IsDemo:               r.IsDemo,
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
		OperationID: "list-ihadr-notes",
		Security:    actorSecurity(),
		Middlewares: huma.Middlewares{
			auth.requireActor(api, true),
			requireRoleMiddleware(api, "Only MEDIATOR or AUDITOR may read IHADR mediation notes", canReadIHADRNotes),
		},
		Method:      http.MethodGet,
		Path:        "/api/v1/workbench/complaints/{complaintId}/ihadr-notes",
		Summary:     "Read and decrypt IHADR Without Prejudice notes (MEDIATOR and AUDITOR only)",
	}, func(ctx context.Context, in *struct {
		ComplaintID string `path:"complaintId" format:"uuid"`
	}) (*struct {
		CacheControl string `header:"Cache-Control"`
		Body         struct {
			Notes []ihadrNoteItem `json:"notes"`
		}
	}, error) {
		// Uniform refusal regardless of whether notes exist on the complaint.
		actor := actorFromContext(ctx)
		if !canReadIHADRNotes(actor.Role) {
			return nil, huma.Error403Forbidden("role is not permitted to access IHADR mediation notes")
		}
		if pool == nil || wrapper == nil {
			return nil, huma.Error503ServiceUnavailable("ihadr vault unavailable")
		}
		cid, err := uuid.Parse(in.ComplaintID)
		if err != nil {
			return nil, huma.Error404NotFound("complaint not found")
		}

		out := &struct {
			CacheControl string `header:"Cache-Control"`
			Body         struct {
				Notes []ihadrNoteItem `json:"notes"`
			}
		}{CacheControl: "no-store"}
		out.Body.Notes = []ihadrNoteItem{}

		err = db.WithRLSContext(ctx, pool, actor, func(tx pgx.Tx) error {
			q := sqlcgen.New(tx)
			if _, oErr := q.GetActiveStaffOfficerBySub(ctx, actor.Subject); oErr != nil {
				if errors.Is(oErr, pgx.ErrNoRows) {
					return huma.Error403Forbidden("caller is not an active staff officer")
				}
				return dbError("lookup staff officer", oErr)
			}
			rows, qErr := q.ListEncryptedIHADRNotes(ctx, cid)
			if qErr != nil {
				return dbError("list ihadr notes", qErr)
			}
			for _, r := range rows {
				createdBy := strings.TrimSpace(r.CreatedBySub.String)
				if !r.CreatedBySub.Valid || createdBy == "" {
					return internalError("ihadr note missing created_by_sub", errors.New("corrupt note metadata"))
				}
				pt, decErr := domain.OpenIHADRNote(
					ctx,
					wrapper,
					r.ComplaintID.String(),
					r.NoteID.String(),
					createdBy,
					r.KeyVersion.String,
					r.WrappedDek.String,
					r.Nonce,
					r.Ciphertext,
				)
				if decErr != nil {
					return internalError("decrypt ihadr note", decErr)
				}
				item := ihadrNoteItem{
					NoteID:            r.NoteID.String(),
					ComplaintID:       r.ComplaintID.String(),
					MediatorOfficerID: r.MediatorOfficerID.String(),
					SessionDate:       r.SessionDate.UTC().Format(time.RFC3339),
					SessionOutcome:    r.SessionOutcome,
					NoteText:          string(pt),
					KeyVersion:        r.KeyVersion.String,
					CreatedBySub:      createdBy,
					CreatedAt:         r.CreatedAt.UTC().Format(time.RFC3339),
					IsDemo:            r.IsDemo,
				}
				if r.SettlementOfferKes.Valid {
					item.SettlementOfferKES = domain.FormatKES(r.SettlementOfferKes.Decimal)
				}
				out.Body.Notes = append(out.Body.Notes, item)
			}
			return nil
		})
		if err != nil {
			return nil, err
		}
		logger.Info("ihadr notes accessed", "complaint_id", cid.String(), "actor_role", actor.Role, "count", len(out.Body.Notes))
		return out, nil
	})

	huma.Register(api, huma.Operation{
		OperationID:   "create-ihadr-note",
		Security:      actorSecurity(),
		Middlewares: huma.Middlewares{
			auth.requireActor(api, true),
			requireRoleMiddleware(api, "Only MEDIATOR may create IHADR mediation notes", canWriteIHADRNotes),
		},
		Method:        http.MethodPost,
		Path:          "/api/v1/workbench/complaints/{complaintId}/ihadr-notes",
		DefaultStatus: http.StatusCreated,
		Summary:       "Create an append-only envelope-encrypted IHADR Without Prejudice note (MEDIATOR only)",
	}, func(ctx context.Context, in *struct {
		ComplaintID    string `path:"complaintId" format:"uuid"`
		IdempotencyKey string `header:"X-Idempotency-Key" minLength:"8" maxLength:"200" required:"true"`
		Body           createIHADRNoteBody
	}) (*struct {
		Status       int
		CacheControl string `header:"Cache-Control"`
		Body         ihadrNoteItem
	}, error) {
		// Uniform refusal regardless of whether complaint/notes exist.
		actor := actorFromContext(ctx)
		if !canWriteIHADRNotes(actor.Role) {
			return nil, huma.Error403Forbidden("role is not permitted to create IHADR mediation notes")
		}
		if pool == nil || wrapper == nil {
			return nil, huma.Error503ServiceUnavailable("ihadr vault unavailable")
		}
		cid, err := uuid.Parse(in.ComplaintID)
		if err != nil {
			return nil, huma.Error404NotFound("complaint not found")
		}
		noteText := strings.TrimSpace(in.Body.NoteText)
		if noteText == "" || utf8.RuneCountInString(noteText) > ihadrNoteMaxRunes {
			return nil, huma.Error422UnprocessableEntity("note_text must be 1..20000 characters")
		}
		var offerNull decimal.NullDecimal
		if in.Body.SettlementOfferKES != nil && strings.TrimSpace(*in.Body.SettlementOfferKES) != "" {
			parsedOffer, pErr := decimal.NewFromString(strings.TrimSpace(*in.Body.SettlementOfferKES))
			if pErr != nil || !parsedOffer.IsPositive() || parsedOffer.Exponent() < -2 {
				return nil, huma.Error422UnprocessableEntity("settlement_offer_kes must be a positive decimal with at most 2 decimal places")
			}
			offerNull = decimal.NullDecimal{Decimal: parsedOffer, Valid: true}
		}

		reqBytes, mErr := json.Marshal(struct {
			ComplaintID string              `json:"complaint_id"`
			Body        createIHADRNoteBody `json:"body"`
		}{cid.String(), in.Body})
		if mErr != nil {
			return nil, internalError("encode ihadr note request", mErr)
		}
		reqSum := sha256.Sum256(reqBytes)
		reqHash := hex.EncodeToString(reqSum[:])

		var out ihadrNoteItem
		outStatus := http.StatusCreated

		err = db.WithRLSContext(ctx, pool, actor, func(tx pgx.Tx) error {
			q := sqlcgen.New(tx)
			officer, oErr := q.GetActiveStaffOfficerBySub(ctx, actor.Subject)
			if oErr != nil {
				if errors.Is(oErr, pgx.ErrNoRows) {
					return huma.Error403Forbidden("caller is not an active staff officer")
				}
				return dbError("lookup staff officer", oErr)
			}

			_, claimErr := q.TryClaimIdempotencyKey(ctx, sqlcgen.TryClaimIdempotencyKeyParams{
				ActorSub:      actor.Subject,
				Key:           in.IdempotencyKey,
				RequestSha256: reqHash,
			})
			switch {
			case claimErr == nil:
			case errors.Is(claimErr, pgx.ErrNoRows):
				existing, gErr := q.GetIdempotencyKey(ctx, sqlcgen.GetIdempotencyKeyParams{ActorSub: actor.Subject, Key: in.IdempotencyKey})
				if gErr != nil {
					return internalError("read idempotency key", gErr)
				}
				if existing.RequestSha256 != reqHash {
					return huma.Error422UnprocessableEntity("idempotency key reused with a different request body")
				}
				if existing.Status != "COMPLETED" {
					return huma.ErrorWithHeaders(huma.Error409Conflict("an identical request is still in progress"), http.Header{"Retry-After": {"2"}})
				}
				if uErr := json.Unmarshal(existing.ResponseJson, &out); uErr != nil {
					return internalError("decode stored idempotent ihadr note response", uErr)
				}
				if existing.ResponseStatus.Valid {
					outStatus = int(existing.ResponseStatus.Int32)
				}
				return nil
			default:
				var pgErr *pgconn.PgError
				if errors.As(claimErr, &pgErr) && pgErr.Code == "55P03" {
					return huma.ErrorWithHeaders(huma.Error409Conflict("idempotency lock timeout; retry shortly"), http.Header{"Retry-After": {"2"}})
				}
				return internalError("claim idempotency key", claimErr)
			}

			comp, cErr := q.GetComplaintForIHADRNote(ctx, cid)
			if cErr != nil {
				if errors.Is(cErr, pgx.ErrNoRows) {
					return huma.Error404NotFound("complaint not found")
				}
				return dbError("lookup complaint for ihadr", cErr)
			}
			if comp.SecurityTier == "RESTRICTED_ETHICAL_WALL" && !slices.Contains(comp.EthicalWallPanelSubs, actor.Subject) {
				return huma.Error403Forbidden("caller is not on the ethical-wall panel for this file")
			}
			if comp.CurrentState != "IHADR_ACTIVE" {
				return huma.Error409Conflict("IHADR notes may only be created while the complaint is in IHADR_ACTIVE stage")
			}
			if comp.RespondentLawFirmRegNo != "" {
				conflict, cfErr := q.HasOfficerConflictWithFirm(ctx, sqlcgen.HasOfficerConflictWithFirmParams{
					OfficerID:    officer.OfficerID,
					LawFirmRegNo: pgtype.Text{String: comp.RespondentLawFirmRegNo, Valid: true},
				})
				if cfErr != nil {
					return dbError("check officer conflict registry", cfErr)
				}
				if conflict {
					return huma.Error403Forbidden("officer has a declared conflict of interest with the respondent firm")
				}
			}

			noteID, idErr := uuid.NewV7()
			if idErr != nil {
				return internalError("generate note_id", idErr)
			}
			sealed, sErr := domain.SealIHADRNote(ctx, wrapper, cid.String(), noteID.String(), actor.Subject, []byte(noteText))
			if sErr != nil {
				return huma.Error503ServiceUnavailable("ihadr envelope encryption unavailable")
			}

			row, iErr := q.InsertEncryptedIHADRNote(ctx, sqlcgen.InsertEncryptedIHADRNoteParams{
				NoteID:                   noteID,
				ComplaintID:              cid,
				MediatorOfficerID:        officer.OfficerID,
				WithoutPrejudiceNotesEnc: sealed.Ciphertext,
				SettlementOfferKes:       offerNull,
				SessionOutcome:           in.Body.SessionOutcome,
				WrappedDek:               pgtype.Text{String: sealed.WrappedDEK, Valid: true},
				KeyVersion:               pgtype.Text{String: sealed.KeyVersion, Valid: true},
				Nonce:                    sealed.Nonce,
				Ciphertext:               sealed.Ciphertext,
				AadSha256:                pgtype.Text{String: sealed.AADSHA256, Valid: true},
				CreatedBySub:             pgtype.Text{String: actor.Subject, Valid: true},
				IsDemo:                   comp.IsDemo,
			})
			if iErr != nil {
				return dbError("insert ihadr note", iErr)
			}

			auditDiff := map[string]any{
				"complaint_id":    cid.String(),
				"session_outcome": row.SessionOutcome,
				"key_version":     sealed.KeyVersion,
			}
			if aErr := appendAuditEntry(ctx, tx, actor.Subject, actor.Role, "IHADR_NOTE_CREATED", "ihadr_mediation_notes", row.NoteID, auditDiff); aErr != nil {
				return aErr
			}

			out = ihadrNoteItem{
				NoteID:            row.NoteID.String(),
				ComplaintID:       row.ComplaintID.String(),
				MediatorOfficerID: row.MediatorOfficerID.String(),
				SessionDate:       row.SessionDate.UTC().Format(time.RFC3339),
				SessionOutcome:    row.SessionOutcome,
				NoteText:          noteText,
				KeyVersion:        sealed.KeyVersion,
				CreatedBySub:      actor.Subject,
				CreatedAt:         row.CreatedAt.UTC().Format(time.RFC3339),
				IsDemo:            row.IsDemo,
			}
			if row.SettlementOfferKes.Valid {
				out.SettlementOfferKES = domain.FormatKES(row.SettlementOfferKes.Decimal)
			}

			encoded, mErr := json.Marshal(out)
			if mErr != nil {
				return internalError("encode ihadr note response", mErr)
			}
			if _, kErr := q.CompleteIdempotencyKey(ctx, sqlcgen.CompleteIdempotencyKeyParams{
				ActorSub:       actor.Subject,
				Key:            in.IdempotencyKey,
				ResponseStatus: int32(http.StatusCreated),
				ResponseJson:   encoded,
			}); kErr != nil {
				return dbError("complete idempotency key", kErr)
			}
			return nil
		})
		if err != nil {
			return nil, err
		}
		return &struct {
			Status       int
			CacheControl string `header:"Cache-Control"`
			Body         ihadrNoteItem
		}{Status: outStatus, CacheControl: "no-store", Body: out}, nil
	})
}
