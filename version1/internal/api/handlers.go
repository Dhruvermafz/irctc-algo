package api

import (
	"database/sql"
	"encoding/json"
	"net/http"
	"strconv"
	"time"

	"github.com/google/uuid"

	"github.com/example/railway-reservation/internal/auth"
	"github.com/example/railway-reservation/internal/inventory"
	"github.com/example/railway-reservation/internal/payment"
	"github.com/example/railway-reservation/internal/reservation"
)

// Server holds every dependency the handlers need. Deliberately a plain
// struct of already-constructed collaborators (coordinator, repos, engine)
// rather than reaching into a global -- every handler's dependencies are
// visible in this one place.
type Server struct {
	db          *sql.DB
	coordinator *reservation.Coordinator
	resRepo     *reservation.Repo
	invRepo     *inventory.Repo
	authRepo    *auth.Repo
	payments    *payment.Handler
}

func NewServer(db *sql.DB, coordinator *reservation.Coordinator, resRepo *reservation.Repo, invRepo *inventory.Repo, authRepo *auth.Repo, payments *payment.Handler) *Server {
	return &Server{db: db, coordinator: coordinator, resRepo: resRepo, invRepo: invRepo, authRepo: authRepo, payments: payments}
}

// --- request/response DTOs -------------------------------------------------

type passengerDTO struct {
	Name            string `json:"name"`
	Age             int    `json:"age,omitempty"`
	Gender          string `json:"gender,omitempty"`
	BerthPreference string `json:"berth_preference,omitempty"`
	CoachPreference string `json:"coach_preference,omitempty"`
}

type createReservationRequest struct {
	TrainRunID       uuid.UUID      `json:"train_run_id"`
	ClassCode        string         `json:"class_code,omitempty"`
	FromStationID    uuid.UUID      `json:"from_station_id"`
	ToStationID      uuid.UUID      `json:"to_station_id"`
	FromSegmentNo    int32          `json:"from_segment_no"`
	ToSegmentNo      int32          `json:"to_segment_no"`
	QuotaCode        string         `json:"quota_code,omitempty"`
	Passengers       []passengerDTO `json:"passengers"`
	HoldDurationSecs int            `json:"hold_duration_seconds,omitempty"`
}

type reservationResponse struct {
	ReservationID uuid.UUID  `json:"reservation_id"`
	PNR           string     `json:"pnr"`
	Status        string     `json:"status"`
	HoldExpiresAt *time.Time `json:"hold_expires_at,omitempty"`
}

type reservationDetailResponse struct {
	reservationResponse
	TrainRunID    uuid.UUID      `json:"train_run_id"`
	FromSegmentNo int32          `json:"from_segment_no"`
	ToSegmentNo   int32          `json:"to_segment_no"`
	Passengers    []passengerDTO `json:"passengers"`
}

// --- handlers ----------------------------------------------------------

func (s *Server) Health(w http.ResponseWriter, r *http.Request) {
	if err := s.db.PingContext(r.Context()); err != nil {
		writeError(w, http.StatusServiceUnavailable, "database unreachable")
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

// CreateReservation handles POST /v1/reservations. Requires both bearer
// auth (for UserID) and an Idempotency-Key header (spec §14) -- a missing
// key is rejected outright rather than silently proceeding unprotected,
// since production booking traffic without idempotency protection is
// exactly the scenario spec §43 Scenario 3 warns about.
func (s *Server) CreateReservation(w http.ResponseWriter, r *http.Request) {
	u, ok := auth.UserFromContext(r.Context())
	if !ok {
		writeError(w, http.StatusUnauthorized, "unauthenticated")
		return
	}
	idemKey := r.Header.Get("Idempotency-Key")
	if idemKey == "" {
		writeError(w, http.StatusBadRequest, "Idempotency-Key header is required")
		return
	}

	var req createReservationRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "malformed JSON body")
		return
	}
	if len(req.Passengers) == 0 {
		writeError(w, http.StatusBadRequest, "at least one passenger is required")
		return
	}

	passengers := make([]reservation.Passenger, len(req.Passengers))
	for i, p := range req.Passengers {
		passengers[i] = reservation.Passenger{
			Index: i, Name: p.Name, Age: p.Age, Gender: p.Gender,
			BerthPreference: p.BerthPreference, CoachPreference: p.CoachPreference,
		}
	}

	holdDuration := 15 * time.Minute // spec-typical hold window default
	if req.HoldDurationSecs > 0 {
		holdDuration = time.Duration(req.HoldDurationSecs) * time.Second
	}

	resp, err := s.coordinator.CreateHeld(r.Context(), reservation.CreateRequest{
		UserID:         u.ID,
		TrainRunID:     req.TrainRunID,
		ClassCode:      req.ClassCode,
		FromStationID:  req.FromStationID,
		ToStationID:    req.ToStationID,
		Segment:        inventory.SegmentRange{From: req.FromSegmentNo, To: req.ToSegmentNo},
		QuotaCode:      req.QuotaCode,
		Passengers:     passengers,
		HoldDuration:   holdDuration,
		IdempotencyKey: idemKey,
	})
	if err != nil {
		mapError(w, err)
		return
	}

	writeJSON(w, http.StatusCreated, reservationResponse{
		ReservationID: resp.ReservationID, PNR: resp.PNR, Status: string(resp.Status), HoldExpiresAt: resp.HoldExpiresAt,
	})
}

// GetReservation handles GET /v1/reservations/{id}. Authorization: the
// owning user or an ADMIN may view it (spec keeps auth deliberately
// simple, §40).
func (s *Server) GetReservation(w http.ResponseWriter, r *http.Request) {
	u, ok := auth.UserFromContext(r.Context())
	if !ok {
		writeError(w, http.StatusUnauthorized, "unauthenticated")
		return
	}
	id, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid reservation id")
		return
	}
	res, err := s.resRepo.GetByID(r.Context(), s.db, id)
	if err == sql.ErrNoRows {
		writeError(w, http.StatusNotFound, "reservation not found")
		return
	}
	if err != nil {
		mapError(w, err)
		return
	}
	if res.UserID != u.ID && u.Role != auth.RoleAdmin {
		writeError(w, http.StatusForbidden, "not your reservation")
		return
	}
	writeReservationDetail(w, s, r, res)
}

// GetReservationByPNR handles GET /v1/pnr/{pnr}. PNR lookup is
// intentionally public-ish (no ownership check) in this phase, matching
// how real PNR-status lookups work (the PNR itself is the credential) --
// documented here rather than silently decided.
func (s *Server) GetReservationByPNR(w http.ResponseWriter, r *http.Request) {
	pnr := r.PathValue("pnr")
	res, err := s.resRepo.GetByPNR(r.Context(), s.db, pnr)
	if err == sql.ErrNoRows {
		writeError(w, http.StatusNotFound, "reservation not found")
		return
	}
	if err != nil {
		mapError(w, err)
		return
	}
	writeReservationDetail(w, s, r, res)
}

func writeReservationDetail(w http.ResponseWriter, s *Server, r *http.Request, res reservation.Reservation) {
	passengers, err := s.resRepo.ListPassengers(r.Context(), s.db, res.ID)
	if err != nil {
		mapError(w, err)
		return
	}
	dtoPassengers := make([]passengerDTO, len(passengers))
	for i, p := range passengers {
		dtoPassengers[i] = passengerDTO{Name: p.Name, Age: p.Age, Gender: p.Gender, BerthPreference: p.BerthPreference, CoachPreference: p.CoachPreference}
	}
	writeJSON(w, http.StatusOK, reservationDetailResponse{
		reservationResponse: reservationResponse{
			ReservationID: res.ID, PNR: res.PNR, Status: string(res.Status), HoldExpiresAt: res.HoldExpiresAt,
		},
		TrainRunID: res.TrainRunID, FromSegmentNo: res.Segment.From, ToSegmentNo: res.Segment.To,
		Passengers: dtoPassengers,
	})
}

// ConfirmReservation handles POST /v1/reservations/{id}/confirm. In a full
// deployment this is normally driven by the payment webhook
// (payment.Handler.HandleWebhook -> Coordinator.ConfirmAfterPayment), not
// called directly by a client; this endpoint exists for
// non-online-payment flows (counter/cash bookings) where an operator
// confirms directly. Restricted to ADMIN for that reason.
func (s *Server) ConfirmReservation(w http.ResponseWriter, r *http.Request) {
	u, ok := auth.UserFromContext(r.Context())
	if !ok {
		writeError(w, http.StatusUnauthorized, "unauthenticated")
		return
	}
	if err := auth.RequireRole(u, auth.RoleAdmin); err != nil {
		mapError(w, err)
		return
	}
	id, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid reservation id")
		return
	}
	if err := s.coordinator.ConfirmAfterPayment(r.Context(), id); err != nil {
		mapError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "CONFIRMED"})
}

// CancelReservation handles POST /v1/reservations/{id}/cancel.
func (s *Server) CancelReservation(w http.ResponseWriter, r *http.Request) {
	u, ok := auth.UserFromContext(r.Context())
	if !ok {
		writeError(w, http.StatusUnauthorized, "unauthenticated")
		return
	}
	id, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid reservation id")
		return
	}
	res, err := s.resRepo.GetByID(r.Context(), s.db, id)
	if err == sql.ErrNoRows {
		writeError(w, http.StatusNotFound, "reservation not found")
		return
	}
	if err != nil {
		mapError(w, err)
		return
	}
	if res.UserID != u.ID && u.Role != auth.RoleAdmin {
		writeError(w, http.StatusForbidden, "not your reservation")
		return
	}
	if err := s.coordinator.Cancel(r.Context(), id); err != nil {
		mapError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "CANCELLED"})
}

// Availability handles GET /v1/trains/{trainRunId}/availability. This is
// the READ path (docs/architecture.md §1): advisory, eventually-consistent
// from the caller's point of view, and NEVER the thing a booking decision
// trusts -- CreateReservation revalidates everything transactionally
// regardless of what this endpoint returned. No auth required, matching
// spec §39's separation of search from booking.
func (s *Server) Availability(w http.ResponseWriter, r *http.Request) {
	trainRunID, err := uuid.Parse(r.PathValue("trainRunId"))
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid train run id")
		return
	}
	from, to, classCode, ok := parseAvailabilityQuery(r)
	if !ok {
		writeError(w, http.StatusBadRequest, "from_segment_no and to_segment_no query params are required")
		return
	}

	tx, err := s.db.BeginTx(r.Context(), nil)
	if err != nil {
		mapError(w, err)
		return
	}
	defer tx.Rollback()

	seats, err := s.invRepo.CandidateSeats(r.Context(), tx, trainRunID, classCode, inventory.SegmentRange{From: from, To: to}, 200)
	if err != nil {
		mapError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"train_run_id":    trainRunID,
		"available_seats": len(seats),
	})
}

func parseAvailabilityQuery(r *http.Request) (from, to int32, classCode string, ok bool) {
	q := r.URL.Query()
	fromStr, toStr := q.Get("from_segment_no"), q.Get("to_segment_no")
	if fromStr == "" || toStr == "" {
		return 0, 0, "", false
	}
	f, err := strconv.Atoi(fromStr)
	if err != nil {
		return 0, 0, "", false
	}
	t, err := strconv.Atoi(toStr)
	if err != nil {
		return 0, 0, "", false
	}
	return int32(f), int32(t), q.Get("class_code"), true
}

// PaymentWebhook handles POST /v1/payments/webhook. Deliberately no bearer
// auth here -- production deployments authenticate provider webhooks via
// the provider's own signature scheme (e.g. an HMAC header), not this
// project's user-facing bearer tokens; that provider-specific verification
// is left as a documented TODO rather than faked with a mechanism that
// wouldn't actually match a real provider's scheme.
func (s *Server) PaymentWebhook(w http.ResponseWriter, r *http.Request) {
	var body struct {
		ProviderEventID string          `json:"provider_event_id"`
		PaymentIntentID uuid.UUID       `json:"payment_intent_id"`
		EventType       string          `json:"event_type"`
		Payload         json.RawMessage `json:"payload"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeError(w, http.StatusBadRequest, "malformed JSON body")
		return
	}

	err := s.payments.HandleWebhook(r.Context(), payment.WebhookEvent{
		ProviderEventID: body.ProviderEventID,
		PaymentIntentID: body.PaymentIntentID,
		EventType:       body.EventType,
		Payload:         body.Payload,
	})
	if err == payment.ErrDuplicateWebhook {
		// Spec §43 Scenario 4: booking confirmed once even if the webhook
		// is delivered twice. Still respond 200 -- from the provider's
		// perspective this delivery was handled successfully; retrying it
		// again would not help.
		writeJSON(w, http.StatusOK, map[string]string{"status": "already processed"})
		return
	}
	if err != nil {
		mapError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "processed"})
}
