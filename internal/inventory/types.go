// Package inventory owns the physical-seat / journey-segment domain model
// and the low-level, transaction-scoped operations over it. It has no
// knowledge of HTTP, payments, or business rules -- see internal/allocation
// and internal/rules for those.
package inventory

import (
	"time"

	"github.com/google/uuid"
)

// AllocationStatus mirrors the CHECK constraint on
// inventory_allocations.status.
type AllocationStatus string

const (
	StatusHeld      AllocationStatus = "HELD"
	StatusConfirmed AllocationStatus = "CONFIRMED"
	StatusReleased  AllocationStatus = "RELEASED"
	StatusExpired   AllocationStatus = "EXPIRED"
	StatusCancelled AllocationStatus = "CANCELLED"
)

// active reports whether a status counts toward the overlap invariant --
// must match the WHERE clause of excl_inventory_allocations_no_overlap.
func (s AllocationStatus) active() bool {
	return s == StatusHeld || s == StatusConfirmed
}

type AllocationType string

const (
	AllocationRegular           AllocationType = "REGULAR"
	AllocationRAC               AllocationType = "RAC"
	AllocationQuota             AllocationType = "QUOTA"
	AllocationWaitlistPromotion AllocationType = "WAITLIST_PROMOTION"
)

// SegmentRange is a half-open interval [From, To) over route_segments'
// sequence_no, matching the database's INT4RANGE representation exactly.
// A journey A(0) -> C(2) occupies segments {0, 1}, i.e. From=0, To=2.
type SegmentRange struct {
	From int32
	To   int32
}

// Overlaps reports whether two half-open ranges share any segment. This is
// the application-level mirror of the GiST exclusion constraint's `&&`
// operator -- used for cheap pre-validation before hitting the database,
// never as the sole source of truth.
func (r SegmentRange) Overlaps(other SegmentRange) bool {
	return r.From < other.To && other.From < r.To
}

func (r SegmentRange) Valid() bool {
	return r.From < r.To
}

// Seat is a physical seat belonging to one train run (an `inventory` row).
// BerthType/CoachCode/ClassCode are denormalized read-only metadata carried
// alongside the row purely so the rule engine (internal/rules) can score
// candidates without a second round-trip; they are never used as part of
// the locking/ordering key (that's SeatPosition/CoachSeatID only, see
// ordering.go) so enriching this struct can never change lock semantics.
type Seat struct {
	InventoryID  uuid.UUID
	TrainRunID   uuid.UUID
	CoachSeatID  uuid.UUID
	SeatPosition int32
	BerthType    string
	CoachCode    string
	ClassCode    string
}

// Allocation is one passenger-seat claim over a segment range
// (`inventory_allocations` row).
type Allocation struct {
	ID            uuid.UUID
	InventoryID   uuid.UUID
	ReservationID uuid.UUID
	Segment       SegmentRange
	Status        AllocationStatus
	Type          AllocationType
	HoldExpiresAt *time.Time
}
