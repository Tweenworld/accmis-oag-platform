package httptransport

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"time"

	"accmis-oag-platform/core-go/internal/db"
	"accmis-oag-platform/core-go/internal/db/sqlcgen"
	"accmis-oag-platform/core-go/internal/outbox"
	"github.com/danielgtaylor/huma/v2"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

const serviceClockSkewAllowance = 5 * time.Minute

type s53ServiceResponse struct {
	ComplaintID  string `json:"complaint_id"`
	AccRefNumber string `json:"acc_ref_number"`
	ServedAt     string `json:"served_at"`
	Method       string `json:"service_method"`
	ProofRef     string `json:"proof_reference"`
	RecordedBy   string `json:"recorded_by"`
	RecordedAt   string `json:"recorded_at"`
	ResponseDays int32  `json:"response_days"`
	DeadlineAt   string `json:"section53_due_at"`
}

func (r *s53ServiceResponse) Error() string {
	return "Section 53 service already recorded at " + r.ServedAt + " via " + r.Method + " (" + r.ProofRef + ")"
}

func allowsS53Service(state string) bool {
	switch strings.ToUpper(strings.TrimSpace(state)) {
	case "REGISTERED", "PRELIMINARY_INQUIRY", "AWAITING_HC_TAXATION", "IHADR_ACTIVE", "AWAITING_SUPERVISOR", "AWAITING_COMMISSION_SITTING":
		return true
	default:
		return false
	}
}

func RegisterSection53ServiceRoutes(api huma.API, pool *pgxpool.Pool, auth ActorAuth) {
	// 1. Record first service of Section 53 notice (COUNSEL or SUPERVISOR; contract defines no acr claim here).
	huma.Register(api, huma.Operation{
		OperationID: "record-s53-service",
		Security:    actorSecurity(),
		Middlewares: huma.Middlewares{auth.requireActor(api, true)},
		Method:      http.MethodPost,
		Path:        "/api/v1/workbench/complaints/{complaintId}/record-service",
		Summary:     "Record Section 53 notice service timestamp, method, and proof reference",
	}, func(ctx context.Context, in *struct {
		ComplaintID string `path:"complaintId" format:"uuid"`
		Body        struct {
			ServedAt       string `json:"served_at" required:"true" format:"date-time"`
			ServiceMethod  string `json:"service_method" required:"true" enum:"EMAIL,REGISTERED_POST,PERSONAL_SERVICE"`
			ProofReference string `json:"proof_reference" required:"true" minLength:"1" maxLength:"256"`
		}
	}) (*struct {
		Body s53ServiceResponse
	}, error) {
		if pool == nil {
			return nil, huma.Error503ServiceUnavailable("database unavailable")
		}
		actor := actorFromContext(ctx)
		if actor.Role != "COUNSEL" && actor.Role != "SUPERVISOR" {
			return nil, huma.Error403Forbidden("COUNSEL or SUPERVISOR role required")
		}
		cid, err := uuid.Parse(in.ComplaintID)
		if err != nil {
			return nil, huma.Error400BadRequest("invalid complaintId")
		}
		servedAt, err := time.Parse(time.RFC3339, strings.TrimSpace(in.Body.ServedAt))
		if err != nil {
			return nil, huma.Error400BadRequest("served_at must be RFC 3339")
		}
		servedAt = servedAt.UTC()
		if servedAt.After(time.Now().UTC().Add(serviceClockSkewAllowance)) {
			return nil, huma.Error422UnprocessableEntity("served_at cannot be in the future")
		}
		proofRef := strings.TrimSpace(in.Body.ProofReference)
		if proofRef == "" || len(proofRef) > 256 {
			return nil, huma.Error400BadRequest("proof_reference must be 1..256 characters")
		}

		var out s53ServiceResponse
		var existingConflict *s53ServiceResponse
		err = db.WithRLSContext(ctx, pool, actor, func(tx pgx.Tx) error {
			q := sqlcgen.New(tx)
			row, qErr := q.GetComplaintForS53Service(ctx, cid)
			if qErr != nil {
				if errors.Is(qErr, pgx.ErrNoRows) {
					return huma.Error404NotFound("complaint not found")
				}
				return dbError("load complaint for service", qErr)
			}
			if !allowsS53Service(row.CurrentState) {
				return huma.Error409Conflict("complaint state does not allow recording Section 53 service")
			}
			if servedAt.Before(row.CreatedAt.UTC()) {
				return huma.Error422UnprocessableEntity("served_at cannot precede complaint creation")
			}
			if row.S53NoticeServedAt != nil {
				existingConflict = &s53ServiceResponse{
					ComplaintID:  row.ComplaintID.String(),
					AccRefNumber: row.AccRefNumber,
					ServedAt:     row.S53NoticeServedAt.UTC().Format(time.RFC3339),
					Method:       row.S53ServiceMethod.String,
					ProofRef:     row.S53ServiceProofRef.String,
					RecordedBy:   row.S53ServiceRecordedBy.String,
					ResponseDays: row.S53ResponseDays.Int32,
				}
				if row.S53ServiceRecordedAt != nil {
					existingConflict.RecordedAt = row.S53ServiceRecordedAt.UTC().Format(time.RFC3339)
				}
				if row.S53ResponseDeadlineAt != nil {
					existingConflict.DeadlineAt = row.S53ResponseDeadlineAt.UTC().Format(time.RFC3339)
				}
				return nil
			}

			days, dErr := q.GetS53ResponseWindowDays(ctx)
			if dErr != nil {
				return dbError("read s53 response window setting", dErr)
			}
			if days <= 0 {
				days = 14
			}

			updated, uErr := q.RecordSection53ServiceDetails(ctx, sqlcgen.RecordSection53ServiceDetailsParams{
				ServedAt:       servedAt,
				ServiceMethod:  in.Body.ServiceMethod,
				ProofReference: proofRef,
				RecordedBy:     actor.Subject,
				ResponseDays:   days,
				ComplaintID:    cid,
			})
			if uErr != nil {
				return dbError("record s53 service", uErr)
			}

			if err := appendAuditEntry(ctx, tx, actor.Subject, actor.Role, "S53_SERVICE_RECORDED", "complaints", cid, map[string]any{
				"served_at":       servedAt.Format(time.RFC3339),
				"service_method":  in.Body.ServiceMethod,
				"proof_reference": proofRef,
				"response_days":   days,
			}); err != nil {
				return err
			}

			payload, pErr := json.Marshal(map[string]any{
				"complaint_id":  cid.String(),
				"served_at":     servedAt.Format(time.RFC3339),
				"response_days": days,
			})
			if pErr != nil {
				return internalError("encode service outbox payload", pErr)
			}
			if _, oErr := q.InsertOutboxEvent(ctx, sqlcgen.InsertOutboxEventParams{
				AggregateID: cid,
				Kind:        outbox.KindSection53ServiceRecorded,
				PayloadJson: payload,
			}); oErr != nil {
				return dbError("insert service outbox event", oErr)
			}

			out = s53ServiceResponse{
				ComplaintID:  updated.ComplaintID.String(),
				AccRefNumber: updated.AccRefNumber,
				ServedAt:     updated.S53NoticeServedAt.UTC().Format(time.RFC3339),
				Method:       updated.S53ServiceMethod.String,
				ProofRef:     updated.S53ServiceProofRef.String,
				RecordedBy:   updated.S53ServiceRecordedBy.String,
				RecordedAt:   updated.S53ServiceRecordedAt.UTC().Format(time.RFC3339),
				ResponseDays: updated.S53ResponseDays.Int32,
				DeadlineAt:   updated.S53ResponseDeadlineAt.UTC().Format(time.RFC3339),
			}
			return nil
		})
		if err != nil {
			return nil, err
		}
		if existingConflict != nil {
			return nil, huma.Error409Conflict("Section 53 service already recorded", existingConflict)
		}
		return &struct{ Body s53ServiceResponse }{Body: out}, nil
	})

	// 2. Correct recorded Section 53 service (SUPERVISOR + MFA + mandatory reason).
	huma.Register(api, huma.Operation{
		OperationID: "correct-s53-service",
		Security:    actorSecurity(),
		Middlewares: huma.Middlewares{auth.requireActor(api, true)},
		Method:      http.MethodPost,
		Path:        "/api/v1/workbench/complaints/{complaintId}/correct-service",
		Summary:     "Supervisor MFA correction of recorded Section 53 service details",
	}, func(ctx context.Context, in *struct {
		ComplaintID string `path:"complaintId" format:"uuid"`
		Body        struct {
			ServedAt       string `json:"served_at" required:"true" format:"date-time"`
			ServiceMethod  string `json:"service_method" required:"true" enum:"EMAIL,REGISTERED_POST,PERSONAL_SERVICE"`
			ProofReference string `json:"proof_reference" required:"true" minLength:"1" maxLength:"256"`
			Reason         string `json:"reason" required:"true" minLength:"5" maxLength:"500"`
		}
	}) (*struct {
		Body s53ServiceResponse
	}, error) {
		if pool == nil {
			return nil, huma.Error503ServiceUnavailable("database unavailable")
		}
		actor := actorFromContext(ctx)
		if actor.Role != "SUPERVISOR" {
			return nil, huma.Error403Forbidden("SUPERVISOR role required")
		}
		if actor.ACR != "mfa" {
			return nil, huma.Error403Forbidden("MFA step-up (acr=mfa) required for service correction")
		}
		cid, err := uuid.Parse(in.ComplaintID)
		if err != nil {
			return nil, huma.Error400BadRequest("invalid complaintId")
		}
		servedAt, err := time.Parse(time.RFC3339, strings.TrimSpace(in.Body.ServedAt))
		if err != nil {
			return nil, huma.Error400BadRequest("served_at must be RFC 3339")
		}
		servedAt = servedAt.UTC()
		if servedAt.After(time.Now().UTC().Add(serviceClockSkewAllowance)) {
			return nil, huma.Error422UnprocessableEntity("served_at cannot be in the future")
		}
		proofRef := strings.TrimSpace(in.Body.ProofReference)
		reason := strings.TrimSpace(in.Body.Reason)
		if proofRef == "" || reason == "" {
			return nil, huma.Error400BadRequest("proof_reference and reason are required")
		}

		var out s53ServiceResponse
		err = db.WithRLSContext(ctx, pool, actor, func(tx pgx.Tx) error {
			q := sqlcgen.New(tx)
			oldRow, qErr := q.GetComplaintForS53Service(ctx, cid)
			if qErr != nil {
				if errors.Is(qErr, pgx.ErrNoRows) {
					return huma.Error404NotFound("complaint not found")
				}
				return dbError("load complaint for correction", qErr)
			}
			if oldRow.S53NoticeServedAt == nil {
				return huma.Error409Conflict("Section 53 service has not been recorded yet")
			}
			if servedAt.Before(oldRow.CreatedAt.UTC()) {
				return huma.Error422UnprocessableEntity("served_at cannot precede complaint creation")
			}
			if _, sErr := tx.Exec(ctx, "SELECT set_config('app.s53_service_correction', 'true', true)"); sErr != nil {
				return dbError("enable s53 correction context", sErr)
			}
			days := oldRow.S53ResponseDays.Int32
			if days <= 0 {
				days = 14
			}
			updated, uErr := q.CorrectSection53ServiceDetails(ctx, sqlcgen.CorrectSection53ServiceDetailsParams{
				ServedAt:       servedAt,
				ServiceMethod:  in.Body.ServiceMethod,
				ProofReference: proofRef,
				RecordedBy:     actor.Subject,
				ResponseDays:   days,
				ComplaintID:    cid,
			})
			if uErr != nil {
				return dbError("correct s53 service", uErr)
			}

			if err := appendAuditEntry(ctx, tx, actor.Subject, actor.Role, "S53_SERVICE_CORRECTED", "complaints", cid, map[string]any{
				"reason": reason,
				"old": map[string]any{
					"served_at":       oldRow.S53NoticeServedAt.UTC().Format(time.RFC3339),
					"service_method":  oldRow.S53ServiceMethod.String,
					"proof_reference": oldRow.S53ServiceProofRef.String,
					"response_days":   days,
				},
				"new": map[string]any{
					"served_at":       servedAt.Format(time.RFC3339),
					"service_method":  in.Body.ServiceMethod,
					"proof_reference": proofRef,
					"response_days":   days,
				},
			}); err != nil {
				return err
			}

			payload, pErr := json.Marshal(map[string]any{
				"complaint_id":  cid.String(),
				"served_at":     servedAt.Format(time.RFC3339),
				"response_days": days,
			})
			if pErr != nil {
				return internalError("encode service correction outbox payload", pErr)
			}
			if _, oErr := q.InsertOutboxEvent(ctx, sqlcgen.InsertOutboxEventParams{
				AggregateID: cid,
				Kind:        outbox.KindSection53ServiceRecorded,
				PayloadJson: payload,
			}); oErr != nil {
				return dbError("insert service correction outbox event", oErr)
			}

			out = s53ServiceResponse{
				ComplaintID:  updated.ComplaintID.String(),
				AccRefNumber: updated.AccRefNumber,
				ServedAt:     updated.S53NoticeServedAt.UTC().Format(time.RFC3339),
				Method:       updated.S53ServiceMethod.String,
				ProofRef:     updated.S53ServiceProofRef.String,
				RecordedBy:   updated.S53ServiceRecordedBy.String,
				RecordedAt:   updated.S53ServiceRecordedAt.UTC().Format(time.RFC3339),
				ResponseDays: updated.S53ResponseDays.Int32,
				DeadlineAt:   updated.S53ResponseDeadlineAt.UTC().Format(time.RFC3339),
			}
			return nil
		})
		if err != nil {
			return nil, err
		}
		return &struct{ Body s53ServiceResponse }{Body: out}, nil
	})
}
