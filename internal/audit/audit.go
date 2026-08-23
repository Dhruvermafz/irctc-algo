// Package audit provides one shared helper for writing to the
// audit_events table (migrations/009_infrastructure.sql), which already
// existed before RBAC and is reused here rather than duplicated (spec's
// general instruction to inspect and reuse existing conventions).
// Audit events are append-only and are never the mechanism by which an
// authorization decision is made -- they are a record of decisions
// already made elsewhere (rbac.Authorizer, reservation.Coordinator, etc).
package audit

import (
	"context"
	"database/sql"
	"encoding/json"
	"log/slog"

	"github.com/google/uuid"
)

type Event struct {
	AggregateType string
	AggregateID   uuid.UUID
	EventType     string
	ActorType     string
	ActorID       uuid.UUID
	Metadata      map[string]any
}

// Record inserts an audit event outside any caller-visible transaction by
// default (best-effort, fire-and-forget from the caller's point of view)
// UNLESS RecordTx is used instead. Failures are logged, not propagated --
// an audit-logging failure must never cause an otherwise-successful
// authorization decision or business operation to fail (the audit trail
// is important for investigation, but is not itself a correctness
// dependency of the system it's observing).
func Record(ctx context.Context, db *sql.DB, ev Event) {
	meta, err := json.Marshal(ev.Metadata)
	if err != nil {
		slog.Error("audit: failed to marshal metadata", "error", err)
		return
	}
	_, err = db.ExecContext(ctx, `
		INSERT INTO audit_events (id, aggregate_type, aggregate_id, event_type, actor_type, actor_id, metadata)
		VALUES ($1,$2,$3,$4,$5,$6,$7)
	`, uuid.New(), ev.AggregateType, ev.AggregateID, ev.EventType, ev.ActorType, nullableUUID(ev.ActorID), string(meta))
	if err != nil {
		slog.Error("audit: failed to record event", "event_type", ev.EventType, "error", err)
	}
}

// RecordTx is the transactional counterpart, used when the audit event
// must commit atomically with the business mutation it documents (spec
// §19: role/permission mutations are transactional, and their audit
// events follow the existing transactional-outbox-adjacent convention of
// being written in the same transaction as the mutation itself).
func RecordTx(ctx context.Context, tx *sql.Tx, ev Event) error {
	meta, err := json.Marshal(ev.Metadata)
	if err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, `
		INSERT INTO audit_events (id, aggregate_type, aggregate_id, event_type, actor_type, actor_id, metadata)
		VALUES ($1,$2,$3,$4,$5,$6,$7)
	`, uuid.New(), ev.AggregateType, ev.AggregateID, ev.EventType, ev.ActorType, nullableUUID(ev.ActorID), string(meta))
	return err
}

func nullableUUID(id uuid.UUID) any {
	if id == uuid.Nil {
		return nil
	}
	return id
}
