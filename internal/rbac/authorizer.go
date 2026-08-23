package rbac

import (
	"context"
	"database/sql"

	"github.com/example/railway-reservation/internal/audit"
)

// Authorizer is THE authorization boundary (spec §11): "the authorization
// engine should be usable by HTTP middleware, service methods, background
// jobs, and administrative operations. Do not make HTTP middleware the
// only authorization boundary." Every permission check in this codebase,
// regardless of caller, goes through Can or CanOwnResource -- there is no
// second, ad-hoc "if user.Role == ..." check anywhere else.
type Authorizer struct {
	db   *sql.DB
	repo *Repo
}

func NewAuthorizer(db *sql.DB, repo *Repo) *Authorizer {
	return &Authorizer{db: db, repo: repo}
}

// Can reports whether actor is allowed to perform permission, and records
// an AUTHORIZATION_DENIED audit event on denial (spec §17). System actors
// (background workers) always pass -- they are not subject to RBAC, but
// see internal/rbac.SystemActor's doc comment: they must still be recorded
// distinctly wherever an action they take produces its own audit event
// (that's the caller's job, e.g. the outbox/audit inserts already present
// in internal/waitlist, internal/rac, internal/reservation).
func (a *Authorizer) Can(ctx context.Context, actor Actor, perm Permission) error {
	if actor.Type == ActorTypeSystem {
		return nil
	}
	perms, err := a.repo.EffectivePermissions(ctx, a.db, actor.ActorID)
	if err != nil {
		return err
	}
	if perms[perm] {
		return nil
	}
	audit.Record(ctx, a.db, audit.Event{
		AggregateType: "authorization", AggregateID: actor.ActorID,
		EventType: "AUTHORIZATION_DENIED", ActorType: string(actor.Type), ActorID: actor.ActorID,
		Metadata: map[string]any{"permission": string(perm)},
	})
	return ErrForbidden
}

// CanOwnResource layers ownership on top of a plain permission check
// (spec §12): perm alone ("reservation:view") is never sufficient to
// prove access to a SPECIFIC resource; ownerOnlyPerm succeeds only if
// resourceOwnerID matches the actor, while broadPerm (if the actor holds
// it, e.g. "reservation:view_any") bypasses the ownership check entirely.
// This is the pattern every resource-level handler in internal/api uses
// instead of hand-rolling "if resource.OwnerID != user.ID" checks
// per-handler.
func (a *Authorizer) CanOwnResource(ctx context.Context, actor Actor, ownerOnlyPerm, broadPerm Permission, isOwner bool) error {
	if actor.Type == ActorTypeSystem {
		return nil
	}
	perms, err := a.repo.EffectivePermissions(ctx, a.db, actor.ActorID)
	if err != nil {
		return err
	}
	if perms[broadPerm] {
		return nil
	}
	if perms[ownerOnlyPerm] && isOwner {
		return nil
	}
	audit.Record(ctx, a.db, audit.Event{
		AggregateType: "authorization", AggregateID: actor.ActorID,
		EventType: "AUTHORIZATION_DENIED", ActorType: string(actor.Type), ActorID: actor.ActorID,
		Metadata: map[string]any{"permission": string(ownerOnlyPerm), "broad_permission": string(broadPerm)},
	})
	return ErrForbidden
}
