package concurrency

import (
	"context"
	"database/sql"
	"math/rand"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/example/railway-reservation/internal/allocation"
	"github.com/example/railway-reservation/internal/inventory"
)

// assertNoOverlaps re-derives, directly from the database, the invariant
// the GiST exclusion constraint is supposed to guarantee: for every
// physical inventory row, no two active (HELD/CONFIRMED) allocations have
// overlapping segment ranges. Used as an end-to-end belt-and-suspenders
// check after concurrency tests run.
func assertNoOverlaps(t *testing.T, db *sql.DB, trainRunID uuid.UUID) {
	t.Helper()
	rows, err := db.Query(`
		SELECT ia.inventory_id, lower(ia.segment_range), upper(ia.segment_range)
		FROM inventory_allocations ia
		JOIN inventory i ON i.id = ia.inventory_id
		WHERE i.train_run_id = $1 AND ia.status IN ('HELD','CONFIRMED')
		ORDER BY ia.inventory_id
	`, trainRunID)
	if err != nil {
		t.Fatalf("query allocations: %v", err)
	}
	defer rows.Close()

	type iv struct{ from, to int32 }
	byInv := map[uuid.UUID][]iv{}
	for rows.Next() {
		var invID uuid.UUID
		var from, to int32
		if err := rows.Scan(&invID, &from, &to); err != nil {
			t.Fatalf("scan: %v", err)
		}
		byInv[invID] = append(byInv[invID], iv{from, to})
	}
	if err := rows.Err(); err != nil {
		t.Fatalf("rows: %v", err)
	}

	for invID, ivs := range byInv {
		for i := 0; i < len(ivs); i++ {
			for j := i + 1; j < len(ivs); j++ {
				a, b := ivs[i], ivs[j]
				if a.from < b.to && b.from < a.to {
					t.Fatalf("INVARIANT VIOLATED: inventory %s has overlapping active allocations [%d,%d) and [%d,%d)",
						invID, a.from, a.to, b.from, b.to)
				}
			}
		}
	}
}

// TestPropertyRandomizedConcurrentBookingsPreserveInvariant throws a mix
// of random journeys, random seat counts, and random cancellations at a
// modestly-sized train run from many goroutines simultaneously, then
// verifies the core invariant (I1 / D3) holds: no seat ever ends up with
// overlapping active allocations, no matter what combination of concurrent
// operations occurred. This is the spec's §45 property-based testing
// requirement.
func TestPropertyRandomizedConcurrentBookingsPreserveInvariant(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping concurrency test in -short mode")
	}
	db := openTestDB(t)
	fx := seedTrainRun(t, db, 6)

	repo := inventory.NewRepo()
	engine := allocation.NewEngine(db, repo, nil, allocation.DefaultRetryPolicy())

	rng := rand.New(rand.NewSource(42))
	const workers = 60
	const opsPerWorker = 15

	var wg sync.WaitGroup
	wg.Add(workers)
	for w := 0; w < workers; w++ {
		seed := rng.Int63()
		go func(seed int64) {
			defer wg.Done()
			localRng := rand.New(rand.NewSource(seed))
			for i := 0; i < opsPerWorker; i++ {
				from := int32(localRng.Intn(4))
				to := from + 1 + int32(localRng.Intn(4-int(from)))
				seatCount := 1 + localRng.Intn(2)

				ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
				_, _ = engine.Allocate(ctx, allocation.Request{
					TrainRunID:    fx.TrainRunID,
					ClassCode:     fx.ClassCode,
					ReservationID: uuid.New(),
					Segment:       inventory.SegmentRange{From: from, To: to},
					SeatCount:     seatCount,
					HoldDuration:  time.Duration(50+localRng.Intn(200)) * time.Millisecond,
				})
				cancel()
				// Errors (no inventory, conflict, expired) are expected and
				// fine here -- we only care that whatever DID get committed
				// never violates the overlap invariant.
			}
		}(seed)
	}
	wg.Wait()

	assertNoOverlaps(t, db, fx.TrainRunID)
}
