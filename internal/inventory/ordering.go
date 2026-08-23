package inventory

import "sort"

// SortCandidatesCanonical sorts candidate seats into the single canonical
// lock-acquisition order used everywhere in the system:
// (train_run_id, seat_position, coach_seat_id).
//
// This is the ONLY place the ordering is defined. Every code path in
// internal/allocation that needs to lock more than one inventory row in a
// single transaction MUST route its candidate set through this function
// first. Two transactions requesting overlapping seat sets in different
// request order will, after this sort, acquire locks in the identical
// order, which is what makes deadlocks structurally impossible for this
// code path (see docs/concurrency.md #2-3 and ADR-003).
//
// train_run_id is included in the key even though a single allocation
// request never spans multiple train runs, purely so the comparator has
// one universal, total, and stable ordering regardless of future callers.
func SortCandidatesCanonical(seats []Seat) {
	sort.SliceStable(seats, func(i, j int) bool {
		a, b := seats[i], seats[j]
		if a.TrainRunID != b.TrainRunID {
			return a.TrainRunID.String() < b.TrainRunID.String()
		}
		if a.SeatPosition != b.SeatPosition {
			return a.SeatPosition < b.SeatPosition
		}
		return a.CoachSeatID.String() < b.CoachSeatID.String()
	})
}
