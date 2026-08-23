package concurrency

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/example/railway-reservation/internal/allocation"
	"github.com/example/railway-reservation/internal/inventory"
)

// TestSingleSeatContention is the invariant test explicitly required by
// spec §44/§45: 1000 concurrent booking attempts for ONE seat on ONE train
// must produce exactly one CONFIRMED allocation, never zero (if any
// candidate existed) and never more than one.
func TestSingleSeatContention(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping concurrency test in -short mode")
	}
	db := openTestDB(t)
	fx := seedTrainRun(t, db, 1) // exactly one physical seat

	repo := inventory.NewRepo()
	engine := allocation.NewEngine(db, repo, nil, allocation.DefaultRetryPolicy())

	const concurrentUsers = 1000
	seg := inventory.SegmentRange{From: 0, To: 4} // full journey A->E

	var (
		wg        sync.WaitGroup
		succeeded int64
		conflicts int64
		otherErrs int64
	)

	start := make(chan struct{})
	wg.Add(concurrentUsers)
	for i := 0; i < concurrentUsers; i++ {
		go func() {
			defer wg.Done()
			<-start // release all goroutines at once to maximize contention
			ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
			defer cancel()
			_, err := engine.Allocate(ctx, allocation.Request{
				TrainRunID:    fx.TrainRunID,
				ClassCode:     fx.ClassCode,
				ReservationID: uuid.New(),
				Segment:       seg,
				SeatCount:     1,
			})
			switch {
			case err == nil:
				atomic.AddInt64(&succeeded, 1)
			case errors.Is(err, allocation.ErrNoInventory), errors.Is(err, allocation.ErrInventoryConflict):
				atomic.AddInt64(&conflicts, 1)
			default:
				atomic.AddInt64(&otherErrs, 1)
				t.Logf("unexpected error: %v", err)
			}
		}()
	}
	close(start)
	wg.Wait()

	t.Logf("succeeded=%d conflicts/no-inventory=%d other-errors=%d", succeeded, conflicts, otherErrs)

	if otherErrs != 0 {
		t.Fatalf("expected zero unexpected errors, got %d", otherErrs)
	}
	if succeeded != 1 {
		t.Fatalf("expected exactly 1 successful allocation out of %d concurrent attempts, got %d", concurrentUsers, succeeded)
	}

	// Cross-check directly against the database: the authoritative count
	// of active (HELD/CONFIRMED) allocations for this seat must also be 1.
	var confirmedCount int
	if err := db.QueryRow(`
		SELECT count(*) FROM inventory_allocations ia
		JOIN inventory i ON i.id = ia.inventory_id
		WHERE i.train_run_id = $1 AND ia.status IN ('HELD','CONFIRMED')
	`, fx.TrainRunID).Scan(&confirmedCount); err != nil {
		t.Fatalf("verify count: %v", err)
	}
	if confirmedCount != 1 {
		t.Fatalf("database shows %d active allocations for a single-seat train, invariant violated", confirmedCount)
	}
}
