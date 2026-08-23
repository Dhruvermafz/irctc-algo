package concurrency

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/example/railway-reservation/internal/allocation"
	"github.com/example/railway-reservation/internal/idempotency"
	"github.com/example/railway-reservation/internal/inventory"
	"github.com/example/railway-reservation/internal/reservation"
)

func TestReservationLifecycle_HoldConfirmCancel(t *testing.T) {
	db := openTestDB(t)
	fx := seedTrainRun(t, db, 5)
	coord := reservation.NewCoordinator(db, allocation.NewEngine(db, inventory.NewRepo(), nil, allocation.DefaultRetryPolicy()), reservation.NewRepo(), idempotency.NewRepo())

	ctx := context.Background()
	req := reservation.CreateRequest{
		UserID:        uuid.New(),
		TrainRunID:    fx.TrainRunID,
		ClassCode:     fx.ClassCode,
		FromStationID: fx.StationIDs[0],
		ToStationID:   fx.StationIDs[2],
		Segment:       inventory.SegmentRange{From: 0, To: 2},
		Passengers:    []reservation.Passenger{{Index: 0, Name: "Alice", BerthPreference: "LOWER"}},
		HoldDuration:  2 * time.Second,
	}

	resp, err := coord.CreateHeld(ctx, req)
	if err != nil {
		t.Fatalf("CreateHeld: %v", err)
	}
	if resp.Status != reservation.StatusHeld {
		t.Fatalf("expected HELD, got %s", resp.Status)
	}
	if len(resp.PNR) != 10 {
		t.Fatalf("expected 10-char PNR, got %q", resp.PNR)
	}

	// Confirm while still within the hold window -- must succeed.
	if err := coord.ConfirmAfterPayment(ctx, resp.ReservationID); err != nil {
		t.Fatalf("ConfirmAfterPayment: %v", err)
	}

	// A second confirmation must be rejected (idempotent-safe, not a
	// duplicate CONFIRMED).
	if err := coord.ConfirmAfterPayment(ctx, resp.ReservationID); err != reservation.ErrBookingAlreadyConfirmed {
		t.Fatalf("expected ErrBookingAlreadyConfirmed, got %v", err)
	}

	// Now cancel a CONFIRMED reservation -- must succeed and release
	// inventory (spec: CONFIRMED -> CANCELLED is a valid transition).
	if err := coord.Cancel(ctx, resp.ReservationID); err != nil {
		t.Fatalf("Cancel: %v", err)
	}

	// Cancelling again must fail (terminal state).
	if err := coord.Cancel(ctx, resp.ReservationID); err != reservation.ErrInvalidTransition {
		t.Fatalf("expected ErrInvalidTransition on double-cancel, got %v", err)
	}

	assertNoOverlaps(t, db, fx.TrainRunID)
}

func TestReservationLifecycle_HoldExpiresAndRefusesConfirm(t *testing.T) {
	db := openTestDB(t)
	fx := seedTrainRun(t, db, 5)
	coord := reservation.NewCoordinator(db, allocation.NewEngine(db, inventory.NewRepo(), nil, allocation.DefaultRetryPolicy()), reservation.NewRepo(), idempotency.NewRepo())

	ctx := context.Background()
	resp, err := coord.CreateHeld(ctx, reservation.CreateRequest{
		UserID: uuid.New(), TrainRunID: fx.TrainRunID, ClassCode: fx.ClassCode,
		FromStationID: fx.StationIDs[0], ToStationID: fx.StationIDs[2],
		Segment:      inventory.SegmentRange{From: 0, To: 2},
		Passengers:   []reservation.Passenger{{Index: 0, Name: "Bob"}},
		HoldDuration: 50 * time.Millisecond,
	})
	if err != nil {
		t.Fatalf("CreateHeld: %v", err)
	}

	time.Sleep(150 * time.Millisecond)

	// Payment "succeeds" after the hold window -- confirmation must be
	// refused per the documented hold-wins race resolution
	// (docs/architecture.md §6), not silently accepted.
	err = coord.ConfirmAfterPayment(ctx, resp.ReservationID)
	if err != reservation.ErrReservationExpired {
		t.Fatalf("expected ErrReservationExpired, got %v", err)
	}

	// The seat must now be free for a new booking on the same segment.
	resp2, err := coord.CreateHeld(ctx, reservation.CreateRequest{
		UserID: uuid.New(), TrainRunID: fx.TrainRunID, ClassCode: fx.ClassCode,
		FromStationID: fx.StationIDs[0], ToStationID: fx.StationIDs[2],
		Segment:      inventory.SegmentRange{From: 0, To: 2},
		Passengers:   []reservation.Passenger{{Index: 0, Name: "Carol"}},
		HoldDuration: 2 * time.Second,
	})
	if err != nil {
		t.Fatalf("expected the expired seat to be reusable, got: %v", err)
	}
	if resp2.Status != reservation.StatusHeld {
		t.Fatalf("expected HELD, got %s", resp2.Status)
	}

	assertNoOverlaps(t, db, fx.TrainRunID)
}
