# Railway Reservation Engine

A high-concurrency seat-allocation core for a railway-reservation backend,
**inspired by (not a reproduction of)** systems like IRCTC/PRS. The project
is a from-scratch design exercise: given the well-known hard problem —
"never sell the same seat twice, even under extreme concurrent load" —
work out a correct, defensible answer using standard database and
distributed-systems concurrency-control techniques, then prove it with
tests that actually exercise the concurrency, not just the happy path.

See [`docs/architecture.md`](../docs/architecture.md) and
[`docs/concurrency.md`](../docs/concurrency.md) for the full design
rationale, and [`docs/adr/`](../docs/adr/0001-0012-decisions.md) for the
individual decisions (12 ADRs, one per major trade-off).

## What's actually implemented

Unlike a lot of portfolio projects, the build status here isn't aspirational
— every item below is backed by a package and, for the concurrency-critical
paths, an integration test against a real PostgreSQL instance.

| Area                  | Package(s)               | Status                                                                                                                                                |
| --------------------- | ------------------------ | ----------------------------------------------------------------------------------------------------------------------------------------------------- |
| Schema                | `migrations/` (15 files) | Network, rolling stock, inventory (GiST exclusion constraint), reservations, quota, waitlist/RAC, payments, idempotency/outbox/audit, auth, RBAC      |
| Inventory & locking   | `internal/inventory`     | Segment-range domain types, canonical lock ordering, candidate discovery, `FOR UPDATE` locking, lazy hold reclaim                                     |
| Allocation            | `internal/allocation`    | Discover → lock (canonical order) → re-validate → rank (rules) → insert, wrapped in bounded/jittered retry                                            |
| Rules engine          | `internal/rules`         | Pluggable `AllocationRule` pipeline — berth/coach preference scoring, deterministic passenger-to-seat assignment                                      |
| Reservation lifecycle | `internal/reservation`   | Full state machine (`CREATED → HELD → PAYMENT_PENDING → CONFIRMED`, plus `CANCELLED`/`EXPIRED`/`FAILED`), idempotent `Coordinator`, hold expiry sweep |
| Idempotency           | `internal/idempotency`   | Durable, race-safe idempotency-key claim/complete semantics                                                                                           |
| Payments              | `internal/payment`       | Payment intents decoupled from inventory locks, idempotent webhook handling                                                                           |
| Eventing              | `internal/outbox`        | Transactional outbox insert + `SKIP LOCKED` publishing worker                                                                                         |
| Waitlist              | `internal/waitlist`      | Priority-ordered queue, `PromotionWorker` reusing the allocation engine directly                                                                      |
| RAC                   | `internal/rac`           | Reservation-Against-Cancellation queue, promoted via the same allocation entry point                                                                  |
| Quota                 | `internal/quota`         | Quota-scoped inventory assignment and time-based release back to general inventory                                                                    |
| REST API              | `internal/api`           | Full `net/http` router (Go 1.22 method-qualified patterns), booking, availability, PNR lookup, payment webhook, admin/RBAC endpoints                  |
| Auth                  | `internal/auth`          | Bearer-token authentication, deliberately minimal (one token type, one role check)                                                                    |
| RBAC                  | `internal/rbac`          | Role/permission model, policy checks done inside handlers rather than only in middleware                                                              |
| Server                | `cmd/server`             | Wires DB, auth, router, background workers (expiry, outbox, waitlist/RAC promotion) into a runnable binary                                            |

**Not yet built:** OpenTelemetry tracing / Prometheus metrics wiring,
Docker/docker-compose, k6 load-testing scripts, and formal throughput
benchmarks. The concurrency tests here prove _correctness_ under
contention, not throughput at scale.

## The core invariant, in one place

`migrations/004_inventory.sql`:

```sql
ALTER TABLE inventory_allocations
    ADD CONSTRAINT excl_inventory_allocations_no_overlap
    EXCLUDE USING gist (
        inventory_id WITH =,
        segment_range WITH &&
    )
    WHERE (status IN ('HELD', 'CONFIRMED'));
```

Every other mechanism in this project — canonical lock ordering,
`SELECT ... FOR UPDATE`, idempotency keys, the state machine — exists to
make conflicts _rare_. This constraint is what makes double-booking
_impossible_, even in the presence of an application bug. It's the last
line of defense, not the main line of defense.

## Requirements

- Go 1.22+
- PostgreSQL 15+ with the `btree_gist` and `pgcrypto` extensions available

## Setup

```bash
# 1. Create a database and enable extensions
createdb railway_reservation
psql -d railway_reservation -c 'CREATE EXTENSION IF NOT EXISTS btree_gist;'
psql -d railway_reservation -c 'CREATE EXTENSION IF NOT EXISTS pgcrypto;'

# 2. Apply migrations in order
for f in migrations/*.sql; do
  psql -d railway_reservation -v ON_ERROR_STOP=1 -f "$f"
done

# 3. Fetch Go dependencies
go mod download

# 4. Run the server
go run ./cmd/server
```

## Running the tests

Unit tests (no database required):

```bash
go test ./internal/...
```

Concurrency/integration tests (require a real, running PostgreSQL — these
are deliberately **not mocked**, since the thing being tested is
Postgres's own locking, `SKIP LOCKED`, and exclusion-constraint behavior):

```bash
export RAILWAY_TEST_DSN="postgres://postgres:postgres@localhost:5432/railway_reservation?sslmode=disable"
go test ./tests/concurrency/... -v
```

What the concurrency suite proves — see
[`documentation/TESTING.md`](TESTING.md) for the full breakdown of all 11
integration tests, including the one that caught a real bug during
development.

## API surface

See [`documentation/API.md`](API.md) for the full endpoint reference. In
short: an unauthenticated search/read path (`GET /v1/trains/{id}/availability`,
`GET /v1/pnr/{pnr}`), a bearer-authenticated booking path
(create/get/confirm/cancel reservations), a provider-authenticated payment
webhook, and a bearer + RBAC-checked admin surface for role management.

## Project layout

```
migrations/            SQL schema, applied in numeric order
docs/
  architecture.md       core design rationale, representation trade-off study
  concurrency.md        lock ordering / idempotency / hold / waitlist / claim-pattern design
  status.md             package-by-package build status, what's tested, what's left
  adr/                  architecture decision records (ADR-001 .. ADR-012)
internal/
  inventory/            domain types, canonical lock ordering, repo (DB access, lazy hold reclaim)
  allocation/            the coordinator's inner loop: discover -> lock -> rank (rules) -> insert,
                         bounded retry, error taxonomy
  rules/                 the allocation rule engine: AllocationRule interface, berth/coach
                         preference scoring, deterministic passenger-to-seat assignment
  reservation/           booking state machine, Coordinator (idempotency + allocation +
                         persistence), ConfirmAfterPayment, Cancel, ExpireWorker
  idempotency/           durable idempotency-key claim/complete semantics
  outbox/                transactional outbox insert + SKIP LOCKED publishing worker
  payment/               payment intents + idempotent webhook handling, decoupled from
                         inventory locks
  waitlist/              enqueue + PromotionWorker (reuses allocation.Engine.Allocate directly)
  rac/                   Reservation-Against-Cancellation queue + promotion
  quota/                 quota-scoped inventory assignment + time-based release
  auth/                  bearer-token authentication
  rbac/                  role/permission model + policy checks
  api/                   HTTP router, handlers, middleware
  platform/db/           connection pool setup
  platform/txutil/       the single shared transaction-boundary helper
cmd/server/              runnable binary: wires DB, auth, router, background workers
tests/concurrency/       integration tests against real PostgreSQL
```

## Entry points, if you're reading the code top-down

- `api.NewRouter` — the full HTTP handler tree (`cmd/server/main.go` wires it up).
- `reservation.Coordinator.CreateHeld` — start a new booking (idempotency +
  rule-aware allocation + persistence).
- `reservation.Coordinator.ConfirmAfterPayment` — called from
  `payment.Handler.HandleWebhook` once a payment succeeds.
- `reservation.Coordinator.Cancel` — cancel and release inventory.
- `reservation.ExpireWorker.SweepOnce` — background hold-expiration sweep.
- `waitlist.PromotionWorker.SweepOnce` / `rac.PromotionWorker.SweepOnce` —
  background promotion sweeps (same claim pattern).
- `quota.Repo.Release` — time-based reversion of quota-held seats to
  general inventory.
- `outbox.Worker.PollOnce` — background event-publishing sweep.

## Design philosophy in one paragraph

PostgreSQL is the single source of truth for seat ownership — never Redis,
never application memory. Correctness is enforced _declaratively_ wherever
possible (a GiST exclusion constraint, a state-machine transition table)
rather than only through discipline in application code, because
declarative invariants survive future contributors who haven't read the
docs. Where discipline is unavoidable (lock ordering, claim patterns), it's
centralized in one shared helper so every call site uses it identically.
Every one of these choices, and the ones rejected along the way, is
written down in `docs/adr/` — including the trade-offs the design
deliberately does _not_ try to solve yet (real 2-per-berth RAC sharing,
cross-train-run invariants, throughput at scale).
