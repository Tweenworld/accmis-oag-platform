// Package outbox publishes rows written in the same transaction as a complaint.
//
// The relay starts the Section 53 workflow with the deterministic id "s53-<complaint_id>".
// Temporal rejects a second start with the same id, which the relay treats as success, so
// a crash between "workflow started" and "row marked published" cannot create a second clock.
package outbox

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"accmis-oag-platform/core-go/internal/db/sqlcgen"
	"accmis-oag-platform/core-go/internal/workflows"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"go.temporal.io/api/serviceerror"
)

const (
	KindSection53Workflow        = "SECTION53_WORKFLOW"
	KindSection53ServiceRecorded = "SECTION53_SERVICE_RECORDED"
	batchSize                    = 25
)

// ErrAlreadyStarted is returned by a WorkflowStarter when the workflow id is already in use.
var ErrAlreadyStarted = errors.New("workflow already started")

// WorkflowStarter is the slice of the Temporal client the relay needs.
type WorkflowStarter interface {
	StartSection53(ctx context.Context, workflowID string, in workflows.PreliminaryInquiryInput) error
	SignalSection53Service(ctx context.Context, workflowID string, sig workflows.ServiceRecordedSignal) error
}

// Store is the slice of the generated queries the relay needs.
type Store interface {
	ListPendingOutboxEvents(ctx context.Context, batchSize int32) ([]sqlcgen.Outbox, error)
	MarkOutboxPublished(ctx context.Context, outboxID uuid.UUID) error
	MarkOutboxAttemptFailed(ctx context.Context, arg sqlcgen.MarkOutboxAttemptFailedParams) error
}

type section53Payload struct {
	ComplaintID  string `json:"complaint_id"`
	AccRefNumber string `json:"acc_ref_number"`
}

// WorkflowID is the deterministic Temporal id for a complaint's Section 53 clock.
func WorkflowID(complaintID uuid.UUID) string { return "s53-" + complaintID.String() }

// IsAlreadyStarted reports whether err means the deterministic workflow id is in use.
func IsAlreadyStarted(err error) bool {
	if errors.Is(err, ErrAlreadyStarted) {
		return true
	}
	var started *serviceerror.WorkflowExecutionAlreadyStarted
	return errors.As(err, &started)
}

type section53ServicePayload struct {
	ComplaintID  string `json:"complaint_id"`
	ServedAt     string `json:"served_at"`
	ResponseDays int    `json:"response_days"`
}

// Relay drains the outbox. When Pool is set, DrainOnce claims rows inside a transaction
// using FOR UPDATE SKIP LOCKED so multiple relay workers never process the same row.
type Relay struct {
	Pool    *pgxpool.Pool
	Store   Store
	Starter WorkflowStarter
	Logger  *slog.Logger
}

// DrainOnce processes one batch and returns how many rows were published.
func (r *Relay) DrainOnce(ctx context.Context) (int, error) {
	if r.Starter == nil || (r.Pool == nil && r.Store == nil) {
		return 0, errors.New("outbox relay is not configured")
	}
	if r.Pool != nil {
		published := 0
		err := pgx.BeginTxFunc(ctx, r.Pool, pgx.TxOptions{}, func(tx pgx.Tx) error {
			q := sqlcgen.New(tx)
			rows, err := q.ClaimPendingOutboxEvents(ctx, batchSize)
			if err != nil {
				return fmt.Errorf("claim pending outbox events: %w", err)
			}
			for _, row := range rows {
				if err := r.publish(ctx, row); err != nil {
					r.logger().Warn("outbox publish failed", "outbox_id", row.OutboxID, "kind", row.Kind, "attempts", row.Attempts+1, "err", err)
					if markErr := q.MarkOutboxAttemptFailed(ctx, sqlcgen.MarkOutboxAttemptFailedParams{
						LastError: err.Error(),
						OutboxID:  row.OutboxID,
					}); markErr != nil {
						return fmt.Errorf("record outbox failure: %w", markErr)
					}
					continue
				}
				if err := q.MarkOutboxPublished(ctx, row.OutboxID); err != nil {
					return fmt.Errorf("mark outbox published: %w", err)
				}
				published++
			}
			return nil
		})
		return published, err
	}
	rows, err := r.Store.ListPendingOutboxEvents(ctx, batchSize)
	if err != nil {
		return 0, fmt.Errorf("list pending outbox events: %w", err)
	}
	published := 0
	for _, row := range rows {
		if err := r.publish(ctx, row); err != nil {
			r.logger().Warn("outbox publish failed", "outbox_id", row.OutboxID, "kind", row.Kind, "attempts", row.Attempts+1, "err", err)
			if markErr := r.Store.MarkOutboxAttemptFailed(ctx, sqlcgen.MarkOutboxAttemptFailedParams{
				LastError: err.Error(),
				OutboxID:  row.OutboxID,
			}); markErr != nil {
				return published, fmt.Errorf("record outbox failure: %w", markErr)
			}
			continue
		}
		if err := r.Store.MarkOutboxPublished(ctx, row.OutboxID); err != nil {
			return published, fmt.Errorf("mark outbox published: %w", err)
		}
		published++
	}
	return published, nil
}

func (r *Relay) publish(ctx context.Context, row sqlcgen.Outbox) error {
	switch row.Kind {
	case KindSection53Workflow:
		var p section53Payload
		if err := json.Unmarshal(row.PayloadJson, &p); err != nil {
			return fmt.Errorf("decode payload: %w", err)
		}
		if p.ComplaintID != row.AggregateID.String() {
			return errors.New("payload complaint_id does not match aggregate_id")
		}
		err := r.Starter.StartSection53(ctx, WorkflowID(row.AggregateID), workflows.PreliminaryInquiryInput{
			ComplaintID:      p.ComplaintID,
			AccRefNumber:     p.AccRefNumber,
			NoticeWindowDays: 14,
		})
		if err == nil || IsAlreadyStarted(err) {
			return nil
		}
		return err
	case KindSection53ServiceRecorded:
		var p section53ServicePayload
		if err := json.Unmarshal(row.PayloadJson, &p); err != nil {
			return fmt.Errorf("decode service payload: %w", err)
		}
		if p.ComplaintID != row.AggregateID.String() {
			return errors.New("service payload complaint_id does not match aggregate_id")
		}
		servedAt, err := time.Parse(time.RFC3339, p.ServedAt)
		if err != nil {
			return fmt.Errorf("parse served_at: %w", err)
		}
		return r.Starter.SignalSection53Service(ctx, WorkflowID(row.AggregateID), workflows.ServiceRecordedSignal{
			ServedAt:     servedAt.UTC(),
			ResponseDays: p.ResponseDays,
		})
	default:
		return fmt.Errorf("unknown outbox kind %q", row.Kind)
	}
}

// Run drains the outbox until ctx is cancelled. Failed rows are retried by the
// database backoff in MarkOutboxAttemptFailed.
func (r *Relay) Run(ctx context.Context, every time.Duration) {
	if every <= 0 {
		every = 2 * time.Second
	}
	ticker := time.NewTicker(every)
	defer ticker.Stop()
	for {
		if _, err := r.DrainOnce(ctx); err != nil && ctx.Err() == nil {
			r.logger().Warn("outbox drain failed", "err", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

func (r *Relay) logger() *slog.Logger {
	if r.Logger != nil {
		return r.Logger
	}
	return slog.Default()
}
