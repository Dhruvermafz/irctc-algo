package concurrency

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/example/railway-reservation/internal/allocation"
	"github.com/example/railway-reservation/internal/inventory"
	"github.com/example/railway-reservation/internal/rac"
	"github.com/example/railway-reservation/internal/reservation"
)

// TestRACPromotionNoDoubleAllocation mirrors
// TestWaitlistPromotionNoDoubleAllocation for the RAC queue: two
// rac.PromotionWorker instances racing against a 10-entry queue for 3
// physical seats must promote exactly 3 entries, never double-promote, and
// never violate the overlap invariant.
func TestRACPromotionNoDoubleAllocation(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping concurrency test in -short mode")
	}
	db := openTestDB(t)
	fx := seedTrainRun(t, db, 3)

	repo := inventory.NewRepo()
	allocEngine := allocation.NewEngine(db, repo, nil, allocation.DefaultRetryPolicy())
	resRepo := reservation.NewRepo()
	racRepo := rac.NewRepo()

	ctx := context.Background()

	const numWaiting = 10
	for i := 0; i < numWaiting; i++ {
		if err := seedRACReservation(t, db, resRepo, racRepo, fx, i); err != nil {
			t.Fatalf("seed RAC reservation %d: %v", i, err)
		}
	}

	worker1 := rac.NewPromotionWorker(db, allocEngine, resRepo)
	worker2 := rac.NewPromotionWorker(db, allocEngine, resRepo)

	var wg sync.WaitGroup
	promotedCounts := make([]int, 2)
	sweep := func(idx int, w *rac.PromotionWorker) {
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

	var promotedRows, activeRows int
	if err := db.QueryRow(`SELECT count(*) FROM rac_entries WHERE train_run_id=$1 AND status='PROMOTED'`, fx.TrainRunID).Scan(&promotedRows); err != nil {
		t.Fatalf("count promoted: %v", err)
	}
	if err := db.QueryRow(`SELECT count(*) FROM rac_entries WHERE train_run_id=$1 AND status='ACTIVE'`, fx.TrainRunID).Scan(&activeRows); err != nil {
		t.Fatalf("count active: %v", err)
	}
	if promotedRows != 3 {
		t.Fatalf("expected 3 PROMOTED rac_entries, got %d", promotedRows)
	}
	if activeRows != numWaiting-3 {
		t.Fatalf("expected %d still ACTIVE, got %d", numWaiting-3, activeRows)
	}

	assertNoOverlaps(t, db, fx.TrainRunID)
}
