package reservation

import (
	"context"
	"database/sql"

	"github.com/google/uuid"

	"github.com/example/railway-reservation/internal/outbox"
	"github.com/example/railway-reservation/internal/platform/txutil"
)

// expireLocked transitions an already-locked (via LockReservation, FOR
// UPDATE) reservation and its allocations to EXPIRED. Shared by
// ConfirmAfterPayment (which discovers expiry inline, spec §6) and
// ExpireWorker (the background sweep, spec §13) so there is exactly one
// place that performs this transition.
func (c *Coordinator) expireLocked(ctx context.Context, tx *sql.Tx, res Reservation) error {
	if err := ValidateTransition(res.Status, StatusExpired); err != nil {
		return err
	}
	allocIDs, err := c.resRepo.AllocationIDsForReservation(ctx, tx, res.ID)
	if err != nil {
		return err
	}
	if err := c.resRepo.UpdateAllocationsStatus(ctx, tx, allocIDs, "EXPIRED"); err != nil {
		return err
	}
	if err := c.resRepo.UpdateHoldStatus(ctx, tx, res.ID, "EXPIRED"); err != nil {
		return err
	}
	if err := c.resRepo.UpdateStatus(ctx, tx, res.ID, StatusExpired); err != nil {
		return err
	}
	if err := outbox.Insert(ctx, tx, "reservation", res.ID, "HoldExpired", map[string]any{
		"reservation_id": res.ID, "pnr": res.PNR,
	}); err != nil {
		return err
	}
	return outbox.Insert(ctx, tx, "reservation", res.ID, "SeatReleased", map[string]any{
		"reservation_id": res.ID, "allocation_ids": allocIDs,
	})
}

// ExpireWorker is the background active-expiration sweep (spec §13: "A
// background worker can clean up expired holds... correctness must not
// depend on the worker running at the exact expiration timestamp" -- which
// is why the write path also does lazy expiration independently, see
// inventory.Repo.ReclaimExpired; this worker is a complementary cleanup
// pass, not the sole mechanism).
type ExpireWorker struct {
	db          *sql.DB
	resRepo     *Repo
	coordinator *Coordinator
	batchSize   int
}

func NewExpireWorker(db *sql.DB, resRepo *Repo, coordinator *Coordinator) *ExpireWorker {
	return &ExpireWorker{db: db, resRepo: resRepo, coordinator: coordinator, batchSize: 100}
}

// SweepOnce atomically claims expired ACTIVE holds via a single UPDATE ...
// FROM (SELECT ... FOR UPDATE SKIP LOCKED) RETURNING statement -- see
// waitlist.PromotionWorker.SweepOnce's doc comment for why the claim must
// be one atomic statement rather than a bare SELECT ... FOR UPDATE SKIP
// LOCKED followed by a separate UPDATE (spec §13/§38). Each claimed hold's
// reservation is then expired in its own short transaction.
func (w *ExpireWorker) SweepOnce(ctx context.Context) (expired int, err error) {
	rows, err := w.db.QueryContext(ctx, `
		UPDATE reservation_holds
		SET status = 'PROCESSING'
		WHERE id IN (
		    SELECT id FROM reservation_holds
		    WHERE status = 'ACTIVE' AND expires_at < now()
		    ORDER BY expires_at
		    FOR UPDATE SKIP LOCKED
		    LIMIT $1
		)
		RETURNING reservation_id
	`, w.batchSize)
	if err != nil {
		return 0, err
	}
	var ids []uuid.UUID
	for rows.Next() {
		var id uuid.UUID
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return expired, err
		}
		ids = append(ids, id)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return expired, err
	}

	for _, id := range ids {
		txErr := txutil.WithTx(ctx, w.db, func(tx *sql.Tx) error {
			res, err := w.resRepo.LockReservation(ctx, tx, id)
			if err != nil {
				return err
			}
			// Re-check status under lock -- a concurrent ConfirmAfterPayment
			// or Cancel may have already moved this reservation to a
			// terminal/different state between our claim scan (which reads
			// reservation_holds, not reservations) and this lock. expireLocked
			// itself also owns setting reservation_holds to EXPIRED, replacing
			// the transient PROCESSING marker we set above.
			if res.Status != StatusHeld {
				return nil
			}
			return w.coordinator.expireLocked(ctx, tx, res)
		})
		if txErr != nil {
			return expired, txErr
		}
		expired++
	}
	return expired, nil
}
