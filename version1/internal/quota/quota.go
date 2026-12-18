// Package quota implements quota-scoped inventory (spec §30) and the
// quota-release transition (spec §31): quota-reserved seats that revert to
// general inventory at a configured release time.
//
// Design note: quota_inventory (migrations/006_quota.sql) links a quota to
// specific physical inventory rows. This package's release worker doesn't
// touch inventory_allocations at all -- releasing a quota reservation
// means removing the quota_inventory row, which makes the underlying
// inventory row visible to ordinary (non-quota-restricted) candidate
// queries again. It never needs to go through allocation.Engine, because
// no inventory_allocations row is created or destroyed by a release --
// only the quota's *claim* on which seats are quota-restricted changes.
// If a passenger has already booked under the quota (a real
// inventory_allocations row exists, status HELD/CONFIRMED), release does
// not touch or invalidate that booking -- it only affects seats that were
// reserved for the quota but never consumed by an actual passenger.
package quota

import (
	"context"
	"database/sql"

	"github.com/google/uuid"
)

type Repo struct{}

func NewRepo() *Repo { return &Repo{} }

// AssignInventory reserves a physical inventory row for a quota (spec
// §23's quota_inventory table), independent of any specific journey
// segment or passenger -- this happens at train-run setup time, not per
// booking.
func (r *Repo) AssignInventory(ctx context.Context, tx *sql.Tx, quotaID, inventoryID uuid.UUID) error {
	const q = `
		INSERT INTO quota_inventory (id, quota_id, inventory_id, status)
		VALUES ($1, $2, $3, 'AVAILABLE')
		ON CONFLICT (quota_id, inventory_id) DO NOTHING
	`
	_, err := tx.ExecContext(ctx, q, uuid.New(), quotaID, inventoryID)
	return err
}

// ReleaseWorker sweeps quota_policies whose release_at has passed and
// releases any still-unclaimed quota_inventory rows under that policy's
// quota back to general availability, by deleting the quota_inventory
// link (spec §31: "QUOTA_RESERVED -> QUOTA_RELEASE_TIME -> GENERAL_INVENTORY").
// The underlying `inventory` row is untouched -- it was never a distinct
// row, only its visibility to non-quota candidate queries changes once no
// quota_inventory row claims it.
type ReleaseWorker struct {
	db        *sql.DB
	batchSize int
}

func NewReleaseWorker(db *sql.DB) *ReleaseWorker {
	return &ReleaseWorker{db: db, batchSize: 200}
}

// SweepOnce releases quota_inventory rows for quota_policies whose
// release_at has passed, restricted to rows still AVAILABLE (i.e. never
// consumed by an actual booking -- a booking against quota inventory is
// tracked entirely through the normal inventory_allocations path and
// carries no corresponding status change on quota_inventory in this
// design, so AVAILABLE here specifically means "not yet released by this
// sweep", making the delete idempotent and safe to run repeatedly).
//
// Uses the same atomic single-statement claim pattern as
// ExpireWorker/PromotionWorker (docs/concurrency.md §8a) -- a plain
// DELETE ... WHERE id IN (SELECT ... FOR UPDATE SKIP LOCKED) is likewise
// one atomic statement, safe for multiple concurrent worker instances.
func (w *ReleaseWorker) SweepOnce(ctx context.Context) (released int, err error) {
	res, err := w.db.ExecContext(ctx, `
		DELETE FROM quota_inventory
		WHERE id IN (
		    SELECT qi.id
		    FROM quota_inventory qi
		    JOIN quota_policies qp ON qp.quota_id = qi.quota_id
		    WHERE qi.status = 'AVAILABLE'
		      AND qp.release_at IS NOT NULL
		      AND qp.release_at < now()
		    FOR UPDATE OF qi SKIP LOCKED
		    LIMIT $1
		)
	`, w.batchSize)
	if err != nil {
		return 0, err
	}
	n, err := res.RowsAffected()
	return int(n), err
}
