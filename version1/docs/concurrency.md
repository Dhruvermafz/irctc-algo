# Concurrency Model

## 1. What is locked

Only `inventory` rows (physical seat × train run) that are **candidates**
for the current allocation request — never a whole train run's inventory,
never a whole coach. Candidate discovery (cheap, unlocked reads against the
read model / indexed queries) happens first; only the shortlist is locked.

## 2. Lock ordering

Canonical key: `(train_run_id, coach_seat.position, coach_seat_id)`.

Every code path that acquires more than one inventory lock in a single
transaction — multi-seat booking, group booking, waitlist promotion sweep —
sorts its candidate set by this key before issuing `SELECT ... FOR UPDATE`.
This is enforced in code by a single shared helper
(`inventory.SortCandidatesCanonical`), not duplicated per call site, so
there is exactly one place that can get the ordering wrong.

## 3. Why deadlocks cannot occur under normal operation

Two transactions can only deadlock on row locks if they acquire an
overlapping set of rows in *different* orders. Because every transaction
sorts its candidate set through the same comparator before locking, any two
transactions that both want, say, seats {10, 20, 30} will both lock 10, then
20, then 30. The "A waits for what B holds, B waits for what A holds" cycle
requires opposite acquisition order, which this design structurally
prevents. `tests/concurrency/multi_seat_no_deadlock_test.go` runs many
concurrent transactions requesting overlapping seat sets in randomized
request order and asserts zero deadlock errors are observed.

## 4. What happens during deadlock detection anyway

Canonical ordering covers the paths we control. If a future code path
(bug, or a new feature that doesn't go through the shared allocator) causes
a genuine deadlock, Postgres's detector aborts one transaction with
`SQLSTATE 40P01`. This is classified as `ErrTransientConcurrency` (§36) and
is safe to retry with bounded backoff, because the transaction had not
committed and holds no locks after rollback.

## 5. What happens on serialization failure

We do not run the allocation path at `SERIALIZABLE`, so classic SSI
serialization failures (`40001`) are not expected there. If they occur
(e.g. a future path opts into SERIALIZABLE), they are classified identically
to deadlocks — `ErrTransientConcurrency`, bounded retry, never blind
infinite retry.

## 6. What is authoritative

PostgreSQL. Specifically: the committed rows in `inventory_allocations`
plus the GiST exclusion constraint on `(inventory_id, segment_range)` for
`status IN ('HELD','CONFIRMED')`. Nothing in Redis, in-process memory, or a
cache is ever treated as authoritative for whether a seat is sold.

## 7. Idempotency

`idempotency_keys` is keyed on `(user_id, idempotency_key)`. Before running
allocation, the coordinator looks up the key:

- No row → insert a `PROCESSING` row (unique constraint prevents a
  concurrent duplicate from doing the same) in the *same* transaction as the
  allocation attempt, then proceed.
- Row exists, `request_hash` matches, `status = SUCCEEDED` → return the
  stored `response_body` verbatim; no allocation logic runs.
- Row exists, `request_hash` matches, `status = PROCESSING` → another
  attempt for this exact key is in flight (e.g. a racing retry); respond
  with a 409-class "in progress" so the client backs off and retries the
  *read*, never re-runs allocation concurrently for the same key.
- Row exists, `request_hash` differs → `ErrIdempotencyConflict`.

This guarantees I2: one idempotency key can never produce two successful
reservation resources, because the row that would let a second attempt
proceed doesn't exist until the first attempt's insert commits, and the
unique constraint makes "two processes both see 'no row' and both proceed"
impossible.

## 8. How holds work

A hold is represented both as `inventory_allocations.status = 'HELD'`
(the thing the exclusion constraint actually protects) and as a
`reservation_holds` row carrying `expires_at` for query/reporting
convenience. Validity is **not** cached: every read that needs to know "is
this hold still good" re-checks `status` and `expires_at` transactionally
at the moment it matters (confirmation, cancellation, promotion), never
based on a value read earlier in the request lifecycle.

Expiration is handled two ways, matching spec §13's "correctness must not
depend on the worker running at the exact expiration timestamp":

- **Lazy, on the write path.** `inventory.Repo.ReclaimExpired` runs inside
  every allocation attempt, before the availability check: it transitions
  any stale `HELD` rows (past `hold_expires_at`) overlapping the requested
  segment to `EXPIRED`, in the same transaction, before deciding whether
  the segment is free. This is necessary because a GiST exclusion
  constraint's partial-index predicate can't reference `now()` (not
  immutable), so a stale `HELD` row keeps blocking the constraint until
  something actually flips its status — the write path can't just wait for
  the background worker.
- **Active, via a background sweep.** `reservation.ExpireWorker.SweepOnce`
  periodically claims `reservation_holds` rows past `expires_at` and
  expires their reservations, so holds that are never touched again by a
  write (no retry, no confirmation attempt) still get cleaned up.

Additionally, `reservation.Coordinator.ConfirmAfterPayment` checks
`hold_expires_at` itself at confirmation time and expires the reservation
inline if the hold has lapsed, rather than confirming a stale hold and
relying on the sweep to catch the inconsistency after the fact
(docs/architecture.md §6).

## 8a. The atomic claim pattern for SKIP LOCKED workers

Both `ExpireWorker.SweepOnce` and `waitlist.PromotionWorker.SweepOnce`
claim work with a single statement of the shape:

```sql
UPDATE <queue_table>
SET status = 'PROCESSING', ...
WHERE id IN (
    SELECT id FROM <queue_table>
    WHERE <ready-to-process filter>
    ORDER BY <fairness order>
    FOR UPDATE SKIP LOCKED
    LIMIT $n
)
RETURNING id, ...
```

This single-statement form is required, not a style preference: outside an
explicit transaction, PostgreSQL runs each statement in its own
autocommitted transaction, so a lock taken by a bare `SELECT ... FOR UPDATE
SKIP LOCKED` is released the instant that `SELECT` finishes. A `SELECT`
claim step followed by a *separate* `UPDATE ... WHERE status = 'WAITING'`
provides no real exclusion between two concurrent workers — both can pass
the `SELECT`, and unless the follow-up `UPDATE`'s affected-row-count is
checked, both can wrongly believe they claimed the same row. Folding the
`SELECT` into the `UPDATE`'s subquery makes the whole claim — lock,
skip-already-locked, mark claimed — one atomic operation, which is what
actually guarantees two workers claim disjoint sets of rows. (This was
found and fixed via the integration test
`TestWaitlistPromotionNoDoubleAllocation` during development — the earlier,
two-statement version passed code review but failed under real concurrency,
which is exactly the kind of bug this project's testing strategy, spec §44,
is meant to catch.)

## 9. How waitlist promotion works

A background worker claims waitlist rows via the atomic claim pattern
above (§8a), ordered by `(priority, sequence_no)`, so two workers can never
claim the same entry. For each claimed entry the worker calls the *same*
`allocation.Allocate` entry point a normal booking uses — no special
"promotion bypass" of candidate revalidation or the exclusion constraint.
This guarantees I5 by construction: promotion cannot double-allocate,
because allocation itself cannot double-allocate. Entries whose allocation
attempt finds no inventory are reset to `WAITING` (never dropped) for the
next sweep.

## 10. How horizontal scaling works

See `docs/architecture.md` §7 — coordinators are stateless, partition key is
`train_run_id`, no cross-partition distributed transaction is required
anywhere in the current design.

## 11. Idempotency claim vs. business transaction: not one transaction

`reservation.Coordinator.CreateHeld` does NOT wrap the idempotency claim,
the allocation attempt(s), and reservation-record persistence in one single
transaction. `allocation.Engine.Allocate` manages its own bounded-retry
loop across potentially several short transactions; forcing that inside one
outer transaction would mean holding the idempotency claim's row open for
the retry loop's entire duration — exactly the kind of long-held lock this
design avoids everywhere else. Instead it's four steps, each its own short
transaction: claim the key -> run allocation -> persist the reservation ->
complete the key. This still satisfies I2 (see the full rationale in the
doc comment on `Coordinator` in `internal/reservation/coordinator.go`) because
the claim step's atomic insert means only one caller ever proceeds past it
for a given key. What it gives up versus a single all-encompassing
transaction is documented there too, along with the follow-up (a TTL-based
stale-PROCESSING-key reclaim) needed to fully close that gap.
