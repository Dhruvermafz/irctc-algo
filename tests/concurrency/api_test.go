package concurrency

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"

	"github.com/google/uuid"

	"github.com/example/railway-reservation/internal/allocation"
	"github.com/example/railway-reservation/internal/api"
	"github.com/example/railway-reservation/internal/auth"
	"github.com/example/railway-reservation/internal/idempotency"
	"github.com/example/railway-reservation/internal/inventory"
	"github.com/example/railway-reservation/internal/payment"
	"github.com/example/railway-reservation/internal/rbac"
	"github.com/example/railway-reservation/internal/reservation"
)

// newTestAPIServer wires the full dependency graph exactly as
// cmd/server/main.go does, but returns an httptest.Server so tests can
// exercise the actual HTTP layer (routing, middleware, JSON
// marshaling/unmarshaling, status codes) rather than calling Go functions
// directly -- this is the only test in the suite that proves the API layer
// itself works, as opposed to the coordinator/engine it wraps.
func newTestAPIServer(t *testing.T) *httptest.Server {
	t.Helper()
	db := openTestDB(t)

	invRepo := inventory.NewRepo()
	allocEngine := allocation.NewEngine(db, invRepo, nil, allocation.DefaultRetryPolicy())
	resRepo := reservation.NewRepo()
	idemRepo := idempotency.NewRepo()
	coordinator := reservation.NewCoordinator(db, allocEngine, resRepo, idemRepo)
	authRepo := auth.NewRepo()
	paymentHandler := payment.NewHandler(db, coordinator)

	srv := api.NewServer(db, coordinator, resRepo, invRepo, authRepo, paymentHandler)
	rbacRepo := rbac.NewRepo()
	authorizer := rbac.NewAuthorizer(db, rbacRepo)
	rbacPolicy := rbac.NewPolicyEngine(db, rbacRepo, authorizer)
	rbacSvc := rbac.NewService(db, rbacRepo, rbacPolicy)
	adminSrv := api.NewAdminServer(db, rbacSvc, rbacRepo, authorizer)
	logger := slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelWarn}))
	router := api.NewRouter(logger, db, authRepo, srv, adminSrv)

	ts := httptest.NewServer(router)
	t.Cleanup(ts.Close)
	return ts
}

func doJSON(t *testing.T, method, url string, token string, body any, out any) (*http.Response, []byte) {
	t.Helper()
	var reader io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			t.Fatalf("marshal request body: %v", err)
		}
		reader = bytes.NewReader(b)
	}
	req, err := http.NewRequest(method, url, reader)
	if err != nil {
		t.Fatalf("new request: %v", err)
	}
	req.Header.Set("Content-Type", "application/json")
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("do request: %v", err)
	}
	defer resp.Body.Close()
	respBody, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatalf("read response body: %v", err)
	}
	if out != nil && len(respBody) > 0 {
		if err := json.Unmarshal(respBody, out); err != nil {
			t.Fatalf("unmarshal response body %q: %v", respBody, err)
		}
	}
	return resp, respBody
}

// TestAPI_FullBookingLifecycle exercises the REST layer end-to-end: health
// check -> create user + token (bypassing HTTP, since there's no
// self-signup endpoint in this phase) -> create reservation (with
// Idempotency-Key) -> get by id -> get by PNR -> admin-confirm -> cancel,
// checking status codes and response bodies at every step.
func TestAPI_FullBookingLifecycle(t *testing.T) {
	db := openTestDB(t)
	fx := seedTrainRun(t, db, 5)
	ts := newTestAPIServer(t)
	ctx := context.Background()

	// Health check needs no auth.
	resp, _ := doJSON(t, http.MethodGet, ts.URL+"/healthz", "", nil, nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 from /healthz, got %d", resp.StatusCode)
	}

	// Provision a user + bearer token directly via the repo (no self-signup
	// endpoint in this phase -- see internal/api's doc comments).
	authRepo := auth.NewRepo()
	user, err := authRepo.CreateUser(ctx, db, fmt.Sprintf("rider-%s@example.com", uuid.New().String()[:8]), auth.RoleCustomer)
	if err != nil {
		t.Fatalf("create user: %v", err)
	}
	token, err := authRepo.IssueToken(ctx, db, user.ID, 0)
	if err != nil {
		t.Fatalf("issue token: %v", err)
	}
	adminUser, err := authRepo.CreateUser(ctx, db, fmt.Sprintf("admin-%s@example.com", uuid.New().String()[:8]), auth.RoleAdmin)
	if err != nil {
		t.Fatalf("create admin: %v", err)
	}
	adminToken, err := authRepo.IssueToken(ctx, db, adminUser.ID, 0)
	if err != nil {
		t.Fatalf("issue admin token: %v", err)
	}

	// Unauthenticated create must be rejected.
	resp, _ = doJSON(t, http.MethodPost, ts.URL+"/v1/reservations", "", map[string]any{}, nil)
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expected 401 without a token, got %d", resp.StatusCode)
	}

	createBody := map[string]any{
		"train_run_id":          fx.TrainRunID,
		"class_code":            fx.ClassCode,
		"from_station_id":       fx.StationIDs[0],
		"to_station_id":         fx.StationIDs[2],
		"from_segment_no":       0,
		"to_segment_no":         2,
		"passengers":            []map[string]any{{"name": "API Test Rider", "berth_preference": "LOWER"}},
		"hold_duration_seconds": 60,
	}

	req, _ := http.NewRequest(http.MethodPost, ts.URL+"/v1/reservations", jsonBody(t, createBody))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Idempotency-Key", "api-test-"+uuid.New().String())
	resp2, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("create reservation request: %v", err)
	}
	defer resp2.Body.Close()
	var created struct {
		ReservationID uuid.UUID `json:"reservation_id"`
		PNR           string    `json:"pnr"`
		Status        string    `json:"status"`
	}
	if err := json.NewDecoder(resp2.Body).Decode(&created); err != nil {
		t.Fatalf("decode create response: %v", err)
	}
	if resp2.StatusCode != http.StatusCreated {
		t.Fatalf("expected 201, got %d (body: %+v)", resp2.StatusCode, created)
	}
	if created.Status != "HELD" {
		t.Fatalf("expected HELD, got %s", created.Status)
	}
	if len(created.PNR) != 10 {
		t.Fatalf("expected 10-char PNR, got %q", created.PNR)
	}

	// Missing Idempotency-Key must be rejected.
	req3, _ := http.NewRequest(http.MethodPost, ts.URL+"/v1/reservations", jsonBody(t, createBody))
	req3.Header.Set("Content-Type", "application/json")
	req3.Header.Set("Authorization", "Bearer "+token)
	resp3, err := http.DefaultClient.Do(req3)
	if err != nil {
		t.Fatalf("request: %v", err)
	}
	resp3.Body.Close()
	if resp3.StatusCode != http.StatusBadRequest {
		t.Fatalf("expected 400 without Idempotency-Key, got %d", resp3.StatusCode)
	}

	// GET by id.
	var getResp struct {
		ReservationID uuid.UUID `json:"reservation_id"`
		Status        string    `json:"status"`
	}
	resp, _ = doJSON(t, http.MethodGet, ts.URL+"/v1/reservations/"+created.ReservationID.String(), token, nil, &getResp)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 from GET reservation, got %d", resp.StatusCode)
	}
	if getResp.ReservationID != created.ReservationID {
		t.Fatalf("GET returned wrong reservation")
	}

	// A different user cannot view someone else's reservation.
	otherUser, _ := authRepo.CreateUser(ctx, db, fmt.Sprintf("other-%s@example.com", uuid.New().String()[:8]), auth.RoleCustomer)
	otherToken, _ := authRepo.IssueToken(ctx, db, otherUser.ID, 0)
	resp, _ = doJSON(t, http.MethodGet, ts.URL+"/v1/reservations/"+created.ReservationID.String(), otherToken, nil, nil)
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("expected 403 for a non-owning user, got %d", resp.StatusCode)
	}

	// GET by PNR (public).
	var pnrResp struct {
		PNR    string `json:"pnr"`
		Status string `json:"status"`
	}
	resp, _ = doJSON(t, http.MethodGet, ts.URL+"/v1/pnr/"+created.PNR, "", nil, &pnrResp)
	if resp.StatusCode != http.StatusOK || pnrResp.PNR != created.PNR {
		t.Fatalf("expected PNR lookup to succeed, got status=%d body=%+v", resp.StatusCode, pnrResp)
	}

	// A non-admin cannot confirm.
	resp, _ = doJSON(t, http.MethodPost, ts.URL+"/v1/reservations/"+created.ReservationID.String()+"/confirm", token, nil, nil)
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("expected 403 for non-admin confirm, got %d", resp.StatusCode)
	}

	// Admin confirms.
	resp, _ = doJSON(t, http.MethodPost, ts.URL+"/v1/reservations/"+created.ReservationID.String()+"/confirm", adminToken, nil, nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 for admin confirm, got %d", resp.StatusCode)
	}

	// Owner cancels the now-confirmed reservation.
	resp, _ = doJSON(t, http.MethodPost, ts.URL+"/v1/reservations/"+created.ReservationID.String()+"/cancel", token, nil, nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 for cancel, got %d", resp.StatusCode)
	}

	assertNoOverlaps(t, db, fx.TrainRunID)
}

func jsonBody(t *testing.T, v any) *bytes.Reader {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	return bytes.NewReader(b)
}
