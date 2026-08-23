// Package idempotency implements the durable, database-backed idempotency
// mechanism described in the brief (§14) and docs/concurrency.md #7.
//
// Semantics:
//   - No row for (user_id, key)            -> caller may proceed; a
//     PROCESSING row is inserted in the SAME transaction as the caller's
//     business logic, so a concurrent duplicate request can never also
//     "see no row" and proceed -- the unique constraint on
//     (user_id, idempotency_key) is what makes this atomic.
//   - Row exists, hash matches, SUCCEEDED    -> return the stored response
//     verbatim; no business logic re-runs.
//   - Row exists, hash matches, PROCESSING   -> another attempt for this
//     exact key is in flight; caller should signal "in progress, retry the
//     read" rather than run business logic concurrently for the same key.
//   - Row exists, hash differs               -> ErrConflict.
//
// Stale-claim reclaim (docs/concurrency.md §11): if a caller crashes
// between claiming a key and completing it, the row would otherwise stay
// PROCESSING forever. Begin's staleAfter parameter bounds how long a
// PROCESSING row is trusted as genuinely in-flight before a fresh caller
// is allowed to reclaim it (see Begin's doc comment). DefaultStaleAfter is
// the recommended value for API callers; Janitor additionally sweeps
// long-completed rows so the table doesn't grow unbounded.
package idempotency

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"time"

	"github.com/google/uuid"
)

// DefaultStaleAfter is how long a PROCESSING idempotency claim is trusted
// before it's considered abandoned (crashed process, never completed) and
// eligible for reclaim by a fresh attempt. Chosen well above any realistic
// allocation-attempt duration (bounded retry with backoff caps at a few
// hundred milliseconds, see allocation.RetryPolicy) so a merely-slow
// in-flight request is never mistaken for an abandoned one.
const DefaultStaleAfter = 30 * time.Second

type Status string

const (
	StatusProcessing Status = "PROCESSING"
	StatusSucceeded  Status = "SUCCEEDED"
	StatusFailed     Status = "FAILED"
)

var (
	// ErrConflict: same (user_id, key), different request_hash.
	ErrConflict = errors.New("idempotency: key reused with a different request")

	// ErrInProgress: same (user_id, key, hash), another attempt is still
	// PROCESSING. Not necessarily an error to the end user -- API layer
	// typically maps this to "202 Accepted, poll again" or a 409 telling
	// the client to retry shortly, never to running business logic again
	// concurrently.
	ErrInProgress = errors.New("idempotency: request already in progress")
)

// HashRequest produces a stable digest of a request body for comparison
// against a stored request_hash. Callers own what they hash (typically the
// canonical JSON of the request DTO); this is just the digest function so
// every caller uses the same algorithm.
func HashRequest(v any) (string, error) {
	b, err := json.Marshal(v)
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:]), nil
}

type Repo struct{}

func NewRepo() *Repo { return &Repo{} }

// Begin attempts to claim (userID, key) for a new attempt with the given
// requestHash, inside the caller's transaction. It returns:
//   - (true, "", nil)               if the caller may proceed (row inserted)
//   - (false, storedResponse, nil)  if status=SUCCEEDED and hash matches
//   - (false, "", ErrInProgress)    if status=PROCESSING and hash matches
//     and the claim has not gone stale (see staleAfter below)
//   - (false, "", ErrConflict)      if hash differs
//
// staleAfter bounds how long a PROCESSING row is trusted as "genuinely in
// flight." If a caller's process crashes between claiming a key (Begin)
// and completing it (Complete), the row would otherwise stay PROCESSING
// forever, permanently blocking that (user, key) pair -- this is the gap
// documented in docs/concurrency.md §11 and on Coordinator's doc comment.
// A PROCESSING row older than staleAfter is treated as abandoned and a
// fresh attempt is allowed, by resetting it in place (same row, so the
// UNIQUE constraint still prevents two callers from both reclaiming it
// concurrently -- only one UPDATE ... WHERE created_at < cutoff actually
// matches and returns a row).
func (r *Repo) Begin(ctx context.Context, tx *sql.Tx, userID uuid.UUID, key, requestHash string, staleAfter time.Duration) (proceed bool, storedResponse []byte, err error) {
	const insert = `
		INSERT INTO idempotency_keys (user_id, idempotency_key, request_hash, status)
		VALUES ($1, $2, $3, 'PROCESSING')
		ON CONFLICT (user_id, idempotency_key) DO NOTHING
		RETURNING id
	`
	var id uuid.UUID
	err = tx.QueryRowContext(ctx, insert, userID, key, requestHash).Scan(&id)
	if err == nil {
		return true, nil, nil // we won the race to create the row
	}
	if err != sql.ErrNoRows {
		return false, nil, err
	}

	// Row already existed -- inspect it.
	const sel = `
		SELECT status, request_hash, response_body, created_at
		FROM idempotency_keys
		WHERE user_id = $1 AND idempotency_key = $2
	`
	var status, storedHash string
	var responseBody sql.NullString
	var createdAt time.Time
	if err := tx.QueryRowContext(ctx, sel, userID, key).Scan(&status, &storedHash, &responseBody, &createdAt); err != nil {
		return false, nil, err
	}
	if storedHash != requestHash {
		return false, nil, ErrConflict
	}
	switch Status(status) {
	case StatusSucceeded:
		if responseBody.Valid {
			return false, []byte(responseBody.String), nil
		}
		return false, nil, nil
	case StatusProcessing:
		if staleAfter > 0 && time.Since(createdAt) > staleAfter {
			// Abandoned claim -- reclaim it for this caller. Reset
			// created_at too, so a THIRD caller racing in right now still
			// sees a fresh PROCESSING row rather than immediately treating
			// it as stale again.
			const reclaim = `
				UPDATE idempotency_keys
				SET status = 'PROCESSING', request_hash = $3, response_code = NULL,
				    response_body = NULL, created_at = now()
				WHERE user_id = $1 AND idempotency_key = $2 AND status = 'PROCESSING' AND created_at = $4
			`
			res, err := tx.ExecContext(ctx, reclaim, userID, key, requestHash, createdAt)
			if err != nil {
				return false, nil, err
			}
			n, err := res.RowsAffected()
			if err != nil {
				return false, nil, err
			}
			if n == 1 {
				return true, nil, nil // we won the reclaim
			}
			// Someone else reclaimed or completed it first between our
			// SELECT and this UPDATE -- treat as still in progress rather
			// than looping; caller retries the read shortly.
			return false, nil, ErrInProgress
		}
		return false, nil, ErrInProgress
	default: // FAILED -- permit a fresh attempt by treating it like a fresh key
		const reset = `
			UPDATE idempotency_keys SET status = 'PROCESSING', response_code = NULL, response_body = NULL, created_at = now()
			WHERE user_id = $1 AND idempotency_key = $2
		`
		if _, err := tx.ExecContext(ctx, reset, userID, key); err != nil {
			return false, nil, err
		}
		return true, nil, nil
	}
}

// Complete marks the idempotency record SUCCEEDED (or FAILED) with the
// response to replay on future retries, in the same transaction as the
// business mutation it protects.
func (r *Repo) Complete(ctx context.Context, tx *sql.Tx, userID uuid.UUID, key string, succeeded bool, responseCode int, responseBody []byte, resourceType string, resourceID uuid.UUID) error {
	status := StatusSucceeded
	if !succeeded {
		status = StatusFailed
	}
	// responseBody is passed as a string, not []byte: database/sql's pq
	// driver encodes []byte as bytea, but the column is jsonb -- sending
	// it as text lets Postgres apply the standard text->jsonb assignment
	// cast.
	const update = `
		UPDATE idempotency_keys
		SET status = $3, response_code = $4, response_body = $5,
		    resource_type = $6, resource_id = $7, expires_at = now() + interval '7 days'
		WHERE user_id = $1 AND idempotency_key = $2
	`
	_, err := tx.ExecContext(ctx, update, userID, key, status, responseCode, string(responseBody), resourceType, resourceID)
	return err
}

// Janitor periodically deletes idempotency_keys rows past their
// expires_at. This is independent of the stale-PROCESSING reclaim in
// Begin (which handles crashed-mid-flight callers immediately, on the
// next legitimate attempt) -- Janitor's only job is bounding table growth
// for rows that completed successfully long ago and are no longer needed
// for replay.
type Janitor struct {
	db        *sql.DB
	batchSize int
}

func NewJanitor(db *sql.DB) *Janitor {
	return &Janitor{db: db, batchSize: 1000}
}

func (j *Janitor) SweepOnce(ctx context.Context) (deleted int, err error) {
	res, err := j.db.ExecContext(ctx, `
		DELETE FROM idempotency_keys
		WHERE id IN (
		    SELECT id FROM idempotency_keys
		    WHERE expires_at IS NOT NULL AND expires_at < now()
		    LIMIT $1
		)
	`, j.batchSize)
	if err != nil {
		return 0, err
	}
	n, err := res.RowsAffected()
	return int(n), err
}
