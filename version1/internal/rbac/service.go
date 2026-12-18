package rbac

import (
	"context"
	"database/sql"

	"github.com/google/uuid"

	"github.com/example/railway-reservation/internal/audit"
	"github.com/example/railway-reservation/internal/platform/txutil"
)

// Service is the entry point admin API handlers call -- it never lets a
// handler reach Repo directly for a mutating operation, so the
// policy-check-then-mutate-then-audit sequence can never be accidentally
// skipped by a future handler that "just calls the repo directly to save
// a step" (spec §16: RBAC is foundational infrastructure; Admin
// Management is a consumer of it, not the other way around).
type Service struct {
	db     *sql.DB
	repo   *Repo
	policy *PolicyEngine
}

func NewService(db *sql.DB, repo *Repo, policy *PolicyEngine) *Service {
	return &Service{db: db, repo: repo, policy: policy}
}

// GrantRole assigns roleCode to targetUserID, after the policy engine
// confirms actor is allowed to (self-modification blocked, rank-based
// escalation blocked). The assignment and its audit event commit in one
// transaction (spec §19).
func (s *Service) GrantRole(ctx context.Context, actor Actor, targetUserID uuid.UUID, roleCode string) error {
	role, err := s.repo.GetRoleByCode(ctx, s.db, roleCode)
	if err != nil {
		return err
	}
	if err := s.policy.CanGrantOrRevokeRole(ctx, actor, targetUserID, role); err != nil {
		return err
	}
	return txutil.WithTx(ctx, s.db, func(tx *sql.Tx) error {
		if err := s.repo.AssignRole(ctx, tx, targetUserID, role.ID, actor.ActorID); err != nil {
			return err
		}
		return audit.RecordTx(ctx, tx, audit.Event{
			AggregateType: "user", AggregateID: targetUserID, EventType: "USER_ROLE_ASSIGNED",
			ActorType: string(actor.Type), ActorID: actor.ActorID,
			Metadata: map[string]any{"role": role.Code},
		})
	})
}

// RevokeRole is GrantRole's inverse, under the identical policy.
func (s *Service) RevokeRole(ctx context.Context, actor Actor, targetUserID uuid.UUID, roleCode string) error {
	role, err := s.repo.GetRoleByCode(ctx, s.db, roleCode)
	if err != nil {
		return err
	}
	if err := s.policy.CanGrantOrRevokeRole(ctx, actor, targetUserID, role); err != nil {
		return err
	}
	return txutil.WithTx(ctx, s.db, func(tx *sql.Tx) error {
		if err := s.repo.RevokeRole(ctx, tx, targetUserID, role.ID); err != nil {
			return err
		}
		return audit.RecordTx(ctx, tx, audit.Event{
			AggregateType: "user", AggregateID: targetUserID, EventType: "USER_ROLE_REVOKED",
			ActorType: string(actor.Type), ActorID: actor.ActorID,
			Metadata: map[string]any{"role": role.Code},
		})
	})
}

// GrantPermission adds a permission to a role, after confirming actor may
// modify that role (rank-gated, same as role grants).
func (s *Service) GrantPermission(ctx context.Context, actor Actor, roleCode string, perm Permission) error {
	role, err := s.repo.GetRoleByCode(ctx, s.db, roleCode)
	if err != nil {
		return err
	}
	if err := s.policy.CanModifyRolePermissions(ctx, actor, role); err != nil {
		return err
	}
	return txutil.WithTx(ctx, s.db, func(tx *sql.Tx) error {
		if err := s.repo.AssignPermission(ctx, tx, role.ID, perm); err != nil {
			return err
		}
		return audit.RecordTx(ctx, tx, audit.Event{
			AggregateType: "role", AggregateID: role.ID, EventType: "PERMISSION_ASSIGNED",
			ActorType: string(actor.Type), ActorID: actor.ActorID,
			Metadata: map[string]any{"role": role.Code, "permission": string(perm)},
		})
	})
}

func (s *Service) RevokePermission(ctx context.Context, actor Actor, roleCode string, perm Permission) error {
	role, err := s.repo.GetRoleByCode(ctx, s.db, roleCode)
	if err != nil {
		return err
	}
	if err := s.policy.CanModifyRolePermissions(ctx, actor, role); err != nil {
		return err
	}
	return txutil.WithTx(ctx, s.db, func(tx *sql.Tx) error {
		if err := s.repo.RevokePermission(ctx, tx, role.ID, perm); err != nil {
			return err
		}
		return audit.RecordTx(ctx, tx, audit.Event{
			AggregateType: "role", AggregateID: role.ID, EventType: "PERMISSION_REVOKED",
			ActorType: string(actor.Type), ActorID: actor.ActorID,
			Metadata: map[string]any{"role": role.Code, "permission": string(perm)},
		})
	})
}

// BootstrapRole assigns a role to a user without going through the
// policy engine's actor-based checks -- used only for initial account
// provisioning (e.g. the first SUPER_ADMIN, or a signup flow granting
// CUSTOMER to a brand-new account) and system bootstrap/test setup, never
// reachable from an HTTP handler that takes a request from an
// authenticated actor. Internally uses SystemActor so the resulting audit
// event is recorded distinctly rather than attributed to a human actor
// that didn't actually make this decision.
func (s *Service) BootstrapRole(ctx context.Context, targetUserID uuid.UUID, roleCode string) error {
	role, err := s.repo.GetRoleByCode(ctx, s.db, roleCode)
	if err != nil {
		return err
	}
	return txutil.WithTx(ctx, s.db, func(tx *sql.Tx) error {
		if err := s.repo.AssignRole(ctx, tx, targetUserID, role.ID, uuid.Nil); err != nil {
			return err
		}
		return audit.RecordTx(ctx, tx, audit.Event{
			AggregateType: "user", AggregateID: targetUserID, EventType: "USER_ROLE_ASSIGNED",
			ActorType: string(ActorTypeSystem),
			Metadata:  map[string]any{"role": role.Code, "worker_name": "bootstrap"},
		})
	})
}

// capped below the actor's own highest rank, for the same escalation
// reason as everything else in this file -- an actor should never be able
// to invent a brand-new role ranked at or above themselves and then grant
// it to someone (or themselves, though self-grant is separately blocked).
func (s *Service) CreateRole(ctx context.Context, actor Actor, code, name, description string, rank int) (Role, error) {
	if actor.Type != ActorTypeSystem {
		if err := s.policy.az.Can(ctx, actor, PermRoleCreate); err != nil {
			return Role{}, err
		}
		actorRank, err := s.repo.HighestRank(ctx, s.db, actor.ActorID)
		if err != nil {
			return Role{}, err
		}
		if rank >= actorRank {
			return Role{}, ErrEscalationDenied
		}
	}
	role, err := s.repo.CreateRole(ctx, s.db, code, name, description, rank)
	if err != nil {
		return Role{}, err
	}
	audit.Record(ctx, s.db, audit.Event{
		AggregateType: "role", AggregateID: role.ID, EventType: "ROLE_CREATED",
		ActorType: string(actor.Type), ActorID: actor.ActorID,
		Metadata: map[string]any{"code": code, "rank": rank},
	})
	return role, nil
}

// DeactivateRole deactivates a custom (non-system) role.
func (s *Service) DeactivateRole(ctx context.Context, actor Actor, roleID uuid.UUID) error {
	role, err := s.repo.GetRoleByID(ctx, s.db, roleID)
	if err != nil {
		return err
	}
	if err := s.policy.CanModifyRoleMetadata(ctx, actor, role, true); err != nil {
		return err
	}
	if err := s.repo.SetRoleStatus(ctx, s.db, roleID, RoleStatusInactive); err != nil {
		return err
	}
	audit.Record(ctx, s.db, audit.Event{
		AggregateType: "role", AggregateID: roleID, EventType: "ROLE_DEACTIVATED",
		ActorType: string(actor.Type), ActorID: actor.ActorID,
	})
	return nil
}
