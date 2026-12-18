// Package rac implements the RAC (Reservation Against Cancellation) queue
// (spec §28-29): a priority tier above the plain waitlist, promoted into
// AllocationRAC-typed allocations via the exact same allocation.Engine.Allocate
// entry point as every other allocation path (invariant I5).
//
// Known simplification, stated plainly rather than glossed over: real RAC
// berths are typically shared by two passengers on one physical side-lower
// berth, which is a fundamentally different capacity model from this
// project's core invariant ("no two active allocations may occupy
// overlapping journey segments on the same physical seat," enforced by the
// GiST exclusion constraint on inventory_allocations). Representing true
// 2-per-berth RAC sharing would mean either a capacity-aware exclusion
// rule (e.g. allow up to 2 non-overlapping-by-half allocations per RAC
// berth) or a distinct rac_allocations model with its own concurrency
// invariant -- a real schema/invariant change, not just new application
// code, and is intentionally left as follow-up work rather than modeled
// incorrectly here. What IS implemented and correct in this phase: RAC's
// queue ordering, priority-over-waitlist semantics at the promotion-worker
// level, and concurrency-safe promotion via the shared atomic-claim
// pattern (docs/concurrency.md §8a) -- RAC entries currently promote into
// a full, exclusive AllocationRAC-typed seat allocation exactly like a
// waitlist promotion does, not (yet) a shared half-berth.
package rac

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

// Enqueue adds a reservation to the RAC queue. sequence_no is drawn from a
// dedicated sequence (migrations/007_waitlist.sql) for the same reason as
// waitlist.Repo.Enqueue: explicit, assigned ordering, never physical
// insertion order (spec §29). class is stored per-entry (mirroring
// waitlist_entries.requested_class) so PromotionWorker can promote each
// entry against the class it actually asked for, rather than a single
// worker-wide value.
func (r *Repo) Enqueue(ctx context.Context, tx *sql.Tx, trainRunID, reservationID uuid.UUID, priority int, class string) (uuid.UUID, error) {
	id := uuid.New()
	const q = `
		INSERT INTO rac_entries (id, train_run_id, reservation_id, priority, sequence_no, status, requested_class)
		VALUES ($1, $2, $3, $4, nextval('rac_sequence_no'), 'ACTIVE', $5)
	`
	_, err := tx.ExecContext(ctx, q, id, trainRunID, reservationID, priority, class)
	return id, err
}

// entry is one claimed RAC row, enriched with the journey segment and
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

// PromotionWorker sweeps ACTIVE RAC entries and attempts to promote each
// into a real (currently: full/exclusive, see package doc) seat
// allocation, using the same atomic single-statement SKIP LOCKED claim
// pattern as waitlist.PromotionWorker and reservation.ExpireWorker
// (docs/concurrency.md §8a) so multiple worker instances can never
// promote the same entry.
type PromotionWorker struct {
	db          *sql.DB
	allocEngine *allocation.Engine
	resRepo     *reservation.Repo
	batchSize   int
}

func NewPromotionWorker(db *sql.DB, allocEngine *allocation.Engine, resRepo *reservation.Repo) *PromotionWorker {
	return &PromotionWorker{db: db, allocEngine: allocEngine, resRepo: resRepo, batchSize: 50}
}

// SweepOnce atomically claims up to batchSize ACTIVE entries for the given
// train run (oldest/highest-priority first), then, for each, attempts to
// promote using the journey segment and class recorded on the entry's own
// reservation/requested_class -- never a value supplied by the caller of
// this method, since different queued passengers can want different
// journeys on the same train run.
func (w *PromotionWorker) SweepOnce(ctx context.Context, trainRunID uuid.UUID, holdDuration time.Duration) (promoted int, err error) {
	rows, err := w.db.QueryContext(ctx, `
		UPDATE rac_entries e
		SET status = 'PROCESSING', updated_at = now()
		FROM reservations r
		WHERE e.reservation_id = r.id
		  AND e.id IN (
		    SELECT id FROM rac_entries
		    WHERE train_run_id = $1 AND status = 'ACTIVE'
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
			Type:          inventory.AllocationRAC,
		})

		if allocErr != nil {
			// No inventory this sweep -- release the claim back to ACTIVE,
			// preserving the entry's place in line (priority/sequence_no
			// untouched), same as waitlist.PromotionWorker.
			_ = txutil.WithTx(ctx, w.db, func(tx *sql.Tx) error {
				_, err := tx.ExecContext(ctx, `
					UPDATE rac_entries SET status = 'ACTIVE', updated_at = now()
					WHERE id = $1
				`, e.ID)
				return err
			})
			continue
		}

		txErr := txutil.WithTx(ctx, w.db, func(tx *sql.Tx) error {
			if _, err := tx.ExecContext(ctx, `
				UPDATE rac_entries SET status = 'PROMOTED', updated_at = now() WHERE id = $1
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
			return outbox.Insert(ctx, tx, "rac_entry", e.ID, "RACPromoted", map[string]any{
				"rac_entry_id": e.ID, "reservation_id": e.ReservationID, "pnr": res.PNR,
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
