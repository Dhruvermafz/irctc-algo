package concurrency

import (
	"context"
	"database/sql"
	"os"
	"testing"

	"github.com/google/uuid"

	"github.com/example/railway-reservation/internal/inventory"
	dbpkg "github.com/example/railway-reservation/internal/platform/db"
	"github.com/example/railway-reservation/internal/rac"
	"github.com/example/railway-reservation/internal/reservation"
	"github.com/example/railway-reservation/internal/waitlist"
)

// openTestDB connects to a real, local PostgreSQL instance. These are
// integration/concurrency tests by design (spec §44: "Integration tests
// using real PostgreSQL... do NOT stop at unit tests") -- they are skipped
// if RAILWAY_TEST_DSN isn't set, rather than silently passing against a
// mock that couldn't possibly validate locking/exclusion-constraint
// behavior.
func openTestDB(t *testing.T) *sql.DB {
	t.Helper()
	dsn := os.Getenv("RAILWAY_TEST_DSN")
	if dsn == "" {
		dsn = "postgres://postgres:postgres@localhost:5432/railway_reservation?sslmode=disable"
	}
	db, err := dbpkg.Open(dbpkg.Config{DSN: dsn, MaxOpenConns: 50, MaxIdleConns: 50})
	if err != nil {
		t.Fatalf("connect to test postgres (set RAILWAY_TEST_DSN or run local postgres): %v", err)
	}
	t.Cleanup(func() { db.Close() })
	return db
}

// fixture holds IDs for a freshly seeded train run: 5 stations (A..E, 4
// segments), one coach with `seats` physical seats.
type fixture struct {
	TrainRunID uuid.UUID
	ClassCode  string
	SeatIDs    []uuid.UUID // coach_seat IDs, for reference only
	StationIDs []uuid.UUID // 5 real station rows, A..E in order -- reservations.from/to_station_id are FKs to this table
}

// seedTrainRun creates a self-contained train run with the given number of
// physical seats in one coach and 4 segments (5 stations), so tests can
// request journeys anywhere within [0,4).
func seedTrainRun(t *testing.T, db *sql.DB, seats int) fixture {
	t.Helper()
	ctx := context.Background()

	stationIDs := make([]uuid.UUID, 5)
	for i := range stationIDs {
		stationIDs[i] = uuid.New()
	}
	trainID := uuid.New()
	routeID := uuid.New()
	trainRunID := uuid.New()
	coachID := uuid.New()

	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		t.Fatalf("begin seed tx: %v", err)
	}
	defer tx.Rollback()

	names := []string{"A", "B", "C", "D", "E"}
	for i, id := range stationIDs {
		if _, err := tx.ExecContext(ctx,
			`INSERT INTO stations (id, code, name) VALUES ($1,$2,$3)`,
			id, uuid.New().String()[:8], names[i],
		); err != nil {
			t.Fatalf("insert station: %v", err)
		}
	}

	trainNumber := "T" + uuid.New().String()[:8]
	if _, err := tx.ExecContext(ctx,
		`INSERT INTO trains (id, train_number, name) VALUES ($1,$2,$3)`,
		trainID, trainNumber, "Test Express",
	); err != nil {
		t.Fatalf("insert train: %v", err)
	}

	if _, err := tx.ExecContext(ctx,
		`INSERT INTO train_routes (id, train_id) VALUES ($1,$2)`,
		routeID, trainID,
	); err != nil {
		t.Fatalf("insert route: %v", err)
	}

	for i, sid := range stationIDs {
		if _, err := tx.ExecContext(ctx,
			`INSERT INTO route_stations (train_route_id, station_id, sequence_no) VALUES ($1,$2,$3)`,
			routeID, sid, i,
		); err != nil {
			t.Fatalf("insert route_station: %v", err)
		}
	}

	if _, err := tx.ExecContext(ctx,
		`INSERT INTO train_runs (id, train_id, train_route_id, service_date, status) VALUES ($1,$2,$3, CURRENT_DATE, 'OPEN')`,
		trainRunID, trainID, routeID,
	); err != nil {
		t.Fatalf("insert train_run: %v", err)
	}

	for i := 0; i < 4; i++ {
		if _, err := tx.ExecContext(ctx,
			`INSERT INTO route_segments (train_run_id, from_station_id, to_station_id, sequence_no) VALUES ($1,$2,$3,$4)`,
			trainRunID, stationIDs[i], stationIDs[i+1], i,
		); err != nil {
			t.Fatalf("insert route_segment: %v", err)
		}
	}

	classCode := "SL"
	if _, err := tx.ExecContext(ctx,
		`INSERT INTO coaches (id, train_id, coach_code, coach_type, class_code, position) VALUES ($1,$2,$3,'SLEEPER',$4,1)`,
		coachID, trainID, "S"+uuid.New().String()[:6], classCode,
	); err != nil {
		t.Fatalf("insert coach: %v", err)
	}

	seatIDs := make([]uuid.UUID, seats)
	for i := 0; i < seats; i++ {
		seatID := uuid.New()
		seatIDs[i] = seatID
		if _, err := tx.ExecContext(ctx,
			`INSERT INTO coach_seats (id, coach_id, seat_number, berth_type, position) VALUES ($1,$2,$3,'LOWER',$4)`,
			seatID, coachID, uuid.New().String()[:8], i+1,
		); err != nil {
			t.Fatalf("insert coach_seat: %v", err)
		}
		if _, err := tx.ExecContext(ctx,
			`INSERT INTO inventory (train_run_id, coach_seat_id, seat_position) VALUES ($1,$2,$3)`,
			trainRunID, seatID, i+1,
		); err != nil {
			t.Fatalf("insert inventory: %v", err)
		}
	}

	if err := tx.Commit(); err != nil {
		t.Fatalf("commit seed tx: %v", err)
	}

	return fixture{TrainRunID: trainRunID, ClassCode: classCode, SeatIDs: seatIDs, StationIDs: stationIDs}
}

// seedWaitlistedReservation creates a minimal reservation (status CREATED,
// one passenger, no inventory allocation) and a corresponding WAITING
// waitlist_entries row, mimicking the state a real "no inventory available
// at booking time -> enqueue on waitlist" path would leave behind.
func seedWaitlistedReservation(t *testing.T, db *sql.DB, resRepo *reservation.Repo, wlRepo *waitlist.Repo, fx fixture, idx int) error {
	t.Helper()
	ctx := context.Background()
	reservationID := uuid.New()

	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()

	_, err = resRepo.InsertReservation(ctx, tx, reservation.Reservation{
		ID: reservationID, TrainRunID: fx.TrainRunID,
		FromStationID: fx.StationIDs[0], ToStationID: fx.StationIDs[2],
		Segment: inventory.SegmentRange{From: 0, To: 2},
		Status:  reservation.StatusCreated, PassengerCount: 1,
	})
	if err != nil {
		return err
	}
	if _, err := resRepo.InsertPassenger(ctx, tx, reservationID, reservation.Passenger{
		Index: 0, Name: "Waitlisted Passenger",
	}); err != nil {
		return err
	}
	if _, err := wlRepo.Enqueue(ctx, tx, fx.TrainRunID, reservationID, 0, "SL"); err != nil {
		return err
	}
	return tx.Commit()
}

// seedRACReservation is the RAC-queue counterpart of
// seedWaitlistedReservation.
func seedRACReservation(t *testing.T, db *sql.DB, resRepo *reservation.Repo, racRepo *rac.Repo, fx fixture, idx int) error {
	t.Helper()
	ctx := context.Background()
	reservationID := uuid.New()

	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()

	_, err = resRepo.InsertReservation(ctx, tx, reservation.Reservation{
		ID: reservationID, TrainRunID: fx.TrainRunID,
		FromStationID: fx.StationIDs[0], ToStationID: fx.StationIDs[2],
		Segment: inventory.SegmentRange{From: 0, To: 2},
		Status:  reservation.StatusCreated, PassengerCount: 1,
	})
	if err != nil {
		return err
	}
	if _, err := resRepo.InsertPassenger(ctx, tx, reservationID, reservation.Passenger{
		Index: 0, Name: "RAC Passenger",
	}); err != nil {
		return err
	}
	if _, err := racRepo.Enqueue(ctx, tx, fx.TrainRunID, reservationID, 0, fx.ClassCode); err != nil {
		return err
	}
	return tx.Commit()
}
