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

// TestMultiSeatNoDeadlock is the direct test of spec §10/§43 Scenario 2:
// concurrent multi-seat requests that would race for the same candidate
// pool must never deadlock, regardless of the order in which any individual
// request's underlying seats get discovered. Canonical lock ordering
// (docs/concurrency.md #2-3) is what prevents this.
//
// We create a small, deliberately-contended pool (3 seats) and run many
// concurrent 2-seat requests against it. With only 3 seats and requests for
// 2 at a time, most attempts must contend directly with each other for
// overlapping candidate sets -- if lock ordering were request-order-based
// instead of canonical, this setup would surface deadlocks quickly.
func TestMultiSeatNoDeadlock(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping concurrency test in -short mode")
	}
	db := openTestDB(t)
	fx := seedTrainRun(t, db, 3)

	repo := inventory.NewRepo()
	engine := allocation.NewEngine(db, repo, nil, allocation.DefaultRetryPolicy())

	const attempts = 300
	seg := inventory.SegmentRange{From: 0, To: 4}

	var (
		wg         sync.WaitGroup
		succeeded  int64
		exhausted  int64 // ErrNoInventory / ErrInventoryConflict after retries -- acceptable
		deadlocks  int64
		unexpected int64
	)

	start := make(chan struct{})
	wg.Add(attempts)
	for i := 0; i < attempts; i++ {
		go func() {
			defer wg.Done()
			<-start
			ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
			defer cancel()
			_, err := engine.Allocate(ctx, allocation.Request{
				TrainRunID:    fx.TrainRunID,
				ClassCode:     fx.ClassCode,
				ReservationID: uuid.New(),
				Segment:       seg,
				SeatCount:     2,
				HoldDuration:  2 * time.Second, // hold-then-release so seats churn during the run
			})
			switch {
			case err == nil:
				atomic.AddInt64(&succeeded, 1)
			case errors.Is(err, allocation.ErrNoInventory), errors.Is(err, allocation.ErrInventoryConflict):
				atomic.AddInt64(&exhausted, 1)
			case errors.Is(err, allocation.ErrTransientConcurrency):
				// A raw, unresolved deadlock/serialization failure surfacing
				// to the caller after exhausting bounded retries is exactly
				// the failure mode this design is meant to prevent.
				atomic.AddInt64(&deadlocks, 1)
			default:
				atomic.AddInt64(&unexpected, 1)
				t.Logf("unexpected error: %v", err)
			}
		}()
	}
	close(start)
	wg.Wait()

	t.Logf("succeeded=%d exhausted=%d deadlocks=%d unexpected=%d",
		succeeded, exhausted, deadlocks, unexpected)

	if deadlocks != 0 {
		t.Fatalf("observed %d deadlock/serialization failures surviving bounded retry -- canonical lock ordering invariant violated", deadlocks)
	}
	if unexpected != 0 {
		t.Fatalf("observed %d unexpected errors", unexpected)
	}

	// Final DB-level invariant check: no two active allocations on the same
	// inventory row may have overlapping segment ranges. The exclusion
	// constraint already guarantees this transactionally, but we assert it
	// again here directly against the data as an end-to-end sanity check.
	assertNoOverlaps(t, db, fx.TrainRunID)
}
