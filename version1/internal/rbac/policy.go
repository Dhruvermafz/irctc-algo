package rbac

import (
	"context"
	"database/sql"

	"github.com/google/uuid"

	"github.com/example/railway-reservation/internal/audit"
)

// PolicyEngine enforces the privilege-escalation rules from spec §8/§10:
//
//   - An actor can NEVER modify their OWN role assignments, at all,
//     regardless of what permissions they hold (self-escalation, spec
//     §21). This is a blanket rule, not a permission check, because no
//     permission grant should ever be interpretable as "and also you may
//     promote yourself."
//   - An actor may only grant or revoke a role whose rank is STRICTLY
//     LESS than the actor's own highest active role rank. An ADMIN
//     (rank 30) can grant/revoke STAFF (20) or CUSTOMER (10), but not
//     ADMIN (30) or SUPER_ADMIN (40) -- "target escalation" in spec §21
//     is prevented because no actor can grant a role at or above their
//     own level, which also means only a SUPER_ADMIN (rank 40, and by
//     construction the only rank above ADMIN) can ever grant SUPER_ADMIN.
//   - role:assign is still required as a base permission gate before rank
//     is even considered -- a CUSTOMER with no role:assign permission at
//     all is rejected before rank comparison happens.
//
// This is deliberately a fixed algorithm, not a configurable policy table,
// per spec §8's emphasis that this is "one of the most important
// requirements" -- a data-driven policy is a bigger attack surface (a bug
// or bad seed row in a policy table silently permits escalation) than a
// small, auditable, hard-to-misconfigure function.
type PolicyEngine struct {
	db   *sql.DB
	repo *Repo
	az   *Authorizer
}

func NewPolicyEngine(db *sql.DB, repo *Repo, az *Authorizer) *PolicyEngine {
	return &PolicyEngine{db: db, repo: repo, az: az}
}

// CanGrantOrRevokeRole evaluates whether actor may grant/revoke targetRole
// on targetUserID. Returns nil (allowed) or one of ErrSelfRoleModification,
// ErrForbidden, ErrEscalationDenied.
func (p *PolicyEngine) CanGrantOrRevokeRole(ctx context.Context, actor Actor, targetUserID uuid.UUID, targetRole Role) error {
	if actor.Type == ActorTypeSystem {
		return nil
	}
	if targetUserID == actor.ActorID {
		audit.Record(ctx, p.db, audit.Event{
			AggregateType: "user", AggregateID: targetUserID, EventType: "AUTHORIZATION_DENIED",
			ActorType: string(actor.Type), ActorID: actor.ActorID,
			Metadata: map[string]any{"reason": "self_role_modification", "target_role": targetRole.Code},
		})
		return ErrSelfRoleModification
	}
	if err := p.az.Can(ctx, actor, PermRoleAssign); err != nil {
		return err
	}
	actorRank, err := p.repo.HighestRank(ctx, p.db, actor.ActorID)
	if err != nil {
		return err
	}
	if actorRank <= targetRole.Rank {
		audit.Record(ctx, p.db, audit.Event{
			AggregateType: "user", AggregateID: targetUserID, EventType: "AUTHORIZATION_DENIED",
			ActorType: string(actor.Type), ActorID: actor.ActorID,
			Metadata: map[string]any{
				"reason": "rank_escalation", "target_role": targetRole.Code,
				"actor_rank": actorRank, "target_rank": targetRole.Rank,
			},
		})
		return ErrEscalationDenied
	}
	return nil
}

// CanModifyRolePermissions evaluates whether actor may add/remove
// permissions on role itself (spec §10: "an ordinary ADMIN should not be
// able to remove the permissions that define SUPER_ADMIN"). Same rank
// discipline as role grants: an actor may only modify a role whose rank is
// strictly below their own highest rank, AND system roles additionally
// require the actor's rank to exceed the role's rank by construction
// (SUPER_ADMIN, rank 40, is the only role with no actor able to modify
// it except another SUPER_ADMIN -- there is no rank above 40 in the seed
// data, so this falls out of the same rule rather than needing a special
// case).
func (p *PolicyEngine) CanModifyRolePermissions(ctx context.Context, actor Actor, role Role) error {
	if actor.Type == ActorTypeSystem {
		return nil
	}
	if err := p.az.Can(ctx, actor, PermPermissionAssign); err != nil {
		return err
	}
	actorRank, err := p.repo.HighestRank(ctx, p.db, actor.ActorID)
	if err != nil {
		return err
	}
	if actorRank <= role.Rank {
		audit.Record(ctx, p.db, audit.Event{
			AggregateType: "role", AggregateID: role.ID, EventType: "AUTHORIZATION_DENIED",
			ActorType: string(actor.Type), ActorID: actor.ActorID,
			Metadata: map[string]any{"reason": "rank_escalation", "role": role.Code, "actor_rank": actorRank, "role_rank": role.Rank},
		})
		return ErrEscalationDenied
	}
	return nil
}

// CanModifyRoleMetadata evaluates whether actor may update/deactivate a
// role's own definition (name/description/status). System roles cannot be
// deactivated by anyone through this path (spec §10) -- a genuinely
// different rule from rank-based escalation, since even a SUPER_ADMIN
// deactivating CUSTOMER would break the whole system's default role.
func (p *PolicyEngine) CanModifyRoleMetadata(ctx context.Context, actor Actor, role Role, deactivating bool) error {
	if actor.Type == ActorTypeSystem {
		return nil
	}
	if err := p.az.Can(ctx, actor, PermRoleUpdate); err != nil {
		return err
	}
	if deactivating && role.IsSystem {
		return ErrSystemRoleProtected
	}
	return nil
}
