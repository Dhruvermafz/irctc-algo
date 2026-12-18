# Build Status

This tracks what's implemented against the brief's staged implementation
order (§58) and its 24-item deliverables list (§57), so it's clear at a
glance what's real/tested vs. not yet built.

## Implemented and integration-tested (against real PostgreSQL)

| Phase | Package                                                        | What it does                                                                                                                                                                                   |
| ----- | -------------------------------------------------------------- | ---------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| 1     | `migrations/`                                                  | Full schema: network, rolling stock, inventory (with the GiST exclusion constraint), reservations, quota, waitlist/RAC, payments, idempotency/outbox/audit.                                    |
| 2     | `internal/inventory`                                           | Segment-range domain types, canonical lock ordering (`SortCandidatesCanonical`), the repo layer (candidate discovery, `FOR UPDATE` locking, availability re-check, lazy hold reclaim, insert). |
| 3     | `internal/allocation`                                          | The coordinator's inner loop: discover -> canonical-order lock -> re-validate -> rule-based rank/assign -> insert, wrapped in bounded, jittered retry limited to transient errors.             |
| 4     | `internal/rules`                                               | `AllocationRule` interface, berth/coach preference scoring, deterministic tie-break, `Engine.Assign` for passenger-to-seat matching.                                                           |
| 5     | `internal/reservation` (holds)                                 | `Coordinator.CreateHeld`, `reservation_holds`, dual lazy+active expiration.                                                                                                                    |
| 6     | `internal/reservation` (state machine), `internal/idempotency` | Full `CREATED->HELD->PAYMENT_PENDING->CONFIRMED` (+`CANCELLED`/`EXPIRED`/`FAILED`) state machine with `ValidateTransition`; durable, race-safe idempotency keys wired into `CreateHeld`.       |
| 7     | `internal/payment`, `internal/outbox`                          | Payment intents decoupled from inventory locks; idempotent webhook handling (`payment_events.provider_event_id` UNIQUE); transactional outbox insert + `SKIP LOCKED` publishing worker.        |
| 8     | `internal/waitlist`                                            | Enqueue with explicit `(priority, sequence_no)` ordering; `PromotionWorker` that reuses `allocation.Engine.Allocate` directly, so double-promotion is structurally impossible (I5).            |

## Integration/concurrency tests, all passing (`tests/concurrency/`)

- `TestSingleSeatContention` -- 1000 concurrent bookers, 1 physical seat: exactly 1 success.
- `TestMultiSeatNoDeadlock` -- heavy multi-seat contention on a 3-seat pool: 0 deadlocks.
- `TestPropertyRandomizedConcurrentBookingsPreserveInvariant` -- 60 workers x 15 random ops: overlap invariant holds.
- `TestReservationLifecycle_HoldConfirmCancel` -- full HELD -> CONFIRMED -> CANCELLED path, plus rejection of double-confirm and double-cancel.
- `TestReservationLifecycle_HoldExpiresAndRefusesConfirm` -- the hold-vs-payment race (docs/architecture.md §6): a late "payment succeeded" call is refused once the hold has expired, and the seat becomes bookable again.
- `TestIdempotencyKeyPreventsDuplicateReservations` -- 20 concurrent identical requests, 1 idempotency key: exactly 1 reservation ever created.
- `TestWaitlistPromotionNoDoubleAllocation` -- two `PromotionWorker`s racing against a 10-entry queue for 3 seats: exactly 3 promotions, no double-promotion, overlap invariant holds.

Plus unit tests in `internal/inventory` for segment-overlap math and
canonical-ordering order-independence (no database needed).

**A genuine concurrency bug was found and fixed by this test suite during
development**, not just described in docs: the first version of the
`SKIP LOCKED` worker claim pattern used a bare `SELECT ... FOR UPDATE SKIP
LOCKED` followed by a separate `UPDATE`, which provides no real mutual
exclusion outside an explicit transaction (PostgreSQL autocommits each bare
statement). `TestWaitlistPromotionNoDoubleAllocation` caught it immediately
as an "invalid state transition" error from two workers both promoting the
same entry. Fixed by folding the claim into one atomic
`UPDATE ... FROM (SELECT ... FOR UPDATE SKIP LOCKED) RETURNING` statement.
See `docs/concurrency.md` §8a for the full writeup -- this is exactly the
kind of failure mode spec §44 asks the test suite to catch.

## Also implemented and integration-tested (since the phase table above was written)

| Package             | What it does                                                                                                                                                                                                                                                                                                                                                         |
| ------------------- | -------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| `internal/api`      | Full REST API (spec §39): `net/http` router using Go 1.22 method-qualified patterns, availability/PNR read path, booking/confirm/cancel path, payment webhook, admin/RBAC endpoints.                                                                                                                                                                                 |
| `internal/auth`     | Bearer-token authentication (spec §40): one token type, SHA-256 hashed at rest, one coarse role check.                                                                                                                                                                                                                                                               |
| `internal/rbac`     | Role/permission model and policy checks performed per-handler, not only at the middleware boundary. Covered by `tests/concurrency/rbac_test.go`.                                                                                                                                                                                                                     |
| `internal/rac`      | RAC (Reservation Against Cancellation) queue, promoted through the same `allocation.Engine.Allocate` entry point as waitlist and ordinary bookings. Covered by `tests/concurrency/rac_promotion_test.go`. Known simplification: promotes into a full exclusive seat allocation rather than true 2-per-berth sharing -- see the doc comment in `internal/rac/rac.go`. |
| `internal/quota`    | Quota-scoped inventory assignment and the quota-release transition (`quota_policies.release_at` -> general inventory). Covered by `tests/concurrency/quota_release_test.go`.                                                                                                                                                                                         |
| Idempotency reclaim | Stale-`PROCESSING`-idempotency-key reclaim job, closing the gap described in `docs/concurrency.md` §11. Covered by `tests/concurrency/idempotency_reclaim_test.go`.                                                                                                                                                                                                  |
| `cmd/server`        | Runnable binary wiring DB, auth, router, and all background workers (expiry, outbox, waitlist/RAC promotion, quota release).                                                                                                                                                                                                                                         |

## Not yet built

- Observability wiring -- OpenTelemetry tracing and the specific Prometheus
  metrics listed in spec §41 are not instrumented; the error taxonomy and
  structured transaction boundaries are in place to make this a wiring
  task rather than a design task.
- Docker / docker-compose, k6 load-testing scripts, formal benchmarks
  (spec §54-55) -- not run in this environment; the concurrency tests here
  cover correctness under contention, not throughput/latency
  characterization at scale.
- True 2-per-berth RAC seat sharing (see `internal/rac/rac.go` doc comment
  for why this needs a schema/invariant change, not just application code).
