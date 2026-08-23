package reservation

import (
	"context"
	"database/sql"
	"time"

	"github.com/google/uuid"
	"github.com/lib/pq"
)

type Repo struct{}

func NewRepo() *Repo { return &Repo{} }

// InsertReservation creates the reservation row with a freshly generated,
// collision-retried PNR (see pnr.go), returning the assigned PNR.
func (r *Repo) InsertReservation(ctx context.Context, tx *sql.Tx, res Reservation) (string, error) {
	return insertWithFreshPNR(ctx, tx, func(pnr string) error {
		const q = `
			INSERT INTO reservations
			    (id, pnr, user_id, train_run_id, from_station_id, to_station_id,
			     from_segment_no, to_segment_no, status, quota_code, passenger_count, hold_expires_at)
			VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12)
		`
		_, err := tx.ExecContext(ctx, q,
			res.ID, pnr, res.UserID, res.TrainRunID, res.FromStationID, res.ToStationID,
			res.Segment.From, res.Segment.To, res.Status, nullableStr(res.QuotaCode),
			res.PassengerCount, res.HoldExpiresAt,
		)
		return err
	})
}

func (r *Repo) InsertPassenger(ctx context.Context, tx *sql.Tx, reservationID uuid.UUID, p Passenger) (uuid.UUID, error) {
	id := uuid.New()
	const q = `
		INSERT INTO reservation_passengers
		    (id, reservation_id, passenger_index, name, age, gender, berth_preference, coach_preference)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8)
	`
	_, err := tx.ExecContext(ctx, q, id, reservationID, p.Index, p.Name,
		nullableInt(p.Age), nullableStr(p.Gender), nullableStr(p.BerthPreference), nullableStr(p.CoachPreference))
	return id, err
}

func (r *Repo) LinkAllocation(ctx context.Context, tx *sql.Tx, reservationID, passengerID, inventoryAllocationID uuid.UUID) error {
	const q = `
		INSERT INTO reservation_allocations (reservation_id, passenger_id, inventory_allocation_id)
		VALUES ($1,$2,$3)
	`
	_, err := tx.ExecContext(ctx, q, reservationID, passengerID, inventoryAllocationID)
	return err
}

func (r *Repo) InsertHold(ctx context.Context, tx *sql.Tx, reservationID uuid.UUID, expiresAt time.Time) (uuid.UUID, error) {
	id := uuid.New()
	const q = `
		INSERT INTO reservation_holds (id, reservation_id, status, expires_at)
		VALUES ($1,$2,'ACTIVE',$3)
	`
	_, err := tx.ExecContext(ctx, q, id, reservationID, expiresAt)
	return id, err
}

// LockReservation locks and returns the reservation row, for use before any
// status transition (spec §37: every transition is validated against the
// current, freshly-locked state, never a value read earlier in the
// request).
func (r *Repo) LockReservation(ctx context.Context, tx *sql.Tx, id uuid.UUID) (Reservation, error) {
	const q = `
		SELECT id, pnr, user_id, train_run_id, from_station_id, to_station_id,
		       from_segment_no, to_segment_no, status, coalesce(quota_code,''),
		       passenger_count, hold_expires_at
		FROM reservations
		WHERE id = $1
		FOR UPDATE
	`
	var res Reservation
	var userID uuid.NullUUID
	err := tx.QueryRowContext(ctx, q, id).Scan(
		&res.ID, &res.PNR, &userID, &res.TrainRunID, &res.FromStationID, &res.ToStationID,
		&res.Segment.From, &res.Segment.To, &res.Status, &res.QuotaCode,
		&res.PassengerCount, &res.HoldExpiresAt,
	)
	if userID.Valid {
		res.UserID = userID.UUID
	}
	return res, err
}

func (r *Repo) UpdateStatus(ctx context.Context, tx *sql.Tx, id uuid.UUID, status Status) error {
	const q = `UPDATE reservations SET status = $2, updated_at = now() WHERE id = $1`
	_, err := tx.ExecContext(ctx, q, id, status)
	return err
}

// AllocationIDsForReservation returns the inventory_allocation_ids linked
// to a reservation, for bulk status transitions (confirm/cancel/expire).
func (r *Repo) AllocationIDsForReservation(ctx context.Context, tx *sql.Tx, reservationID uuid.UUID) ([]uuid.UUID, error) {
	rows, err := tx.QueryContext(ctx, `
		SELECT inventory_allocation_id FROM reservation_allocations WHERE reservation_id = $1
	`, reservationID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []uuid.UUID
	for rows.Next() {
		var id uuid.UUID
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out = append(out, id)
	}
	return out, rows.Err()
}

// UpdateAllocationsStatus transitions a set of inventory_allocations rows
// (identified by ID, already implicitly protected because the caller holds
// the parent reservation lock and these IDs were read under that lock) to a
// new status. Used by confirm/cancel/expire -- never by the core seat
// allocation path itself.
func (r *Repo) UpdateAllocationsStatus(ctx context.Context, tx *sql.Tx, ids []uuid.UUID, status string) error {
	if len(ids) == 0 {
		return nil
	}
	const q = `
		UPDATE inventory_allocations
		SET status = $2, updated_at = now()
		WHERE id = ANY($1)
	`
	_, err := tx.ExecContext(ctx, q, pq.Array(ids), status)
	return err
}

func (r *Repo) UpdateHoldStatus(ctx context.Context, tx *sql.Tx, reservationID uuid.UUID, status string) error {
	// Matches ACTIVE (the normal case) and PROCESSING (the transient
	// marker ExpireWorker.SweepOnce sets while atomically claiming a hold
	// for expiry -- see reservation/expire.go) so expireLocked's own
	// transition still applies regardless of which of those two states the
	// row was in when this reservation got locked.
	const q = `
		UPDATE reservation_holds
		SET status = $2, released_at = now()
		WHERE reservation_id = $1 AND status IN ('ACTIVE', 'PROCESSING')
	`
	_, err := tx.ExecContext(ctx, q, reservationID, status)
	return err
}

// GetByID is a read-only (no lock) lookup for API GET handlers. Unlike
// LockReservation, this does not take FOR UPDATE and must never be used as
// input to a status transition -- transitions always re-read under
// LockReservation inside their own transaction.
func (r *Repo) GetByID(ctx context.Context, db *sql.DB, id uuid.UUID) (Reservation, error) {
	const q = `
		SELECT id, pnr, user_id, train_run_id, from_station_id, to_station_id,
		       from_segment_no, to_segment_no, status, coalesce(quota_code,''),
		       passenger_count, hold_expires_at
		FROM reservations
		WHERE id = $1
	`
	return scanReservation(db.QueryRowContext(ctx, q, id))
}

// GetByPNR is the read-only counterpart keyed on the public PNR identifier
// (spec §39's GET /pnr/{pnr}).
func (r *Repo) GetByPNR(ctx context.Context, db *sql.DB, pnr string) (Reservation, error) {
	const q = `
		SELECT id, pnr, user_id, train_run_id, from_station_id, to_station_id,
		       from_segment_no, to_segment_no, status, coalesce(quota_code,''),
		       passenger_count, hold_expires_at
		FROM reservations
		WHERE pnr = $1
	`
	return scanReservation(db.QueryRowContext(ctx, q, pnr))
}

func scanReservation(row *sql.Row) (Reservation, error) {
	var res Reservation
	var userID uuid.NullUUID
	err := row.Scan(
		&res.ID, &res.PNR, &userID, &res.TrainRunID, &res.FromStationID, &res.ToStationID,
		&res.Segment.From, &res.Segment.To, &res.Status, &res.QuotaCode,
		&res.PassengerCount, &res.HoldExpiresAt,
	)
	if userID.Valid {
		res.UserID = userID.UUID
	}
	return res, err
}

// ListPassengers returns all passengers for a reservation, for API GET
// responses.
func (r *Repo) ListPassengers(ctx context.Context, db *sql.DB, reservationID uuid.UUID) ([]Passenger, error) {
	rows, err := db.QueryContext(ctx, `
		SELECT passenger_index, name, coalesce(age,0), coalesce(gender,''),
		       coalesce(berth_preference,''), coalesce(coach_preference,'')
		FROM reservation_passengers
		WHERE reservation_id = $1
		ORDER BY passenger_index
	`, reservationID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Passenger
	for rows.Next() {
		var p Passenger
		if err := rows.Scan(&p.Index, &p.Name, &p.Age, &p.Gender, &p.BerthPreference, &p.CoachPreference); err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

func nullableStr(s string) any {
	if s == "" {
		return nil
	}
	return s
}

func nullableInt(i int) any {
	if i == 0 {
		return nil
	}
	return i
}
