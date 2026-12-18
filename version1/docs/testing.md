# Testing

## Why the concurrency tests aren't mocked

The thing under test in `tests/concurrency/` is PostgreSQL's own locking,
`SKIP LOCKED`, and exclusion-constraint behavior. Mocking the database
would mean testing a fake implementation of the exact mechanism the whole
design rests on. So these tests require a real, running PostgreSQL:

```bash
export RAILWAY_TEST_DSN="postgres://postgres:postgres@localhost:5432/railway_reservation?sslmode=disable"
go test ./tests/concurrency/... -v
```

## What each test proves

| Test                                                        | Setup                                                                        | Invariant checked                                                                                                |
| ----------------------------------------------------------- | ---------------------------------------------------------------------------- | ---------------------------------------------------------------------------------------------------------------- |
| `TestSingleSeatContention`                                  | 1000 concurrent booking attempts for one physical seat                       | Exactly 1 succeeds — verified both from API-level results and an independent DB count                            |
| `TestMultiSeatNoDeadlock`                                   | Many concurrent 2-seat requests against a deliberately contended 3-seat pool | Zero deadlocks survive bounded retry, because every multi-seat lock acquisition uses the same canonical ordering |
| `TestPropertyRandomizedConcurrentBookingsPreserveInvariant` | Random journeys/seat-counts/hold-durations fired from 60 concurrent workers  | No two active allocations on the same physical seat ever overlap in journey segments                             |
| `TestReservationLifecycle_HoldConfirmCancel`                | Full booking lifecycle through `reservation.Coordinator`                     | `HELD → CONFIRMED → CANCELLED` succeeds; invalid double-transitions are rejected                                 |
| `TestReservationLifecycle_HoldExpiresAndRefusesConfirm`     | Confirmation attempted after the hold window has passed                      | A late confirmation is refused, and the seat becomes bookable again immediately                                  |
| `TestIdempotencyKeyPreventsDuplicateReservations`           | 20 concurrent identical requests sharing one idempotency key                 | Exactly one reservation is ever created                                                                          |
| `TestWaitlistPromotionNoDoubleAllocation`                   | Two `PromotionWorker`s racing against a 10-entry queue for 3 seats           | Exactly 3 promotions; no entry is ever double-promoted                                                           |
| RBAC tests (`rbac_test.go`)                                 | Role/permission checks across admin endpoints                                | Authorization is enforced per-handler, not just at the middleware boundary                                       |
| RAC promotion tests (`rac_promotion_test.go`)               | RAC queue promoted via the shared allocation entry point                     | RAC promotion races safely against regular bookings and other RAC promotions                                     |
| Quota release tests (`quota_release_test.go`)               | Time-based quota-to-general-inventory transition                             | Released seats become bookable without disturbing existing confirmed bookings                                    |
| `TestIdempotencyKeyReclaim` (`idempotency_reclaim_test.go`) | Stale `PROCESSING` idempotency keys                                          | Reclaim logic doesn't create duplicate reservations                                                              |

Plus unit tests in `internal/inventory` for segment-overlap math and
canonical-ordering order-independence — no database required.

## A real bug this suite caught

The first version of the `SKIP LOCKED` worker claim pattern used a bare
`SELECT ... FOR UPDATE SKIP LOCKED` followed by a separate `UPDATE`, which
provides no real mutual exclusion outside an explicit transaction
(PostgreSQL autocommits each bare statement). `TestWaitlistPromotionNoDoubleAllocation`
caught it immediately as an "invalid state transition" error from two
workers promoting the same entry. The fix folds the claim into a single
atomic `UPDATE ... FROM (SELECT ... FOR UPDATE SKIP LOCKED) RETURNING`
statement. Full writeup: `docs/concurrency.md` §8a, ADR-012.

This is the kind of result that's worth highlighting in a portfolio
context: the test suite didn't just document intended behavior, it found
a genuine concurrency bug during development.
