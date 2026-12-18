package main

import (
	"context"
	"fmt"

	"github.com/google/uuid"

	dbpkg "github.com/example/railway-reservation/internal/platform/db"
)

func main() {
	db, err := dbpkg.Open(dbpkg.Config{DSN: "postgres://postgres:postgres@localhost:5432/railway_reservation?sslmode=disable"})
	if err != nil {
		panic(err)
	}
	ctx := context.Background()

	trainRunID := uuid.MustParse("88888888-8888-8888-8888-888888888888")

	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		panic(err)
	}
	defer tx.Rollback()

	q := `
		INSERT INTO reservations
		    (id, pnr, user_id, train_run_id, from_station_id, to_station_id,
		     from_segment_no, to_segment_no, status, quota_code, passenger_count, hold_expires_at)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12)
	`
	_, err = tx.ExecContext(ctx, q,
		uuid.New(), "TESTPNR02", uuid.New(), trainRunID, uuid.New(), uuid.New(),
		int32(0), int32(2), "HELD", nil, 1, nil,
	)
	fmt.Println("err:", err)
}
