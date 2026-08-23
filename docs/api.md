# API Reference

Built on Go 1.22's standard-library `http.ServeMux`, using method-qualified
patterns (`"POST /v1/reservations"`) and path parameters (`{id}`) — no
external router dependency. See `internal/api/router.go`.

## Public (no authentication)

Search/availability is deliberately unauthenticated and treated as
**advisory only** — it never determines booking success (see
`docs/architecture.md` §1). Every booking request re-validates inventory
inside its own transaction regardless of what availability last reported.

| Method | Path                                   | Handler                      | Purpose                                                                                                   |
| ------ | -------------------------------------- | ---------------------------- | --------------------------------------------------------------------------------------------------------- |
| GET    | `/healthz`                             | `Server.Health`              | Liveness check                                                                                            |
| GET    | `/v1/trains/{trainRunId}/availability` | `Server.Availability`        | Read-model seat availability for a train run                                                              |
| GET    | `/v1/pnr/{pnr}`                        | `Server.GetReservationByPNR` | Look up a reservation by PNR                                                                              |
| POST   | `/v1/payments/webhook`                 | `Server.PaymentWebhook`      | Payment-provider callback. Authenticated by the provider's own signature scheme, not a user bearer token. |

## Booking path (bearer-authenticated)

| Method | Path                            | Handler                     | Purpose                                           |
| ------ | ------------------------------- | --------------------------- | ------------------------------------------------- |
| POST   | `/v1/reservations`              | `Server.CreateReservation`  | Create a held reservation (idempotency-key aware) |
| GET    | `/v1/reservations/{id}`         | `Server.GetReservation`     | Fetch a reservation                               |
| POST   | `/v1/reservations/{id}/confirm` | `Server.ConfirmReservation` | Confirm a held reservation after payment          |
| POST   | `/v1/reservations/{id}/cancel`  | `Server.CancelReservation`  | Cancel and release inventory                      |

## Admin / RBAC surface (bearer + per-handler authorization)

Middleware only establishes _identity_ for this subtree — each handler
independently calls `rbac.Authorizer.Can` before acting, following the
project's explicit rule that HTTP middleware must never be the sole
authorization boundary.

| Method | Path                                | Handler                       | Purpose                   |
| ------ | ----------------------------------- | ----------------------------- | ------------------------- |
| GET    | `/v1/roles`                         | `AdminServer.ListRoles`       | List roles                |
| GET    | `/v1/admin/permissions`             | `AdminServer.ListPermissions` | List permissions          |
| POST   | `/v1/admin/users/{id}/roles`        | `AdminServer.AssignUserRole`  | Grant a role to a user    |
| DELETE | `/v1/admin/users/{id}/roles/{role}` | `AdminServer.RevokeUserRole`  | Revoke a role from a user |

## Middleware chain

Applied outer-to-inner in `NewRouter`:

1. `withRequestID` — attaches a request ID for tracing/log correlation.
2. `loggingMiddleware(logger)` — structured request logging.
3. `authMiddleware(db, authRepo)` — bearer-token → `auth.User` in context,
   applied only to the authenticated subtree (`/v1/reservations*`,
   `/v1/roles`, `/v1/admin/*`).

## Authentication

`internal/auth` implements a deliberately minimal scheme: one bearer token
type, hashed (SHA-256) at rest, one role check (`CUSTOMER` / `ADMIN`) — no
OAuth or session complexity, so the auth layer doesn't compete for
attention with the reservation-correctness work that's the actual point of
the project. Fine-grained authorization beyond the coarse role is handled
by `internal/rbac`.
