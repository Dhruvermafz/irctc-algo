package reservation

import (
	"context"
	"crypto/rand"
	"database/sql"
	"fmt"
)

// pnrAlphabet excludes visually ambiguous characters (0/O, 1/I/L) per spec
// §38's "human-readable if practical" requirement.
const pnrAlphabet = "23456789ABCDEFGHJKMNPQRSTUVWXYZ"

// generatePNR produces a 10-character random, human-readable identifier.
// Chosen over a database sequence (spec §38 asks us to justify the choice)
// because:
//   - a sequence is a single hot row/counter that becomes a serialization
//     point shared by every reservation across every partition, which
//     directly fights the horizontal-scaling goal (docs/architecture.md §7,
//     partitioned by train_run_id with no cross-partition coordination);
//   - a random identifier requires no coordination between coordinator
//     instances or partitions at all;
//   - collision probability at 10 chars from a 32-symbol alphabet
//     (32^10 ~= 1.1 * 10^15 space) is negligible at any realistic booking
//     volume, and the UNIQUE constraint on reservations.pnr plus a bounded
//     retry loop (see below) makes a collision safe rather than merely
//     "unlikely."
//   - ULIDs/UUIDv7 were considered but rejected for the PUBLIC identifier
//     specifically because their time-ordered prefix leaks issuance
//     order/volume to anyone who can see a PNR, which real-world PNRs
//     deliberately avoid; UUIDv7 remains the right choice for internal
//     primary keys, just not this externally-facing one.
func generatePNR() (string, error) {
	b := make([]byte, 10)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	out := make([]byte, 10)
	for i, v := range b {
		out[i] = pnrAlphabet[int(v)%len(pnrAlphabet)]
	}
	return string(out), nil
}

// insertWithFreshPNR retries PNR generation on the rare UNIQUE-constraint
// collision, bounded (never an unbounded loop, per spec §35).
func insertWithFreshPNR(ctx context.Context, tx *sql.Tx, insert func(pnr string) error) (string, error) {
	const maxAttempts = 5
	var lastErr error
	for i := 0; i < maxAttempts; i++ {
		pnr, err := generatePNR()
		if err != nil {
			return "", err
		}
		if err := insert(pnr); err != nil {
			lastErr = err
			continue
		}
		return pnr, nil
	}
	return "", fmt.Errorf("reservation: exhausted PNR generation attempts: %w", lastErr)
}
