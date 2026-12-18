// Package reservation implements the booking state machine (spec §12,
// §37) and the coordinator that ties idempotency, the rule/allocation
// engines, and reservation-record persistence into one user-facing
// operation. internal/allocation and internal/inventory remain the only
// code that mutates inventory_allocations; this package owns the
// reservations/reservation_passengers/reservation_allocations/
// reservation_holds tables and orchestrates calls into allocation.Engine.
package reservation

import "errors"

type Status string

const (
	StatusCreated        Status = "CREATED"
	StatusHeld           Status = "HELD"
	StatusPaymentPending Status = "PAYMENT_PENDING"
	StatusConfirmed      Status = "CONFIRMED"
	StatusCancelled      Status = "CANCELLED"
	StatusExpired        Status = "EXPIRED"
	StatusFailed         Status = "FAILED"
)

// transitions is the single source of truth for which state changes are
// legal (spec §12: "Invalid transitions must be rejected... CONFIRMED ->
// HOLD must not be possible"). Every status mutation in this package goes
// through ValidateTransition.
var transitions = map[Status]map[Status]bool{
	StatusCreated: {
		StatusHeld:      true,
		StatusFailed:    true,
		StatusCancelled: true,
	},
	StatusHeld: {
		StatusPaymentPending: true,
		// HELD -> CONFIRMED directly is allowed because this phase's
		// payment integration (internal/payment) calls
		// ConfirmAfterPayment as soon as a webhook reports success,
		// without an intermediate "mark PAYMENT_PENDING" API step. If a
		// future phase adds an explicit "payment initiated" transition,
		// HELD -> PAYMENT_PENDING -> CONFIRMED becomes the normal path
		// and this direct edge can be removed or restricted.
		StatusConfirmed: true,
		StatusExpired:   true,
		StatusCancelled: true,
	},
	StatusPaymentPending: {
		StatusConfirmed: true,
		StatusFailed:    true,
		StatusExpired:   true,
	},
	StatusConfirmed: {
		StatusCancelled: true,
	},
	// StatusCancelled, StatusExpired, StatusFailed are terminal: no
	// outgoing transitions.
}

var ErrInvalidTransition = errors.New("reservation: invalid state transition")

func ValidateTransition(from, to Status) error {
	allowed, ok := transitions[from]
	if !ok || !allowed[to] {
		return ErrInvalidTransition
	}
	return nil
}
