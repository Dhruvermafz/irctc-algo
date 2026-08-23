// Package api is the thin REST layer over the coordinator/engine functions
// built in earlier phases (spec §39). It contains no business logic --
// every handler's job is: parse the request, call into
// internal/reservation, internal/payment, or internal/inventory, and map
// the result/error onto an HTTP response. All the correctness-critical
// work happens below this layer.
package api

import (
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"

	"github.com/example/railway-reservation/internal/allocation"
	"github.com/example/railway-reservation/internal/auth"
	"github.com/example/railway-reservation/internal/idempotency"
	"github.com/example/railway-reservation/internal/reservation"
)

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	if v != nil {
		_ = json.NewEncoder(w).Encode(v)
	}
}

type errorBody struct {
	Error string `json:"error"`
}

func writeError(w http.ResponseWriter, status int, msg string) {
	writeJSON(w, status, errorBody{Error: msg})
}

// mapError translates the error taxonomies from allocation, reservation,
// and idempotency into HTTP status codes (spec §36: "Map these cleanly to
// API responses"). Kept as one function so the mapping is defined in
// exactly one place rather than duplicated per handler.
func mapError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, allocation.ErrNoInventory), errors.Is(err, allocation.ErrInventoryConflict):
		writeError(w, http.StatusConflict, "no inventory available")
	case errors.Is(err, allocation.ErrInvalidJourney):
		writeError(w, http.StatusBadRequest, "invalid journey segment")
	case errors.Is(err, allocation.ErrInvalidQuota):
		writeError(w, http.StatusBadRequest, "invalid quota")
	case errors.Is(err, allocation.ErrRuleViolation):
		writeError(w, http.StatusConflict, "no candidate satisfies passenger requirements")
	case errors.Is(err, allocation.ErrTransientConcurrency):
		writeError(w, http.StatusServiceUnavailable, "temporarily unable to process, please retry")
	case errors.Is(err, reservation.ErrNotFound):
		writeError(w, http.StatusNotFound, "reservation not found")
	case errors.Is(err, reservation.ErrInvalidTransition):
		writeError(w, http.StatusConflict, "invalid state transition for current reservation status")
	case errors.Is(err, reservation.ErrReservationExpired):
		writeError(w, http.StatusConflict, "reservation hold has expired")
	case errors.Is(err, reservation.ErrBookingAlreadyConfirmed):
		writeError(w, http.StatusConflict, "reservation is already confirmed")
	case errors.Is(err, reservation.ErrNoPassengers):
		writeError(w, http.StatusBadRequest, "at least one passenger is required")
	case errors.Is(err, idempotency.ErrConflict):
		writeError(w, http.StatusUnprocessableEntity, "idempotency key reused with a different request body")
	case errors.Is(err, idempotency.ErrInProgress):
		writeError(w, http.StatusConflict, "a request with this idempotency key is already in progress, retry shortly")
	case errors.Is(err, auth.ErrInvalidToken):
		writeError(w, http.StatusUnauthorized, "invalid or expired token")
	case errors.Is(err, auth.ErrForbidden):
		writeError(w, http.StatusForbidden, "insufficient permissions")
	default:
		slog.Error("unhandled error", "error", err)
		writeError(w, http.StatusInternalServerError, "internal error")
	}
}
