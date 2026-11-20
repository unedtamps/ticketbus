package kafka

import (
	"context"
	"time"
)

// RetryPolicy bounds how long one message may occupy its partition.
//
// Delays use full jitter: a uniform wait in [0, min(MaxDelay,
// BaseDelay*2^(attempt-1))). The jitter keeps a batch of messages that failed
// together from retrying in lockstep, and the budget keeps a poison message
// from stalling the partition forever.
type RetryPolicy struct {
	MaxAttempts int
	BaseDelay   time.Duration
	MaxDelay    time.Duration
	Budget      time.Duration
}

// normalized fills the defaults so a zero policy still behaves sensibly.
func (p RetryPolicy) normalized() RetryPolicy {
	if p.MaxAttempts < 1 {
		p.MaxAttempts = 1
	}
	if p.BaseDelay <= 0 {
		p.BaseDelay = 200 * time.Millisecond
	}
	if p.MaxDelay <= 0 {
		p.MaxDelay = 5 * time.Second
	}
	if p.MaxDelay < p.BaseDelay {
		p.MaxDelay = p.BaseDelay
	}
	return p
}

// Delay returns the wait before the next attempt. attempt is the number of the
// attempt that just failed (1 for the first failure). rnd is in [0, 1).
func (p RetryPolicy) Delay(attempt int, rnd float64) time.Duration {
	p = p.normalized()
	if attempt < 1 {
		attempt = 1
	}
	ceiling := p.MaxDelay
	// Cap the shift so a large attempt count cannot overflow into a negative
	// duration.
	if attempt <= 20 {
		if d := p.BaseDelay << (attempt - 1); d > 0 && d < p.MaxDelay {
			ceiling = d
		}
	}
	if rnd < 0 {
		rnd = 0
	}
	if rnd >= 1 {
		rnd = 0.999999
	}
	return time.Duration(rnd * float64(ceiling))
}

// NewRetryPolicy builds a policy from the millisecond configuration values the
// services carry.
func NewRetryPolicy(maxAttempts, baseMs, maxMs, budgetMs int) RetryPolicy {
	return RetryPolicy{
		MaxAttempts: maxAttempts,
		BaseDelay:   time.Duration(baseMs) * time.Millisecond,
		MaxDelay:    time.Duration(maxMs) * time.Millisecond,
		Budget:      time.Duration(budgetMs) * time.Millisecond,
	}
}

// sleepCtx waits for d, returning early when ctx is cancelled. It reports
// whether the full wait happened.
func sleepCtx(ctx context.Context, d time.Duration) bool {
	if d <= 0 {
		return ctx.Err() == nil
	}
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-t.C:
		return true
	}
}
