package core

import (
	"context"
	"sync"
	"time"
)

// Limiter is a small token-bucket rate limiter with a global pause gate used
// when a target answers 429/503.
type Limiter struct {
	rate  float64
	burst float64

	mu         sync.Mutex
	tokens     float64
	last       time.Time
	pauseUntil time.Time
}

// NewLimiter builds a limiter. rate <= 0 means unlimited (pause still applies).
func NewLimiter(rate int) *Limiter {
	l := &Limiter{rate: float64(rate), last: time.Now(), tokens: 1}
	if rate > 0 {
		l.burst = float64(rate) / 10
		if l.burst < 1 {
			l.burst = 1
		}
		if l.burst > 20 {
			l.burst = 20
		}
	}
	return l
}

// Wait blocks until a request token is available or ctx is cancelled.
func (l *Limiter) Wait(ctx context.Context) error {
	for {
		l.mu.Lock()
		now := time.Now()
		if now.Before(l.pauseUntil) {
			d := l.pauseUntil.Sub(now)
			l.mu.Unlock()
			if err := sleepCtx(ctx, d); err != nil {
				return err
			}
			continue
		}
		if l.rate <= 0 {
			l.mu.Unlock()
			return nil
		}
		l.tokens += now.Sub(l.last).Seconds() * l.rate
		if l.tokens > l.burst {
			l.tokens = l.burst
		}
		l.last = now
		if l.tokens >= 1 {
			l.tokens--
			l.mu.Unlock()
			return nil
		}
		need := (1 - l.tokens) / l.rate
		l.mu.Unlock()
		if err := sleepCtx(ctx, time.Duration(need*float64(time.Second))); err != nil {
			return err
		}
	}
}

// Pause globally suspends requests for d (WAF backoff).
func (l *Limiter) Pause(d time.Duration) {
	if d <= 0 {
		return
	}
	l.mu.Lock()
	until := time.Now().Add(d)
	if until.After(l.pauseUntil) {
		l.pauseUntil = until
	}
	l.mu.Unlock()
}

// Paused reports whether the limiter is currently in a WAF backoff window.
func (l *Limiter) Paused() bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	return time.Now().Before(l.pauseUntil)
}

func sleepCtx(ctx context.Context, d time.Duration) error {
	if d <= 0 {
		return nil
	}
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}
