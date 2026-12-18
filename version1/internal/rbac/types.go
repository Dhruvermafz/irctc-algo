// Package rbac is the authorization domain: roles, permissions, the
// role/permission assignment graph, and the Authorizer that answers "what
// is this actor allowed to do." It is deliberately separate from
// internal/auth (identity/authentication -- "who are you") and does not
// duplicate the users table; it references users.id as a foreign key like
// every other domain does.
//
// Layering (spec's final architectural rule):
//
//	Authentication (internal/auth) -> RBAC (this package) ->
//	Resource Authorization (ownership checks, still this package) ->
//	Domain Service (internal/reservation, internal/inventory, ...)
//
// RBAC depends on nothing from internal/api or any admin-specific code;
// internal/api's admin handlers are a CONSUMER of this package, never the
// other way around (spec §16).
package rbac

import (
	"errors"

	"github.com/google/uuid"
)

// Permission codes, derived from this project's actual routes/domain
// (spec §4), not invented wholesale. Kept as typed constants so handlers
// never pass a raw string literal that could typo silently into "always
// deny" or, worse, a permission that happens to collide with a different
// one.
type Permission string

const (
	PermReservationCreate    Permission = "reservation:create"
	PermReservationView      Permission = "reservation:view"
	PermReservationViewAny   Permission = "reservation:view_any"
	PermReservationCancel    Permission = "reservation:cancel"
	PermReservationCancelAny Permission = "reservation:cancel_any"
	PermReservationConfirm   Permission = "reservation:confirm"

	PermInventoryView   Permission = "inventory:view"
	PermInventoryManage Permission = "inventory:manage"

	PermTrainView   Permission = "train:view"
	PermTrainManage Permission = "train:manage"

	PermQuotaView   Permission = "quota:view"
	PermQuotaManage Permission = "quota:manage"

	PermUserView    Permission = "user:view"
	PermUserCreate  Permission = "user:create"
	PermUserUpdate  Permission = "user:update"
	PermUserSuspend Permission = "user:suspend"

	PermRoleView         Permission = "role:view"
	PermRoleCreate       Permission = "role:create"
	PermRoleUpdate       Permission = "role:update"
	PermRoleAssign       Permission = "role:assign"
	PermPermissionAssign Permission = "permission:assign"

	PermAuditView Permission = "audit:view"
)

// System role codes -- must match migrations/015_rbac_seed.sql exactly.
const (
	RoleCustomer   = "CUSTOMER"
	RoleStaff      = "STAFF"
	RoleAdmin      = "ADMIN"
	RoleSuperAdmin = "SUPER_ADMIN"
)

var (
	ErrForbidden            = errors.New("rbac: actor lacks the required permission")
	ErrEscalationDenied     = errors.New("rbac: actor is not authorized to grant/revoke this role")
	ErrSelfRoleModification = errors.New("rbac: actor cannot modify their own role assignments")
	ErrSystemRoleProtected  = errors.New("rbac: system roles cannot be modified this way")
	ErrRoleNotFound         = errors.New("rbac: role not found")
)

type RoleStatus string

const (
	RoleStatusActive   RoleStatus = "ACTIVE"
	RoleStatusInactive RoleStatus = "INACTIVE"
)

type Role struct {
	ID          uuid.UUID
	Code        string
	Name        string
	Description string
	Rank        int
	IsSystem    bool
	Status      RoleStatus
}

// ActorType distinguishes real authenticated users from background
// workers acting on the system's behalf (spec §15: "Background workers
// must not pretend to be ordinary users... use an explicit system
// actor/context").
type ActorType string

const (
	ActorTypeUser   ActorType = "USER"
	ActorTypeSystem ActorType = "SYSTEM"
)

// Actor is who is attempting an action -- either a real user (ActorID
// set) or a named background worker (ActorType=SYSTEM, WorkerName set,
// ActorID zero). System actors bypass RBAC entirely (Authorizer.Can
// short-circuits to allow) but are still recorded distinctly in audit
// events, never disguised as a human user.
type Actor struct {
	Type       ActorType
	ActorID    uuid.UUID
	WorkerName string
}

func UserActor(id uuid.UUID) Actor { return Actor{Type: ActorTypeUser, ActorID: id} }

func SystemActor(workerName string) Actor {
	return Actor{Type: ActorTypeSystem, WorkerName: workerName}
}
