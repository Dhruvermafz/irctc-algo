package api

import (
	"database/sql"
	"log/slog"
	"net/http"

	"github.com/example/railway-reservation/internal/auth"
)

// NewRouter builds the full HTTP handler tree. Uses the standard library's
// http.ServeMux (Go 1.22+ supports method-qualified patterns like
// "POST /v1/reservations" and path parameters like "{id}" natively --
// see spec §2's "prefer the Go standard library where practical" and
// §50's "avoid unnecessary frameworks").
func NewRouter(logger *slog.Logger, db *sql.DB, authRepo *auth.Repo, srv *Server, adminSrv *AdminServer) http.Handler {
	mux := http.NewServeMux()

	mux.HandleFunc("GET /healthz", srv.Health)

	// Search/read path -- no auth (docs/architecture.md §1: search is not booking).
	mux.HandleFunc("GET /v1/trains/{trainRunId}/availability", srv.Availability)
	mux.HandleFunc("GET /v1/pnr/{pnr}", srv.GetReservationByPNR)

	// Payment webhook -- provider-authenticated (see PaymentWebhook's doc
	// comment), not user-bearer-authenticated.
	mux.HandleFunc("POST /v1/payments/webhook", srv.PaymentWebhook)

	// Booking path -- requires bearer auth.
	authed := http.NewServeMux()
	authed.HandleFunc("POST /v1/reservations", srv.CreateReservation)
	authed.HandleFunc("GET /v1/reservations/{id}", srv.GetReservation)
	authed.HandleFunc("POST /v1/reservations/{id}/confirm", srv.ConfirmReservation)
	authed.HandleFunc("POST /v1/reservations/{id}/cancel", srv.CancelReservation)

	// RBAC/admin surface (spec §24) -- every handler here does its own
	// rbac.Authorizer.Can/policy check internally (see admin_handlers.go);
	// authMiddleware only establishes identity, never authorization, for
	// this subtree, consistent with spec §11 ("do not make HTTP middleware
	// the only authorization boundary").
	authed.HandleFunc("GET /v1/roles", adminSrv.ListRoles)
	authed.HandleFunc("GET /v1/admin/permissions", adminSrv.ListPermissions)
	authed.HandleFunc("POST /v1/admin/users/{id}/roles", adminSrv.AssignUserRole)
	authed.HandleFunc("DELETE /v1/admin/users/{id}/roles/{role}", adminSrv.RevokeUserRole)

	mux.Handle("/v1/reservations", authMiddleware(db, authRepo)(authed))
	mux.Handle("/v1/reservations/", authMiddleware(db, authRepo)(authed))
	mux.Handle("/v1/roles", authMiddleware(db, authRepo)(authed))
	mux.Handle("/v1/admin/", authMiddleware(db, authRepo)(authed))

	var handler http.Handler = mux
	handler = loggingMiddleware(logger)(handler)
	handler = withRequestID(handler)
	return handler
}
