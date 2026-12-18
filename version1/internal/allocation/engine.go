// Package allocation is the reservation coordinator's inner loop: it turns
// a validated request into either a set of committed inventory_allocations
// rows or a well-classified error. This is the centerpiece referenced by
// the brief's §62 -- everything else in the system (API handlers, payment,
// notifications) is a thin layer around this.
package allocation

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/google/uuid"

	"github.com/example/railway-reservation/internal/inventory"
	"github.com/example/railway-reservation/internal/platform/txutil"
	"github.com/example/railway-reservation/internal/rules"
)

// Request describes one atomic seat-allocation attempt: "give me SeatCount
// seats on TrainRunID (optionally restricted to ClassCode) for Segment,
// under ReservationID." A group/multi-passenger booking is one Request with
// SeatCount = passenger count, so all seats for the group are locked and
// allocated inside a single transaction -- never seat-by-seat across
// separate transactions, which is what would create the classic multi-seat
// deadlock shape described in the brief §10.
type Request struct {
	TrainRunID    uuid.UUID
	ClassCode     string // "" = any class
	ReservationID uuid.UUID
	Segment       inventory.SegmentRange
	SeatCount     int
	HoldDuration  time.Duration // 0 = allocate directly as CONFIRMED, no hold

	// Type distinguishes regular bookings from RAC/quota/waitlist-promotion
	// allocations. Defaults to inventory.AllocationRegular when the zero
	// value is passed. Waitlist promotion (internal/waitlist) is the only
	// caller expected to set inventory.AllocationWaitlistPromotion, and it
	// still goes through this exact function -- see the comment on
	// Allocate below re: invariant I5.
	Type inventory.AllocationType

	// Passengers optionally supplies per-passenger preferences used by the
	// rule engine to choose *which* of the available candidates each
	// passenger gets (berth/coach preference, spec §32). If nil, one
	// Passenger per seat is synthesized with Index 0..SeatCount-1 and no
	// preference, and Assignments[i].PassengerIndex == i in request order.
	Passengers []rules.Passenger
}

// Assigned is one committed allocation together with which passenger index
// (from Request.Passengers, or the synthesized 0..SeatCount-1 order) it was
// assigned to -- callers (internal/reservation) use this to link
// reservation_allocations rows to the correct passenger.
type Assigned struct {
	PassengerIndex int
	Allocation     inventory.Allocation
}

type Result struct {
	Allocations []Assigned
}

type Engine struct {
	db    *sql.DB
	repo  *inventory.Repo
	rules *rules.Engine
	retry RetryPolicy

	// candidateOverfetch controls how many extra candidates beyond
	// SeatCount are discovered per attempt, to absorb candidates that turn
	// out to be taken by the time locks are acquired (discovery-to-lock
	// race, see inventory.Repo.StillAvailable) without needing a whole new
	// attempt/transaction for small races, and to give the rule engine a
	// meaningfully sized pool to actually rank rather than a bare minimum.
	candidateOverfetch int
}

func NewEngine(db *sql.DB, repo *inventory.Repo, ruleEngine *rules.Engine, retry RetryPolicy) *Engine {
	if ruleEngine == nil {
		ruleEngine = rules.NewEngine(rules.DefaultRules())
	}
	return &Engine{db: db, repo: repo, rules: ruleEngine, retry: retry, candidateOverfetch: 8}
}

// Allocate is the public entry point. It validates the request, then runs
// the transactional attempt with bounded retry on transient concurrency
// errors only (see retry.go). This is the ONLY exported way to mutate
// inventory allocations in this codebase -- waitlist promotion
// (internal/waitlist) calls this same function rather than bypassing it,
// which is what guarantees promotion can't double-allocate (invariant I5):
// promotion cannot violate the overlap invariant because nothing about how
// it calls Allocate differs from a regular booking's call.
func (e *Engine) Allocate(ctx context.Context, req Request) (*Result, error) {
	if err := validate(req); err != nil {
		return nil, err
	}
	passengers := normalizePassengers(req)

	var result *Result
	err := runWithRetry(ctx, e.retry, func() error {
		r, err := e.attempt(ctx, req, passengers)
		if err != nil {
			return err
		}
		result = r
		return nil
	})
	if err != nil {
		return nil, err
	}
	return result, nil
}

func validate(req Request) error {
	if !req.Segment.Valid() {
		return ErrInvalidJourney
	}
	if req.SeatCount <= 0 {
		return ErrInvalidJourney
	}
	if req.ReservationID == uuid.Nil {
		return ErrInvalidJourney
	}
	if req.Passengers != nil && len(req.Passengers) != req.SeatCount {
		return ErrInvalidJourney
	}
	return nil
}

func normalizePassengers(req Request) []rules.Passenger {
	if req.Passengers != nil {
		return req.Passengers
	}
	ps := make([]rules.Passenger, req.SeatCount)
	for i := range ps {
		ps[i] = rules.Passenger{Index: i}
	}
	return ps
}

// attempt is exactly one transaction: begin -> discover -> lock (canonical
// order) -> revalidate under lock -> rule-based assignment -> insert ->
// commit. See docs/architecture.md §0 for the line-by-line rationale of
// each step and docs/concurrency.md for what's locked, in what order, and
// why.
func (e *Engine) attempt(ctx context.Context, req Request, passengers []rules.Passenger) (*Result, error) {
	var result *Result

	txErr := txutil.WithTx(ctx, e.db, func(tx *sql.Tx) error {
		limit := req.SeatCount + e.candidateOverfetch

		candidates, err := e.repo.CandidateSeats(ctx, tx, req.TrainRunID, req.ClassCode, req.Segment, limit)
		if err != nil {
			return err
		}
		if len(candidates) < req.SeatCount {
			return ErrNoInventory
		}

		// Canonical ordering is applied here (before locking) AND is
		// redundantly enforced by the ORDER BY inside LockSeats' query --
		// the query's ORDER BY is what actually governs Postgres's lock
		// acquisition order. This ordering is ONLY about deadlock
		// avoidance; it has no bearing on which seat a passenger prefers --
		// that's the rule engine's job, applied after locking, below.
		inventory.SortCandidatesCanonical(candidates)

		ids := make([]uuid.UUID, len(candidates))
		for i, c := range candidates {
			ids[i] = c.InventoryID
		}

		locked, err := e.repo.LockSeats(ctx, tx, ids)
		if err != nil {
			return mapInventoryErr(err)
		}

		// Re-check ALL locked candidates (not just the first SeatCount) so
		// the rule engine has the full still-available pool to rank, not
		// just whatever happened to lock first in canonical order. Before
		// checking, reclaim any stale HELD rows whose hold has expired --
		// this is the write-path half of lazy expiration (spec §13); see
		// inventory.Repo.ReclaimExpired for why it must happen here rather
		// than being purely a background-worker concern.
		available := make([]inventory.Seat, 0, len(locked))
		for _, s := range locked {
			if err := e.repo.ReclaimExpired(ctx, tx, s.InventoryID, req.Segment); err != nil {
				return err
			}
			ok, err := e.repo.StillAvailable(ctx, tx, s.InventoryID, req.Segment)
			if err != nil {
				return err
			}
			if ok {
				available = append(available, s)
			}
		}
		if len(available) < req.SeatCount {
			// Some locked candidates were claimed by a transaction that
			// committed between our unlocked discovery read and acquiring
			// the row lock. This is a normal, expected occurrence under
			// contention, not a bug -- it's exactly what ErrInventoryConflict
			// exists to classify: transient, safe to retry (a fresh
			// attempt will discover fresh candidates), bounded by
			// RetryPolicy.MaxAttempts.
			return ErrInventoryConflict
		}

		assignments, err := e.rules.Assign(available, passengers)
		if err != nil {
			if errors.Is(err, rules.ErrInsufficientCandidates) {
				return ErrInventoryConflict
			}
			return ErrRuleViolation
		}

		status := inventory.StatusConfirmed
		var holdExpiresAt *time.Time
		if req.HoldDuration > 0 {
			status = inventory.StatusHeld
			t := time.Now().Add(req.HoldDuration)
			holdExpiresAt = &t
		}
		allocType := req.Type
		if allocType == "" {
			allocType = inventory.AllocationRegular
		}

		allocs := make([]Assigned, 0, len(assignments))
		for _, a := range assignments {
			id, err := e.repo.InsertAllocation(
				ctx, tx, a.Seat.InventoryID, req.ReservationID, req.Segment,
				status, allocType, holdExpiresAt,
			)
			if err != nil {
				// Should not happen given the FOR UPDATE lock held above
				// for the whole transaction duration, but the exclusion
				// constraint is checked regardless -- if it ever does
				// fire, treat it exactly like any other conflict rather
				// than trusting that "this can't happen."
				return mapInventoryErr(err)
			}
			allocs = append(allocs, Assigned{
				PassengerIndex: a.PassengerIndex,
				Allocation: inventory.Allocation{
					ID: id, InventoryID: a.Seat.InventoryID, ReservationID: req.ReservationID,
					Segment: req.Segment, Status: status, Type: allocType,
					HoldExpiresAt: holdExpiresAt,
				},
			})
		}

		result = &Result{Allocations: allocs}
		return nil
	})

	if txErr != nil {
		return nil, txErr
	}
	return result, nil
}

func mapInventoryErr(err error) error {
	switch {
	case errors.Is(err, inventory.ErrExclusionViolation):
		return ErrInventoryConflict
	case errors.Is(err, inventory.ErrDeadlockDetected), errors.Is(err, inventory.ErrSerializationFailure):
		return ErrTransientConcurrency
	default:
		return err
	}
}
