package acl

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/nats-io/nats.go"
	"github.com/nats-io/nats.go/jetstream"
	"github.com/sony/gobreaker/v2"
)

// ResilientAgencyGateway wraps outbound 3-Mode ACL dispatches in lock-free per-agency
// gobreaker/v2 circuit breakers with automatic NATS JetStream DLQ fallback (R04).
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
		if _, dlqErr := g.js.PublishMsg(ctx, msg); dlqErr != nil {
			return fmt.Errorf("agency %s failed (%w) and DLQ publish failed: %v", agencyName, err, dlqErr)
		}
	}
	return fmt.Errorf("agency %s dispatch queued to DLQ: %w", agencyName, err)
}
