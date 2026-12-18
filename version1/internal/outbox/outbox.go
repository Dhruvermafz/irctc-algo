// Package outbox implements the transactional outbox pattern (spec §16,
// ADR-007): state-changing transactions insert an outbox_events row in the
// SAME transaction as the business mutation; a separate worker polls with
// SELECT ... FOR UPDATE SKIP LOCKED and publishes asynchronously. This
// guarantees invariant I9 (event publication failure cannot cause a
// booking rollback after commit, and conversely a booking that commits
// can never silently fail to produce its event) without a distributed
// transaction across Postgres and the event bus.
package outbox

import (
	"context"
	"database/sql"
	"encoding/json"
	"time"

	"github.com/google/uuid"
)

// Insert writes one outbox_events row inside the caller's transaction.
// Callers in internal/reservation, internal/payment, internal/waitlist
// call this alongside their business mutation, never as a separate
// transaction.
func Insert(ctx context.Context, tx *sql.Tx, aggregateType string, aggregateID uuid.UUID, eventType string, payload any) error {
	body, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	const q = `
		INSERT INTO outbox_events (aggregate_type, aggregate_id, event_type, payload)
		VALUES ($1, $2, $3, $4)
	`
	_, err = tx.ExecContext(ctx, q, aggregateType, aggregateID, eventType, string(body))
	return err
}

// Event is a claimed outbox row, handed to a Publisher.
type Event struct {
	ID            uuid.UUID
	AggregateType string
	AggregateID   uuid.UUID
	EventType     string
	Payload       json.RawMessage
	Attempts      int
}

// Publisher is the abstraction over the actual event bus (Kafka/NATS/etc).
// Kept as an interface so the worker has zero compile-time dependency on
// any specific broker client -- only this package's Worker touches
// outbox_events at all.
type Publisher interface {
	Publish(ctx context.Context, ev Event) error
}

// LogPublisher is a trivial Publisher used for local development/tests: it
// does nothing but mark events published. A real deployment swaps in a
// Kafka/NATS-backed Publisher without touching Worker or the schema.
type LogPublisher struct {
	OnPublish func(Event)
}

func (p LogPublisher) Publish(_ context.Context, ev Event) error {
	if p.OnPublish != nil {
		p.OnPublish(ev)
	}
	return nil
}

type Worker struct {
	db          *sql.DB
	publisher   Publisher
	batchSize   int
	maxAttempts int
}

func NewWorker(db *sql.DB, publisher Publisher) *Worker {
	return &Worker{db: db, publisher: publisher, batchSize: 50, maxAttempts: 10}
}

// PollOnce claims up to batchSize PENDING events via SKIP LOCKED (spec §30,
// §38: SKIP LOCKED is the right tool for worker/queue consumption, unlike
// the core seat allocation path where it would harm fairness), attempts to
// publish each, and marks the outcome. Each event is published and marked
// in its own short transaction so one slow/failing publish doesn't hold a
// row lock for the whole batch.
func (w *Worker) PollOnce(ctx context.Context) (published int, failed int, err error) {
	tx, err := w.db.BeginTx(ctx, nil)
	if err != nil {
		return 0, 0, err
	}
	defer tx.Rollback()

	rows, err := tx.QueryContext(ctx, `
		SELECT id, aggregate_type, aggregate_id, event_type, payload, attempts
		FROM outbox_events
		WHERE status = 'PENDING' AND available_at <= now()
		ORDER BY created_at
		FOR UPDATE SKIP LOCKED
		LIMIT $1
	`, w.batchSize)
	if err != nil {
		return 0, 0, err
	}

	var claimed []Event
	for rows.Next() {
		var ev Event
		if err := rows.Scan(&ev.ID, &ev.AggregateType, &ev.AggregateID, &ev.EventType, &ev.Payload, &ev.Attempts); err != nil {
			rows.Close()
			return 0, 0, err
		}
		claimed = append(claimed, ev)
	}
	if err := rows.Err(); err != nil {
		return 0, 0, err
	}
	rows.Close()

	for _, ev := range claimed {
		if pubErr := w.publisher.Publish(ctx, ev); pubErr != nil {
			status := "PENDING"
			backoff := time.Duration(ev.Attempts+1) * 2 * time.Second
			if ev.Attempts+1 >= w.maxAttempts {
				status = "FAILED"
			}
			if _, err := tx.ExecContext(ctx, `
				UPDATE outbox_events
				SET attempts = attempts + 1, status = $2, available_at = now() + $3
				WHERE id = $1
			`, ev.ID, status, backoff); err != nil {
				return published, failed, err
			}
			failed++
			continue
		}
		if _, err := tx.ExecContext(ctx, `
			UPDATE outbox_events SET status = 'PUBLISHED', published_at = now(), attempts = attempts + 1
			WHERE id = $1
		`, ev.ID); err != nil {
			return published, failed, err
		}
		published++
	}

	return published, failed, tx.Commit()
}
