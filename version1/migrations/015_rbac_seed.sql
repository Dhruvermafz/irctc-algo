-- Seeds the four system roles (spec §3) and the permission set derived
-- from this project's actual routes/domain (spec §4: "must be derived
-- from the existing application routes and domain," not invented
-- wholesale). Ranks are relative, used only by the escalation policy in
-- internal/rbac/policy.go -- see migrations/014's comment on `roles.rank`.

INSERT INTO roles (code, name, description, rank, is_system) VALUES
    ('CUSTOMER',    'Customer',    'A rider booking their own travel.',                 10, TRUE),
    ('STAFF',       'Staff',       'Front-line operations staff.',                      20, TRUE),
    ('ADMIN',       'Admin',       'Organization administrator.',                       30, TRUE),
    ('SUPER_ADMIN', 'Super Admin', 'Full system authority, including RBAC itself.',      40, TRUE);

INSERT INTO permissions (code, description) VALUES
    ('reservation:create',  'Create a reservation for oneself.'),
    ('reservation:view',    'View a reservation one owns.'),
    ('reservation:view_any','View any reservation regardless of owner.'),
    ('reservation:cancel',  'Cancel a reservation one owns.'),
    ('reservation:cancel_any', 'Cancel any reservation regardless of owner.'),
    ('reservation:confirm', 'Directly confirm a reservation (counter/cash booking flows).'),

    ('inventory:view',      'View train run availability/inventory.'),
    ('inventory:manage',    'Modify train run inventory configuration.'),

    ('train:view',          'View train/route definitions.'),
    ('train:manage',        'Create/modify train/route definitions.'),

    ('quota:view',          'View quota policies.'),
    ('quota:manage',        'Create/modify quota policies.'),

    ('user:view',           'View another user''s account.'),
    ('user:create',         'Create a new user account.'),
    ('user:update',         'Update another user''s account.'),
    ('user:suspend',        'Suspend/reactivate a user account.'),

    ('role:view',           'View roles and their permissions.'),
    ('role:create',         'Create a new (custom) role.'),
    ('role:update',         'Update a role''s metadata or deactivate it.'),
    ('role:assign',         'Assign or revoke a role on a user, subject to the escalation policy.'),
    ('permission:assign',   'Assign or revoke a permission on a role, subject to the escalation policy.'),

    ('audit:view',          'View authorization/administrative audit events.');

-- STAFF: front-line operational capabilities, no user/role administration.
INSERT INTO role_permissions (role_id, permission_id)
SELECT r.id, p.id FROM roles r, permissions p
WHERE r.code = 'STAFF' AND p.code IN (
    'reservation:create', 'reservation:view', 'reservation:view_any',
    'reservation:cancel', 'reservation:cancel_any', 'reservation:confirm',
    'inventory:view', 'train:view', 'quota:view'
);

-- CUSTOMER: only what a rider needs for their own bookings.
INSERT INTO role_permissions (role_id, permission_id)
SELECT r.id, p.id FROM roles r, permissions p
WHERE r.code = 'CUSTOMER' AND p.code IN (
    'reservation:create', 'reservation:view', 'reservation:cancel', 'inventory:view'
);

-- ADMIN: everything STAFF has, plus user/role administration EXCEPT
-- granting/revoking SUPER_ADMIN or modifying SUPER_ADMIN's own
-- permissions -- that boundary is enforced by rank in
-- internal/rbac/policy.go, not by withholding role:assign itself (spec
-- §10: "an ordinary ADMIN may be able to assign STAFF... should not be
-- able to remove the permissions that define SUPER_ADMIN" -- the
-- permission is present, the *policy* is what blocks the specific
-- dangerous target).
INSERT INTO role_permissions (role_id, permission_id)
SELECT r.id, p.id FROM roles r, permissions p
WHERE r.code = 'ADMIN' AND p.code IN (
    'reservation:create', 'reservation:view', 'reservation:view_any',
    'reservation:cancel', 'reservation:cancel_any', 'reservation:confirm',
    'inventory:view', 'inventory:manage', 'train:view', 'train:manage',
    'quota:view', 'quota:manage',
    'user:view', 'user:create', 'user:update', 'user:suspend',
    'role:view', 'role:create', 'role:update', 'role:assign', 'permission:assign',
    'audit:view'
);

-- SUPER_ADMIN gets every permission that exists, including ones added
-- later (spec §3: "additional roles/permissions without code changes") --
-- expressed as "all of them" rather than an enumerated list, since by
-- definition SUPER_ADMIN's grant is total.
INSERT INTO role_permissions (role_id, permission_id)
SELECT r.id, p.id FROM roles r, permissions p
WHERE r.code = 'SUPER_ADMIN';
