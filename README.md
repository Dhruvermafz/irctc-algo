# RailSutra — an unconventional mock railway reservation system

One Go binary (standard library only, no database) that runs:

| URL | What |
|---|---|
| `http://localhost:8080/` | **Passenger site**: search, seat availability, book, simulated payment, e-ticket, cancel, PNR status, schedule and live status |
| `http://localhost:8080/admin/` | **Ops console**: dashboard, Flood Lab, seat maps, run operations, bookings, refunds, users, RBAC, fraud watch, settings, ledger |
| `http://localhost:8080/api/...` | JSON API used by both |

> **Everything is mock data.** RailSutra is a fictional brand. Station names are real cities; trains, timetables, fares, users and payments are all invented. It isn't affiliated with IRCTC or Indian Railways. The site looks and works like an Indian rail booking site but carries its own name and a "mock" banner on every page. The payment gateway only offers buttons to simulate success or failure, and it never asks for card or bank details.

## Run it

```bash
go run ./cmd/railsutra            # or: go build -o railsutra ./cmd/railsutra && ./railsutra
# flags: -addr :8080   -seed 1500   (mock bookings created at startup)
```

Requires Go 1.22+. The built frontend is already in `web/dist` and embedded in the binary, so Node isn't needed just to run it.

### Frontend (Vite + React + TypeScript + Tailwind v4 + shadcn/ui)

The source is in `frontend/`. A single SPA serves both the passenger site (`/`) and the ops console (`/admin`).

```bash
cd frontend
npm install
npm run dev        # http://localhost:5173, proxies /api to the Go server on :8080
npm run build      # type-checks, then writes ../web/dist (re-run `go build` to embed it)
```

The shadcn/ui components live in `frontend/src/components/ui` (new-york style, `components.json` included). You can add more with `npx shadcn@latest add <component>`.

### What the passenger site covers (IRCTC-style, decluttered)

| IRCTC feature | RailSutra |
|---|---|
| Book ticket widget (from/to, date, class, quota, concession, flexible date, available berths only) | Searchable station comboboxes, Today/Tomorrow/Day-after chips, concession only shown for GN quota |
| Train list with filters & sorting | Class, train type, departure/arrival time-slot filters; sort by departure, arrival, fastest, most seats; 7-day date strip |
| Class availability + next 6 days | Click a class to open a 6-day (7 with flexible date) availability calendar with fare breakup and Book button |
| Passenger details | Master list picker, berth preference, food choice (pantry trains), auto-lower-berth for seniors |
| Booking options | Book only if all confirmed, at least one lower berth, all in same coach, auto-upgradation, travel insurance. If a condition can't be met, nothing is booked |
| Review & payment | Berths shown as already allotted, hold countdown, simulated gateway (UPI/Card/Net banking/Wallet, success or failure) |
| E-ticket | Printable mock ticket, live passenger status with promotion count, history |
| Cancellation / TDR | Partial or full cancel with refund estimate; TDR filing (reviewed in the console's TDR queue) |
| My Transactions | Upcoming / completed / cancelled tabs, search, sort by journey or booking date, TDR history |
| PNR enquiry, train schedule, live status, chart vacancy | All public; vacancy shows free hops per berth after chart preparation |
| Profile master list | Save up to 20 frequent travellers |

| Login | Password | Role | Sees |
|---|---|---|---|
| `superadmin` | `super123` | SUPER_ADMIN | everything, incl. system settings & ledger tamper demo |
| `admin` | `admin123` | ADMIN | everything except system settings |
| `staff` | `staff123` | STAFF | bookings, counter booking, payments, read-only ops |
| `demo` | `demo123` | CUSTOMER | passenger site |
| `cust01`..`cust40` | `pass123` | CUSTOMER | passenger site |

Tests: `go test -race ./...`

## What's unconventional (vs. the original Postgres engine)

The original `railway-reservation` project serialised seat ownership in PostgreSQL. It used row locks taken in canonical order, a GiST exclusion constraint over `int4range`, and `SKIP LOCKED` workers. RailSutra keeps the same invariants and state machine but gets them a different way:

1. **One goroutine conductor per train run (actor model).** Every read and write for a train on a date is a closure sent to that run's inbox and executed one at a time. This removes the need for row locks, lock ordering, deadlock retries and mutexes on inventory: serialisation is structural. Different runs proceed fully in parallel (`internal/engine/run.go`).
2. **Berths are `uint64` segment bitmasks.** A journey from stop *i* to stop *j* needs bits `[i, j)`. It fits if `occupancy & mask == 0`. One berth carries several passengers on non-overlapping hops, the same idea as the original `int4range && int4range` check reduced to a single AND instruction.
3. **"Berth Tetris" allocation.** The scorer prefers berths whose existing occupancy touches the new journey end to end. It avoids splitting pristine berths, so long through journeys stay bookable. It also keeps families in one coach and bay and gives seniors (and women 45+) lower berths (`internal/engine/alloc.go`).
4. **Segment-aware RAC/WL promotion.** Any release runs RAC→CNF, then WL→CNF/RAC, until nothing moves. A short-hop waitlister can move ahead in the queue only when nobody ahead fits the freed hops.
5. **Hash-chained event ledger.** Every booking, payment, promotion and admin action is appended to a SHA-256 chain and streamed live (SSE) to the console. *Verify* re-hashes the chain. *Tamper demo* edits a past event so you can watch verification fail (`internal/ledger`).
6. **Built-in invariant auditor.** This rebuilds every berth bitmap from passenger records and checks for overlaps, drift and queue consistency. It runs after every flood and on demand.

Carried over from the original: the reservation state machine (HELD → CONFIRMED / EXPIRED / FAILED / CANCELLED), idempotency keys, hold expiry, quotas, RAC/WL, and the RBAC roles, permissions and rank-based escalation policy (extended with ops permissions).

## Flood Lab (Admin → Flood Lab, needs `flood:run`)

| Mode | What it does |
|---|---|
| **storm** | random trains, dates, classes, segments, 1–N passengers, some Tatkal |
| **rush** | everyone books one train/date/class (Tatkal-style contention on one actor) |
| **retry-storm** | each logical booking is sent 3× concurrently with the same `Idempotency-Key`. The report proves that each request created at most one PNR |
| **churn** | heavy cancellations to exercise promotion chains |

Each mode can run **via HTTP** (full stack: auth, JSON, idempotency, real sockets) or **via engine** (the core alone). Knobs include total, concurrency (≤1000), passengers per booking, and the percentage paid, failed or cancelled. The live report shows progress, bookings/sec, p50/p90/p99 latency and the outcome mix. When the flood ends, the invariant audit runs and the result appears with the report.

Measured in a 2-vCPU sandbox: **~3,200 bookings/s over HTTP** (p99 ≈ 120 ms at 200 concurrent clients) and **~75,000/s via the engine** on a single train (p99 ≈ 11 ms at 300 workers). The audit passed every time.

Start one from the API:
```bash
TOKEN=$(curl -s -XPOST localhost:8080/api/auth/login -d '{"username":"superadmin","password":"super123"}' | jq -r .token)
curl -XPOST localhost:8080/api/admin/flood -H "Authorization: Bearer $TOKEN" \
  -d '{"mode":"storm","via":"http","total":20000,"concurrency":200,"paxMin":1,"paxMax":4,"payPct":75,"failPayPct":5,"cancelPct":8}'
curl localhost:8080/api/admin/flood -H "Authorization: Bearer $TOKEN"
```

## Admin console privileges

| Section | Permission(s) | Abilities |
|---|---|---|
| Dashboard | `inventory:view` | KPIs, attempts/sec chart, outcome mix, busiest runs, live ledger stream |
| Flood Lab | `flood:run` | load/contention/idempotency tests + invariant audit |
| System Health | `system:health` | goroutines, heap, GC, actor count, inbox depth, on-demand audit |
| Train Runs & Seat Maps | `inventory:view` + per action | per-hop seat map, RAC/WL queues; **cancel run** (auto full refunds), **restore**, **set delay** (`train:manage`); **prepare chart** (drops WL with refund) (`chart:prepare`); **release quotas to GN** (`quota:manage`); **add coach** (promotes waitlist immediately) (`inventory:manage`) |
| Train Catalog | `train:view` / `train:manage` | list trains; create a new train with route, days and consist |
| Quotas & Settings | `quota:view` / `quota:manage` / `system:manage` | booking window, maintenance mode, Tatkal window, hold TTL, WL limit, max passengers, ARP days, rate limit, fraud threshold, site announcement |
| Bookings / PNR | `reservation:view_any` | search by PNR, name, user, train, date, status, channel; full detail and history |
| | `reservation:cancel_any` | cancel any passenger(s); a reason means a full refund |
| | `reservation:confirm` | force-confirm a held booking (cash) |
| | `refund:issue` | manual TDR/goodwill refund |
| Counter Booking | `reservation:confirm` | book and confirm for a walk-in passenger |
| Payments, refunds & TDR | `payment:view` / `refund:issue` | gateway intents, captured/failed/refunded, net revenue; TDR queue with approve (refund) / reject |
| Users | `user:*`, `role:assign` | search, create, suspend (kills sessions), reactivate, grant/revoke roles |
| Roles & Permissions | `role:*`, `permission:assign` | permission matrix, custom roles, activate/deactivate |
| Fraud Watch | `user:view` (+`user:suspend`) | booking-velocity suspects, one-click suspend |
| Ledger & Audit Trail | `audit:view`, `ledger:verify`, `system:manage` | filter events, verify the hash chain, tamper demo, repair |

The escalation policy is enforced server-side. You can only act on users and roles ranked below you, and only grant permissions you hold yourself. SUPER_ADMIN's permissions are immutable, and the last SUPER_ADMIN can't be removed.

## Domain rules (mock)

- Classes 1A, 2A, 3A, SL, CC, 2S with realistic berth layouts (LB/MB/UB/SL/SU, WS/MS/AS).
- Quotas: **GN**; **TQ** Tatkal (every 4th berth, only while the window is open, max 4 passengers, surcharge, no refund on a confirmed cancel); **LD** ladies; **SS** senior/lower berth; **RAC** side-lowers (2 passengers each).
- Fare = distance × class rate (with a minimum) + reservation charge + superfast charge + Tatkal + 5% GST on AC classes.
- Holds last `holdTtlSeconds` (default 300). An unpaid hold expires and frees its berths, which triggers promotions.
- Cancellation: CNF loses a flat class charge, RAC/WL lose ₹60 clerkage, and Tatkal CNF gets nothing back. A railway-initiated cancel gets a full refund.
- Chart preparation removes the remaining waitlist (refunded) and allows only current bookings on free berths.
- Per-user booking rate limit (staff and bots exempt) and a fraud velocity list.

## Layout

```
cmd/railsutra/        main: wiring, seed, HTTP server
internal/core/        stations, trains, classes, berth layouts, fares, MOCK catalogue
internal/engine/      actor-per-run engine, allocation, promotion, payments, audit (+ tests)
internal/ledger/      hash-chained journal + live fan-out
internal/iam/         users, sessions, roles, permissions, escalation policy
internal/flood/       Flood Lab load generator (HTTP or engine)
internal/seed/        mock users and bookings
internal/api/         REST API + SSE + static serving
frontend/             Vite + React + TS + Tailwind + shadcn/ui source (site + console)
web/dist/             built frontend, embedded into the Go binary
```

State is in memory and resets on restart. That's intentional for a mock and for flood testing.
