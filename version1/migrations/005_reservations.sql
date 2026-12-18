CREATE TABLE reservations (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),

    pnr VARCHAR(20) UNIQUE,

    user_id UUID,

    train_run_id UUID NOT NULL REFERENCES train_runs(id),

    from_station_id UUID NOT NULL REFERENCES stations(id),
    to_station_id UUID NOT NULL REFERENCES stations(id),

    -- segment_no bounds redundantly capture the requested journey as
    -- [from_segment_no, to_segment_no) so the coordinator doesn't need to
    -- re-derive it from station IDs on every subsequent state transition.
    from_segment_no INTEGER NOT NULL,
    to_segment_no INTEGER NOT NULL,

    status VARCHAR(30) NOT NULL DEFAULT 'CREATED'
        CHECK (status IN (
            'CREATED','HELD','PAYMENT_PENDING','CONFIRMED',
            'CANCELLED','EXPIRED','FAILED'
        )),

    quota_code VARCHAR(30),

    passenger_count INTEGER NOT NULL CHECK (passenger_count > 0),

    hold_expires_at TIMESTAMPTZ,

    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT now(),

    CHECK (to_segment_no > from_segment_no)
);

CREATE INDEX idx_reservations_train_run_status ON reservations(train_run_id, status);
CREATE INDEX idx_reservations_user ON reservations(user_id);

CREATE TABLE reservation_passengers (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),

    reservation_id UUID NOT NULL REFERENCES reservations(id) ON DELETE CASCADE,

    passenger_index INTEGER NOT NULL,

    name TEXT NOT NULL,
    age INTEGER,
    gender VARCHAR(20),

    berth_preference VARCHAR(30),
    coach_preference VARCHAR(30),

    metadata JSONB NOT NULL DEFAULT '{}',

    UNIQUE(reservation_id, passenger_index)
);

CREATE TABLE reservation_allocations (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),

    reservation_id UUID NOT NULL REFERENCES reservations(id),
    passenger_id UUID NOT NULL REFERENCES reservation_passengers(id),
    inventory_allocation_id UUID NOT NULL REFERENCES inventory_allocations(id),

    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),

    -- D6: a passenger cannot have two active seat allocations for the same
    -- reservation; an inventory_allocation row belongs to exactly one
    -- passenger.
    UNIQUE(passenger_id),
    UNIQUE(inventory_allocation_id)
);

CREATE TABLE reservation_holds (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),

    reservation_id UUID NOT NULL REFERENCES reservations(id),

    -- PROCESSING is a transient marker used only by
    -- reservation.ExpireWorker.SweepOnce's atomic claim step (see
    -- internal/reservation/expire.go) -- it is set and then immediately
    -- replaced by EXPIRED/CONVERTED/CANCELLED within the same worker
    -- iteration, never left as a resting state.
    status VARCHAR(30) NOT NULL
        CHECK (status IN ('ACTIVE','PROCESSING','CONVERTED','EXPIRED','CANCELLED')),

    expires_at TIMESTAMPTZ NOT NULL,

    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    released_at TIMESTAMPTZ
);

CREATE INDEX idx_reservation_holds_reservation ON reservation_holds(reservation_id);
