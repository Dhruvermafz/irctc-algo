package allocation

import (
	"context"
	"errors"
	"math/rand"
	"time"
)

// RetryPolicy bounds retries strictly to transient concurrency errors
// (spec §35: never `for { retry() }`, never retry invalid requests, quota
// violations, no-inventory, payment failures, or authorization failures).
type RetryPolicy struct {
	MaxAttempts int
	BaseDelay   time.Duration
	MaxDelay    time.Duration
}

func DefaultRetryPolicy() RetryPolicy {
	return RetryPolicy{
		MaxAttempts: 5,
		BaseDelay:   5 * time.Millisecond,
		MaxDelay:    100 * time.Millisecond,
	}
}

// isRetryable reports whether err is a transient concurrency error safe to
// retry. Everything else (ErrNoInventory, ErrInvalidJourney, ErrInvalidQuota,
// ErrRuleViolation, ...) is returned to the caller immediately.
func isRetryable(err error) bool {
	return errors.Is(err, ErrTransientConcurrency) || errors.Is(err, ErrInventoryConflict)
}

func (p RetryPolicy) backoff(attempt int) time.Duration {
	d := p.BaseDelay << attempt
	if d > p.MaxDelay || d <= 0 {
		d = p.MaxDelay
	}
	// full jitter, per standard exponential-backoff-with-jitter practice
	return time.Duration(rand.Int63n(int64(d) + 1))
}

// runWithRetry executes op up to MaxAttempts times, sleeping with bounded,
// jittered exponential backoff between attempts, but only while errors
// classify as transient. Non-transient errors return immediately without
// consuming further attempts.
func runWithRetry(ctx context.Context, p RetryPolicy, op func() error) error {
	var lastErr error
	for attempt := 0; attempt < p.MaxAttempts; attempt++ {
		lastErr = op()
		if lastErr == nil {
			return nil
		}
		if !isRetryable(lastErr) {
			return lastErr
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(p.backoff(attempt)):
		}
	}
	return lastErr
}
