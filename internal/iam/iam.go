// Package iam is users, sessions, roles, permissions and the escalation
// policy. The role/permission model is carried over from the original
// Postgres project (migrations/014-015) and extended with operational
// permissions an admin console needs (flood testing, chart preparation,
// refunds, system settings).
package iam

import (
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"errors"
	"fmt"
	"sort"
	"strings"
	"sync"
	"time"
)

var (
	ErrNotFound     = errors.New("not found")
	ErrForbidden    = errors.New("forbidden")
	ErrBadLogin     = errors.New("invalid username or password")
	ErrSuspended    = errors.New("account suspended")
	ErrExists       = errors.New("already exists")
	ErrEscalation   = errors.New("escalation policy: you cannot act on a role or user ranked at or above your own")
	ErrSystemLocked = errors.New("SUPER_ADMIN permissions are immutable")
)

type Permission struct {
	Code  string `json:"code"`
	Desc  string `json:"desc"`
	Group string `json:"group"`
}

var Permissions = []Permission{
	{"reservation:create", "Create a reservation for oneself", "Reservations"},
	{"reservation:view", "View own reservations", "Reservations"},
	{"reservation:view_any", "View any reservation / PNR search", "Reservations"},
	{"reservation:cancel", "Cancel own reservation", "Reservations"},
	{"reservation:cancel_any", "Cancel any reservation", "Reservations"},
	{"reservation:confirm", "Force-confirm a held reservation (counter/cash)", "Reservations"},
	{"refund:issue", "Issue manual refunds", "Payments"},
	{"payment:view", "View payment intents & reconciliation", "Payments"},
	{"inventory:view", "View train-run availability / seat maps", "Operations"},
	{"inventory:manage", "Add coaches, release quotas, tatkal window", "Operations"},
	{"train:view", "View train definitions", "Operations"},
	{"train:manage", "Create trains, cancel runs, set delays", "Operations"},
	{"chart:prepare", "Prepare reservation chart for a run", "Operations"},
	{"quota:view", "View quota configuration", "Operations"},
	{"quota:manage", "Change quota configuration", "Operations"},
	{"user:view", "View user accounts and fraud watch", "Users"},
	{"user:create", "Create user accounts", "Users"},
	{"user:update", "Update user accounts", "Users"},
	{"user:suspend", "Suspend / reactivate users", "Users"},
	{"role:view", "View roles and permissions", "RBAC"},
	{"role:create", "Create custom roles", "RBAC"},
	{"role:update", "Update / deactivate roles", "RBAC"},
	{"role:assign", "Assign roles to users", "RBAC"},
	{"permission:assign", "Grant / revoke permissions on roles", "RBAC"},
	{"audit:view", "View the event ledger / audit trail", "Audit"},
	{"ledger:verify", "Verify ledger hash chain", "Audit"},
	{"system:manage", "System settings, maintenance mode, announcements", "System"},
	{"system:health", "View runtime health", "System"},
	{"flood:run", "Run booking flood / load tests", "System"},
}

type Role struct {
	Code   string          `json:"code"`
	Name   string          `json:"name"`
	Desc   string          `json:"desc"`
	Rank   int             `json:"rank"`
	System bool            `json:"system"`
	Active bool            `json:"active"`
	Perms  map[string]bool `json:"perms"`
}

type User struct {
	ID        string    `json:"id"`
	Username  string    `json:"username"`
	Name      string    `json:"name"`
	Email     string    `json:"email"`
	Mobile    string    `json:"mobile"`
	Roles     []string  `json:"roles"`
	Suspended bool      `json:"suspended"`
	Bot       bool      `json:"bot"`
	CreatedAt time.Time `json:"createdAt"`
	LastLogin time.Time `json:"lastLogin"`
	salt      string
	hash      string
}

type session struct {
	userID  string
	expires time.Time
}

type Store struct {
	mu       sync.RWMutex
	users    map[string]*User // by id
	byName   map[string]*User
	roles    map[string]*Role
	sessions map[string]session
	nextID   int
	saved    map[string][]SavedPax
}

// SavedPax is an entry in a user's master passenger list.
type SavedPax struct {
	Name   string `json:"name"`
	Age    int    `json:"age"`
	Gender string `json:"gender"`
	Pref   string `json:"berthPref"`
	Food   string `json:"food"`
	IDType string `json:"idType"`
	Senior bool   `json:"senior"`
}

func (s *Store) MasterList(uid string) []SavedPax {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return append([]SavedPax{}, s.saved[uid]...)
}

func (s *Store) SetMasterList(uid string, l []SavedPax) error {
	if len(l) > 20 {
		return fmt.Errorf("master list holds at most 20 passengers")
	}
	for i, p := range l {
		if len(strings.TrimSpace(p.Name)) < 2 || p.Age < 1 || p.Age > 125 {
			return fmt.Errorf("entry %d: name and age 1-125 required", i+1)
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.saved[uid] = l
	return nil
}

func NewStore() *Store {
	s := &Store{users: map[string]*User{}, byName: map[string]*User{}, roles: map[string]*Role{}, sessions: map[string]session{}, nextID: 1000, saved: map[string][]SavedPax{}}
	all := map[string]bool{}
	for _, p := range Permissions {
		all[p.Code] = true
	}
	set := func(codes ...string) map[string]bool {
		m := map[string]bool{}
		for _, c := range codes {
			m[c] = true
		}
		return m
	}
	s.roles["CUSTOMER"] = &Role{"CUSTOMER", "Customer", "A rider booking their own travel", 10, true, true,
		set("reservation:create", "reservation:view", "reservation:cancel", "inventory:view", "train:view")}
	s.roles["STAFF"] = &Role{"STAFF", "Staff", "Front-line operations / counter staff", 20, true, true,
		set("reservation:create", "reservation:view", "reservation:view_any", "reservation:cancel", "reservation:cancel_any",
			"reservation:confirm", "inventory:view", "train:view", "quota:view", "payment:view", "user:view")}
	s.roles["ADMIN"] = &Role{"ADMIN", "Admin", "Organisation administrator", 30, true, true,
		set("reservation:create", "reservation:view", "reservation:view_any", "reservation:cancel", "reservation:cancel_any",
			"reservation:confirm", "refund:issue", "payment:view", "inventory:view", "inventory:manage", "train:view", "train:manage",
			"chart:prepare", "quota:view", "quota:manage", "user:view", "user:create", "user:update", "user:suspend",
			"role:view", "role:create", "role:update", "role:assign", "permission:assign", "audit:view", "ledger:verify",
			"system:health", "flood:run")}
	s.roles["SUPER_ADMIN"] = &Role{"SUPER_ADMIN", "Super Admin", "Full system authority including RBAC and system settings", 40, true, true, all}
	return s
}

func newToken() string {
	b := make([]byte, 24)
	rand.Read(b)
	return hex.EncodeToString(b)
}

func hashPw(salt, pw string) string {
	// Mock-grade hashing (salted SHA-256). A production system would use
	// bcrypt/argon2; this demo is stdlib-only and holds mock users only.
	h := sha256.Sum256([]byte(salt + ":" + pw))
	return hex.EncodeToString(h[:])
}

type NewUser struct {
	Username, Password, Name, Email, Mobile string
	Roles                                   []string
	Bot                                     bool
}

func (s *Store) Create(nu NewUser) (*User, error) {
	nu.Username = strings.ToLower(strings.TrimSpace(nu.Username))
	if len(nu.Username) < 3 || len(nu.Password) < 4 {
		return nil, fmt.Errorf("username must be 3+ chars and password 4+ chars")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.byName[nu.Username]; ok {
		return nil, ErrExists
	}
	for _, r := range nu.Roles {
		if _, ok := s.roles[r]; !ok {
			return nil, fmt.Errorf("unknown role %s", r)
		}
	}
	if len(nu.Roles) == 0 {
		nu.Roles = []string{"CUSTOMER"}
	}
	s.nextID++
	salt := newToken()[:16]
	u := &User{ID: fmt.Sprintf("U%d", s.nextID), Username: nu.Username, Name: nu.Name, Email: nu.Email, Mobile: nu.Mobile,
		Roles: nu.Roles, Bot: nu.Bot, CreatedAt: time.Now(), salt: salt, hash: hashPw(salt, nu.Password)}
	s.users[u.ID] = u
	s.byName[u.Username] = u
	return u, nil
}

func (s *Store) Login(username, pw string) (string, *User, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	u, ok := s.byName[strings.ToLower(strings.TrimSpace(username))]
	if !ok || subtle.ConstantTimeCompare([]byte(hashPw(u.salt, pw)), []byte(u.hash)) != 1 {
		return "", nil, ErrBadLogin
	}
	if u.Suspended {
		return "", nil, ErrSuspended
	}
	tok := newToken()
	s.sessions[tok] = session{u.ID, time.Now().Add(12 * time.Hour)}
	u.LastLogin = time.Now()
	return tok, u, nil
}

// IssueToken creates a session without a password (used for the internal
// flood bot).
func (s *Store) IssueToken(userID string, ttl time.Duration) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	tok := newToken()
	s.sessions[tok] = session{userID, time.Now().Add(ttl)}
	return tok
}

func (s *Store) Logout(tok string) {
	s.mu.Lock()
	delete(s.sessions, tok)
	s.mu.Unlock()
}

func (s *Store) Authenticate(tok string) (*User, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	ss, ok := s.sessions[tok]
	if !ok || time.Now().After(ss.expires) {
		return nil, ErrBadLogin
	}
	u := s.users[ss.userID]
	if u == nil {
		return nil, ErrBadLogin
	}
	if u.Suspended {
		return nil, ErrSuspended
	}
	return u, nil
}

// Can reports whether the user holds a permission via any active role.
func (s *Store) Can(u *User, perm string) bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	for _, rc := range u.Roles {
		if r := s.roles[rc]; r != nil && r.Active && r.Perms[perm] {
			return true
		}
	}
	return false
}

func (s *Store) PermsOf(u *User) []string {
	s.mu.RLock()
	defer s.mu.RUnlock()
	m := map[string]bool{}
	for _, rc := range u.Roles {
		if r := s.roles[rc]; r != nil && r.Active {
			for p, ok := range r.Perms {
				if ok {
					m[p] = true
				}
			}
		}
	}
	out := make([]string, 0, len(m))
	for p := range m {
		out = append(out, p)
	}
	sort.Strings(out)
	return out
}

func (s *Store) rankLocked(u *User) int {
	max := 0
	for _, rc := range u.Roles {
		if r := s.roles[rc]; r != nil && r.Active && r.Rank > max {
			max = r.Rank
		}
	}
	return max
}

func (s *Store) Rank(u *User) int {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.rankLocked(u)
}

func (s *Store) isSuper(u *User) bool {
	for _, r := range u.Roles {
		if r == "SUPER_ADMIN" {
			return true
		}
	}
	return false
}

func (s *Store) Users(q string) []*User {
	s.mu.RLock()
	defer s.mu.RUnlock()
	q = strings.ToLower(q)
	out := []*User{}
	for _, u := range s.users {
		if q == "" || strings.Contains(strings.ToLower(u.Username+" "+u.Name+" "+u.Email+" "+u.ID), q) {
			out = append(out, u)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out
}

func (s *Store) User(id string) (*User, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	u, ok := s.users[id]
	return u, ok
}

func (s *Store) UserByName(name string) (*User, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	u, ok := s.byName[strings.ToLower(name)]
	return u, ok
}

// canTouchUser: actor may modify target only if strictly out-ranks them
// (SUPER_ADMIN may modify anyone but themselves-demotion is still allowed).
func (s *Store) canTouchUser(actor, target *User) bool {
	if s.isSuper(actor) {
		return true
	}
	return s.rankLocked(actor) > s.rankLocked(target)
}

func (s *Store) SetSuspended(actor *User, id string, v bool) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	t, ok := s.users[id]
	if !ok {
		return ErrNotFound
	}
	if t.ID == actor.ID {
		return fmt.Errorf("you cannot suspend yourself")
	}
	if !s.canTouchUser(actor, t) {
		return ErrEscalation
	}
	t.Suspended = v
	if v {
		for tok, ss := range s.sessions {
			if ss.userID == id {
				delete(s.sessions, tok)
			}
		}
	}
	return nil
}

func (s *Store) AssignRole(actor *User, id, role string, grant bool) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	t, ok := s.users[id]
	if !ok {
		return ErrNotFound
	}
	r, ok := s.roles[role]
	if !ok {
		return ErrNotFound
	}
	if !s.isSuper(actor) && (r.Rank >= s.rankLocked(actor) || !s.canTouchUser(actor, t)) {
		return ErrEscalation
	}
	has := -1
	for i, rc := range t.Roles {
		if rc == role {
			has = i
		}
	}
	if grant && has < 0 {
		t.Roles = append(t.Roles, role)
	}
	if !grant && has >= 0 {
		if role == "SUPER_ADMIN" && s.countSupersLocked() <= 1 {
			return fmt.Errorf("refusing to remove the last SUPER_ADMIN")
		}
		t.Roles = append(t.Roles[:has:has], t.Roles[has+1:]...)
	}
	return nil
}

func (s *Store) countSupersLocked() int {
	n := 0
	for _, u := range s.users {
		if s.isSuper(u) && !u.Suspended {
			n++
		}
	}
	return n
}

func (s *Store) Roles() []*Role {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := []*Role{}
	for _, r := range s.roles {
		cp := *r
		cp.Perms = map[string]bool{}
		for k, v := range r.Perms {
			cp.Perms[k] = v
		}
		out = append(out, &cp)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Rank < out[j].Rank })
	return out
}

func (s *Store) CreateRole(actor *User, code, name, desc string, rank int) error {
	code = strings.ToUpper(strings.TrimSpace(code))
	if code == "" || name == "" {
		return fmt.Errorf("code and name required")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.roles[code]; ok {
		return ErrExists
	}
	if !s.isSuper(actor) && rank >= s.rankLocked(actor) {
		return ErrEscalation
	}
	s.roles[code] = &Role{Code: code, Name: name, Desc: desc, Rank: rank, Active: true, Perms: map[string]bool{}}
	return nil
}

func (s *Store) SetRolePerm(actor *User, role, perm string, grant bool) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	r, ok := s.roles[role]
	if !ok {
		return ErrNotFound
	}
	if role == "SUPER_ADMIN" {
		return ErrSystemLocked
	}
	valid := false
	for _, p := range Permissions {
		valid = valid || p.Code == perm
	}
	if !valid {
		return fmt.Errorf("unknown permission %s", perm)
	}
	if !s.isSuper(actor) {
		if r.Rank >= s.rankLocked(actor) {
			return ErrEscalation
		}
		// you can only hand out permissions you hold yourself
		if grant {
			holds := false
			for _, rc := range actor.Roles {
				if ar := s.roles[rc]; ar != nil && ar.Active && ar.Perms[perm] {
					holds = true
				}
			}
			if !holds {
				return ErrEscalation
			}
		}
	}
	if grant {
		r.Perms[perm] = true
	} else {
		delete(r.Perms, perm)
	}
	return nil
}

func (s *Store) SetRoleActive(actor *User, role string, active bool) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	r, ok := s.roles[role]
	if !ok {
		return ErrNotFound
	}
	if r.System {
		return fmt.Errorf("system roles cannot be deactivated")
	}
	if !s.isSuper(actor) && r.Rank >= s.rankLocked(actor) {
		return ErrEscalation
	}
	r.Active = active
	return nil
}

func (s *Store) SessionCount() int {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return len(s.sessions)
}
