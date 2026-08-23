package rbac

import (
	"context"
	"database/sql"

	"github.com/google/uuid"
)

type Repo struct{}

func NewRepo() *Repo { return &Repo{} }

// EffectivePermissions resolves the union of every permission granted by
// every ACTIVE role a user holds (spec §6). Duplicate permissions across
// roles collapse naturally via SELECT DISTINCT -- "duplicate permissions
// must not cause duplicate authorization behavior" is satisfied by set
// semantics, not by any application-level deduplication logic.
func (r *Repo) EffectivePermissions(ctx context.Context, db *sql.DB, userID uuid.UUID) (map[Permission]bool, error) {
	rows, err := db.QueryContext(ctx, `
		SELECT DISTINCT p.code
		FROM user_roles ur
		JOIN roles r ON r.id = ur.role_id AND r.status = 'ACTIVE'
		JOIN role_permissions rp ON rp.role_id = r.id
		JOIN permissions p ON p.id = rp.permission_id
		WHERE ur.user_id = $1
	`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[Permission]bool{}
	for rows.Next() {
		var code string
		if err := rows.Scan(&code); err != nil {
			return nil, err
		}
		out[Permission(code)] = true
	}
	return out, rows.Err()
}

// HighestRank returns the highest rank among the user's ACTIVE roles, or
// -1 if the user has no roles. Used exclusively by the escalation policy
// (policy.go) -- never as a substitute for a real permission check.
func (r *Repo) HighestRank(ctx context.Context, db *sql.DB, userID uuid.UUID) (int, error) {
	var rank sql.NullInt64
	err := db.QueryRowContext(ctx, `
		SELECT max(r.rank)
		FROM user_roles ur
		JOIN roles r ON r.id = ur.role_id AND r.status = 'ACTIVE'
		WHERE ur.user_id = $1
	`, userID).Scan(&rank)
	if err != nil {
		return -1, err
	}
	if !rank.Valid {
		return -1, nil
	}
	return int(rank.Int64), nil
}

// UserRoleCodes returns the codes of every ACTIVE role a user holds.
func (r *Repo) UserRoleCodes(ctx context.Context, db *sql.DB, userID uuid.UUID) ([]string, error) {
	rows, err := db.QueryContext(ctx, `
		SELECT r.code
		FROM user_roles ur
		JOIN roles r ON r.id = ur.role_id AND r.status = 'ACTIVE'
		WHERE ur.user_id = $1
		ORDER BY r.rank DESC
	`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var c string
		if err := rows.Scan(&c); err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

func (r *Repo) GetRoleByCode(ctx context.Context, db *sql.DB, code string) (Role, error) {
	const q = `SELECT id, code, name, coalesce(description,''), rank, is_system, status FROM roles WHERE code = $1`
	var role Role
	err := db.QueryRowContext(ctx, q, code).Scan(&role.ID, &role.Code, &role.Name, &role.Description, &role.Rank, &role.IsSystem, &role.Status)
	if err == sql.ErrNoRows {
		return Role{}, ErrRoleNotFound
	}
	return role, err
}

func (r *Repo) GetRoleByID(ctx context.Context, db *sql.DB, id uuid.UUID) (Role, error) {
	const q = `SELECT id, code, name, coalesce(description,''), rank, is_system, status FROM roles WHERE id = $1`
	var role Role
	err := db.QueryRowContext(ctx, q, id).Scan(&role.ID, &role.Code, &role.Name, &role.Description, &role.Rank, &role.IsSystem, &role.Status)
	if err == sql.ErrNoRows {
		return Role{}, ErrRoleNotFound
	}
	return role, err
}

func (r *Repo) ListRoles(ctx context.Context, db *sql.DB) ([]Role, error) {
	rows, err := db.QueryContext(ctx, `
		SELECT id, code, name, coalesce(description,''), rank, is_system, status
		FROM roles ORDER BY rank
	`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Role
	for rows.Next() {
		var role Role
		if err := rows.Scan(&role.ID, &role.Code, &role.Name, &role.Description, &role.Rank, &role.IsSystem, &role.Status); err != nil {
			return nil, err
		}
		out = append(out, role)
	}
	return out, rows.Err()
}

// CreateRole creates a new CUSTOM role (spec §10: system roles are seeded,
// not created through this path -- is_system is always false here).
func (r *Repo) CreateRole(ctx context.Context, db *sql.DB, code, name, description string, rank int) (Role, error) {
	id := uuid.New()
	_, err := db.ExecContext(ctx, `
		INSERT INTO roles (id, code, name, description, rank, is_system, status)
		VALUES ($1,$2,$3,$4,$5, FALSE, 'ACTIVE')
	`, id, code, name, description, rank)
	if err != nil {
		return Role{}, err
	}
	return Role{ID: id, Code: code, Name: name, Description: description, Rank: rank, Status: RoleStatusActive}, nil
}

// SetRoleStatus deactivates/reactivates a role. System roles cannot be
// deactivated through this path (spec §10) -- checked by the caller
// (Authorizer/service layer), not silently allowed here.
func (r *Repo) SetRoleStatus(ctx context.Context, db *sql.DB, roleID uuid.UUID, status RoleStatus) error {
	_, err := db.ExecContext(ctx, `UPDATE roles SET status = $2, updated_at = now() WHERE id = $1`, roleID, status)
	return err
}

// AssignPermission grants a permission to a role. Idempotent: assigning a
// permission the role already has is a no-op, not an error (mirrors
// AssignRole's idempotency, same rationale: concurrent duplicate admin
// actions must not surface a spurious constraint-violation error).
func (r *Repo) AssignPermission(ctx context.Context, tx *sql.Tx, roleID uuid.UUID, perm Permission) error {
	_, err := tx.ExecContext(ctx, `
		INSERT INTO role_permissions (role_id, permission_id)
		SELECT $1, id FROM permissions WHERE code = $2
		ON CONFLICT (role_id, permission_id) DO NOTHING
	`, roleID, perm)
	return err
}

func (r *Repo) RevokePermission(ctx context.Context, tx *sql.Tx, roleID uuid.UUID, perm Permission) error {
	_, err := tx.ExecContext(ctx, `
		DELETE FROM role_permissions
		WHERE role_id = $1 AND permission_id = (SELECT id FROM permissions WHERE code = $2)
	`, roleID, perm)
	return err
}

// AssignRole grants a role to a user. Idempotent via ON CONFLICT DO
// NOTHING against the (user_id, role_id) composite primary key (spec §22:
// concurrent role assignment must never produce duplicate assignments or
// an error for an already-held role). grantedBy may be uuid.Nil (recorded
// as SQL NULL, e.g. for Service.BootstrapRole's system-initiated grants)
// since granted_by is a nullable FK to users, not itself required.
func (r *Repo) AssignRole(ctx context.Context, tx *sql.Tx, userID, roleID uuid.UUID, grantedBy uuid.UUID) error {
	var grantedByParam any
	if grantedBy != uuid.Nil {
		grantedByParam = grantedBy
	}
	_, err := tx.ExecContext(ctx, `
		INSERT INTO user_roles (user_id, role_id, granted_by)
		VALUES ($1, $2, $3)
		ON CONFLICT (user_id, role_id) DO NOTHING
	`, userID, roleID, grantedByParam)
	return err
}

func (r *Repo) RevokeRole(ctx context.Context, tx *sql.Tx, userID, roleID uuid.UUID) error {
	_, err := tx.ExecContext(ctx, `DELETE FROM user_roles WHERE user_id = $1 AND role_id = $2`, userID, roleID)
	return err
}

// ListPermissionCodes returns every known permission code, for the admin
// "GET /admin/permissions" listing endpoint (spec §24).
func (r *Repo) ListPermissionCodes(ctx context.Context, db *sql.DB) ([]string, error) {
	rows, err := db.QueryContext(ctx, `SELECT code FROM permissions ORDER BY code`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var c string
		if err := rows.Scan(&c); err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}
