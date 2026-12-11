package outbox

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	"accmis-oag-platform/core-go/internal/db/sqlcgen"
	"accmis-oag-platform/core-go/internal/workflows"
	"github.com/google/uuid"
)

type fakeStore struct {
	rows      []sqlcgen.Outbox
	published map[uuid.UUID]bool
	failures  map[uuid.UUID]int
}

func (s *fakeStore) ListPendingOutboxEvents(_ context.Context, _ int32) ([]sqlcgen.Outbox, error) {
	var pending []sqlcgen.Outbox
	for _, row := range s.rows {
		if !s.published[row.OutboxID] {
			pending = append(pending, row)
		}
	}
	return pending, nil
}

func (s *fakeStore) MarkOutboxPublished(_ context.Context, id uuid.UUID) error {
	s.published[id] = true
	return nil
}

func (s *fakeStore) MarkOutboxAttemptFailed(_ context.Context, arg sqlcgen.MarkOutboxAttemptFailedParams) error {
	s.failures[arg.OutboxID]++
	return nil
}

type fakeStarter struct {
	failNext int
	started  map[string]workflows.PreliminaryInquiryInput
}

func (f *fakeStarter) StartSection53(_ context.Context, id string, in workflows.PreliminaryInquiryInput) error {
	if f.failNext > 0 {
		f.failNext--
		return errors.New("temporal unavailable")
	}
	if _, ok := f.started[id]; ok {
		return ErrAlreadyStarted
	}
	f.started[id] = in
	return nil
}

func (f *fakeStarter) SignalSection53Service(_ context.Context, _ string, _ workflows.ServiceRecordedSignal) error {
	return nil
}

func section53Row(t *testing.T) sqlcgen.Outbox {
	t.Helper()
	complaintID := uuid.New()
	payload, err := json.Marshal(map[string]string{"complaint_id": complaintID.String(), "acc_ref_number": "ACC/2026/00001"})
	if err != nil {
		t.Fatal(err)
	}
	return sqlcgen.Outbox{OutboxID: uuid.New(), AggregateID: complaintID, Kind: KindSection53Workflow, PayloadJson: payload}
}

func TestRelayRetriesAfterTemporalFailure(t *testing.T) {
	row := section53Row(t)
	store := &fakeStore{rows: []sqlcgen.Outbox{row}, published: map[uuid.UUID]bool{}, failures: map[uuid.UUID]int{}}
	starter := &fakeStarter{failNext: 1, started: map[string]workflows.PreliminaryInquiryInput{}}
	relay := &Relay{Store: store, Starter: starter}

	if n, err := relay.DrainOnce(t.Context()); err != nil || n != 0 {
		t.Fatalf("first drain: published=%d err=%v, want 0 and nil", n, err)
	}
	if store.published[row.OutboxID] || store.failures[row.OutboxID] != 1 {
		t.Fatalf("a Temporal failure must leave the row pending with one recorded attempt")
	}

	if n, err := relay.DrainOnce(t.Context()); err != nil || n != 1 {
		t.Fatalf("retry drain: published=%d err=%v, want 1 and nil", n, err)
	}
	in, ok := starter.started[WorkflowID(row.AggregateID)]
	if !ok || in.ComplaintID != row.AggregateID.String() || in.NoticeWindowDays != 14 {
		t.Fatalf("workflow not started with the deterministic id and input: %+v", in)
	}
}

func TestRelayTreatsAlreadyStartedAsSuccess(t *testing.T) {
	row := section53Row(t)
	store := &fakeStore{rows: []sqlcgen.Outbox{row}, published: map[uuid.UUID]bool{}, failures: map[uuid.UUID]int{}}
	starter := &fakeStarter{started: map[string]workflows.PreliminaryInquiryInput{WorkflowID(row.AggregateID): {}}}
	relay := &Relay{Store: store, Starter: starter}

	if n, err := relay.DrainOnce(t.Context()); err != nil || n != 1 {
		t.Fatalf("published=%d err=%v, want 1 and nil", n, err)
	}
	if store.failures[row.OutboxID] != 0 {
		t.Fatal("already-started must not count as a failure")
	}
}

func TestRelayRejectsMismatchedPayload(t *testing.T) {
	row := section53Row(t)
	row.AggregateID = uuid.New()
	store := &fakeStore{rows: []sqlcgen.Outbox{row}, published: map[uuid.UUID]bool{}, failures: map[uuid.UUID]int{}}
	relay := &Relay{Store: store, Starter: &fakeStarter{started: map[string]workflows.PreliminaryInquiryInput{}}}

	if _, err := relay.DrainOnce(t.Context()); err != nil {
		t.Fatal(err)
	}
	if store.published[row.OutboxID] || store.failures[row.OutboxID] != 1 {
		t.Fatal("a payload that names a different complaint must never start a workflow")
	}
}
