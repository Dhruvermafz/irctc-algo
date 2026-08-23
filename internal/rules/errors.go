package rules

import "errors"

var (
	// ErrInsufficientCandidates: fewer eligible candidates than passengers
	// requiring assignment.
	ErrInsufficientCandidates = errors.New("rules: insufficient candidates for passenger count")

	// ErrRuleViolation: a passenger has zero eligible candidates left in
	// the pool (every remaining candidate was rejected by at least one
	// rule).
	ErrRuleViolation = errors.New("rules: no eligible candidate for passenger")
)
