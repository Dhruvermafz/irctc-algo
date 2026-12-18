-- Minimal auth schema (spec §40: "implement User, Role, Session/token,
-- Authorization but do not allow auth complexity to dominate the
-- project"). Deliberately simple: bearer tokens hashed at rest, no roles
-- table yet (a single `role` column is enough for the one authorization
-- check this phase needs -- see internal/auth).
CREATE TABLE users (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),

    email TEXT NOT NULL UNIQUE,
    role VARCHAR(30) NOT NULL DEFAULT 'CUSTOMER'
        CHECK (role IN ('CUSTOMER', 'ADMIN')),

    created_at TIMESTAMPTZ NOT NULL DEFAULT now()
);

-- Tokens are stored as a SHA-256 hash, never the plaintext value -- the
-- plaintext is only ever returned once, at issuance time, to the caller.
CREATE TABLE api_tokens (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),

    user_id UUID NOT NULL REFERENCES users(id),
    token_hash TEXT NOT NULL UNIQUE,

    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    expires_at TIMESTAMPTZ,
    revoked_at TIMESTAMPTZ
);

CREATE INDEX idx_api_tokens_user ON api_tokens(user_id);
