package concurrency

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/example/railway-reservation/internal/allocation"
	"github.com/example/railway-reservation/internal/inventory"
	"github.com/example/railway-reservation/internal/reservation"
	"github.com/example/railway-reservation/internal/waitlist"
)

// TestWaitlistPromotionNoDoubleAllocation is the direct test of spec §43
// Scenario 8 ("Two workers process the same waitlist -> only one
// succeeds") and invariant I5. We seed a train run with 3 free seats and 10
// waiting-list entries all wanting one seat each on the same segment, then
// run two PromotionWorker instances concurrently, repeatedly, against the
// same queue. Exactly 3 entries may ever be promoted (matching available
// inventory), and the overlap invariant must hold throughout.
func TestWaitlistPromotionNoDoubleAllocation(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping concurrency test in -short mode")
	}
	db := openTestDB(t)
	fx := seedTrainRun(t, db, 3)

	repo := inventory.NewRepo()
	allocEngine := allocation.NewEngine(db, repo, nil, allocation.DefaultRetryPolicy())
	resRepo := reservation.NewRepo()
	wlRepo := waitlist.NewRepo()

	ctx := context.Background()

	// Seed 10 waitlisted reservations (status CREATED, with one passenger
	// each and no inventory allocation yet) and their waitlist_entries.
	const numWaiting = 10
	for i := 0; i < numWaiting; i++ {
		if err := seedWaitlistedReservation(t, db, resRepo, wlRepo, fx, i); err != nil {
			t.Fatalf("seed waitlisted reservation %d: %v", i, err)
		}
	}

	worker1 := waitlist.NewPromotionWorker(db, allocEngine, resRepo)
	worker2 := waitlist.NewPromotionWorker(db, allocEngine, resRepo)

	var wg sync.WaitGroup
	promotedCounts := make([]int, 2)
	sweep := func(idx int, w *waitlist.PromotionWorker) {
		defer wg.Done()
		total := 0
		for round := 0; round < 5; round++ {
			n, err := w.SweepOnce(ctx, fx.TrainRunID, 3*time.Second)
			if err != nil {
				t.Errorf("worker %d sweep: %v", idx, err)
				return
			}
			total += n
			time.Sleep(10 * time.Millisecond)
		}
		promotedCounts[idx] = total
	}

	wg.Add(2)
	go sweep(0, worker1)
	go sweep(1, worker2)
	wg.Wait()

	totalPromoted := promotedCounts[0] + promotedCounts[1]
	t.Logf("worker1 promoted=%d worker2 promoted=%d total=%d", promotedCounts[0], promotedCounts[1], totalPromoted)

	if totalPromoted != 3 {
		t.Fatalf("expected exactly 3 promotions (matching 3 physical seats), got %d", totalPromoted)
	}

	// No waitlist entry should ever be double-promoted: exactly 3 entries
	// PROMOTED, the rest still WAITING.
	var promotedRows, waitingRows int
	if err := db.QueryRow(`SELECT count(*) FROM waitlist_entries WHERE train_run_id=$1 AND status='PROMOTED'`, fx.TrainRunID).Scan(&promotedRows); err != nil {
		t.Fatalf("count promoted: %v", err)
	}
	if err := db.QueryRow(`SELECT count(*) FROM waitlist_entries WHERE train_run_id=$1 AND status='WAITING'`, fx.TrainRunID).Scan(&waitingRows); err != nil {
		t.Fatalf("count waiting: %v", err)
	}
	if promotedRows != 3 {
		t.Fatalf("expected 3 PROMOTED waitlist_entries, got %d", promotedRows)
	}
	if waitingRows != numWaiting-3 {
		t.Fatalf("expected %d still WAITING, got %d", numWaiting-3, waitingRows)
	}

	assertNoOverlaps(t, db, fx.TrainRunID)
}
