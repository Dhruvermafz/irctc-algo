# Architecture: Railway Reservation Engine

This is an inspired-by design, grounded in public knowledge of railway
reservation behavior (segment-based seat sharing, RAC/waitlist, quotas) and
in standard database/distributed-systems concurrency-control research. It is
**not** a reproduction of any proprietary system's internals.

## 0. The central question

> What is the smallest authoritative resource that must be serialized to
> guarantee that two concurrent reservations cannot allocate overlapping
> inventory?

**Answer: a single `(inventory_id, segment_range)` row in PostgreSQL,
protected by a GiST exclusion constraint, mutated inside one short ACID
transaction that takes row locks in a canonical order.**

Concretely:

- **What is locked?** The specific `inventory` rows (physical seats) that are
  candidates for the request — never the whole train run's inventory. Locked
  via `SELECT ... FOR UPDATE` on `inventory` rows in a deterministic order,
  immediately before insert of the `inventory_allocations` row.
- **Where is it stored?** PostgreSQL, single primary, in the
  `inventory_allocations` table, protected by a GiST `EXCLUDE` constraint on
  `(inventory_id, segment_range)` for rows with status in `('HELD',
  'CONFIRMED')`. This is the ultimate backstop even if application locking
  logic has a bug.
- **Who owns it?** Whichever Go process's goroutine currently holds the
  Postgres row lock inside its transaction. Ownership is transferred purely
  by transaction commit/rollback — there is no separate "lock owner" concept
  in the app tier.
- **How long is it locked?** Only for the duration of the allocation
  transaction (target: single-digit milliseconds) — never across an HTTP
  call to a payment provider, Kafka publish, or Redis call.
- **What happens if the process crashes mid-transaction?** PostgreSQL rolls
  the transaction back automatically; the row locks are released; no
  allocation row was ever committed. Nothing to recover.
- **What happens if the client retries?** The `Idempotency-Key` mechanism
  (durable table, keyed on `(user_id, idempotency_key)`) returns the
  original result rather than re-running allocation, whether the first
  attempt is still in flight, succeeded, or failed permanently.
- **What happens if payment succeeds after the hold expired?** This is an
  explicit race (see §6) resolved by re-validating the hold's
  `status`/`expires_at` transactionally at confirmation time, not by trusting
  the payment webhook's timing.
- **What happens with multi-seat requests?** All candidate inventory rows
  for one reservation attempt are locked together, in one transaction, in a
  single canonical order (§3) — never seat-by-seat across separate
  transactions.
- **What about partial route overlap?** Overlap is a *segment interval*
  question, not a *seat* question. `[0,3)` and `[2,4)` overlap on `[2,3)` and
  are rejected regardless of whether the two requests were for the "same"
  logical journey; `[0,2)` and `[2,4)` do not overlap and are both valid on
  the same physical seat. This is enforced identically whether the
  conflicting rows come from the same transaction or two concurrent ones.

## 1. Two paths, one authority

```
Client
  │
  ├── GET  /availability ──► Search/Read Path ──► cache / read replica
  │                             (eventually consistent, advisory only)
  │
  └── POST /reservations ──► Booking Path ──► Reservation Coordinator
                                                   │
                                              Rule Engine
                                                   │
                                              Inventory Engine
                                                   │
                                       PostgreSQL (single ACID txn)
                                                   │
                                          Outbox → Event Bus (async)
```

`GET /availability` **never** determines booking success. Every booking
request revalidates authoritative inventory inside its own transaction,
because availability computed even 5ms earlier can be stale under
contention (§21 of the brief).

Redis, where used, sits *beside* this path for caching/rate limiting only
(§4). It is never consulted to decide whether a seat is sold.

## 2. Inventory representation (chosen: interval + GiST exclusion)

Four options were evaluated:

| Option | Description | Verdict |
|---|---|---|
| A. seat × segment row | One row per seat per atomic segment | Rejected: write amplification (an N-segment journey on one seat = N rows), and "confirm" becomes a multi-row transaction with no single constraint capturing "no overlap" — you'd need application code to check adjacency, which is exactly the kind of invariant we want the DB to own. |
| B. seat with interval per allocation | One row per *allocation*, storing `[from_segment, to_segment)` | **Selected.** |
| C. bitmap of occupied segments | Seat row carries a bitmask of occupied segments | Rejected: bitmask mutation is a read-modify-write on a single hot row per seat, which serializes *all* allocation activity for that seat (including non-overlapping journeys) behind one row's lock, and doesn't naturally represent per-passenger ownership (needed for cancellation, audit, RAC promotion of a *specific* interval). |
| D. hybrid | Bitmap for fast candidate search + interval rows for truth | Rejected for v1: adds a second source of truth that must stay consistent with the interval rows; premature — interval rows already index efficiently for the access patterns we have (§ below). Revisit only if benchmarks show candidate-generation scans are the bottleneck. |

**Why B wins:** it matches the actual entity being created (a passenger's
claim to a seat for part of a journey), it lets PostgreSQL's native
`int4range` + GiST `EXCLUDE` constraint enforce the core physical invariant
declaratively (D3), it doesn't force unrelated non-overlapping bookings on
the same seat to contend for the same row, and it's directly auditable — the
allocation row *is* the audit record. Write amplification is minimal: one
row per passenger-seat, not per passenger-seat-atomic-segment.

The database-level guarantee:

```sql
ALTER TABLE inventory_allocations
  ADD CONSTRAINT excl_inventory_allocations_no_overlap
  EXCLUDE USING gist (
    inventory_id WITH =,
    segment_range WITH &&
  )
  WHERE (status IN ('HELD', 'CONFIRMED'));
```

This is not a performance optimization — it is the last line of defense.
Application-level candidate discovery and row locking make conflicts *rare*;
this constraint makes them *impossible*, including in the presence of
application bugs, isolation-level surprises, or future contributors who
don't fully internalize the concurrency model.

## 3. Deadlock avoidance: canonical lock ordering

Deadlocks are prevented by construction, not detected and retried:

**Canonical order:** `train_run_id → coach_seat.position → coach_seat_id`.
All candidate inventory IDs for one allocation attempt are sorted by this
key before any `SELECT ... FOR UPDATE`. Every code path that locks more than
one inventory row (single multi-seat booking, group booking, waitlist
promotion sweep) uses the *same* comparator.

Two transactions requesting `{Seat 10, 20, 30}` and `{Seat 30, 20, 10}`
both end up locking in the identical `10 → 20 → 30` order, so the standard
"hold-and-wait in reverse order" deadlock shape cannot occur. This is
verified directly by `tests/concurrency/multi_seat_no_deadlock_test.go`.

Why not just rely on Postgres's deadlock detector? It works, but it is a
*reactive* mechanism: it costs a detection cycle, aborts a victim
transaction, and forces the client-visible latency/complexity of a retry
path. Canonical ordering removes the failure mode at the source; the
detector remains as a safety net for cases we haven't anticipated (e.g. a
future feature that locks resources outside this discipline), not as the
primary mechanism.

## 4. Redis' role — explicitly bounded

Redis MAY be used for: rate limiting login/search endpoints, caching
`GET /availability` read-model results, ephemeral request coordination
(e.g. best-effort "someone is already viewing this seat" UI hints). Redis is
**never** used to answer "is this seat sold" for a real booking decision.

Failure-mode analysis for `SETNX`-style locking, which is why it is *not*
used as the seat-ownership mechanism:

- Redis unavailable/partitioned → app-tier lock cannot be acquired or
  released; if it were authoritative, this alone would either wrongly block
  all bookings or wrongly allow double-booking, depending on fail-open vs
  fail-closed choice. Neither is acceptable for ticket ownership.
- Process crash / GC pause past the lease TTL → another process can acquire
  the "lock" while the first process's in-flight Postgres transaction is
  still running, believing it now owns the seat exclusively. Two writers,
  zero real mutual exclusion.
- Clock skew → lease expiry judged inconsistently across nodes.
- DB commit succeeds but the Redis unlock call fails/times out → the "lock"
  outlives the transaction it was meant to protect, causing false
  contention for subsequent legitimate requests (self-inflicted denial of
  availability), while providing zero additional correctness once Postgres
  already committed.

None of these failure modes can cause double-booking *if Postgres is the
only thing that decides ownership* — worst case with Redis down is degraded
cache-hit rate on search, not corrupted inventory (invariant I8).

## 5. Isolation level

Default: **READ COMMITTED** plus explicit `SELECT ... FOR UPDATE` on the
specific candidate inventory rows, backed by the GiST exclusion constraint.

Why not SERIALIZABLE everywhere: SERIALIZABLE in Postgres uses predicate
locking / SSI and aborts transactions on detected serialization anomalies
under contention, which is exactly the "hot train" scenario (§24 of the
brief) — the worst possible place to add abort-and-retry overhead across
the whole read/write set. Because the allocation transaction already (a)
explicitly locks only the rows it's about to mutate and (b) has a
declarative uniqueness/overlap guarantee independent of transaction
ordering, READ COMMITTED + row locks + exclusion constraint gives the same
end correctness as SERIALIZABLE for this specific write path, at much lower
abort/retry cost. The trade-off being made explicit: READ COMMITTED permits
non-repeatable reads for *other* queries in the same transaction (e.g. a
plain read of `inventory` for a different candidate that isn't locked) —
that's acceptable here because every field the allocation decision depends
on is re-read under `FOR UPDATE` at decision time, not trusted from an
earlier unlocked read.

Where SERIALIZABLE *is* considered: none of the current core paths need it.
If a future rule requires cross-row invariants that can't be expressed as a
single exclusion constraint (e.g. "total confirmed allocations across all
seats in this quota ≤ N" without a dedicated counter row), SERIALIZABLE
or an explicit counter row with `FOR UPDATE` should be evaluated then,
scoped to that path only.

## 6. Explicit races

**Hold expiration vs. in-flight payment confirmation.** A hold has
`expires_at`. Confirmation is a transaction that does:
`SELECT allocation FOR UPDATE` → check `status = 'HELD' AND now() <
hold_expires_at` → if true, transition to `CONFIRMED`; if false, reject with
`ErrReservationExpired` regardless of what the payment provider says. The
payment-confirmed-but-hold-expired case is therefore not ambiguous: the
booking is not confirmed, and a compensating refund/reversal workflow (async,
outside this transaction) is triggered from the payment side. We choose
"hold wins" over "payment wins" because re-selling an expired hold's seat to
someone else must never be reversible by a late payment; the seat may
already be legitimately re-held by a different passenger by the time the
late payment arrives.

**Cancellation vs. waitlist promotion.** Cancellation transactionally marks
the allocation `CANCELLED`. A separate promotion worker claims waitlist
entries with `SELECT ... FOR UPDATE SKIP LOCKED` (queue-consumption pattern,
§28/§38 of the brief) so two workers can never promote the same entry, then
attempts allocation using the *same* inventory engine entry point as a
normal booking — it gets no special bypass of the exclusion constraint or
candidate revalidation. This means promotion races safely against a *new*
regular booking landing on the same freshly-released seat: exactly one wins,
by ordinary transactional conflict, not a bespoke code path.

## 7. Horizontal scaling / partitioning

The reservation coordinator is stateless and partitioned logically by
`train_run_id` (all resource IDs used for lock ordering are scoped within
one train run — journeys never span multiple train runs in one allocation).
This means:

- No distributed transaction is ever required across train runs.
- Coordinator instances can be scaled horizontally behind a load balancer
  with no coordinator-level shared state; correctness is enforced entirely
  by Postgres regardless of which instance a request lands on.
- If/when a single Postgres primary becomes the bottleneck, the natural
  shard key is `train_run_id` (e.g. hash or range partitioning by train run
  across multiple Postgres primaries), because no invariant in this design
  spans train runs.

## 8. Status of this build

Phases 1-8 of the staged build (schema, inventory engine, rule engine,
reservation holds, booking state machine + idempotency, payment
abstraction + outbox, RAC/waitlist promotion) are implemented and covered
by integration tests against real PostgreSQL. See `docs/status.md` for the
full package-by-package breakdown, what each concurrency/integration test
proves, and what remains (REST API layer, auth, observability wiring,
Docker/k6, benchmarks -- phases 9-10).
