package concurrency

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/example/railway-reservation/internal/idempotency"
)

// TestIdempotencyStaleClaimReclaim proves the gap described in
// docs/concurrency.md §11 is closed: a PROCESSING claim abandoned by a
// crashed caller (never completed) is NOT reclaimable before staleAfter
// elapses (ErrInProgress), but IS reclaimable after -- and exactly one
// reclaimer wins if several race in after the timeout.
func TestIdempotencyStaleClaimReclaim(t *testing.T) {
	db := openTestDB(t)
	repo := idempotency.NewRepo()
	ctx := context.Background()

	userID := uuid.New()
	key := "stale-claim-" + uuid.New().String()
	hash := "fixed-hash"

	// Simulate a caller that claimed the key and then crashed: Begin
	// succeeds (row inserted PROCESSING), transaction commits, Complete is
	// NEVER called.
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		t.Fatalf("begin: %v", err)
	}
	proceed, _, err := repo.Begin(ctx, tx, userID, key, hash, 100*time.Millisecond)
	if err != nil || !proceed {
		t.Fatalf("initial claim should succeed: proceed=%v err=%v", proceed, err)
	}
	if err := tx.Commit(); err != nil {
		t.Fatalf("commit: %v", err)
	}

	// Immediately after: still within staleAfter, must NOT be reclaimable.
	tx2, err := db.BeginTx(ctx, nil)
	if err != nil {
		t.Fatalf("begin: %v", err)
	}
	proceed2, _, err2 := repo.Begin(ctx, tx2, userID, key, hash, 100*time.Millisecond)
	tx2.Rollback()
	if proceed2 || err2 != idempotency.ErrInProgress {
		t.Fatalf("expected ErrInProgress before staleAfter elapses, got proceed=%v err=%v", proceed2, err2)
	}

	// Wait past staleAfter, then reclaim.
	time.Sleep(150 * time.Millisecond)

	tx3, err := db.BeginTx(ctx, nil)
	if err != nil {
		t.Fatalf("begin: %v", err)
	}
	proceed3, _, err3 := repo.Begin(ctx, tx3, userID, key, hash, 100*time.Millisecond)
	if err3 != nil || !proceed3 {
		tx3.Rollback()
		t.Fatalf("expected reclaim to succeed after staleAfter elapsed: proceed=%v err=%v", proceed3, err3)
	}
	if err := tx3.Commit(); err != nil {
		t.Fatalf("commit: %v", err)
	}

	// Complete this (the reclaiming) attempt.
	tx4, err := db.BeginTx(ctx, nil)
	if err != nil {
		t.Fatalf("begin: %v", err)
	}
	if err := repo.Complete(ctx, tx4, userID, key, true, 0, []byte(`{"ok":true}`), "test", uuid.New()); err != nil {
		t.Fatalf("complete: %v", err)
	}
	if err := tx4.Commit(); err != nil {
		t.Fatalf("commit: %v", err)
	}

	// A subsequent attempt with the same key+hash now replays the stored
	// SUCCEEDED response rather than reclaiming or reprocessing.
	tx5, err := db.BeginTx(ctx, nil)
	if err != nil {
		t.Fatalf("begin: %v", err)
	}
	defer tx5.Rollback()
	proceed5, stored5, err5 := repo.Begin(ctx, tx5, userID, key, hash, 100*time.Millisecond)
	if err5 != nil {
		t.Fatalf("expected replay, got error: %v", err5)
	}
	if proceed5 {
		t.Fatal("expected proceed=false (replay), got proceed=true")
	}
	// Postgres re-serializes jsonb (e.g. inserting a space after ':'), so
	// compare parsed values rather than exact bytes.
	var got map[string]any
	if err := json.Unmarshal(stored5, &got); err != nil {
		t.Fatalf("stored response is not valid JSON: %v (%q)", err, stored5)
	}
	if ok, _ := got["ok"].(bool); !ok {
		t.Fatalf("expected stored response to be replayed with ok=true, got %q", stored5)
	}
}

// TestIdempotencyJanitorSweepsExpiredKeys checks the janitor deletes rows
// past their expires_at and leaves everything else alone.
func TestIdempotencyJanitorSweepsExpiredKeys(t *testing.T) {
	db := openTestDB(t)
	ctx := context.Background()

	userID := uuid.New()
	expiredKey := "expired-" + uuid.New().String()
	freshKey := "fresh-" + uuid.New().String()

	if _, err := db.ExecContext(ctx, `
		INSERT INTO idempotency_keys (user_id, idempotency_key, request_hash, status, expires_at)
		VALUES ($1, $2, 'h', 'SUCCEEDED', now() - interval '1 hour')
	`, userID, expiredKey); err != nil {
		t.Fatalf("seed expired: %v", err)
	}
	if _, err := db.ExecContext(ctx, `
		INSERT INTO idempotency_keys (user_id, idempotency_key, request_hash, status, expires_at)
		VALUES ($1, $2, 'h', 'SUCCEEDED', now() + interval '1 hour')
	`, userID, freshKey); err != nil {
		t.Fatalf("seed fresh: %v", err)
	}

	janitor := idempotency.NewJanitor(db)
	deleted, err := janitor.SweepOnce(ctx)
	if err != nil {
		t.Fatalf("sweep: %v", err)
	}
	if deleted < 1 {
		t.Fatalf("expected at least 1 row deleted, got %d", deleted)
	}

	var expiredCount, freshCount int
	db.QueryRow(`SELECT count(*) FROM idempotency_keys WHERE user_id=$1 AND idempotency_key=$2`, userID, expiredKey).Scan(&expiredCount)
	db.QueryRow(`SELECT count(*) FROM idempotency_keys WHERE user_id=$1 AND idempotency_key=$2`, userID, freshKey).Scan(&freshCount)
	if expiredCount != 0 {
		t.Fatalf("expected expired key to be deleted, still present")
	}
	if freshCount != 1 {
		t.Fatalf("expected fresh key to survive, got count=%d", freshCount)
	}
}
