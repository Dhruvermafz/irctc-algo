CREATE TABLE stations (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    code VARCHAR(10) NOT NULL UNIQUE,
    name TEXT NOT NULL,
    timezone TEXT NOT NULL DEFAULT 'Asia/Kolkata',

    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE TABLE trains (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),

    train_number VARCHAR(20) NOT NULL UNIQUE,
    name TEXT NOT NULL,

    active BOOLEAN NOT NULL DEFAULT TRUE,

    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE TABLE train_routes (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),

    train_id UUID NOT NULL REFERENCES trains(id),

    version INTEGER NOT NULL DEFAULT 1,
    active BOOLEAN NOT NULL DEFAULT TRUE,

    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),

    UNIQUE(train_id, version)
);

CREATE TABLE route_stations (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),

    train_route_id UUID NOT NULL REFERENCES train_routes(id),
    station_id UUID NOT NULL REFERENCES stations(id),

    sequence_no INTEGER NOT NULL,

    arrival_offset_seconds INTEGER,
    departure_offset_seconds INTEGER,

    UNIQUE(train_route_id, sequence_no),
    UNIQUE(train_route_id, station_id)
);

-- Operational instance of a train on a specific service date.
-- Inventory is always scoped to a train_run, never to a bare train.
CREATE TABLE train_runs (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),

    train_id UUID NOT NULL REFERENCES trains(id),
    train_route_id UUID NOT NULL REFERENCES train_routes(id),

    service_date DATE NOT NULL,

    status VARCHAR(30) NOT NULL DEFAULT 'SCHEDULED'
        CHECK (status IN (
            'SCHEDULED','OPEN','BOARDING','IN_PROGRESS','COMPLETED','CANCELLED'
        )),

    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT now(),

    UNIQUE(train_id, service_date)
);

CREATE INDEX idx_train_runs_train_date ON train_runs(train_id, service_date);

-- One row per atomic hop between adjacent stops on a given train run.
-- sequence_no is the "segment index" referenced by inventory_allocations
-- as an INT4RANGE, e.g. journey A(0)->C(2) occupies range [0,2).
CREATE TABLE route_segments (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),

    train_run_id UUID NOT NULL REFERENCES train_runs(id),

    from_station_id UUID NOT NULL REFERENCES stations(id),
    to_station_id UUID NOT NULL REFERENCES stations(id),

    sequence_no INTEGER NOT NULL,

    UNIQUE(train_run_id, sequence_no)
);

CREATE INDEX idx_route_segments_run ON route_segments(train_run_id, sequence_no);
