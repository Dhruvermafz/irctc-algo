CREATE TABLE quotas (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),

    code VARCHAR(30) NOT NULL UNIQUE,
    name TEXT NOT NULL,
    priority INTEGER NOT NULL,
    active BOOLEAN NOT NULL DEFAULT TRUE,

    created_at TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE TABLE quota_policies (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),

    quota_id UUID NOT NULL REFERENCES quotas(id),
    train_run_id UUID REFERENCES train_runs(id),
    class_code VARCHAR(20),

    allocation_limit INTEGER,
    release_at TIMESTAMPTZ,

    policy JSONB NOT NULL DEFAULT '{}',

    created_at TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE TABLE quota_inventory (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),

    quota_id UUID NOT NULL REFERENCES quotas(id),
    inventory_id UUID NOT NULL REFERENCES inventory(id),

    status VARCHAR(30) NOT NULL DEFAULT 'AVAILABLE',

    UNIQUE(quota_id, inventory_id)
);
