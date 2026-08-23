// Package txutil makes transaction boundaries explicit at every call site
// (spec §51: "For every function that mutates reservation inventory, I
// should be able to answer: where does the transaction begin/commit/roll
// back"). WithTx is the ONLY way code in this project opens a transaction
// against reservation inventory, so that boundary is always in exactly one
// place per operation and never implicit.
package txutil

import (
	"context"
	"database/sql"
	"fmt"
)

// WithTx runs fn inside a new transaction. On success, commits. On any
// error returned by fn (or a panic), rolls back. It never performs network
// I/O other than the database calls fn itself makes -- callers must not
// call out to payment providers, Kafka, or Redis from inside fn (see
// docs/architecture.md §8: "external systems must never hold database
// locks").
func WithTx(ctx context.Context, db *sql.DB, fn func(tx *sql.Tx) error) (err error) {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("txutil: begin: %w", err)
	}

	defer func() {
		if p := recover(); p != nil {
			_ = tx.Rollback()
			panic(p)
		}
	}()

	if err = fn(tx); err != nil {
		if rbErr := tx.Rollback(); rbErr != nil {
			return fmt.Errorf("%w (rollback also failed: %v)", err, rbErr)
		}
		return err
	}

	if err = tx.Commit(); err != nil {
		return fmt.Errorf("txutil: commit: %w", err)
	}
	return nil
}
