// Package waitlist implements the waiting-list/RAC queue (spec §28-29) and
// its promotion worker. Promotion NEVER bypasses allocation.Engine.Allocate
// -- it calls the exact same entry point a regular booking uses, which is
// what makes "two workers can never promote the same entry to the same
// seat" true by construction (invariant I5) rather than by a second,
// independently-maintained locking scheme.
package waitlist

import (
	"context"
	"database/sql"
	"time"

	"github.com/google/uuid"

	"github.com/example/railway-reservation/internal/allocation"
	"github.com/example/railway-reservation/internal/inventory"
	"github.com/example/railway-reservation/internal/outbox"
	"github.com/example/railway-reservation/internal/platform/txutil"
	"github.com/example/railway-reservation/internal/reservation"
)

type Repo struct{}

func NewRepo() *Repo { return &Repo{} }

// Enqueue adds a reservation to the waitlist. sequence_no is drawn from a
// dedicated sequence (migrations/007_waitlist.sql) rather than relying on
// physical insertion order (spec §29: "Do not rely on database insertion
// order. Define the exact fairness semantics") -- ordering is always
// (priority, sequence_no), an explicit, assigned pair.
func (r *Repo) Enqueue(ctx context.Context, tx *sql.Tx, trainRunID, reservationID uuid.UUID, priority int, class string) (uuid.UUID, error) {
	id := uuid.New()
	const q = `
		INSERT INTO waitlist_entries (id, train_run_id, reservation_id, priority, sequence_no, status, requested_class)
		VALUES ($1, $2, $3, $4, nextval('waitlist_sequence_no'), 'WAITING', $5)
	`
	_, err := tx.ExecContext(ctx, q, id, trainRunID, reservationID, priority, class)
	return id, err
}

// entry is one claimed waitlist row, enriched with the journey segment and
// class actually requested -- sourced from the linked reservation (which
// already stores from_segment_no/to_segment_no) and this table's own
// requested_class, NOT from a worker-wide parameter. Different queued
// passengers can want different journeys/classes on the same train run;
// promoting them all against one caller-supplied segment/class would be
// wrong.
type entry struct {
	ID             uuid.UUID
	TrainRunID     uuid.UUID
	ReservationID  uuid.UUID
	Segment        inventory.SegmentRange
	RequestedClass string
}

// PromotionWorker sweeps WAITING entries (oldest/highest-priority first)
// and attempts to promote each into a real seat allocation.
type PromotionWorker struct {
	db          *sql.DB
	allocEngine *allocation.Engine
	resRepo     *reservation.Repo
	batchSize   int
}

func NewPromotionWorker(db *sql.DB, allocEngine *allocation.Engine, resRepo *reservation.Repo) *PromotionWorker {
	return &PromotionWorker{db: db, allocEngine: allocEngine, resRepo: resRepo, batchSize: 50}
}

// SweepOnce atomically claims up to batchSize WAITING entries for the
// given train run (oldest/highest-priority first) via a single UPDATE ...
// FROM (SELECT ... FOR UPDATE SKIP LOCKED) RETURNING statement, then, for
// each, attempts to promote using the journey segment and class recorded
// on the entry's own reservation/requested_class.
//
// The claim MUST be one atomic statement, not a SELECT ... FOR UPDATE
// SKIP LOCKED followed by a separate UPDATE: outside an explicit
// transaction, PostgreSQL runs each statement in its own autocommitted
// transaction, so a lock taken by a bare SELECT is released the instant
// that SELECT finishes -- it provides no exclusion at all against a
// second worker's SELECT racing in in between. Folding the SELECT (with
// FOR UPDATE SKIP LOCKED) into a subquery of a single UPDATE...RETURNING
// keeps the whole claim -- lock rows, skip ones already locked, mark them
// PROCESSING -- as one atomic operation, which is what actually makes two
// concurrent workers claim disjoint sets of entries (spec §28/§38,
// invariant I5).
//
// Entries that fail to find inventory are reset to WAITING for the next
// sweep -- they are NOT marked as anything else, so a transient failure
// never silently drops someone from the queue.
func (w *PromotionWorker) SweepOnce(ctx context.Context, trainRunID uuid.UUID, holdDuration time.Duration) (promoted int, err error) {
	rows, err := w.db.QueryContext(ctx, `
		UPDATE waitlist_entries e
		SET status = 'PROCESSING', updated_at = now()
		FROM reservations r
		WHERE e.reservation_id = r.id
		  AND e.id IN (
		    SELECT id FROM waitlist_entries
		    WHERE train_run_id = $1 AND status = 'WAITING'
		    ORDER BY priority, sequence_no
		    FOR UPDATE SKIP LOCKED
		    LIMIT $2
		  )
		RETURNING e.id, e.train_run_id, e.reservation_id, coalesce(e.requested_class,''),
		          r.from_segment_no, r.to_segment_no
	`, trainRunID, w.batchSize)
	if err != nil {
		return 0, err
	}
	var entries []entry
	for rows.Next() {
		var e entry
		if err := rows.Scan(&e.ID, &e.TrainRunID, &e.ReservationID, &e.RequestedClass,
			&e.Segment.From, &e.Segment.To); err != nil {
			rows.Close()
			return promoted, err
		}
		entries = append(entries, e)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return promoted, err
	}

	for _, e := range entries {
		allocResult, allocErr := w.allocEngine.Allocate(ctx, allocation.Request{
			TrainRunID:    e.TrainRunID,
			ClassCode:     e.RequestedClass,
			ReservationID: e.ReservationID,
			Segment:       e.Segment,
			SeatCount:     1,
			HoldDuration:  holdDuration,
			Type:          inventory.AllocationWaitlistPromotion,
		})

		if allocErr != nil {
			// No inventory (or conflict) this sweep -- release the claim
			// back to WAITING so the next sweep (or a different worker)
			// can try again. This does not lose the entry's place in
			// line: priority/sequence_no are untouched.
			_ = txutil.WithTx(ctx, w.db, func(tx *sql.Tx) error {
				_, err := tx.ExecContext(ctx, `
					UPDATE waitlist_entries SET status = 'WAITING', updated_at = now()
					WHERE id = $1
				`, e.ID)
				return err
			})
			continue
		}

		txErr := txutil.WithTx(ctx, w.db, func(tx *sql.Tx) error {
			if _, err := tx.ExecContext(ctx, `
				UPDATE waitlist_entries SET status = 'PROMOTED', updated_at = now() WHERE id = $1
			`, e.ID); err != nil {
				return err
			}

			res, err := w.resRepo.LockReservation(ctx, tx, e.ReservationID)
			if err != nil {
				return err
			}
			if err := reservation.ValidateTransition(res.Status, reservation.StatusHeld); err != nil {
				return err
			}

			passengerID, err := firstPassengerID(ctx, tx, e.ReservationID)
			if err != nil {
				return err
			}
			for _, a := range allocResult.Allocations {
				if err := w.resRepo.LinkAllocation(ctx, tx, e.ReservationID, passengerID, a.Allocation.ID); err != nil {
					return err
				}
			}
			if err := w.resRepo.UpdateStatus(ctx, tx, e.ReservationID, reservation.StatusHeld); err != nil {
				return err
			}
			return outbox.Insert(ctx, tx, "waitlist_entry", e.ID, "WaitlistPromoted", map[string]any{
				"waitlist_entry_id": e.ID, "reservation_id": e.ReservationID, "pnr": res.PNR,
			})
		})
		if txErr != nil {
			return promoted, txErr
		}
		promoted++
	}

	return promoted, nil
}

func firstPassengerID(ctx context.Context, tx *sql.Tx, reservationID uuid.UUID) (uuid.UUID, error) {
	var id uuid.UUID
	err := tx.QueryRowContext(ctx, `
		SELECT id FROM reservation_passengers WHERE reservation_id = $1 ORDER BY passenger_index LIMIT 1
	`, reservationID).Scan(&id)
	return id, err
}
