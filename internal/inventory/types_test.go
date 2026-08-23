package inventory

import (
	"testing"

	"github.com/google/uuid"
)

func TestSegmentRangeOverlaps(t *testing.T) {
	cases := []struct {
		name     string
		a, b     SegmentRange
		expected bool
	}{
		{"adjacent, no overlap", SegmentRange{0, 2}, SegmentRange{2, 4}, false},
		{"overlap by one segment", SegmentRange{0, 3}, SegmentRange{2, 4}, true},
		{"identical", SegmentRange{0, 4}, SegmentRange{0, 4}, true},
		{"disjoint far apart", SegmentRange{0, 1}, SegmentRange{3, 4}, false},
		{"b fully inside a", SegmentRange{0, 4}, SegmentRange{1, 2}, true},
		{"a fully inside b", SegmentRange{1, 2}, SegmentRange{0, 4}, true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := c.a.Overlaps(c.b); got != c.expected {
				t.Errorf("%v.Overlaps(%v) = %v, want %v", c.a, c.b, got, c.expected)
			}
			// symmetry
			if got := c.b.Overlaps(c.a); got != c.expected {
				t.Errorf("(symmetric) %v.Overlaps(%v) = %v, want %v", c.b, c.a, got, c.expected)
			}
		})
	}
}

func TestSegmentRangeValid(t *testing.T) {
	if !(SegmentRange{0, 1}).Valid() {
		t.Error("[0,1) should be valid")
	}
	if (SegmentRange{2, 2}).Valid() {
		t.Error("[2,2) should be invalid (empty range)")
	}
	if (SegmentRange{3, 1}).Valid() {
		t.Error("[3,1) should be invalid (inverted range)")
	}
}

// TestSortCandidatesCanonicalIsOrderIndependent proves the key deadlock-
// avoidance property directly: sorting the same seat set in any starting
// permutation always produces the identical resulting order. Two
// transactions that request the same seats in opposite order must end up
// locking them in the same order once passed through this function.
func TestSortCandidatesCanonicalIsOrderIndependent(t *testing.T) {
	runID := uuid.New()
	seatA := Seat{InventoryID: uuid.New(), TrainRunID: runID, CoachSeatID: uuid.New(), SeatPosition: 10}
	seatB := Seat{InventoryID: uuid.New(), TrainRunID: runID, CoachSeatID: uuid.New(), SeatPosition: 20}
	seatC := Seat{InventoryID: uuid.New(), TrainRunID: runID, CoachSeatID: uuid.New(), SeatPosition: 30}

	order1 := []Seat{seatA, seatB, seatC}
	order2 := []Seat{seatC, seatB, seatA}
	order3 := []Seat{seatB, seatC, seatA}

	SortCandidatesCanonical(order1)
	SortCandidatesCanonical(order2)
	SortCandidatesCanonical(order3)

	want := []int32{10, 20, 30}
	for _, got := range [][]Seat{order1, order2, order3} {
		if len(got) != 3 {
			t.Fatalf("expected 3 seats, got %d", len(got))
		}
		for i, s := range got {
			if s.SeatPosition != want[i] {
				t.Errorf("position mismatch at index %d: got %d, want %d", i, s.SeatPosition, want[i])
			}
		}
	}
}
