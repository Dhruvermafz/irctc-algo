CREATE TABLE coaches (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),

    train_id UUID NOT NULL REFERENCES trains(id),

    coach_code VARCHAR(20) NOT NULL,
    coach_type VARCHAR(30) NOT NULL,
    class_code VARCHAR(20) NOT NULL,

    position INTEGER NOT NULL,

    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),

    UNIQUE(train_id, coach_code)
);

CREATE TABLE coach_seats (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),

    coach_id UUID NOT NULL REFERENCES coaches(id),

    seat_number VARCHAR(20) NOT NULL,
    berth_type VARCHAR(30)
        CHECK (berth_type IN (
            'LOWER','MIDDLE','UPPER','SIDE_LOWER','SIDE_UPPER','CHAIR','UNKNOWN'
        )),
    seat_type VARCHAR(30),

    -- position gives a stable, deterministic ordering within a coach; it is
    -- part of the canonical lock-ordering key together with train_run_id
    -- (see docs/concurrency.md #2).
    position INTEGER NOT NULL,

    metadata JSONB NOT NULL DEFAULT '{}',

    UNIQUE(coach_id, seat_number)
);

CREATE INDEX idx_coach_seats_coach_position ON coach_seats(coach_id, position);
