package api

import (
	"context"
	"database/sql"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/example/railway-reservation/internal/auth"
)

// requestIDHeader is echoed back to the caller and included in every log
// line for a request, so a person reporting an issue can correlate their
// client-side error with server logs (spec §41: every attempt should carry
// a request_id).
const requestIDHeader = "X-Request-Id"

type ctxKey string

const requestIDContextKey ctxKey = "api.request_id"

func withRequestID(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		reqID := r.Header.Get(requestIDHeader)
		if reqID == "" {
			reqID = uuid.New().String()
		}
		w.Header().Set(requestIDHeader, reqID)
		ctx := context.WithValue(r.Context(), requestIDContextKey, reqID)
		next.ServeHTTP(w, r.WithContext(ctx))
	})
}

// loggingMiddleware logs one structured line per request: method, path,
// status, duration, request_id -- never request/response bodies (spec §42:
// don't log sensitive passenger data, payment credentials, or auth
// secrets).
func loggingMiddleware(logger *slog.Logger) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			start := time.Now()
			sw := &statusWriter{ResponseWriter: w, status: http.StatusOK}
			next.ServeHTTP(sw, r)
			logger.Info("http_request",
				"method", r.Method,
				"path", r.URL.Path,
				"status", sw.status,
				"duration_ms", time.Since(start).Milliseconds(),
				"request_id", w.Header().Get(requestIDHeader),
			)
		})
	}
}

type statusWriter struct {
	http.ResponseWriter
	status int
}

func (s *statusWriter) WriteHeader(code int) {
	s.status = code
	s.ResponseWriter.WriteHeader(code)
}

// authMiddleware extracts a bearer token, authenticates it against the
// database (never cached -- see auth.Repo.Authenticate's doc comment), and
// attaches the resulting auth.User to the request context. Returns 401 on
// any failure; handlers that need a user call auth.UserFromContext and can
// assume it's present (the middleware already rejected the request
// otherwise).
func authMiddleware(db *sql.DB, authRepo *auth.Repo) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			h := r.Header.Get("Authorization")
			token, ok := strings.CutPrefix(h, "Bearer ")
			if !ok || token == "" {
				writeError(w, http.StatusUnauthorized, "missing or malformed Authorization header")
				return
			}
			u, err := authRepo.Authenticate(r.Context(), db, token)
			if err != nil {
				mapError(w, err)
				return
			}
			r = r.WithContext(auth.WithUser(r.Context(), u))
			next.ServeHTTP(w, r)
		})
	}
}
