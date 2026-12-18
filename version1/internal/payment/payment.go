// Package payment is deliberately thin: its only job is to (a) record
// payment intents against a reservation and (b) process provider webhooks
// idempotently, handing off to reservation.Coordinator.ConfirmAfterPayment
// for the actual state transition. It NEVER opens a transaction that also
// touches inventory_allocations directly, and it never calls out to a
// provider from inside a database transaction (spec §15: "Never make seat
// ownership depend on payment request succeeded inside the inventory
// transaction... external systems must never hold database locks").
package payment

import (
	"context"
	"database/sql"
	"errors"

	"github.com/google/uuid"

	"github.com/example/railway-reservation/internal/outbox"
	"github.com/example/railway-reservation/internal/platform/txutil"
	"github.com/example/railway-reservation/internal/reservation"
)

type Status string

const (
	StatusCreated   Status = "CREATED"
	StatusPending   Status = "PENDING"
	StatusSucceeded Status = "SUCCEEDED"
	StatusFailed    Status = "FAILED"
	StatusCancelled Status = "CANCELLED"
	StatusRefunded  Status = "REFUNDED"
)

var ErrDuplicateWebhook = errors.New("payment: duplicate webhook event (already processed)")

type Repo struct{}

func NewRepo() *Repo { return &Repo{} }

// CreateIntent records a payment intent for a reservation. Called after a
// reservation is HELD, entirely outside any inventory transaction.
func (r *Repo) CreateIntent(ctx context.Context, db *sql.DB, reservationID uuid.UUID, provider string, amountMinor int64, currency string) (uuid.UUID, error) {
	id := uuid.New()
	_, err := db.ExecContext(ctx, `
		INSERT INTO payment_intents (id, reservation_id, provider, amount_minor, currency, status)
		VALUES ($1,$2,$3,$4,$5,'CREATED')
	`, id, reservationID, provider, amountMinor, currency)
	return id, err
}

// Handler processes provider webhooks.
type Handler struct {
	db          *sql.DB
	coordinator *reservation.Coordinator
}

func NewHandler(db *sql.DB, coordinator *reservation.Coordinator) *Handler {
	return &Handler{db: db, coordinator: coordinator}
}

// WebhookEvent is the minimal shape a provider webhook payload is mapped
// to before reaching this package -- provider-specific parsing lives
// outside this package by design.
type WebhookEvent struct {
	ProviderEventID string
	PaymentIntentID uuid.UUID
	EventType       string // e.g. "payment.succeeded", "payment.failed"
	Payload         []byte
}

// HandleWebhook is idempotent by construction: payment_events has a UNIQUE
// constraint on provider_event_id (migrations/008_payments.sql), so a
// duplicate delivery of the same event simply fails that insert and is
// reported as ErrDuplicateWebhook rather than being processed twice (spec
// §15 Scenario 4: "Payment succeeds but webhook is delivered twice ->
// booking confirmed once"). The webhook-event insert and the
// payment_intents status update happen in one short transaction; the
// actual reservation confirmation (which touches inventory_allocations) is
// a SEPARATE call into reservation.Coordinator, which manages its own
// transaction -- deliberately not nested inside this one, for the same
// reason described in reservation.Coordinator's docstring re: transaction
// boundaries.
func (h *Handler) HandleWebhook(ctx context.Context, ev WebhookEvent) error {
	var reservationID uuid.UUID
	var alreadyProcessed bool

	txErr := txutil.WithTx(ctx, h.db, func(tx *sql.Tx) error {
		var count int
		if err := tx.QueryRowContext(ctx, `
			SELECT count(*) FROM payment_events WHERE provider_event_id = $1
		`, ev.ProviderEventID).Scan(&count); err != nil {
			return err
		}
		if count > 0 {
			alreadyProcessed = true
			return nil
		}

		if _, err := tx.ExecContext(ctx, `
			INSERT INTO payment_events (id, payment_intent_id, provider_event_id, event_type, payload)
			VALUES ($1,$2,$3,$4,$5)
		`, uuid.New(), ev.PaymentIntentID, ev.ProviderEventID, ev.EventType, string(ev.Payload)); err != nil {
			return err
		}

		newStatus := ""
		switch ev.EventType {
		case "payment.succeeded":
			newStatus = "SUCCEEDED"
		case "payment.failed":
			newStatus = "FAILED"
		default:
			return nil // unrecognized event types are recorded but not acted on
		}

		if err := tx.QueryRowContext(ctx, `
			UPDATE payment_intents SET status = $2, updated_at = now()
			WHERE id = $1
			RETURNING reservation_id
		`, ev.PaymentIntentID, newStatus).Scan(&reservationID); err != nil {
			return err
		}

		eventType := "PaymentConfirmed"
		if newStatus == "FAILED" {
			eventType = "PaymentFailed"
		}
		return outbox.Insert(ctx, tx, "payment_intent", ev.PaymentIntentID, eventType, map[string]any{
			"payment_intent_id": ev.PaymentIntentID, "reservation_id": reservationID,
		})
	})
	if txErr != nil {
		return txErr
	}
	if alreadyProcessed {
		return ErrDuplicateWebhook
	}
	if ev.EventType != "payment.succeeded" || reservationID == uuid.Nil {
		return nil
	}

	// Confirmation happens outside the transaction above, as its own
	// operation with its own transaction and its own hold-expiry race
	// handling (docs/architecture.md §6). If this call fails or the
	// process crashes here, the payment_intent is already durably marked
	// SUCCEEDED -- a reconciliation job (spec §15 Scenario 5) can find
	// SUCCEEDED payment_intents whose reservation never reached CONFIRMED
	// and retry ConfirmAfterPayment, which is safe to call again (it's
	// idempotent: already-CONFIRMED returns ErrBookingAlreadyConfirmed,
	// already-EXPIRED returns ErrReservationExpired, neither corrupts
	// state).
	return h.coordinator.ConfirmAfterPayment(ctx, reservationID)
}
