// Package ratelimit provides a small in-process fixed-window limiter.
//
// It is a defence in depth for endpoints that Kong also limits. It is intentionally
// non-distributed: with several core-go replicas the effective limit is multiplied,
// which is acceptable because Kong is the authoritative edge limit.
package ratelimit

import (
	"sync"
	"time"
)

type window struct {
	count int
	start time.Time
}

// Limiter allows at most PerWindow events per Window per key.
type Limiter struct {
	mu        sync.Mutex
	windows   map[string]*window
	limit     int
	period    time.Duration
	lastSweep time.Time
}

// New creates a limiter with the given limit per period.
func New(limit int, period time.Duration) *Limiter {
	if limit < 1 {
		limit = 1
	}
	if period <= 0 {
		period = time.Minute
	}
	return &Limiter{windows: make(map[string]*window), limit: limit, period: period, lastSweep: time.Now()}
}

// Allow records one event for key and reports whether it is within the limit.
func (l *Limiter) Allow(key string) bool {
	return l.AllowN(key, 1)
}

// AllowN records n events for key and reports whether they fit in the window.
func (l *Limiter) AllowN(key string, n int) bool {
	if n < 1 {
		n = 1
	}
	now := time.Now()
	l.mu.Lock()
	defer l.mu.Unlock()

	if now.Sub(l.lastSweep) > 10*l.period {
		for k, w := range l.windows {
			if now.Sub(w.start) >= l.period {
				delete(l.windows, k)
			}
		}
		l.lastSweep = now
	}

	w, ok := l.windows[key]
	if !ok || now.Sub(w.start) >= l.period {
		l.windows[key] = &window{count: n, start: now}
		return n <= l.limit
	}
	w.count += n
	return w.count <= l.limit
}
