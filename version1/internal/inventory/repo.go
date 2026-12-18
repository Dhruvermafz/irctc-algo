package inventory

import (
	"context"
	"database/sql"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/lib/pq"
)

// Repo is a thin, transaction-scoped data access layer. It deliberately has
// no retry logic, no rule evaluation, and no cross-transaction state -- all
// of that lives in internal/allocation, which composes these primitives.
type Repo struct{}

func NewRepo() *Repo { return &Repo{} }

// CandidateSeats performs cheap, UNLOCKED candidate discovery: seats on the
// given train run (optionally filtered by class) that currently have no
// active allocation overlapping the requested segment. This is advisory --
// results can be stale by the time locks are acquired, which is expected
// and handled by LockSeats + the exclusion constraint (see
// docs/architecture.md §21, §23: never lock the whole inventory set, only
// a small discovered candidate list).
func (r *Repo) CandidateSeats(
	ctx context.Context,
	tx *sql.Tx,
	trainRunID uuid.UUID,
	classCode string,
	seg SegmentRange,
	limit int,
) ([]Seat, error) {
	if !seg.Valid() {
		return nil, fmt.Errorf("invalid segment range [%d,%d)", seg.From, seg.To)
	}

	// Note: HELD rows past their hold_expires_at are treated as non-blocking
	// here (lazy expiration on the read side, spec §13) even though the
	// background expiry worker (internal/reservation.ExpireWorker) may not
	// have flushed their status to EXPIRED yet. The authoritative
	// write-path equivalent is inventory.Repo.ReclaimExpired, which
	// actually flips the row's status transactionally before the insert
	// that depends on it -- this query is read-only/advisory and never the
	// final word on whether an allocation can be inserted.
	query := `
		SELECT i.id, i.train_run_id, i.coach_seat_id, i.seat_position,
		       coalesce(cs.berth_type, ''), c.coach_code, c.class_code
		FROM inventory i
		JOIN coach_seats cs ON cs.id = i.coach_seat_id
		JOIN coaches c ON c.id = cs.coach_id
		WHERE i.train_run_id = $1
		  AND i.status = 'AVAILABLE'
		  AND ($2 = '' OR c.class_code = $2)
		  AND NOT EXISTS (
		      SELECT 1 FROM inventory_allocations ia
		      WHERE ia.inventory_id = i.id
		        AND ia.segment_range && int4range($3, $4)
		        AND (
		            ia.status = 'CONFIRMED'
		            OR (ia.status = 'HELD' AND (ia.hold_expires_at IS NULL OR ia.hold_expires_at > now()))
		        )
		  )
		ORDER BY i.seat_position
		LIMIT $5
	`
	rows, err := tx.QueryContext(ctx, query, trainRunID, classCode, seg.From, seg.To, limit)
	if err != nil {
		return nil, fmt.Errorf("candidate discovery: %w", err)
	}
	defer rows.Close()

	var out []Seat
	for rows.Next() {
		var s Seat
		if err := rows.Scan(&s.InventoryID, &s.TrainRunID, &s.CoachSeatID, &s.SeatPosition,
			&s.BerthType, &s.CoachCode, &s.ClassCode); err != nil {
			return nil, err
		}
		out = append(out, s)
	}
	return out, rows.Err()
}

// LockSeats acquires row locks on exactly the given inventory rows, in the
// single canonical order (train_run_id, seat_position, coach_seat_id) --
// see SortCandidatesCanonical and docs/concurrency.md §2. The ORDER BY in
// this query IS the lock-acquisition order: PostgreSQL locks rows in the
// order the plan produces them under FOR UPDATE, so an explicit ORDER BY
// matching the canonical key is what actually enforces deterministic
// acquisition -- not merely sorting the ID slice beforehand.
func (r *Repo) LockSeats(ctx context.Context, tx *sql.Tx, ids []uuid.UUID) ([]Seat, error) {
	if len(ids) == 0 {
		return nil, nil
	}
	// Note: the metadata columns (berth_type etc.) are joined in for the
	// rule engine's benefit, but the FOR UPDATE lock itself applies only to
	// the `inventory` row (via `FOR UPDATE OF i`) -- we must not lock
	// coach_seats/coaches rows, which are shared reference data read by
	// many concurrent requests and would otherwise become an unrelated
	// source of contention/deadlock risk.
	query := `
		SELECT i.id, i.train_run_id, i.coach_seat_id, i.seat_position,
		       coalesce(cs.berth_type, ''), c.coach_code, c.class_code
		FROM inventory i
		JOIN coach_seats cs ON cs.id = i.coach_seat_id
		JOIN coaches c ON c.id = cs.coach_id
		WHERE i.id = ANY($1)
		ORDER BY i.train_run_id, i.seat_position, i.coach_seat_id
		FOR UPDATE OF i
	`
	rows, err := tx.QueryContext(ctx, query, pq.Array(ids))
	if err != nil {
		return nil, classifyPGError(err)
	}
	defer rows.Close()

	var out []Seat
	for rows.Next() {
		var s Seat
		if err := rows.Scan(&s.InventoryID, &s.TrainRunID, &s.CoachSeatID, &s.SeatPosition,
			&s.BerthType, &s.CoachCode, &s.ClassCode); err != nil {
			return nil, err
		}
		out = append(out, s)
	}
	return out, rows.Err()
}

// StillAvailable re-checks, under the lock just acquired by LockSeats,
// whether the given inventory row still has no active allocation
// overlapping seg. This closes the discovery-to-lock race window: another
// transaction could have committed an overlapping allocation for this seat
// between CandidateSeats (unlocked) and LockSeats (locked). Because we now
// hold the row lock, no *further* conflicting insert can land until we
// release it, so this check plus the subsequent insert (protected by the
// exclusion constraint as the final backstop) is safe.
func (r *Repo) StillAvailable(ctx context.Context, tx *sql.Tx, inventoryID uuid.UUID, seg SegmentRange) (bool, error) {
	const query = `
		SELECT NOT EXISTS (
		    SELECT 1 FROM inventory_allocations
		    WHERE inventory_id = $1
		      AND status IN ('HELD','CONFIRMED')
		      AND segment_range && int4range($2, $3)
		)
	`
	var ok bool
	err := tx.QueryRowContext(ctx, query, inventoryID, seg.From, seg.To).Scan(&ok)
	return ok, err
}

// ReclaimExpired implements lazy hold expiration on the write path (spec
// §13). PostgreSQL exclusion constraints can't reference now() in a
// partial-index predicate (it isn't immutable), so a HELD row past its
// hold_expires_at continues to block the exclusion constraint until
// something actually flips its status. Rather than requiring every writer
// to wait for the background expiry worker (docs/concurrency.md #8), the
// write path itself transitions any stale HELD rows overlapping the
// requested segment to EXPIRED, transactionally, before checking
// availability. This is safe because the caller already holds the FOR
// UPDATE lock on the parent `inventory` row for the duration of the
// transaction, and every writer to this inventory's allocations goes
// through that same lock (see docs/concurrency.md #1-2) -- so no other
// transaction can be concurrently mutating these specific
// inventory_allocations rows while we do this.
func (r *Repo) ReclaimExpired(ctx context.Context, tx *sql.Tx, inventoryID uuid.UUID, seg SegmentRange) error {
	const query = `
		UPDATE inventory_allocations
		SET status = 'EXPIRED', updated_at = now()
		WHERE inventory_id = $1
		  AND status = 'HELD'
		  AND hold_expires_at IS NOT NULL
		  AND hold_expires_at < now()
		  AND segment_range && int4range($2, $3)
	`
	_, err := tx.ExecContext(ctx, query, inventoryID, seg.From, seg.To)
	return err
}

// InsertAllocation creates a new HELD (or directly CONFIRMED, for callers
// that don't use a hold step) allocation row. The exclusion constraint on
// inventory_allocations is the final, unconditional guarantee that this
// cannot violate the overlap invariant even if every application-level
// check above had a bug -- see migrations/004_inventory.sql.
func (r *Repo) InsertAllocation(
	ctx context.Context,
	tx *sql.Tx,
	inventoryID, reservationID uuid.UUID,
	seg SegmentRange,
	status AllocationStatus,
	allocType AllocationType,
	holdExpiresAt *time.Time,
) (uuid.UUID, error) {
	const query = `
		INSERT INTO inventory_allocations
		    (inventory_id, reservation_id, segment_range, status, allocation_type, hold_expires_at)
		VALUES ($1, $2, int4range($3, $4), $5, $6, $7)
		RETURNING id
	`
	var id uuid.UUID
	err := tx.QueryRowContext(ctx, query,
		inventoryID, reservationID, seg.From, seg.To, status, allocType, holdExpiresAt,
	).Scan(&id)
	if err != nil {
		return uuid.Nil, classifyPGError(err)
	}
	return id, nil
}

// classifyPGError maps low-level Postgres error codes to sentinel errors
// so callers never need to know about pq.Error / SQLSTATE directly.
func classifyPGError(err error) error {
	if err == nil {
		return nil
	}
	if pgErr, ok := err.(*pq.Error); ok {
		switch pgErr.Code {
		case "23P01": // exclusion_violation
			return ErrExclusionViolation
		case "40P01": // deadlock_detected
			return ErrDeadlockDetected
		case "40001": // serialization_failure
			return ErrSerializationFailure
		}
	}
	return err
}
