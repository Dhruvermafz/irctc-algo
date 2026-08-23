CREATE TABLE waitlist_entries (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),

    train_run_id UUID NOT NULL REFERENCES train_runs(id),
    reservation_id UUID NOT NULL REFERENCES reservations(id),

    priority INTEGER NOT NULL,
    sequence_no BIGINT NOT NULL,

    status VARCHAR(30) NOT NULL DEFAULT 'WAITING'
        CHECK (status IN ('WAITING','PROCESSING','PROMOTED','EXPIRED','CANCELLED')),

    requested_class VARCHAR(20),

    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT now()
);

-- Ordering is explicit (priority, sequence_no), never physical insertion
-- order, per docs/adr ADR-009.
CREATE INDEX idx_waitlist_run_status_priority
    ON waitlist_entries(train_run_id, status, priority, sequence_no);

CREATE SEQUENCE waitlist_sequence_no;

CREATE TABLE rac_entries (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),

    train_run_id UUID NOT NULL REFERENCES train_runs(id),
    reservation_id UUID NOT NULL REFERENCES reservations(id),

    priority INTEGER NOT NULL,
    sequence_no BIGINT NOT NULL,

    status VARCHAR(30) NOT NULL DEFAULT 'ACTIVE'
        CHECK (status IN ('ACTIVE','PROCESSING','PROMOTED','CANCELLED','EXPIRED')),

    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE INDEX idx_rac_run_status_priority
    ON rac_entries(train_run_id, status, priority, sequence_no);

CREATE SEQUENCE rac_sequence_no;
