// Package auth implements the minimal bearer-token authentication and
// role-based authorization described in spec §40. Deliberately small: one
// token type, one role check, no OAuth/session complexity, so it doesn't
// compete for attention with the reservation-correctness work that's the
// actual point of this project.
package auth

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"time"

	"github.com/google/uuid"
)

type Role string

const (
	RoleCustomer Role = "CUSTOMER"
	RoleAdmin    Role = "ADMIN"
)

var (
	ErrInvalidToken = errors.New("auth: invalid or expired token")
	ErrForbidden    = errors.New("auth: insufficient role")
)

type User struct {
	ID    uuid.UUID
	Email string
	Role  Role
}

// contextKey avoids collisions with other packages' context keys.
type contextKey string

const userContextKey contextKey = "auth.user"

// WithUser returns a context carrying the authenticated user, used by
// middleware.
func WithUser(ctx context.Context, u User) context.Context {
	return context.WithValue(ctx, userContextKey, u)
}

// UserFromContext retrieves the authenticated user set by middleware.
// Handlers that require auth should treat a missing user as a bug (the
// middleware should have already rejected the request), not re-validate.
func UserFromContext(ctx context.Context) (User, bool) {
	u, ok := ctx.Value(userContextKey).(User)
	return u, ok
}

// hashToken never stores the plaintext token -- only its SHA-256 digest,
// so a database read (backup leak, SQL injection, etc.) can't be used to
// authenticate as anyone.
func hashToken(plain string) string {
	sum := sha256.Sum256([]byte(plain))
	return hex.EncodeToString(sum[:])
}

// generatePlainToken produces a 32-byte random token, hex-encoded.
func generatePlainToken() (string, error) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return hex.EncodeToString(b), nil
}

type Repo struct{}

func NewRepo() *Repo { return &Repo{} }

// CreateUser inserts a new user. Returns ErrConflict-shaped error from the
// UNIQUE constraint on email if the caller retries with a duplicate --
// deliberately not wrapped/translated here, since this is an admin-only
// operation in this phase and a raw DB error is acceptable for now.
func (r *Repo) CreateUser(ctx context.Context, db *sql.DB, email string, role Role) (User, error) {
	id := uuid.New()
	_, err := db.ExecContext(ctx, `INSERT INTO users (id, email, role) VALUES ($1,$2,$3)`, id, email, role)
	if err != nil {
		return User{}, err
	}
	return User{ID: id, Email: email, Role: role}, nil
}

// IssueToken creates a new API token for a user and returns the plaintext
// value -- the ONLY time the plaintext is ever available; only its hash is
// persisted.
func (r *Repo) IssueToken(ctx context.Context, db *sql.DB, userID uuid.UUID, ttl time.Duration) (plainToken string, err error) {
	plainToken, err = generatePlainToken()
	if err != nil {
		return "", err
	}
	var expiresAt *time.Time
	if ttl > 0 {
		t := time.Now().Add(ttl)
		expiresAt = &t
	}
	_, err = db.ExecContext(ctx, `
		INSERT INTO api_tokens (id, user_id, token_hash, expires_at)
		VALUES ($1, $2, $3, $4)
	`, uuid.New(), userID, hashToken(plainToken), expiresAt)
	if err != nil {
		return "", err
	}
	return plainToken, nil
}

// Authenticate validates a plaintext bearer token and returns the
// associated user, or ErrInvalidToken if it's unknown, expired, or
// revoked. Every check (expiry, revocation) happens against the database
// at the moment of the call -- never cached -- matching the project's
// general policy of not trusting values read earlier in a request
// lifecycle (docs/architecture.md's recurring theme, applied here to auth
// rather than inventory).
func (r *Repo) Authenticate(ctx context.Context, db *sql.DB, plainToken string) (User, error) {
	const q = `
		SELECT u.id, u.email, u.role
		FROM api_tokens t
		JOIN users u ON u.id = t.user_id
		WHERE t.token_hash = $1
		  AND t.revoked_at IS NULL
		  AND (t.expires_at IS NULL OR t.expires_at > now())
	`
	var u User
	err := db.QueryRowContext(ctx, q, hashToken(plainToken)).Scan(&u.ID, &u.Email, &u.Role)
	if err == sql.ErrNoRows {
		return User{}, ErrInvalidToken
	}
	if err != nil {
		return User{}, err
	}
	return u, nil
}

// RequireRole is a small authorization helper: handlers call it after
// pulling the user from context to enforce a minimum role.
func RequireRole(u User, role Role) error {
	if role == RoleAdmin && u.Role != RoleAdmin {
		return ErrForbidden
	}
	return nil
}
