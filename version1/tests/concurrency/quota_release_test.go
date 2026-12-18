package concurrency

import (
	"context"
	"testing"

	"github.com/google/uuid"

	"github.com/example/railway-reservation/internal/quota"
)

// TestQuotaReleaseWorker proves spec §31: quota_inventory rows under a
// policy whose release_at has passed are released (deleted) back to
// general availability, while rows under a policy that hasn't reached its
// release time yet, and rows under any policy that were already claimed
// (status != AVAILABLE), are left untouched.
func TestQuotaReleaseWorker(t *testing.T) {
	db := openTestDB(t)
	fx := seedTrainRun(t, db, 5)
	ctx := context.Background()

	quotaExpired := uuid.New()
	quotaFuture := uuid.New()

	if _, err := db.ExecContext(ctx, `INSERT INTO quotas (id, code, name, priority) VALUES ($1,$2,'Ladies Quota',1)`,
		quotaExpired, "LADIES-"+uuid.New().String()[:8]); err != nil {
		t.Fatalf("insert quota: %v", err)
	}
	if _, err := db.ExecContext(ctx, `INSERT INTO quotas (id, code, name, priority) VALUES ($1,$2,'Tatkal Quota',2)`,
		quotaFuture, "TATKAL-"+uuid.New().String()[:8]); err != nil {
		t.Fatalf("insert quota: %v", err)
	}

	if _, err := db.ExecContext(ctx, `
		INSERT INTO quota_policies (id, quota_id, train_run_id, release_at)
		VALUES ($1, $2, $3, now() - interval '1 hour')
	`, uuid.New(), quotaExpired, fx.TrainRunID); err != nil {
		t.Fatalf("insert expired policy: %v", err)
	}
	if _, err := db.ExecContext(ctx, `
		INSERT INTO quota_policies (id, quota_id, train_run_id, release_at)
		VALUES ($1, $2, $3, now() + interval '1 hour')
	`, uuid.New(), quotaFuture, fx.TrainRunID); err != nil {
		t.Fatalf("insert future policy: %v", err)
	}

	repo := quota.NewRepo()

	// Get real inventory rows to assign.
	rows, err := db.QueryContext(ctx, `SELECT id FROM inventory WHERE train_run_id = $1 ORDER BY seat_position LIMIT 3`, fx.TrainRunID)
	if err != nil {
		t.Fatalf("query inventory: %v", err)
	}
	var invIDs []uuid.UUID
	for rows.Next() {
		var id uuid.UUID
		if err := rows.Scan(&id); err != nil {
			t.Fatal(err)
		}
		invIDs = append(invIDs, id)
	}
	rows.Close()
	if len(invIDs) < 3 {
		t.Fatalf("expected at least 3 inventory rows, got %d", len(invIDs))
	}

	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		t.Fatalf("begin: %v", err)
	}
	// invIDs[0] under the EXPIRED policy -- should be released.
	if err := repo.AssignInventory(ctx, tx, quotaExpired, invIDs[0]); err != nil {
		t.Fatalf("assign expired: %v", err)
	}
	// invIDs[1] under the FUTURE policy -- should NOT be released yet.
	if err := repo.AssignInventory(ctx, tx, quotaFuture, invIDs[1]); err != nil {
		t.Fatalf("assign future: %v", err)
	}
	if err := tx.Commit(); err != nil {
		t.Fatalf("commit: %v", err)
	}

	// invIDs[2] under the EXPIRED policy but already CLAIMED -- should NOT
	// be released by this sweep (only AVAILABLE rows are eligible).
	if _, err := db.ExecContext(ctx, `
		INSERT INTO quota_inventory (id, quota_id, inventory_id, status) VALUES ($1,$2,$3,'CLAIMED')
	`, uuid.New(), quotaExpired, invIDs[2]); err != nil {
		t.Fatalf("insert claimed: %v", err)
	}

	worker := quota.NewReleaseWorker(db)
	released, err := worker.SweepOnce(ctx)
	if err != nil {
		t.Fatalf("sweep: %v", err)
	}
	if released != 1 {
		t.Fatalf("expected exactly 1 row released, got %d", released)
	}

	var count0, count1, count2 int
	db.QueryRow(`SELECT count(*) FROM quota_inventory WHERE inventory_id=$1`, invIDs[0]).Scan(&count0)
	db.QueryRow(`SELECT count(*) FROM quota_inventory WHERE inventory_id=$1`, invIDs[1]).Scan(&count1)
	db.QueryRow(`SELECT count(*) FROM quota_inventory WHERE inventory_id=$1`, invIDs[2]).Scan(&count2)

	if count0 != 0 {
		t.Fatalf("expected invIDs[0] (expired, available) to be released, still present")
	}
	if count1 != 1 {
		t.Fatalf("expected invIDs[1] (future policy) to remain, got count=%d", count1)
	}
	if count2 != 1 {
		t.Fatalf("expected invIDs[2] (expired but already claimed) to remain, got count=%d", count2)
	}

	// Running the sweep again must be a no-op (idempotent).
	released2, err := worker.SweepOnce(ctx)
	if err != nil {
		t.Fatalf("second sweep: %v", err)
	}
	if released2 != 0 {
		t.Fatalf("expected second sweep to release 0 rows, got %d", released2)
	}
}
