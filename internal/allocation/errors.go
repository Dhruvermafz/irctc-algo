package allocation

import "errors"

// Error taxonomy (spec §36). Callers use errors.Is against these sentinels.
// Only ErrTransientConcurrency is ever safe to retry automatically; every
// other error reflects a request/state condition that retrying will not fix.
var (
	// ErrNoInventory: no candidate seats satisfy the request at all.
	ErrNoInventory = errors.New("allocation: no inventory available")

	// ErrInventoryConflict: candidates existed but were claimed by a
	// concurrent transaction between discovery and commit. Distinct from
	// ErrNoInventory because it's informative for metrics/retry policy,
	// even though the immediate caller-visible handling (bounded retry,
	// then fall through to RAC/waitlist) is the same.
	ErrInventoryConflict = errors.New("allocation: inventory conflict")

	// ErrReservationExpired: hold's expires_at has passed as evaluated
	// transactionally at the moment of use (never trusted from an earlier
	// read). See docs/architecture.md §6.
	ErrReservationExpired = errors.New("allocation: reservation hold expired")

	// ErrInvalidJourney: segment range is malformed (e.g. From >= To) or
	// outside the train run's route.
	ErrInvalidJourney = errors.New("allocation: invalid journey segment")

	// ErrInvalidQuota: requested quota code doesn't exist / isn't active
	// for this train run.
	ErrInvalidQuota = errors.New("allocation: invalid quota")

	// ErrRuleViolation: the rule engine rejected every candidate.
	ErrRuleViolation = errors.New("allocation: rule violation")

	// ErrIdempotencyConflict: same idempotency key, different request hash.
	ErrIdempotencyConflict = errors.New("allocation: idempotency key conflict")

	// ErrBookingAlreadyConfirmed: attempted to re-run allocation logic
	// against a reservation that's already CONFIRMED.
	ErrBookingAlreadyConfirmed = errors.New("allocation: booking already confirmed")

	// ErrPaymentPending: an operation that requires CONFIRMED/HELD state
	// was attempted while a reservation is PAYMENT_PENDING.
	ErrPaymentPending = errors.New("allocation: payment pending")

	// ErrTransientConcurrency: deadlock (40P01) or serialization failure
	// (40001) detected by Postgres. Safe to retry with bounded backoff;
	// the transaction was rolled back and holds no locks.
	ErrTransientConcurrency = errors.New("allocation: transient concurrency error")
)
