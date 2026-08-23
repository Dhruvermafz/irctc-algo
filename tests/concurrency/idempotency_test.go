package concurrency

import (
	"context"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/example/railway-reservation/internal/allocation"
	"github.com/example/railway-reservation/internal/idempotency"
	"github.com/example/railway-reservation/internal/inventory"
	"github.com/example/railway-reservation/internal/reservation"
)

// TestIdempotencyKeyPreventsDuplicateReservations is the direct test of
// invariant I2: "A single idempotency key cannot produce two successful
// reservations," and spec §43 Scenario 3 (client times out and retries).
// Many goroutines fire the identical request (same user, same idempotency
// key, same body) concurrently; at most one may actually create a
// reservation, and every caller must eventually be able to observe that
// one outcome.
func TestIdempotencyKeyPreventsDuplicateReservations(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping concurrency test in -short mode")
	}
	db := openTestDB(t)
	fx := seedTrainRun(t, db, 5)

	repo := inventory.NewRepo()
	allocEngine := allocation.NewEngine(db, repo, nil, allocation.DefaultRetryPolicy())
	coord := reservation.NewCoordinator(db, allocEngine, reservation.NewRepo(), idempotency.NewRepo())

	userID := uuid.New()
	key := "test-idem-key-" + uuid.New().String()

	req := reservation.CreateRequest{
		UserID: userID, TrainRunID: fx.TrainRunID, ClassCode: fx.ClassCode,
		FromStationID: fx.StationIDs[0], ToStationID: fx.StationIDs[2],
		Segment:        inventory.SegmentRange{From: 0, To: 2},
		Passengers:     []reservation.Passenger{{Index: 0, Name: "Dave"}},
		HoldDuration:   3 * time.Second,
		IdempotencyKey: key,
	}

	const attempts = 20
	var (
		wg         sync.WaitGroup
		succeeded  int64
		inProgress int64
	)
	reservationIDs := make(chan uuid.UUID, attempts)

	start := make(chan struct{})
	wg.Add(attempts)
	for i := 0; i < attempts; i++ {
		go func() {
			defer wg.Done()
			<-start
			ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
			defer cancel()
			resp, err := coord.CreateHeld(ctx, req)
			switch {
			case err == nil:
				atomic.AddInt64(&succeeded, 1)
				reservationIDs <- resp.ReservationID
			case err == idempotency.ErrInProgress:
				atomic.AddInt64(&inProgress, 1)
			default:
				t.Errorf("unexpected error: %v", err)
			}
		}()
	}
	close(start)
	wg.Wait()
	close(reservationIDs)

	t.Logf("succeeded=%d in-progress=%d", succeeded, inProgress)

	if succeeded == 0 {
		t.Fatal("expected at least one attempt to succeed")
	}

	seen := map[uuid.UUID]bool{}
	for id := range reservationIDs {
		seen[id] = true
	}
	if len(seen) != 1 {
		t.Fatalf("expected exactly one distinct reservation ID across all successful responses, got %d: %v", len(seen), seen)
	}

	// Cross-check against the database directly.
	var count int
	if err := db.QueryRow(`SELECT count(*) FROM reservations WHERE user_id = $1`, userID).Scan(&count); err != nil {
		t.Fatalf("count reservations: %v", err)
	}
	if count != 1 {
		t.Fatalf("expected exactly 1 reservation row for this idempotency key, database shows %d", count)
	}
}
