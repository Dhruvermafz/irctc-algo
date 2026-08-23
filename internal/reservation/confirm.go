package reservation

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/google/uuid"

	"github.com/example/railway-reservation/internal/outbox"
	"github.com/example/railway-reservation/internal/platform/txutil"
)

var (
	ErrReservationExpired      = errors.New("reservation: hold expired")
	ErrBookingAlreadyConfirmed = errors.New("reservation: already confirmed")
)

// ConfirmAfterPayment implements the race resolution documented in
// docs/architecture.md §6: "hold wins over payment." It is called from the
// payment webhook handler (internal/payment) once a payment is confirmed,
// and revalidates the hold transactionally at the moment of confirmation --
// never trusting whatever the hold's status looked like when the payment
// intent was created. If the hold already expired, the booking is NOT
// confirmed, regardless of the payment outcome; the caller is responsible
// for triggering a compensating refund workflow (outside this transaction,
// asynchronous -- payments must never hold inventory locks, spec §15).
func (c *Coordinator) ConfirmAfterPayment(ctx context.Context, reservationID uuid.UUID) error {
	return txutil.WithTx(ctx, c.db, func(tx *sql.Tx) error {
		res, err := c.resRepo.LockReservation(ctx, tx, reservationID)
		if err != nil {
			if err == sql.ErrNoRows {
				return ErrNotFound
			}
			return err
		}

		if res.Status == StatusConfirmed {
			return ErrBookingAlreadyConfirmed
		}
		if res.Status != StatusHeld && res.Status != StatusPaymentPending {
			return ErrInvalidTransition
		}
		if res.HoldExpiresAt != nil && time.Now().After(*res.HoldExpiresAt) {
			// Hold expired between the payment succeeding upstream and this
			// confirmation call landing. Transition to EXPIRED here rather
			// than leaving it dangling for the background worker -- we
			// already hold the row lock, so do it now.
			if err := c.expireLocked(ctx, tx, res); err != nil {
				return err
			}
			return ErrReservationExpired
		}

		allocIDs, err := c.resRepo.AllocationIDsForReservation(ctx, tx, reservationID)
		if err != nil {
			return err
		}
		if err := c.resRepo.UpdateAllocationsStatus(ctx, tx, allocIDs, "CONFIRMED"); err != nil {
			return err
		}
		if err := c.resRepo.UpdateHoldStatus(ctx, tx, reservationID, "CONVERTED"); err != nil {
			return err
		}
		if err := ValidateTransition(res.Status, StatusConfirmed); err != nil {
			return err
		}
		if err := c.resRepo.UpdateStatus(ctx, tx, reservationID, StatusConfirmed); err != nil {
			return err
		}

		return outbox.Insert(ctx, tx, "reservation", reservationID, "BookingConfirmed", map[string]any{
			"reservation_id": reservationID, "pnr": res.PNR,
		})
	})
}

var ErrNotFound = errors.New("reservation: not found")
