package reservation

import (
	"context"
	"database/sql"

	"github.com/google/uuid"

	"github.com/example/railway-reservation/internal/outbox"
	"github.com/example/railway-reservation/internal/platform/txutil"
)

// Cancel transitions a reservation to CANCELLED and releases its inventory
// allocations. Releasing here means setting inventory_allocations.status
// to CANCELLED -- which immediately removes it from the exclusion
// constraint's protected set (status NOT IN ('HELD','CONFIRMED')) and from
// CandidateSeats' NOT EXISTS check, so the freed segment becomes visible to
// new bookings and to the waitlist-promotion worker's next sweep as soon as
// this transaction commits (spec §28: "Inventory released -> Eligible
// queue entries discovered"). Promotion itself happens asynchronously in
// internal/waitlist, not inline in this call, to keep this transaction
// short (docs/architecture.md §8).
func (c *Coordinator) Cancel(ctx context.Context, reservationID uuid.UUID) error {
	return txutil.WithTx(ctx, c.db, func(tx *sql.Tx) error {
		res, err := c.resRepo.LockReservation(ctx, tx, reservationID)
		if err != nil {
			if err == sql.ErrNoRows {
				return ErrNotFound
			}
			return err
		}

		if err := ValidateTransition(res.Status, StatusCancelled); err != nil {
			return err
		}

		allocIDs, err := c.resRepo.AllocationIDsForReservation(ctx, tx, reservationID)
		if err != nil {
			return err
		}
		if err := c.resRepo.UpdateAllocationsStatus(ctx, tx, allocIDs, "CANCELLED"); err != nil {
			return err
		}
		if err := c.resRepo.UpdateHoldStatus(ctx, tx, reservationID, "CANCELLED"); err != nil {
			return err
		}
		if err := c.resRepo.UpdateStatus(ctx, tx, reservationID, StatusCancelled); err != nil {
			return err
		}

		if err := outbox.Insert(ctx, tx, "reservation", reservationID, "BookingCancelled", map[string]any{
			"reservation_id": reservationID, "pnr": res.PNR,
		}); err != nil {
			return err
		}
		return outbox.Insert(ctx, tx, "reservation", reservationID, "SeatReleased", map[string]any{
			"reservation_id": reservationID, "allocation_ids": allocIDs,
		})
	})
}
