package watch

import (
	"context"
	"sync"
	"time"
)

// bucket is a token bucket: rate polls per second for one provider across all
// its targets (and CheckNow), with a burst of one second's worth (at least 1 —
// so gr's 0.5 req/s never bursts).
type bucket struct {
	mu     sync.Mutex
	tokens float64
	last   time.Time
}

func (b *bucket) refill(now time.Time, rate float64) {
	burst := rate
	if burst < 1 {
		burst = 1
	}
	if b.last.IsZero() {
		b.tokens, b.last = burst, now
		return
	}
	b.tokens += now.Sub(b.last).Seconds() * rate
	if b.tokens > burst {
		b.tokens = burst
	}
	b.last = now
}

// take consumes a token if one is available.
func (b *bucket) take(now time.Time, rate float64) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.refill(now, rate)
	if b.tokens >= 1 {
		b.tokens--
		return true
	}
	return false
}

// wait blocks until a token is available or ctx ends (uses the real clock).
func (b *bucket) wait(ctx context.Context, rate float64) error {
	for {
		if b.take(time.Now(), rate) {
			return nil
		}
		b.mu.Lock()
		need := time.Duration((1 - b.tokens) / rate * float64(time.Second))
		b.mu.Unlock()
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(need):
		}
	}
}

// Circuit breaker parameters.
const (
	breakerThreshold = 5               // consecutive failures that open it
	breakerCooldown  = 5 * time.Minute // how long it stays open
	maxBackoff       = 15 * time.Minute
)

// Breaker states.
const (
	BreakerClosed   = "closed"
	BreakerOpen     = "open"
	BreakerHalfOpen = "half-open"
)

// breaker pauses a provider after repeated failures so a broken upstream isn't
// hammered. After the cooldown one poll is let through (half-open): success
// closes it, failure re-opens it.
type breaker struct {
	state     string
	failures  int
	openUntil time.Time
}

func (b *breaker) allow(now time.Time) bool {
	switch b.state {
	case BreakerOpen:
		if now.Before(b.openUntil) {
			return false
		}
		b.state = BreakerHalfOpen
		return true
	case BreakerHalfOpen:
		return false // one trial poll at a time
	}
	return true
}

// record notes a poll outcome; it returns true when the breaker just opened.
func (b *breaker) record(ok bool, now time.Time) bool {
	if ok {
		b.state, b.failures = BreakerClosed, 0
		return false
	}
	b.failures++
	if b.state == BreakerHalfOpen || b.failures >= breakerThreshold {
		b.state, b.openUntil = BreakerOpen, now.Add(breakerCooldown)
		return true
	}
	return false
}

// backoff is the wait before retrying a target after n consecutive failures.
func backoff(interval time.Duration, n int) time.Duration {
	d := interval
	for i := 0; i < n && d < maxBackoff; i++ {
		d *= 2
	}
	if d > maxBackoff {
		d = maxBackoff
	}
	return d
}
