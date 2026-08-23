package concurrency

import (
	"context"
	"database/sql"
	"fmt"
	"testing"

	"github.com/google/uuid"

	"github.com/example/railway-reservation/internal/rbac"
)

// newRBACHarness wires the RBAC dependency graph and returns a helper for
// creating users pre-assigned a given system role via BootstrapRole (spec
// test setup, not a code path reachable from an authenticated HTTP
// request).
type rbacHarness struct {
	db     *sql.DB
	repo   *rbac.Repo
	az     *rbac.Authorizer
	policy *rbac.PolicyEngine
	svc    *rbac.Service
}

func newRBACHarness(t *testing.T) *rbacHarness {
	t.Helper()
	db := openTestDB(t)
	repo := rbac.NewRepo()
	az := rbac.NewAuthorizer(db, repo)
	policy := rbac.NewPolicyEngine(db, repo, az)
	svc := rbac.NewService(db, repo, policy)
	return &rbacHarness{db: db, repo: repo, az: az, policy: policy, svc: svc}
}

func (h *rbacHarness) newUserWithRole(t *testing.T, ctx context.Context, roleCode string) uuid.UUID {
	t.Helper()
	id := uuid.New()
	if _, err := h.db.ExecContext(ctx, `INSERT INTO users (id, email, role) VALUES ($1,$2,$3)`,
		id, fmt.Sprintf("%s-%s@example.com", roleCode, id.String()[:8]), "CUSTOMER"); err != nil {
		t.Fatalf("insert user: %v", err)
	}
	if roleCode != "" {
		if err := h.svc.BootstrapRole(ctx, id, roleCode); err != nil {
			t.Fatalf("bootstrap role %s: %v", roleCode, err)
		}
	}
	return id
}

// TestRBAC_EffectivePermissions proves basic resolution: a role's granted
// permissions are visible, ungranted ones aren't, and revoking a
// permission from a role immediately removes it from every holder's
// effective set (spec §21 "Permission revocation").
func TestRBAC_EffectivePermissions(t *testing.T) {
	h := newRBACHarness(t)
	ctx := context.Background()

	staffUser := h.newUserWithRole(t, ctx, rbac.RoleStaff)

	if err := h.az.Can(ctx, rbac.UserActor(staffUser), rbac.PermReservationView); err != nil {
		t.Fatalf("STAFF should have reservation:view, got %v", err)
	}
	if err := h.az.Can(ctx, rbac.UserActor(staffUser), rbac.PermUserSuspend); err != rbac.ErrForbidden {
		t.Fatalf("STAFF should NOT have user:suspend, got %v", err)
	}

	// Have a SUPER_ADMIN revoke reservation:view from STAFF, then verify
	// the staff user immediately loses it -- no caching, no stale grant.
	superAdmin := h.newUserWithRole(t, ctx, rbac.RoleSuperAdmin)
	if err := h.svc.RevokePermission(ctx, rbac.UserActor(superAdmin), rbac.RoleStaff, rbac.PermReservationView); err != nil {
		t.Fatalf("revoke permission: %v", err)
	}
	if err := h.az.Can(ctx, rbac.UserActor(staffUser), rbac.PermReservationView); err != rbac.ErrForbidden {
		t.Fatalf("expected reservation:view to be gone immediately after revocation, got %v", err)
	}

	// Restore it so this test doesn't leave global seed data mutated for
	// any test that runs after it in the same database.
	if err := h.svc.GrantPermission(ctx, rbac.UserActor(superAdmin), rbac.RoleStaff, rbac.PermReservationView); err != nil {
		t.Fatalf("restore permission: %v", err)
	}
}

// TestRBAC_VerticalPrivilegeEscalation is spec §21's vertical escalation
// matrix: CUSTOMER attempting STAFF operations, STAFF attempting ADMIN
// operations, ADMIN attempting SUPER_ADMIN operations -- all denied.
func TestRBAC_VerticalPrivilegeEscalation(t *testing.T) {
	h := newRBACHarness(t)
	ctx := context.Background()

	customer := h.newUserWithRole(t, ctx, rbac.RoleCustomer)
	staff := h.newUserWithRole(t, ctx, rbac.RoleStaff)
	admin := h.newUserWithRole(t, ctx, rbac.RoleAdmin)
	target := h.newUserWithRole(t, ctx, rbac.RoleCustomer)

	// CUSTOMER cannot perform a STAFF-level action (no role:assign at all).
	if err := h.az.Can(ctx, rbac.UserActor(customer), rbac.PermInventoryManage); err != rbac.ErrForbidden {
		t.Fatalf("expected CUSTOMER denied inventory:manage, got %v", err)
	}

	// STAFF cannot assign roles at all (STAFF has no role:assign permission).
	if err := h.svc.GrantRole(ctx, rbac.UserActor(staff), target, rbac.RoleStaff); err != rbac.ErrForbidden {
		t.Fatalf("expected STAFF denied role:assign entirely, got %v", err)
	}

	// ADMIN cannot grant SUPER_ADMIN (rank 40) or even ADMIN (rank 30) --
	// only strictly-lower ranks (spec §21 "ADMIN attempting SUPER_ADMIN
	// operations").
	if err := h.svc.GrantRole(ctx, rbac.UserActor(admin), target, rbac.RoleSuperAdmin); err != rbac.ErrEscalationDenied {
		t.Fatalf("expected ADMIN denied granting SUPER_ADMIN, got %v", err)
	}
	if err := h.svc.GrantRole(ctx, rbac.UserActor(admin), target, rbac.RoleAdmin); err != rbac.ErrEscalationDenied {
		t.Fatalf("expected ADMIN denied granting its own rank (ADMIN), got %v", err)
	}

	// ADMIN CAN grant STAFF (strictly lower rank) -- the positive case,
	// proving the policy isn't just "always deny."
	if err := h.svc.GrantRole(ctx, rbac.UserActor(admin), target, rbac.RoleStaff); err != nil {
		t.Fatalf("expected ADMIN able to grant STAFF, got %v", err)
	}
	codes, err := h.repo.UserRoleCodes(ctx, h.db, target)
	if err != nil {
		t.Fatalf("list role codes: %v", err)
	}
	found := false
	for _, c := range codes {
		if c == rbac.RoleStaff {
			found = true
		}
	}
	if !found {
		t.Fatalf("expected target to hold STAFF after grant, codes=%v", codes)
	}
}

// TestRBAC_SelfEscalation is spec §21's self-escalation matrix: a user
// can never modify their own role assignments, regardless of what
// permissions they hold -- even a SUPER_ADMIN cannot self-grant/self-revoke
// through this path.
func TestRBAC_SelfEscalation(t *testing.T) {
	h := newRBACHarness(t)
	ctx := context.Background()

	admin := h.newUserWithRole(t, ctx, rbac.RoleAdmin)
	superAdmin := h.newUserWithRole(t, ctx, rbac.RoleSuperAdmin)

	if err := h.svc.GrantRole(ctx, rbac.UserActor(admin), admin, rbac.RoleStaff); err != rbac.ErrSelfRoleModification {
		t.Fatalf("expected ADMIN denied self-granting even a lower role, got %v", err)
	}
	if err := h.svc.GrantRole(ctx, rbac.UserActor(admin), admin, rbac.RoleSuperAdmin); err != rbac.ErrSelfRoleModification {
		t.Fatalf("expected ADMIN denied self-granting SUPER_ADMIN, got %v", err)
	}
	// Self-escalation is checked BEFORE the rank check, so even a
	// SUPER_ADMIN (who would otherwise out-rank everything) still cannot
	// touch their own assignments.
	if err := h.svc.RevokeRole(ctx, rbac.UserActor(superAdmin), superAdmin, rbac.RoleSuperAdmin); err != rbac.ErrSelfRoleModification {
		t.Fatalf("expected SUPER_ADMIN denied self-revocation, got %v", err)
	}
}

// TestRBAC_TargetEscalation_RankCappedEvenWithPermission is spec §21's
// target escalation case: an actor granted role:assign directly is STILL
// blocked from granting a role at or above their own rank -- the base
// permission gate and the rank gate are two independent checks, not one
// masquerading as the other.
func TestRBAC_TargetEscalation_RankCappedEvenWithPermission(t *testing.T) {
	h := newRBACHarness(t)
	ctx := context.Background()

	superAdmin := h.newUserWithRole(t, ctx, rbac.RoleSuperAdmin)
	staff := h.newUserWithRole(t, ctx, rbac.RoleStaff)
	target := h.newUserWithRole(t, ctx, rbac.RoleCustomer)

	// Grant STAFF the role:assign permission directly (something a
	// misconfigured deployment might do) -- prove the RANK check still
	// blocks escalation even though the base permission gate now passes.
	if err := h.svc.GrantPermission(ctx, rbac.UserActor(superAdmin), rbac.RoleStaff, rbac.PermRoleAssign); err != nil {
		t.Fatalf("grant role:assign to STAFF: %v", err)
	}
	t.Cleanup(func() {
		_ = h.svc.RevokePermission(ctx, rbac.UserActor(superAdmin), rbac.RoleStaff, rbac.PermRoleAssign)
	})

	if err := h.az.Can(ctx, rbac.UserActor(staff), rbac.PermRoleAssign); err != nil {
		t.Fatalf("expected STAFF to now have role:assign, got %v", err)
	}
	// STAFF (rank 20) still cannot grant STAFF (rank 20) or ADMIN (rank 30)
	// to someone else -- rank(actor) must be STRICTLY greater than
	// rank(target role).
	if err := h.svc.GrantRole(ctx, rbac.UserActor(staff), target, rbac.RoleStaff); err != rbac.ErrEscalationDenied {
		t.Fatalf("expected STAFF denied granting its own rank even with role:assign, got %v", err)
	}
	// But CAN grant CUSTOMER (rank 10, strictly below STAFF's 20).
	if err := h.svc.GrantRole(ctx, rbac.UserActor(staff), target, rbac.RoleCustomer); err != nil {
		t.Fatalf("expected STAFF able to grant CUSTOMER (strictly lower rank), got %v", err)
	}
}

// TestRBAC_SystemRoleProtected proves spec §10: system roles cannot be
// deactivated through the admin API, even by a SUPER_ADMIN.
func TestRBAC_SystemRoleProtected(t *testing.T) {
	h := newRBACHarness(t)
	ctx := context.Background()

	superAdmin := h.newUserWithRole(t, ctx, rbac.RoleSuperAdmin)
	customerRole, err := h.repo.GetRoleByCode(ctx, h.db, rbac.RoleCustomer)
	if err != nil {
		t.Fatalf("get role: %v", err)
	}

	if err := h.svc.DeactivateRole(ctx, rbac.UserActor(superAdmin), customerRole.ID); err != rbac.ErrSystemRoleProtected {
		t.Fatalf("expected system role protected from deactivation even by SUPER_ADMIN, got %v", err)
	}
}

// TestRBAC_RoleRevocationRemovesEffectivePermission is spec §21's "Role
// removal": remove a role from a user, verify the permissions it granted
// disappear from their effective set.
func TestRBAC_RoleRevocationRemovesEffectivePermission(t *testing.T) {
	h := newRBACHarness(t)
	ctx := context.Background()

	superAdmin := h.newUserWithRole(t, ctx, rbac.RoleSuperAdmin)
	user := h.newUserWithRole(t, ctx, rbac.RoleStaff)

	if err := h.az.Can(ctx, rbac.UserActor(user), rbac.PermInventoryView); err != nil {
		t.Fatalf("expected STAFF to have inventory:view, got %v", err)
	}

	if err := h.svc.RevokeRole(ctx, rbac.UserActor(superAdmin), user, rbac.RoleStaff); err != nil {
		t.Fatalf("revoke STAFF: %v", err)
	}
	if err := h.az.Can(ctx, rbac.UserActor(user), rbac.PermInventoryView); err != rbac.ErrForbidden {
		t.Fatalf("expected inventory:view to disappear after STAFF role revoked, got %v", err)
	}
}

// TestRBAC_OwnershipCheck proves spec §12: a plain permission
// ("reservation:view") does not by itself grant access to a specific
// resource -- CanOwnResource additionally requires ownership unless the
// broad ("reservation:view_any") permission is held.
func TestRBAC_OwnershipCheck(t *testing.T) {
	h := newRBACHarness(t)
	ctx := context.Background()

	customer := h.newUserWithRole(t, ctx, rbac.RoleCustomer)
	staff := h.newUserWithRole(t, ctx, rbac.RoleStaff)

	// CUSTOMER viewing their OWN reservation: allowed.
	if err := h.az.CanOwnResource(ctx, rbac.UserActor(customer), rbac.PermReservationView, rbac.PermReservationViewAny, true); err != nil {
		t.Fatalf("expected owner allowed, got %v", err)
	}
	// CUSTOMER viewing SOMEONE ELSE's reservation: denied (CUSTOMER has no
	// reservation:view_any).
	if err := h.az.CanOwnResource(ctx, rbac.UserActor(customer), rbac.PermReservationView, rbac.PermReservationViewAny, false); err != rbac.ErrForbidden {
		t.Fatalf("expected non-owner denied, got %v", err)
	}
	// STAFF viewing SOMEONE ELSE's reservation: allowed, because STAFF
	// holds reservation:view_any (bypasses ownership entirely).
	if err := h.az.CanOwnResource(ctx, rbac.UserActor(staff), rbac.PermReservationView, rbac.PermReservationViewAny, false); err != nil {
		t.Fatalf("expected STAFF allowed via broad permission, got %v", err)
	}
}

// TestRBAC_SystemActorBypassesRBAC proves spec §15: background workers use
// an explicit system actor that is not subject to permission checks at
// all (distinct from impersonating a human user).
func TestRBAC_SystemActorBypassesRBAC(t *testing.T) {
	h := newRBACHarness(t)
	ctx := context.Background()

	sys := rbac.SystemActor("test_worker")
	if err := h.az.Can(ctx, sys, rbac.PermUserSuspend); err != nil {
		t.Fatalf("expected system actor to bypass RBAC entirely, got %v", err)
	}
}

// TestRBAC_ConcurrentRoleAssignmentIsIdempotent is spec §22: concurrent
// role assignment must never produce duplicate assignments, enforced by
// the (user_id, role_id) composite primary key plus ON CONFLICT DO
// NOTHING (migrations/014, internal/rbac/repo.go).
func TestRBAC_ConcurrentRoleAssignmentIsIdempotent(t *testing.T) {
	h := newRBACHarness(t)
	ctx := context.Background()

	superAdmin := h.newUserWithRole(t, ctx, rbac.RoleSuperAdmin)
	target := h.newUserWithRole(t, ctx, rbac.RoleCustomer)

	const attempts = 20
	errCh := make(chan error, attempts)
	for i := 0; i < attempts; i++ {
		go func() {
			errCh <- h.svc.GrantRole(ctx, rbac.UserActor(superAdmin), target, rbac.RoleStaff)
		}()
	}
	for i := 0; i < attempts; i++ {
		if err := <-errCh; err != nil {
			t.Fatalf("concurrent grant should never error (idempotent), got %v", err)
		}
	}

	var count int
	if err := h.db.QueryRowContext(ctx, `
		SELECT count(*) FROM user_roles ur JOIN roles r ON r.id = ur.role_id
		WHERE ur.user_id = $1 AND r.code = $2
	`, target, rbac.RoleStaff).Scan(&count); err != nil {
		t.Fatalf("count: %v", err)
	}
	if count != 1 {
		t.Fatalf("expected exactly 1 user_roles row despite %d concurrent grants, got %d", attempts, count)
	}
}
