package rules

// BerthPreferenceRule scores candidates by how well their berth type
// matches the passenger's stated preference. Never rejects a candidate
// (berth preference is "influence scoring, not an absolute guarantee" per
// spec §32) -- it only ever returns Eligible=true with a score contribution.
type BerthPreferenceRule struct{}

func (BerthPreferenceRule) Name() string { return "BerthPreferenceRule" }

func (BerthPreferenceRule) Evaluate(ctx AllocationContext) RuleResult {
	pref := ctx.Passenger.BerthPreference
	if pref == "" || pref == "ANY" {
		return RuleResult{Eligible: true, Score: 0, Reason: "no preference stated"}
	}
	if ctx.Candidate.Seat.BerthType == pref {
		return RuleResult{Eligible: true, Score: 100, Reason: "exact berth match"}
	}
	return RuleResult{Eligible: true, Score: 0, Reason: "berth mismatch, still acceptable"}
}

// CoachPreferenceRule scores candidates by coach match. Same
// "preferred/acceptable" (not absolute) semantics as berth preference.
type CoachPreferenceRule struct{}

func (CoachPreferenceRule) Name() string { return "CoachPreferenceRule" }

func (CoachPreferenceRule) Evaluate(ctx AllocationContext) RuleResult {
	pref := ctx.Passenger.CoachPreference
	if pref == "" {
		return RuleResult{Eligible: true, Score: 0, Reason: "no preference stated"}
	}
	if ctx.Candidate.Seat.CoachCode == pref {
		return RuleResult{Eligible: true, Score: 50, Reason: "exact coach match"}
	}
	return RuleResult{Eligible: true, Score: 0, Reason: "coach mismatch, still acceptable"}
}

// DeterministicTieBreakRule contributes no score of its own -- it exists so
// Engine.Rank has a documented, explicit final tie-breaker (spec §19:
// "use explicit priorities... deterministic tie breaker") rather than
// leaving equal-scored candidates in whatever order they happened to
// arrive in. The actual tie-break (by CoachSeatID) is applied by Engine
// after all rule scores are summed, not by this rule itself; it is kept
// here as a named, documented step in the pipeline for auditability.
type DeterministicTieBreakRule struct{}

func (DeterministicTieBreakRule) Name() string { return "DeterministicTieBreakRule" }

func (DeterministicTieBreakRule) Evaluate(ctx AllocationContext) RuleResult {
	return RuleResult{Eligible: true, Score: 0, Reason: "tie-break applied at ranking stage, not scoring stage"}
}

// DefaultRules returns the standard rule pipeline in priority order. Rules
// enabled/disabled per deployment can be composed by passing a different
// slice to NewEngine -- nothing in Engine hardcodes this list.
func DefaultRules() []AllocationRule {
	return []AllocationRule{
		BerthPreferenceRule{},
		CoachPreferenceRule{},
		DeterministicTieBreakRule{},
	}
}
