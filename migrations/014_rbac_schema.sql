-- RBAC schema (RBAC spec, this project's docs/adr addendum). Builds on the
-- existing `users`/`api_tokens` tables from migrations/012_auth.sql --
-- authentication (who are you) is unchanged; this migration adds
-- authorization (what can you do) as its own domain, per the layering:
--
--   Authentication -> RBAC -> Resource Authorization -> Domain Service
--
-- users.role (the single CHECK-constrained column from 012) remains as a
-- convenience "primary role" label used at account-creation time and for
-- simple display purposes. It is explicitly NOT the authorization
-- mechanism anymore: internal/rbac.Authorizer resolves effective
-- permissions via user_roles -> role_permissions -> permissions, not by
-- reading this column. Widened here to include the two new system roles.
ALTER TABLE users DROP CONSTRAINT users_role_check;
ALTER TABLE users
    ADD CONSTRAINT users_role_check
    CHECK (role IN ('CUSTOMER', 'STAFF', 'ADMIN', 'SUPER_ADMIN'));

-- roles: persistent, administrable entities. is_system=true marks the four
-- built-in roles (spec §10: "system roles must be protected from arbitrary
-- modification"); rank is used ONLY for the privilege-escalation policy in
-- internal/rbac (an actor may only grant/revoke roles with rank strictly
-- less than the highest rank among their own roles) -- rank is NOT
-- permission inheritance (spec §7: keep hierarchy and permission grants
-- conceptually separate). See internal/rbac/policy.go for exactly how
-- rank is used.
CREATE TABLE roles (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),

    code VARCHAR(50) NOT NULL UNIQUE,
    name TEXT NOT NULL,
    description TEXT,

    rank INTEGER NOT NULL,
    is_system BOOLEAN NOT NULL DEFAULT FALSE,

    status VARCHAR(20) NOT NULL DEFAULT 'ACTIVE'
        CHECK (status IN ('ACTIVE', 'INACTIVE')),

    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT now()
);

-- permissions: atomic <resource>:<action> capabilities (spec §4). Also
-- persistent/administrable, though in practice this project's permission
-- set is fixed application code (spec §4: "do not create hundreds of
-- meaningless permissions") -- seeded once, not created through the admin
-- API in this phase.
CREATE TABLE permissions (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),

    code VARCHAR(100) NOT NULL UNIQUE,
    description TEXT,

    created_at TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE TABLE role_permissions (
    role_id UUID NOT NULL REFERENCES roles(id),
    permission_id UUID NOT NULL REFERENCES permissions(id),

    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),

    PRIMARY KEY (role_id, permission_id)
);

-- user_roles: a user may have multiple roles (spec §6). The composite
-- primary key is the concurrency-safety mechanism spec §22 asks for:
-- concurrent "assign role" attempts for the same (user, role) pair can
-- never create duplicate assignments -- the second INSERT simply
-- conflicts, handled via ON CONFLICT DO NOTHING in
-- internal/rbac.Repo.AssignRole, so "assign a role the user already has"
-- is idempotent rather than an error.
CREATE TABLE user_roles (
    user_id UUID NOT NULL REFERENCES users(id),
    role_id UUID NOT NULL REFERENCES roles(id),

    granted_by UUID REFERENCES users(id),
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),

    PRIMARY KEY (user_id, role_id)
);

CREATE INDEX idx_user_roles_user ON user_roles(user_id);
CREATE INDEX idx_role_permissions_role ON role_permissions(role_id);
