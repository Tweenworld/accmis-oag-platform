package acl

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/nats-io/nats.go"
	"github.com/nats-io/nats.go/jetstream"
	"github.com/sony/gobreaker/v2"
)

var ErrQueuedToDLQ = errors.New("ERR_QUEUED_TO_DLQ")

// ResilientAgencyGateway wraps outbound 3-Mode ACL dispatches in lock-free per-agency
// gobreaker/v2 circuit breakers with automatic NATS JetStream DLQ fallback (R04).
//
// Circuit Breaker Settings (per agency):
// - Name: "accmis-acl-<agency>"
// - MaxRequests: 2 (half-open state allows 2 requests to test recovery)
// - Interval: 60 seconds (statistics window for failure counting)
// - Timeout: 30 seconds (breaker stays open for 30s before transitioning to half-open)
// - ReadyToTrip: opens breaker after 3 consecutive failures
//
// Retry Backoff Policy:
// The circuit breaker itself does not implement application-level retries.
// Callers should implement exponential backoff with jitter when receiving
// ErrQueuedToDLQ or circuit breaker errors:
//   - Initial interval: 500ms
//   - Multiplier: 2.0
//   - Max interval: 30s
//   - Jitter: ±10%
// This mirrors Temporal activity retry policy for consistency across the platform.
type ResilientAgencyGateway struct {
	js       jetstream.JetStream
	breakers sync.Map // map[string]*gobreaker.CircuitBreaker[struct{}]
}

func NewResilientAgencyGateway(js jetstream.JetStream) *ResilientAgencyGateway {
	return &ResilientAgencyGateway{js: js}
}

func (g *ResilientAgencyGateway) breakerFor(agency string) *gobreaker.CircuitBreaker[struct{}] {
	if cb, ok := g.breakers.Load(agency); ok {
		return cb.(*gobreaker.CircuitBreaker[struct{}])
	}
	settings := gobreaker.Settings{
		Name:        "accmis-acl-" + agency,
		MaxRequests: 2,
		Interval:    60 * time.Second,
		Timeout:     30 * time.Second,
		ReadyToTrip: func(counts gobreaker.Counts) bool {
			return counts.ConsecutiveFailures >= 3
		},
	}
	cb := gobreaker.NewCircuitBreaker[struct{}](settings)
	actual, _ := g.breakers.LoadOrStore(agency, cb)
	return actual.(*gobreaker.CircuitBreaker[struct{}])
}

// ExecuteOutbound executes transportFn through the agency's circuit breaker. On failure
// or open breaker, it idempotently publishes the payload to accmis.acl.dlq.<agency>.
func (g *ResilientAgencyGateway) ExecuteOutbound(
	ctx context.Context,
	agencyName string,
	idempotencyKey string,
	payload []byte,
	transportFn func(ctx context.Context, payload []byte) error,
) error {
	cb := g.breakerFor(agencyName)
	_, err := cb.Execute(func() (struct{}, error) {
		return struct{}{}, transportFn(ctx, payload)
	})
	if err == nil {
		return nil
	}

	if g.js != nil {
		subject := "accmis.acl.dlq." + strings.ToLower(strings.TrimSpace(agencyName))
		msg := nats.NewMsg(subject)
		msg.Data = payload
		if idempotencyKey != "" {
			msg.Header.Set("Nats-Msg-Id", idempotencyKey)
		}
		pubCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		defer cancel()
		if _, dlqErr := g.js.PublishMsg(pubCtx, msg); dlqErr != nil {
			return fmt.Errorf("agency %s failed (%w) and DLQ publish failed: %v", agencyName, err, dlqErr)
		}
		return ErrQueuedToDLQ
	}
	return fmt.Errorf("agency %s dispatch failed and no DLQ available: %w", agencyName, err)
}
