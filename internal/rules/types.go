// Package rules implements the allocation rule engine described in the
// brief (§17-20): a composable, ordered, deterministic pipeline that scores
// and filters candidate seats, kept entirely separate from the
// concurrency-control code in internal/allocation. Rules never touch the
// database, never sleep, never use randomness, and never depend on map
// iteration order -- given the same candidates and the same context, Rank
// always returns the same order (spec §19: "same inventory + same request
// + same rules + same system state => same result").
package rules

import (
	"github.com/example/railway-reservation/internal/inventory"
)

// Passenger captures the subset of a passenger's request that rules can
// score against. Kept minimal and independent of the reservation package's
// full passenger record so this package has no dependency on it.
type Passenger struct {
	Index           int
	BerthPreference string // "LOWER","UPPER","SIDE_LOWER","SIDE_UPPER","MIDDLE","ANY", or "" for none
	CoachPreference string // preferred coach_code, or "" for none
}

// AllocationContext is the read-only input every rule evaluates against.
// It never carries a *sql.Tx or any I/O handle -- rules are pure.
type AllocationContext struct {
	Candidate Candidate
	Passenger Passenger
}

// Candidate wraps an inventory.Seat plus whatever else future rules might
// need (kept as its own type, rather than exporting inventory.Seat
// directly, so this package's public API doesn't leak inventory's internal
// shape).
type Candidate struct {
	Seat inventory.Seat
}

// RuleResult is what one rule contributes for one (candidate, passenger)
// pair.
//
//   - Eligible=false removes the candidate from consideration entirely for
//     this passenger, regardless of what other rules score it.
//   - Score is additive across all rules that ran; higher is better.
//     Rules that only filter (no preference to express) return Score=0.
type RuleResult struct {
	Eligible bool
	Score    int
	Reason   string
}

// AllocationRule is the single extension point for business rules (spec
// §18). Concrete rules in rules.go implement this interface; Engine (in
// engine.go) composes an ordered list of them.
type AllocationRule interface {
	Name() string
	Evaluate(ctx AllocationContext) RuleResult
}
