package inventory

import "errors"

// Low-level sentinels mirroring specific PostgreSQL SQLSTATE codes. The
// allocation package maps these onto its own business-level error taxonomy
// (ErrInventoryConflict, ErrTransientConcurrency); this package stays
// storage-focused and doesn't know about retry policy.
var (
	// ErrExclusionViolation: SQLSTATE 23P01 -- the GiST exclusion
	// constraint on inventory_allocations rejected an overlapping active
	// allocation. This is the database-enforced backstop for the core
	// physical invariant; seeing it should be rare in normal operation
	// (application-level locking should prevent it) but must always be
	// handled correctly, not treated as a bug.
	ErrExclusionViolation = errors.New("inventory: exclusion constraint violated (overlapping allocation)")

	// ErrDeadlockDetected: SQLSTATE 40P01.
	ErrDeadlockDetected = errors.New("inventory: deadlock detected")

	// ErrSerializationFailure: SQLSTATE 40001.
	ErrSerializationFailure = errors.New("inventory: serialization failure")
)
