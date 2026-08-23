package reservation

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"

	"github.com/example/railway-reservation/internal/allocation"
	"github.com/example/railway-reservation/internal/idempotency"
	"github.com/example/railway-reservation/internal/outbox"
	"github.com/example/railway-reservation/internal/platform/txutil"
	"github.com/example/railway-reservation/internal/rules"
)

var (
	ErrNoPassengers = errors.New("reservation: at least one passenger is required")
)

// Coordinator is the single entry point for "create a new reservation"
// (spec §25). It composes, in order: idempotency claim -> rule-aware
// allocation (which internally does candidate discovery, canonical
// locking, and atomic insert) -> reservation-record persistence ->
// idempotency completion.
//
// A note on transaction boundaries (spec §51): the idempotency claim, the
// allocation attempt(s), and the reservation-record persistence are NOT
// all one single transaction. allocation.Engine.Allocate manages its own
// bounded-retry loop across potentially several short transactions (see
// docs/architecture.md §0), and forcing that inside one outer transaction
// held open across retries would mean holding the idempotency claim's
// locks for the retry loop's whole duration -- exactly the kind of long-
// held lock this design avoids elsewhere. Instead:
//
//  1. Claim the idempotency key in its own short transaction (commits
//     immediately, so concurrent duplicates see PROCESSING right away).
//  2. Run allocation (its own transaction(s)).
//  3. Persist the reservation record + links + hold + outbox event in one
//     short transaction.
//  4. Complete the idempotency key in its own short transaction.
//
// This still satisfies I2 (one idempotency key can never produce two
// successful reservations): step 1's atomic claim means only one caller
// ever proceeds past it for a given key; every concurrent duplicate gets
// ErrInProgress and must retry the read later, once step 4 has recorded
// the outcome. What it gives up, versus a single all-encompassing
// transaction, is atomicity between "the idempotency key exists" and "the
// reservation exists" during the brief window between steps 1 and 4 -- if
// the process crashes in that window, the key would otherwise be left
// PROCESSING forever for that caller. This gap is closed by
// idempotency.Repo.Begin's staleAfter parameter (see its doc comment): a
// PROCESSING row older than idempotency.DefaultStaleAfter is treated as
// abandoned and reclaimed by the next legitimate attempt, guarded so only
// one reclaimer wins even if several callers race in after the same
// timeout. idempotency.Janitor separately sweeps long-completed rows to
// bound table growth -- a different concern (storage, not correctness).
type Coordinator struct {
	db          *sql.DB
	allocEngine *allocation.Engine
	resRepo     *Repo
	idemRepo    *idempotency.Repo
}

func NewCoordinator(db *sql.DB, allocEngine *allocation.Engine, resRepo *Repo, idemRepo *idempotency.Repo) *Coordinator {
	return &Coordinator{db: db, allocEngine: allocEngine, resRepo: resRepo, idemRepo: idemRepo}
}

func (c *Coordinator) CreateHeld(ctx context.Context, req CreateRequest) (*CreateResponse, error) {
	if len(req.Passengers) == 0 {
		return nil, ErrNoPassengers
	}
	if !req.Segment.Valid() {
		return nil, allocation.ErrInvalidJourney
	}

	reqHash, err := idempotency.HashRequest(req)
	if err != nil {
		return nil, err
	}

	// Step 1: claim the idempotency key, if one was supplied.
	if req.IdempotencyKey != "" {
		var proceed bool
		var stored []byte
		txErr := txutil.WithTx(ctx, c.db, func(tx *sql.Tx) error {
			p, s, err := c.idemRepo.Begin(ctx, tx, req.UserID, req.IdempotencyKey, reqHash, idempotency.DefaultStaleAfter)
			proceed, stored = p, s
			return err
		})
		if txErr != nil {
			return nil, txErr // ErrConflict or ErrInProgress surface here
		}
		if !proceed {
			if stored == nil {
				return nil, idempotency.ErrInProgress
			}
			var resp CreateResponse
			if err := json.Unmarshal(stored, &resp); err != nil {
				return nil, err
			}
			return &resp, nil
		}
	}

	resp, bizErr := c.createHeldInner(ctx, req)

	// Step 4: complete the idempotency key with whatever happened,
	// success or failure, so retries get a deterministic replay rather
	// than re-running allocation.
	if req.IdempotencyKey != "" {
		succeeded := bizErr == nil
		var body []byte
		if succeeded {
			body, _ = json.Marshal(resp)
		}
		var resourceID uuid.UUID
		if resp != nil {
			resourceID = resp.ReservationID
		}
		_ = txutil.WithTx(ctx, c.db, func(tx *sql.Tx) error {
			return c.idemRepo.Complete(ctx, tx, req.UserID, req.IdempotencyKey, succeeded, 0, body, "reservation", resourceID)
		})
	}

	return resp, bizErr
}

func (c *Coordinator) createHeldInner(ctx context.Context, req CreateRequest) (*CreateResponse, error) {
	// Step 2: allocation. Rule-engine passenger preferences flow straight
	// through to allocation.Request.Passengers.
	rulePassengers := make([]rules.Passenger, len(req.Passengers))
	for i, p := range req.Passengers {
		rulePassengers[i] = rules.Passenger{
			Index:           p.Index,
			BerthPreference: p.BerthPreference,
			CoachPreference: p.CoachPreference,
		}
	}

	reservationID := uuid.New()
	allocResult, err := c.allocEngine.Allocate(ctx, allocation.Request{
		TrainRunID:    req.TrainRunID,
		ClassCode:     req.ClassCode,
		ReservationID: reservationID,
		Segment:       req.Segment,
		SeatCount:     len(req.Passengers),
		HoldDuration:  req.HoldDuration,
		Passengers:    rulePassengers,
	})
	if err != nil {
		return nil, err
	}

	// Step 3: persist the reservation record + links + hold + outbox event
	// in one short transaction.
	var holdExpiresAt *time.Time
	if req.HoldDuration > 0 {
		t := time.Now().Add(req.HoldDuration)
		holdExpiresAt = &t
	}

	var pnr string
	txErr := txutil.WithTx(ctx, c.db, func(tx *sql.Tx) error {
		status := StatusHeld
		if holdExpiresAt == nil {
			status = StatusConfirmed
		}

		var insErr error
		pnr, insErr = c.resRepo.InsertReservation(ctx, tx, Reservation{
			ID: reservationID, UserID: req.UserID, TrainRunID: req.TrainRunID,
			FromStationID: req.FromStationID, ToStationID: req.ToStationID,
			Segment: req.Segment, Status: status, QuotaCode: req.QuotaCode,
			PassengerCount: len(req.Passengers), HoldExpiresAt: holdExpiresAt,
		})
		if insErr != nil {
			return fmt.Errorf("insert reservation: %w", insErr)
		}

		passengerIDs := make(map[int]uuid.UUID, len(req.Passengers))
		for _, p := range req.Passengers {
			id, err := c.resRepo.InsertPassenger(ctx, tx, reservationID, p)
			if err != nil {
				return fmt.Errorf("insert passenger: %w", err)
			}
			passengerIDs[p.Index] = id
		}

		for _, a := range allocResult.Allocations {
			pid, ok := passengerIDs[a.PassengerIndex]
			if !ok {
				return fmt.Errorf("no passenger for index %d", a.PassengerIndex)
			}
			if err := c.resRepo.LinkAllocation(ctx, tx, reservationID, pid, a.Allocation.ID); err != nil {
				return fmt.Errorf("link allocation: %w", err)
			}
		}

		if holdExpiresAt != nil {
			if _, err := c.resRepo.InsertHold(ctx, tx, reservationID, *holdExpiresAt); err != nil {
				return fmt.Errorf("insert hold: %w", err)
			}
		}

		eventType := "ReservationHeld"
		if status == StatusConfirmed {
			eventType = "BookingConfirmed"
		}
		if err := outbox.Insert(ctx, tx, "reservation", reservationID, eventType, map[string]any{
			"reservation_id": reservationID, "pnr": pnr, "status": status,
		}); err != nil {
			return fmt.Errorf("insert outbox event: %w", err)
		}

		return nil
	})
	if txErr != nil {
		return nil, txErr
	}

	status := StatusHeld
	if holdExpiresAt == nil {
		status = StatusConfirmed
	}
	return &CreateResponse{ReservationID: reservationID, PNR: pnr, Status: status, HoldExpiresAt: holdExpiresAt}, nil
}
