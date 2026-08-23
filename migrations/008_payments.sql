CREATE TABLE payment_intents (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),

    reservation_id UUID NOT NULL REFERENCES reservations(id),

    provider VARCHAR(50) NOT NULL,
    provider_reference TEXT,

    amount_minor BIGINT NOT NULL,
    currency CHAR(3) NOT NULL,

    status VARCHAR(30) NOT NULL
        CHECK (status IN ('CREATED','PENDING','SUCCEEDED','FAILED','CANCELLED','REFUNDED')),

    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE INDEX idx_payment_intents_reservation ON payment_intents(reservation_id);

CREATE TABLE payment_events (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),

    payment_intent_id UUID NOT NULL REFERENCES payment_intents(id),

    provider_event_id TEXT NOT NULL,
    event_type VARCHAR(50) NOT NULL,
    payload JSONB NOT NULL,

    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),

    -- Makes webhook processing idempotent: a duplicate delivery of the same
    -- provider_event_id cannot be inserted twice.
    UNIQUE(provider_event_id)
);
