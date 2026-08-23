package api

import (
	"database/sql"
	"encoding/json"
	"net/http"

	"github.com/google/uuid"

	"github.com/example/railway-reservation/internal/auth"
	"github.com/example/railway-reservation/internal/rbac"
)

// AdminServer holds the RBAC dependencies for the admin API surface (spec
// §24). Kept as its own struct, separate from Server, so the "RBAC is
// foundational, Admin Management is a consumer of it" boundary (spec §16)
// is visible in the code structure, not just in prose: AdminServer depends
// on rbac.Service/Authorizer; nothing in package rbac imports this file.
type AdminServer struct {
	db       *sql.DB
	rbacSvc  *rbac.Service
	rbacRepo *rbac.Repo
	az       *rbac.Authorizer
}

func NewAdminServer(db *sql.DB, rbacSvc *rbac.Service, rbacRepo *rbac.Repo, az *rbac.Authorizer) *AdminServer {
	return &AdminServer{db: db, rbacSvc: rbacSvc, rbacRepo: rbacRepo, az: az}
}

func actorFromContext(r *http.Request) (rbac.Actor, bool) {
	u, ok := auth.UserFromContext(r.Context())
	if !ok {
		return rbac.Actor{}, false
	}
	return rbac.UserActor(u.ID), true
}

// ListRoles handles GET /v1/roles. Requires role:view.
func (a *AdminServer) ListRoles(w http.ResponseWriter, r *http.Request) {
	actor, ok := actorFromContext(r)
	if !ok {
		writeError(w, http.StatusUnauthorized, "unauthenticated")
		return
	}
	if err := a.az.Can(r.Context(), actor, rbac.PermRoleView); err != nil {
		mapRBACError(w, err)
		return
	}
	roles, err := a.rbacRepo.ListRoles(r.Context(), a.db)
	if err != nil {
		mapError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, roles)
}

// ListPermissions handles GET /admin/permissions. Requires role:view (the
// permission catalog itself isn't sensitive, but listing it is still an
// administrative action, not a public one).
func (a *AdminServer) ListPermissions(w http.ResponseWriter, r *http.Request) {
	actor, ok := actorFromContext(r)
	if !ok {
		writeError(w, http.StatusUnauthorized, "unauthenticated")
		return
	}
	if err := a.az.Can(r.Context(), actor, rbac.PermRoleView); err != nil {
		mapRBACError(w, err)
		return
	}
	codes, err := a.rbacRepo.ListPermissionCodes(r.Context(), a.db)
	if err != nil {
		mapError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, codes)
}

type roleAssignmentRequest struct {
	Role string `json:"role"`
}

// AssignUserRole handles POST /admin/users/{id}/roles. Every rule in
// spec §8/§21 (self-escalation, target-escalation, base permission gate)
// is enforced inside rbac.Service.GrantRole -- this handler's only job is
// parsing the request and mapping the resulting error to an HTTP status.
func (a *AdminServer) AssignUserRole(w http.ResponseWriter, r *http.Request) {
	actor, ok := actorFromContext(r)
	if !ok {
		writeError(w, http.StatusUnauthorized, "unauthenticated")
		return
	}
	targetUserID, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid user id")
		return
	}
	var body roleAssignmentRequest
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeError(w, http.StatusBadRequest, "malformed JSON body")
		return
	}
	if err := a.rbacSvc.GrantRole(r.Context(), actor, targetUserID, body.Role); err != nil {
		mapRBACError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "role assigned"})
}

// RevokeUserRole handles DELETE /admin/users/{id}/roles/{role}.
func (a *AdminServer) RevokeUserRole(w http.ResponseWriter, r *http.Request) {
	actor, ok := actorFromContext(r)
	if !ok {
		writeError(w, http.StatusUnauthorized, "unauthenticated")
		return
	}
	targetUserID, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid user id")
		return
	}
	roleCode := r.PathValue("role")
	if err := a.rbacSvc.RevokeRole(r.Context(), actor, targetUserID, roleCode); err != nil {
		mapRBACError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "role revoked"})
}

// mapRBACError extends mapError with the RBAC-specific error taxonomy.
func mapRBACError(w http.ResponseWriter, err error) {
	switch err {
	case rbac.ErrForbidden:
		writeError(w, http.StatusForbidden, "insufficient permissions")
	case rbac.ErrEscalationDenied:
		writeError(w, http.StatusForbidden, "cannot grant or modify a role at or above your own rank")
	case rbac.ErrSelfRoleModification:
		writeError(w, http.StatusForbidden, "cannot modify your own role assignments")
	case rbac.ErrSystemRoleProtected:
		writeError(w, http.StatusForbidden, "system roles cannot be modified this way")
	case rbac.ErrRoleNotFound:
		writeError(w, http.StatusNotFound, "role not found")
	default:
		mapError(w, err)
	}
}
