-- inventory: physical seat belonging to a specific train run.
-- Deliberately has NO 'booked' boolean -- availability is always derived
-- from inventory_allocations, because one physical seat can be legitimately
-- occupied by different passengers on different, non-overlapping segments.
CREATE TABLE inventory (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),

    train_run_id UUID NOT NULL REFERENCES train_runs(id),
    coach_seat_id UUID NOT NULL REFERENCES coach_seats(id),

    status VARCHAR(30) NOT NULL DEFAULT 'AVAILABLE'
        CHECK (status IN ('AVAILABLE','BLOCKED','OUT_OF_SERVICE')),

    -- Denormalized for lock-ordering and candidate queries without a join;
    -- kept in sync at insert time (immutable thereafter, since a seat's
    -- physical position doesn't change within a train run's lifecycle).
    seat_position INTEGER NOT NULL,

    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),

    UNIQUE(train_run_id, coach_seat_id)
);

CREATE INDEX idx_inventory_run_position ON inventory(train_run_id, seat_position);

-- The single most important table in the system.
--
-- segment_range is a half-open INT4RANGE [from_segment_no, to_segment_no)
-- over route_segments.sequence_no. Two active (HELD/CONFIRMED) allocations
-- for the SAME inventory row are permitted only if their segment_range
-- values do NOT overlap. This is not just checked in application code --
-- it is a database-enforced invariant via the exclusion constraint below,
-- so it holds even under concurrent transactions and even if application
-- logic has a bug (see docs/architecture.md #2 and #34-35 of the brief).
CREATE TABLE inventory_allocations (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),

    inventory_id UUID NOT NULL REFERENCES inventory(id),
    reservation_id UUID NOT NULL,

    segment_range INT4RANGE NOT NULL,

    status VARCHAR(30) NOT NULL
        CHECK (status IN ('HELD','CONFIRMED','RELEASED','EXPIRED','CANCELLED')),

    allocation_type VARCHAR(30) NOT NULL DEFAULT 'REGULAR'
        CHECK (allocation_type IN ('REGULAR','RAC','QUOTA','WAITLIST_PROMOTION')),

    hold_expires_at TIMESTAMPTZ,

    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT now(),

    CHECK (lower(segment_range) < upper(segment_range))
);

-- THE core physical inventory invariant (D3 / I1):
-- for one physical inventory item, no two active allocations may occupy
-- overlapping journey segments.
ALTER TABLE inventory_allocations
    ADD CONSTRAINT excl_inventory_allocations_no_overlap
    EXCLUDE USING gist (
        inventory_id WITH =,
        segment_range WITH &&
    )
    WHERE (status IN ('HELD', 'CONFIRMED'));

CREATE INDEX idx_inventory_allocations_inventory_status
    ON inventory_allocations(inventory_id, status);

CREATE INDEX idx_inventory_allocations_reservation
    ON inventory_allocations(reservation_id);

-- Supports lazy + active expiration scans (see docs/concurrency.md #8):
-- a partial index over only currently-HELD rows keeps the expiry sweep
-- cheap regardless of how many CONFIRMED/CANCELLED rows have accumulated.
CREATE INDEX idx_inventory_allocations_held_expiry
    ON inventory_allocations(hold_expires_at)
    WHERE status = 'HELD';
