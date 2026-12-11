// Package scorecard keeps the quarterly materialised view fresh without blocking intake
// commits on a full refresh.
//
// The refresh runs through accmis_refresh_quarterly_scorecard() (006_e2e_wiring.sql): the
// application role does not own the view, so it may only call that SECURITY DEFINER
// function. CONCURRENTLY relies on the unique index from 002_quarterly_views.sql. Intake
// calls Notify() after commit; refreshes are debounced to at most one per minInterval.
package scorecard

import (
	"context"
	"log/slog"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

const refreshStatement = "SELECT accmis_refresh_quarterly_scorecard()"

// notify is buffered so a burst of intake commits collapses into one pending refresh.
var notify = make(chan struct{}, 1)

// Notify asks the refresher for a refresh. It never blocks and is safe on the request path.
func Notify() {
	select {
	case notify <- struct{}{}:
	default:
	}
}

// Run refreshes periodically and on demand until ctx is cancelled.
func Run(ctx context.Context, pool *pgxpool.Pool, every, minInterval time.Duration) {
	logger := slog.Default()
	if pool == nil {
		return
	}
	if every <= 0 {
		every = 5 * time.Minute
	}
	if minInterval <= 0 {
		minInterval = 30 * time.Second
	}
	ticker := time.NewTicker(every)
	defer ticker.Stop()

	last := time.Time{}
	refresh := func() {
		if time.Since(last) < minInterval {
			return
		}
		start := time.Now()
		if _, err := pool.Exec(ctx, refreshStatement); err != nil {
			logger.Warn("scorecard refresh failed", "err", err)
			return
		}
		last = time.Now()
		logger.Info("scorecard materialised view refreshed", "took_ms", time.Since(start).Milliseconds())
	}

	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			refresh()
		case <-notify:
			// Absorb a small burst so a batch of intake commits does not serialise refreshes.
			time.Sleep(2 * time.Second)
			for {
				select {
				case <-notify:
				default:
					goto drained
				}
			}
		drained:
			refresh()
		}
	}
}
