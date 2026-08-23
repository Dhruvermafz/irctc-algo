package reservation

import (
	"time"

	"github.com/google/uuid"

	"github.com/example/railway-reservation/internal/inventory"
)

type Passenger struct {
	Index           int
	Name            string
	Age             int
	Gender          string
	BerthPreference string
	CoachPreference string
}

type Reservation struct {
	ID             uuid.UUID
	PNR            string
	UserID         uuid.UUID
	TrainRunID     uuid.UUID
	FromStationID  uuid.UUID
	ToStationID    uuid.UUID
	Segment        inventory.SegmentRange
	Status         Status
	QuotaCode      string
	PassengerCount int
	HoldExpiresAt  *time.Time
}

// CreateRequest is the coordinator's input for a new booking attempt.
type CreateRequest struct {
	UserID        uuid.UUID
	TrainRunID    uuid.UUID
	ClassCode     string
	FromStationID uuid.UUID
	ToStationID   uuid.UUID
	Segment       inventory.SegmentRange
	QuotaCode     string
	Passengers    []Passenger
	HoldDuration  time.Duration

	// IdempotencyKey, if set, protects this request via internal/idempotency.
	// Empty means "no idempotency protection" (caller's responsibility --
	// production API handlers should always require one, see docs).
	IdempotencyKey string
}

// CreateResponse is what gets stored as the idempotency-replayable
// response body, and returned to the caller.
type CreateResponse struct {
	ReservationID uuid.UUID  `json:"reservation_id"`
	PNR           string     `json:"pnr"`
	Status        Status     `json:"status"`
	HoldExpiresAt *time.Time `json:"hold_expires_at,omitempty"`
}
