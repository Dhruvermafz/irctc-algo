package rules

import (
	"sort"

	"github.com/example/railway-reservation/internal/inventory"
)

// Engine composes an ordered list of AllocationRule and turns "N passengers
// + M available candidate seats" into a deterministic seat assignment.
type Engine struct {
	rules []AllocationRule
}

func NewEngine(rules []AllocationRule) *Engine {
	if len(rules) == 0 {
		rules = DefaultRules()
	}
	return &Engine{rules: rules}
}

// Assignment pairs one passenger (by index into the original request) with
// one candidate seat.
type Assignment struct {
	PassengerIndex int
	Seat           inventory.Seat
}

// scored is an internal (candidate, total-score, eligible) tuple used only
// during ranking.
type scored struct {
	seat     inventory.Seat
	score    int
	eligible bool
}

// evaluate runs every rule in the pipeline against one (candidate,
// passenger) pair and combines the results: eligible only if every rule
// says eligible; score is the sum of every rule's score contribution. This
// is the literal implementation of spec §17's pipeline diagram
// (candidate -> rule engine -> filtering -> scoring).
func (e *Engine) evaluate(seat inventory.Seat, p Passenger) scored {
	total := 0
	eligible := true
	for _, r := range e.rules {
		res := r.Evaluate(AllocationContext{Candidate: Candidate{Seat: seat}, Passenger: p})
		if !res.Eligible {
			eligible = false
		}
		total += res.Score
	}
	return scored{seat: seat, score: total, eligible: eligible}
}

// Assign deterministically matches passengers to candidate seats.
//
// Algorithm (documented per spec §19 -- must stay stable, since callers
// depend on identical inputs producing identical output):
//
//  1. Passengers are processed in ascending Index order.
//  2. For each passenger, every not-yet-assigned candidate is scored
//     against that passenger's preferences.
//  3. The highest-scoring eligible candidate is chosen; ties are broken by
//     ascending CoachSeatID string (a stable, arbitrary-but-fixed total
//     order -- see DeterministicTieBreakRule).
//  4. That candidate is removed from the pool and the next passenger is
//     processed against the remaining pool.
//
// This is greedy, not globally-optimal group-continuity placement -- that
// refinement (spec §33, "group continuity score") is intentionally left for
// a follow-on iteration on top of this same interface; Assign already gives
// deterministic, auditable, preference-aware output, which is the
// correctness-critical property.
func (e *Engine) Assign(candidates []inventory.Seat, passengers []Passenger) ([]Assignment, error) {
	if len(candidates) < len(passengers) {
		return nil, ErrInsufficientCandidates
	}

	pool := make([]inventory.Seat, len(candidates))
	copy(pool, candidates)

	ps := make([]Passenger, len(passengers))
	copy(ps, passengers)
	sort.Slice(ps, func(i, j int) bool { return ps[i].Index < ps[j].Index })

	assignments := make([]Assignment, 0, len(ps))
	for _, p := range ps {
		if len(pool) == 0 {
			return nil, ErrInsufficientCandidates
		}

		scoredPool := make([]scored, 0, len(pool))
		for _, s := range pool {
			sc := e.evaluate(s, p)
			if sc.eligible {
				scoredPool = append(scoredPool, sc)
			}
		}
		if len(scoredPool) == 0 {
			return nil, ErrRuleViolation
		}

		sort.SliceStable(scoredPool, func(i, j int) bool {
			if scoredPool[i].score != scoredPool[j].score {
				return scoredPool[i].score > scoredPool[j].score // higher score first
			}
			return scoredPool[i].seat.CoachSeatID.String() < scoredPool[j].seat.CoachSeatID.String()
		})

		best := scoredPool[0].seat
		assignments = append(assignments, Assignment{PassengerIndex: p.Index, Seat: best})

		// remove best from pool
		next := pool[:0]
		for _, s := range pool {
			if s.InventoryID != best.InventoryID {
				next = append(next, s)
			}
		}
		pool = next
	}

	return assignments, nil
}
