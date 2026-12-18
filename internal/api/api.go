// Package api exposes the engine over JSON/HTTP and serves the two
// embedded front-ends: the passenger site (/) and the admin console
// (/admin/).
package api

import (
	"encoding/json"
	"errors"
	"io/fs"
	"net/http"
	"runtime"
	"strconv"
	"strings"
	"time"

	"github.com/example/railsutra/internal/core"
	"github.com/example/railsutra/internal/engine"
	"github.com/example/railsutra/internal/flood"
	"github.com/example/railsutra/internal/iam"
	"github.com/example/railsutra/internal/ledger"
)

type Server struct {
	E   *engine.Engine
	IAM *iam.Store
	L   *ledger.Ledger
	Lab *flood.Lab
	Web fs.FS
}

type ctxUser struct{}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(v)
}

func writeErr(w http.ResponseWriter, err error) {
	var ee *engine.Err
	switch {
	case errors.As(err, &ee):
		writeJSON(w, ee.Status, map[string]any{"error": ee})
	case errors.Is(err, iam.ErrBadLogin):
		writeJSON(w, 401, map[string]any{"error": map[string]string{"code": "UNAUTHORIZED", "message": err.Error()}})
	case errors.Is(err, iam.ErrSuspended):
		writeJSON(w, 403, map[string]any{"error": map[string]string{"code": "SUSPENDED", "message": err.Error()}})
	case errors.Is(err, iam.ErrForbidden), errors.Is(err, iam.ErrEscalation), errors.Is(err, iam.ErrSystemLocked):
		writeJSON(w, 403, map[string]any{"error": map[string]string{"code": "FORBIDDEN", "message": err.Error()}})
	case errors.Is(err, iam.ErrNotFound):
		writeJSON(w, 404, map[string]any{"error": map[string]string{"code": "NOT_FOUND", "message": err.Error()}})
	case errors.Is(err, iam.ErrExists):
		writeJSON(w, 409, map[string]any{"error": map[string]string{"code": "EXISTS", "message": err.Error()}})
	default:
		writeJSON(w, 400, map[string]any{"error": map[string]string{"code": "BAD_REQUEST", "message": err.Error()}})
	}
}

func bad(w http.ResponseWriter, msg string) {
	writeJSON(w, 400, map[string]any{"error": map[string]string{"code": "BAD_REQUEST", "message": msg}})
}

func decode(r *http.Request, v any) error {
	r.Body = http.MaxBytesReader(nil, r.Body, 1<<20)
	if err := json.NewDecoder(r.Body).Decode(v); err != nil {
		return errors.New("invalid JSON body")
	}
	return nil
}

func (s *Server) user(r *http.Request) (*iam.User, error) {
	tok := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
	if tok == "" {
		tok = r.URL.Query().Get("token")
	}
	if tok == "" {
		return nil, iam.ErrBadLogin
	}
	return s.IAM.Authenticate(tok)
}

type handler func(w http.ResponseWriter, r *http.Request, u *iam.User)

func (s *Server) auth(perm string, h handler) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		u, err := s.user(r)
		if err != nil {
			writeErr(w, err)
			return
		}
		if perm != "" && !s.IAM.Can(u, perm) {
			writeJSON(w, 403, map[string]any{"error": map[string]string{"code": "FORBIDDEN", "message": "missing permission " + perm}})
			return
		}
		h(w, r, u)
	}
}

func (s *Server) audit(u *iam.User, kind, subject string, data map[string]any) {
	s.L.Append(kind, u.Username, subject, data)
}

func (s *Server) actor(u *iam.User, r *http.Request) engine.Actor {
	ch := "web"
	if r.Header.Get("X-Channel") == "flood" && u.Bot {
		ch = "flood"
	}
	return engine.Actor{UserID: u.ID, Username: u.Username, Channel: ch, Exempt: u.Bot || s.IAM.Can(u, "reservation:view_any")}
}

func (s *Server) Routes() http.Handler {
	m := http.NewServeMux()

	// ---------- public
	m.HandleFunc("GET /api/meta", s.meta)
	m.HandleFunc("GET /api/stations", s.stations)
	m.HandleFunc("GET /api/search", s.search)
	m.HandleFunc("GET /api/trains", s.trains)
	m.HandleFunc("GET /api/trains/{no}", s.trainDetail)
	m.HandleFunc("GET /api/pnr/{pnr}", s.pnrStatus)
	m.HandleFunc("GET /api/live/{no}/{date}", s.liveStatus)
	m.HandleFunc("POST /api/auth/register", s.register)
	m.HandleFunc("POST /api/auth/login", s.login)
	m.HandleFunc("POST /api/auth/logout", s.auth("", s.logout))
	m.HandleFunc("GET /api/me", s.auth("", s.me))
	m.HandleFunc("GET /api/availability/{no}", s.calendar)
	m.HandleFunc("GET /api/vacancy/{no}/{date}", s.vacancy)
	m.HandleFunc("GET /api/tdr-reasons", func(w http.ResponseWriter, r *http.Request) { writeJSON(w, 200, engine.TDRReasons) })
	m.HandleFunc("GET /api/me/passengers", s.auth("", s.getMaster))
	m.HandleFunc("PUT /api/me/passengers", s.auth("", s.putMaster))
	m.HandleFunc("GET /api/tdrs", s.auth("reservation:view", s.myTDRs))
	m.HandleFunc("POST /api/bookings/{pnr}/tdr", s.auth("reservation:cancel", s.fileTDR))

	// ---------- passenger (authenticated)
	m.HandleFunc("POST /api/bookings", s.auth("reservation:create", s.book))
	m.HandleFunc("GET /api/bookings", s.auth("reservation:view", s.myBookings))
	m.HandleFunc("GET /api/bookings/{pnr}", s.auth("reservation:view", s.getBooking))
	m.HandleFunc("POST /api/bookings/{pnr}/pay", s.auth("reservation:view", s.pay))
	m.HandleFunc("POST /api/bookings/{pnr}/cancel", s.auth("reservation:cancel", s.cancel))

	// ---------- admin
	m.HandleFunc("GET /api/admin/overview", s.auth("inventory:view", s.overview))
	m.HandleFunc("GET /api/admin/stream", s.auth("audit:view", s.stream))
	m.HandleFunc("GET /api/admin/runs", s.auth("inventory:view", s.runs))
	m.HandleFunc("GET /api/admin/runs/{no}/{date}", s.auth("inventory:view", s.runDetail))
	m.HandleFunc("POST /api/admin/runs/{no}/{date}/action", s.auth("", s.runAction))
	m.HandleFunc("POST /api/admin/trains", s.auth("train:manage", s.createTrain))
	m.HandleFunc("GET /api/admin/bookings", s.auth("reservation:view_any", s.adminBookings))
	m.HandleFunc("GET /api/admin/bookings/{pnr}", s.auth("reservation:view_any", s.adminBooking))
	m.HandleFunc("POST /api/admin/bookings/{pnr}/cancel", s.auth("reservation:cancel_any", s.adminCancel))
	m.HandleFunc("POST /api/admin/bookings/{pnr}/confirm", s.auth("reservation:confirm", s.adminConfirm))
	m.HandleFunc("POST /api/admin/bookings/{pnr}/refund", s.auth("refund:issue", s.adminRefund))
	m.HandleFunc("POST /api/admin/counter-booking", s.auth("reservation:confirm", s.counterBooking))
	m.HandleFunc("GET /api/admin/payments", s.auth("payment:view", s.payments))
	m.HandleFunc("GET /api/admin/tdrs", s.auth("payment:view", s.adminTDRs))
	m.HandleFunc("POST /api/admin/tdrs/{id}/resolve", s.auth("refund:issue", s.resolveTDR))
	m.HandleFunc("GET /api/admin/users", s.auth("user:view", s.users))
	m.HandleFunc("POST /api/admin/users", s.auth("user:create", s.createUser))
	m.HandleFunc("POST /api/admin/users/{id}/suspend", s.auth("user:suspend", s.suspendUser))
	m.HandleFunc("POST /api/admin/users/{id}/roles", s.auth("role:assign", s.userRole))
	m.HandleFunc("GET /api/admin/roles", s.auth("role:view", s.roles))
	m.HandleFunc("POST /api/admin/roles", s.auth("role:create", s.createRole))
	m.HandleFunc("POST /api/admin/roles/{code}/perms", s.auth("permission:assign", s.rolePerm))
	m.HandleFunc("POST /api/admin/roles/{code}/active", s.auth("role:update", s.roleActive))
	m.HandleFunc("GET /api/admin/settings", s.auth("quota:view", s.getSettings))
	m.HandleFunc("PUT /api/admin/settings", s.auth("", s.putSettings))
	m.HandleFunc("GET /api/admin/fraud", s.auth("user:view", s.fraud))
	m.HandleFunc("GET /api/admin/ledger", s.auth("audit:view", s.ledgerQuery))
	m.HandleFunc("GET /api/admin/ledger/verify", s.auth("ledger:verify", s.ledgerVerify))
	m.HandleFunc("POST /api/admin/ledger/tamper-demo", s.auth("system:manage", s.ledgerTamper))
	m.HandleFunc("POST /api/admin/ledger/repair", s.auth("system:manage", s.ledgerRepair))
	m.HandleFunc("POST /api/admin/audit/invariant", s.auth("inventory:view", s.invariant))
	m.HandleFunc("GET /api/admin/health", s.auth("system:health", s.health))
	m.HandleFunc("GET /api/admin/flood", s.auth("flood:run", s.floodGet))
	m.HandleFunc("POST /api/admin/flood", s.auth("flood:run", s.floodStart))
	m.HandleFunc("POST /api/admin/flood/stop", s.auth("flood:run", s.floodStop))

	// ---------- static: the React SPA (passenger site + /admin console)
	dist, _ := fs.Sub(s.Web, "dist")
	files := http.FileServer(http.FS(dist))
	m.HandleFunc("GET /api/", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, 404, map[string]any{"error": map[string]string{"code": "NOT_FOUND", "message": "no such API route"}})
	})
	m.HandleFunc("GET /", func(w http.ResponseWriter, r *http.Request) {
		p := strings.TrimPrefix(r.URL.Path, "/")
		if p != "" {
			if f, err := dist.Open(p); err == nil {
				st, _ := f.Stat()
				f.Close()
				if st != nil && !st.IsDir() {
					if strings.HasPrefix(p, "assets/") {
						w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
					}
					files.ServeHTTP(w, r)
					return
				}
			}
		}
		// client-side route: hand back the SPA shell
		b, err := fs.ReadFile(dist, "index.html")
		if err != nil {
			http.Error(w, "frontend not built: run `npm run build` in ./frontend", 500)
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Cache-Control", "no-cache")
		w.Write(b)
	})
	return secHeaders(m)
}

func secHeaders(h http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("X-Frame-Options", "SAMEORIGIN")
		w.Header().Set("X-Mock-System", "true")
		h.ServeHTTP(w, r)
	})
}

// ================================================================ public

func (s *Server) meta(w http.ResponseWriter, r *http.Request) {
	st := s.E.Settings()
	cls := []*core.ClassInfo{}
	for _, c := range core.ClassOrder {
		cls = append(cls, core.Classes[c])
	}
	now := time.Now().In(engine.IST)
	writeJSON(w, 200, map[string]any{
		"stations": s.E.Cat.Stations(), "classes": cls, "quotas": core.Quotas,
		"announcement": st.Announcement, "bookingOpen": st.BookingOpen, "tatkalOpen": st.TatkalOpen, "maintenance": st.Maintenance,
		"arpDays": st.ARPDays, "maxPassengers": st.MaxPassengers, "holdTtlSeconds": st.HoldTTLSeconds,
		"today": now.Format("2006-01-02"), "serverTime": now.Format(time.RFC3339), "mock": true,
		"concessions": core.Concessions, "insurancePerPax": engine.InsurancePerPax, "tdrReasons": engine.TDRReasons,
	})
}

func (s *Server) stations(w http.ResponseWriter, r *http.Request) {
	q := strings.ToLower(r.URL.Query().Get("q"))
	out := []core.Station{}
	for _, st := range s.E.Cat.Stations() {
		if q == "" || strings.Contains(strings.ToLower(st.Code+" "+st.Name), q) {
			out = append(out, st)
		}
	}
	writeJSON(w, 200, out)
}

func (s *Server) search(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	from, to := strings.ToUpper(q.Get("from")), strings.ToUpper(q.Get("to"))
	if from == "" || to == "" || from == to {
		bad(w, "from and to stations are required and must differ")
		return
	}
	res, err := s.E.Search(from, to, q.Get("date"), strings.ToUpper(q.Get("quota")))
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, 200, map[string]any{"results": res})
}

func (s *Server) trains(w http.ResponseWriter, r *http.Request) {
	type row struct {
		*core.Train
		Days string `json:"days"`
		From string `json:"from"`
		To   string `json:"to"`
	}
	out := []row{}
	for _, t := range s.E.Cat.Trains() {
		out = append(out, row{t, t.DaysLabel(), t.Stops[0].Station, t.Stops[len(t.Stops)-1].Station})
	}
	writeJSON(w, 200, out)
}

func (s *Server) trainDetail(w http.ResponseWriter, r *http.Request) {
	t, ok := s.E.Cat.Train(r.PathValue("no"))
	if !ok {
		writeJSON(w, 404, map[string]any{"error": map[string]string{"code": "NO_TRAIN", "message": "train not found"}})
		return
	}
	stops := []map[string]any{}
	for _, st := range t.Stops {
		sn, _ := s.E.Cat.Station(st.Station)
		stops = append(stops, map[string]any{"station": st.Station, "name": sn.Name, "arr": st.Arr, "dep": st.Dep, "day": st.Day, "km": st.Km})
	}
	writeJSON(w, 200, map[string]any{"train": t, "days": t.DaysLabel(), "stops": stops})
}

// pnrStatus is public, so personal details are masked.
func (s *Server) pnrStatus(w http.ResponseWriter, r *http.Request) {
	v, err := s.E.Get(r.PathValue("pnr"))
	if err != nil {
		writeErr(w, err)
		return
	}
	pax := []map[string]any{}
	for _, p := range v.Passengers {
		pax = append(pax, map[string]any{"no": p.No, "bookingStatus": p.AtBook, "currentStatus": p.Current})
	}
	writeJSON(w, 200, map[string]any{"pnr": v.PNR, "train": v.Train, "trainName": v.TrainName, "date": v.Date, "from": v.From, "to": v.To,
		"fromName": v.FromName, "toName": v.ToName, "departs": v.Departs, "arrives": v.Arrives, "class": v.Class, "quota": v.Quota,
		"status": v.Status, "chartPrepared": v.Chart, "runCancelled": v.RunCanceled, "delayMinutes": v.DelayMin, "passengers": pax})
}

func (s *Server) liveStatus(w http.ResponseWriter, r *http.Request) {
	no, date := r.PathValue("no"), r.PathValue("date")
	run, er := s.E.Run(no, date)
	if er != nil {
		writeErr(w, er)
		return
	}
	sum := run.Summary()
	t, _ := s.E.Cat.Train(no)
	d, _ := engine.ParseDate(date)
	now := time.Now()
	stops := []map[string]any{}
	for i, st := range t.Stops {
		sn, _ := s.E.Cat.Station(st.Station)
		sched := scheduled(t, d, i)
		exp := sched.Add(time.Duration(sum.Delay) * time.Minute)
		state := "upcoming"
		if exp.Before(now) {
			state = "departed"
		}
		stops = append(stops, map[string]any{"station": st.Station, "name": sn.Name, "scheduled": sched.Format("02 Jan 15:04"), "expected": exp.Format("02 Jan 15:04"), "state": state, "km": st.Km})
	}
	writeJSON(w, 200, map[string]any{"train": t.Number, "name": t.Name, "date": date, "delayMinutes": sum.Delay, "cancelled": sum.Cancelled, "stops": stops, "simulated": true})
}

func scheduled(t *core.Train, d time.Time, i int) time.Time {
	st := t.Stops[i]
	hm := st.Dep
	if hm == "--" {
		hm = st.Arr
	}
	tm, _ := time.ParseInLocation("15:04", hm, engine.IST)
	return time.Date(d.Year(), d.Month(), d.Day(), tm.Hour(), tm.Minute(), 0, 0, engine.IST).AddDate(0, 0, st.Day-1)
}

func (s *Server) register(w http.ResponseWriter, r *http.Request) {
	var in struct{ Username, Password, Name, Email, Mobile string }
	if err := decode(r, &in); err != nil {
		bad(w, err.Error())
		return
	}
	u, err := s.IAM.Create(iam.NewUser{Username: in.Username, Password: in.Password, Name: in.Name, Email: in.Email, Mobile: in.Mobile})
	if err != nil {
		writeErr(w, err)
		return
	}
	s.L.Append("user.registered", u.Username, u.ID, nil)
	tok, u, _ := s.IAM.Login(in.Username, in.Password)
	writeJSON(w, 201, map[string]any{"token": tok, "user": u, "permissions": s.IAM.PermsOf(u)})
}

func (s *Server) login(w http.ResponseWriter, r *http.Request) {
	var in struct{ Username, Password string }
	if err := decode(r, &in); err != nil {
		bad(w, err.Error())
		return
	}
	tok, u, err := s.IAM.Login(in.Username, in.Password)
	if err != nil {
		s.L.Append("auth.failed", in.Username, in.Username, nil)
		writeErr(w, err)
		return
	}
	s.L.Append("auth.login", u.Username, u.ID, nil)
	writeJSON(w, 200, map[string]any{"token": tok, "user": u, "permissions": s.IAM.PermsOf(u), "rank": s.IAM.Rank(u)})
}

func (s *Server) logout(w http.ResponseWriter, r *http.Request, u *iam.User) {
	s.IAM.Logout(strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer "))
	writeJSON(w, 200, map[string]any{"ok": true})
}

func (s *Server) me(w http.ResponseWriter, r *http.Request, u *iam.User) {
	writeJSON(w, 200, map[string]any{"user": u, "permissions": s.IAM.PermsOf(u), "rank": s.IAM.Rank(u)})
}

// ============================================================= passenger

func (s *Server) book(w http.ResponseWriter, r *http.Request, u *iam.User) {
	var req engine.BookReq
	if err := decode(r, &req); err != nil {
		bad(w, err.Error())
		return
	}
	v, replay, err := s.E.Book(s.actor(u, r), req, r.Header.Get("Idempotency-Key"))
	if err != nil {
		writeErr(w, err)
		return
	}
	code := 201
	if replay {
		code = 200
		w.Header().Set("Idempotent-Replay", "true")
	}
	writeJSON(w, code, map[string]any{"booking": v, "replayed": replay})
}

func (s *Server) myBookings(w http.ResponseWriter, r *http.Request, u *iam.User) {
	out := []*engine.BookingView{}
	pn := s.E.UserPNRs(u.ID)
	for i := len(pn) - 1; i >= 0 && len(out) < 100; i-- {
		if v, err := s.E.Get(pn[i]); err == nil {
			out = append(out, v)
		}
	}
	writeJSON(w, 200, out)
}

func (s *Server) owned(w http.ResponseWriter, r *http.Request, u *iam.User, anyPerm string) (*engine.BookingView, bool) {
	v, err := s.E.Get(r.PathValue("pnr"))
	if err != nil {
		writeErr(w, err)
		return nil, false
	}
	if v.UserID != u.ID && !s.IAM.Can(u, anyPerm) {
		writeJSON(w, 404, map[string]any{"error": map[string]string{"code": "NO_PNR", "message": "PNR not found in your account"}})
		return nil, false
	}
	return v, true
}

func (s *Server) getBooking(w http.ResponseWriter, r *http.Request, u *iam.User) {
	if v, ok := s.owned(w, r, u, "reservation:view_any"); ok {
		writeJSON(w, 200, v)
	}
}

func (s *Server) pay(w http.ResponseWriter, r *http.Request, u *iam.User) {
	v, ok := s.owned(w, r, u, "reservation:view_any")
	if !ok {
		return
	}
	var in struct{ Outcome, Method string }
	decode(r, &in)
	if in.Outcome != "fail" {
		in.Outcome = "success"
	}
	if in.Method == "" {
		in.Method = "MOCK-UPI"
	}
	nv, err := s.E.Pay(u.Username, v.PNR, in.Outcome, "SIMULATED-"+in.Method, false)
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, 200, map[string]any{"booking": nv})
}

func (s *Server) cancel(w http.ResponseWriter, r *http.Request, u *iam.User) {
	v, ok := s.owned(w, r, u, "reservation:cancel_any")
	if !ok {
		return
	}
	var in struct {
		Passengers []int `json:"passengers"`
	}
	decode(r, &in)
	idx := []int{}
	for _, p := range in.Passengers {
		idx = append(idx, p-1)
	}
	nv, err := s.E.Cancel(u.Username, v.PNR, idx, "")
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, 200, map[string]any{"booking": nv})
}

// ================================================================= admin

func (s *Server) overview(w http.ResponseWriter, r *http.Request, u *iam.User) {
	runs := s.E.Runs()
	top := []engine.RunSummary{}
	for _, rn := range runs {
		top = append(top, rn.Summary())
	}
	// busiest first
	for i := 1; i < len(top); i++ {
		for j := i; j > 0 && top[j].Bookings > top[j-1].Bookings; j-- {
			top[j], top[j-1] = top[j-1], top[j]
		}
	}
	if len(top) > 12 {
		top = top[:12]
	}
	writeJSON(w, 200, map[string]any{"metrics": s.E.Metrics(), "series": s.E.Series(), "runs": len(runs), "topRuns": top,
		"trains": len(s.E.Cat.Trains()), "users": len(s.IAM.Users("")), "sessions": s.IAM.SessionCount(), "ledger": s.L.Stats(),
		"settings": s.E.Settings(), "suspects": len(s.E.Suspects()), "uptimeSec": int(s.E.Uptime().Seconds())})
}

// stream is a Server-Sent Events feed of the ledger.
func (s *Server) stream(w http.ResponseWriter, r *http.Request, u *iam.User) {
	fl, ok := w.(http.Flusher)
	if !ok {
		bad(w, "streaming unsupported")
		return
	}
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")
	ch := s.L.Subscribe(512)
	defer s.L.Unsubscribe(ch)
	ping := time.NewTicker(15 * time.Second)
	defer ping.Stop()
	fmtSSE := func(e ledger.Event) {
		b, _ := json.Marshal(e)
		w.Write([]byte("data: "))
		w.Write(b)
		w.Write([]byte("\n\n"))
	}
	w.Write([]byte(": connected\n\n"))
	fl.Flush()
	// batch writes so a flood doesn't produce one flush per event
	flush := time.NewTicker(200 * time.Millisecond)
	defer flush.Stop()
	pending := 0
	for {
		select {
		case <-r.Context().Done():
			return
		case e := <-ch:
			if pending < 60 { // per-200ms cap; the console only needs a taste during floods
				fmtSSE(e)
			}
			pending++
		case <-flush.C:
			if pending > 0 {
				if pending > 60 {
					w.Write([]byte("event: skipped\ndata: " + strconv.Itoa(pending-60) + "\n\n"))
				}
				fl.Flush()
				pending = 0
			}
		case <-ping.C:
			w.Write([]byte(": ping\n\n"))
			fl.Flush()
		}
	}
}

func (s *Server) runs(w http.ResponseWriter, r *http.Request, u *iam.User) {
	date := r.URL.Query().Get("date")
	train := r.URL.Query().Get("train")
	out := []engine.RunSummary{}
	if date != "" {
		// materialise runs for that date so admins can act on empty ones
		d, err := engine.ParseDate(date)
		if err != nil {
			bad(w, "bad date")
			return
		}
		for _, t := range s.E.Cat.Trains() {
			if train != "" && t.Number != train {
				continue
			}
			if t.RunsOnDate(d) {
				if rn, er := s.E.Run(t.Number, date); er == nil {
					out = append(out, rn.Summary())
				}
			}
		}
	} else {
		for _, rn := range s.E.Runs() {
			if train == "" || rn.TrainNo == train {
				out = append(out, rn.Summary())
			}
		}
	}
	writeJSON(w, 200, out)
}

func (s *Server) runDetail(w http.ResponseWriter, r *http.Request, u *iam.User) {
	rn, er := s.E.Run(r.PathValue("no"), r.PathValue("date"))
	if er != nil {
		writeErr(w, er)
		return
	}
	writeJSON(w, 200, rn.Detail())
}

var actionPerm = map[string]string{
	"cancel-run": "train:manage", "restore-run": "train:manage", "delay": "train:manage",
	"chart": "chart:prepare", "unchart": "chart:prepare",
	"release-quota": "quota:manage", "add-coach": "inventory:manage",
}

func (s *Server) runAction(w http.ResponseWriter, r *http.Request, u *iam.User) {
	var in struct{ Action, Value string }
	if err := decode(r, &in); err != nil {
		bad(w, err.Error())
		return
	}
	perm, ok := actionPerm[in.Action]
	if !ok {
		bad(w, "unknown action")
		return
	}
	if !s.IAM.Can(u, perm) {
		writeJSON(w, 403, map[string]any{"error": map[string]string{"code": "FORBIDDEN", "message": "missing permission " + perm}})
		return
	}
	msg, err := s.E.RunAction(u.Username, r.PathValue("no"), r.PathValue("date"), in.Action, in.Value)
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, 200, map[string]any{"ok": true, "message": msg})
}

func (s *Server) createTrain(w http.ResponseWriter, r *http.Request, u *iam.User) {
	var t core.Train
	if err := decode(r, &t); err != nil {
		bad(w, err.Error())
		return
	}
	if err := s.E.Cat.AddTrain(&t); err != nil {
		bad(w, err.Error())
		return
	}
	s.audit(u, "train.created", t.Number, map[string]any{"name": t.Name, "stops": len(t.Stops)})
	writeJSON(w, 201, t)
}

func (s *Server) adminBookings(w http.ResponseWriter, r *http.Request, u *iam.User) {
	q := r.URL.Query()
	lim, _ := strconv.Atoi(q.Get("limit"))
	writeJSON(w, 200, s.E.Bookings(engine.BookingFilter{Q: q.Get("q"), Status: q.Get("status"), Train: q.Get("train"), Date: q.Get("date"), User: q.Get("user"), Channel: q.Get("channel"), Limit: lim}))
}

func (s *Server) adminBooking(w http.ResponseWriter, r *http.Request, u *iam.User) {
	v, err := s.E.Get(r.PathValue("pnr"))
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, 200, v)
}

func (s *Server) adminCancel(w http.ResponseWriter, r *http.Request, u *iam.User) {
	var in struct {
		Passengers []int  `json:"passengers"`
		Reason     string `json:"reason"`
	}
	decode(r, &in)
	idx := []int{}
	for _, p := range in.Passengers {
		idx = append(idx, p-1)
	}
	reason := ""
	if in.Reason != "" {
		reason = "admin: " + in.Reason
	}
	v, err := s.E.Cancel(u.Username, r.PathValue("pnr"), idx, reason)
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, 200, v)
}

func (s *Server) adminConfirm(w http.ResponseWriter, r *http.Request, u *iam.User) {
	v, err := s.E.Pay(u.Username, r.PathValue("pnr"), "success", "COUNTER", true)
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, 200, v)
}

func (s *Server) adminRefund(w http.ResponseWriter, r *http.Request, u *iam.User) {
	var in struct {
		Amount int    `json:"amount"`
		Note   string `json:"note"`
	}
	decode(r, &in)
	v, err := s.E.Refund(u.Username, r.PathValue("pnr"), in.Amount, in.Note)
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, 200, v)
}

// counterBooking: staff books on behalf of a walk-in passenger and
// confirms it immediately (cash).
func (s *Server) counterBooking(w http.ResponseWriter, r *http.Request, u *iam.User) {
	var req engine.BookReq
	if err := decode(r, &req); err != nil {
		bad(w, err.Error())
		return
	}
	a := engine.Actor{UserID: u.ID, Username: u.Username, Channel: "counter", Exempt: true}
	v, _, err := s.E.Book(a, req, r.Header.Get("Idempotency-Key"))
	if err != nil {
		writeErr(w, err)
		return
	}
	v2, err := s.E.Pay(u.Username, v.PNR, "success", "COUNTER", true)
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, 201, v2)
}

func (s *Server) payments(w http.ResponseWriter, r *http.Request, u *iam.User) {
	m := s.E.Metrics()
	writeJSON(w, 200, map[string]any{"payments": s.E.Payments(300, r.URL.Query().Get("status")),
		"summary": map[string]int64{"captured": m["paid"], "failed": m["paymentFailed"], "revenue": m["revenue"], "refunds": m["refunds"], "net": m["revenue"] - m["refunds"]}})
}

type userRow struct {
	*iam.User
	Rank      int      `json:"rank"`
	PNRs      int      `json:"pnrs"`
	Effective []string `json:"permissions,omitempty"`
}

func (s *Server) users(w http.ResponseWriter, r *http.Request, u *iam.User) {
	out := []userRow{}
	for _, x := range s.IAM.Users(r.URL.Query().Get("q")) {
		out = append(out, userRow{x, s.IAM.Rank(x), len(s.E.UserPNRs(x.ID)), nil})
	}
	writeJSON(w, 200, out)
}

func (s *Server) createUser(w http.ResponseWriter, r *http.Request, u *iam.User) {
	var in struct {
		Username, Password, Name, Email, Mobile string
		Roles                                   []string
	}
	if err := decode(r, &in); err != nil {
		bad(w, err.Error())
		return
	}
	// can only create users with roles below your own rank
	if s.IAM.Rank(u) < 40 {
		roles := s.IAM.Roles()
		for _, rc := range in.Roles {
			for _, ro := range roles {
				if ro.Code == rc && ro.Rank >= s.IAM.Rank(u) {
					writeErr(w, iam.ErrEscalation)
					return
				}
			}
		}
	}
	nu, err := s.IAM.Create(iam.NewUser{Username: in.Username, Password: in.Password, Name: in.Name, Email: in.Email, Mobile: in.Mobile, Roles: in.Roles})
	if err != nil {
		writeErr(w, err)
		return
	}
	s.audit(u, "user.created", nu.ID, map[string]any{"username": nu.Username, "roles": strings.Join(nu.Roles, ",")})
	writeJSON(w, 201, nu)
}

func (s *Server) suspendUser(w http.ResponseWriter, r *http.Request, u *iam.User) {
	var in struct{ Suspended bool }
	decode(r, &in)
	if err := s.IAM.SetSuspended(u, r.PathValue("id"), in.Suspended); err != nil {
		writeErr(w, err)
		return
	}
	s.audit(u, "user.suspension", r.PathValue("id"), map[string]any{"suspended": in.Suspended})
	writeJSON(w, 200, map[string]any{"ok": true})
}

func (s *Server) userRole(w http.ResponseWriter, r *http.Request, u *iam.User) {
	var in struct {
		Role  string
		Grant bool
	}
	decode(r, &in)
	if err := s.IAM.AssignRole(u, r.PathValue("id"), in.Role, in.Grant); err != nil {
		writeErr(w, err)
		return
	}
	s.audit(u, "rbac.role_assignment", r.PathValue("id"), map[string]any{"role": in.Role, "grant": in.Grant})
	writeJSON(w, 200, map[string]any{"ok": true})
}

func (s *Server) roles(w http.ResponseWriter, r *http.Request, u *iam.User) {
	writeJSON(w, 200, map[string]any{"roles": s.IAM.Roles(), "permissions": iam.Permissions, "yourRank": s.IAM.Rank(u)})
}

func (s *Server) createRole(w http.ResponseWriter, r *http.Request, u *iam.User) {
	var in struct {
		Code, Name, Desc string
		Rank             int
	}
	decode(r, &in)
	if err := s.IAM.CreateRole(u, in.Code, in.Name, in.Desc, in.Rank); err != nil {
		writeErr(w, err)
		return
	}
	s.audit(u, "rbac.role_created", strings.ToUpper(in.Code), map[string]any{"rank": in.Rank})
	writeJSON(w, 201, map[string]any{"ok": true})
}

func (s *Server) rolePerm(w http.ResponseWriter, r *http.Request, u *iam.User) {
	var in struct {
		Perm  string
		Grant bool
	}
	decode(r, &in)
	if err := s.IAM.SetRolePerm(u, r.PathValue("code"), in.Perm, in.Grant); err != nil {
		writeErr(w, err)
		return
	}
	s.audit(u, "rbac.permission", r.PathValue("code"), map[string]any{"perm": in.Perm, "grant": in.Grant})
	writeJSON(w, 200, map[string]any{"ok": true})
}

func (s *Server) roleActive(w http.ResponseWriter, r *http.Request, u *iam.User) {
	var in struct{ Active bool }
	decode(r, &in)
	if err := s.IAM.SetRoleActive(u, r.PathValue("code"), in.Active); err != nil {
		writeErr(w, err)
		return
	}
	s.audit(u, "rbac.role_active", r.PathValue("code"), map[string]any{"active": in.Active})
	writeJSON(w, 200, map[string]any{"ok": true})
}

func (s *Server) getSettings(w http.ResponseWriter, r *http.Request, u *iam.User) {
	writeJSON(w, 200, s.E.Settings())
}

// putSettings: quota:manage may change tatkal/WL knobs; everything else
// (maintenance, booking window, announcement, rate limits) needs
// system:manage.
func (s *Server) putSettings(w http.ResponseWriter, r *http.Request, u *iam.User) {
	var in engine.Settings
	if err := decode(r, &in); err != nil {
		bad(w, err.Error())
		return
	}
	cur := s.E.Settings()
	sys := s.IAM.Can(u, "system:manage")
	quota := s.IAM.Can(u, "quota:manage")
	if !sys && !quota {
		writeErr(w, iam.ErrForbidden)
		return
	}
	if !sys {
		keep := cur
		keep.TatkalOpen, keep.WLLimit = in.TatkalOpen, in.WLLimit
		in = keep
	}
	if err := s.E.SetSettings(in); err != nil {
		bad(w, err.Error())
		return
	}
	diff := map[string]any{}
	b1, _ := json.Marshal(cur)
	b2, _ := json.Marshal(in)
	var m1, m2 map[string]any
	json.Unmarshal(b1, &m1)
	json.Unmarshal(b2, &m2)
	for k, v := range m2 {
		if m1[k] != v {
			diff[k] = v
		}
	}
	s.audit(u, "system.settings", "settings", diff)
	writeJSON(w, 200, in)
}

func (s *Server) fraud(w http.ResponseWriter, r *http.Request, u *iam.User) {
	type row struct {
		engine.Suspect
		Username  string `json:"username"`
		Bot       bool   `json:"bot"`
		Suspended bool   `json:"suspended"`
	}
	out := []row{}
	for _, x := range s.E.Suspects() {
		rw := row{Suspect: x}
		if usr, ok := s.IAM.User(x.UserID); ok {
			rw.Username, rw.Bot, rw.Suspended = usr.Username, usr.Bot, usr.Suspended
		}
		out = append(out, rw)
	}
	writeJSON(w, 200, map[string]any{"threshold": s.E.Settings().FraudThreshold, "suspects": out})
}

func (s *Server) ledgerQuery(w http.ResponseWriter, r *http.Request, u *iam.User) {
	q := r.URL.Query()
	lim, _ := strconv.Atoi(q.Get("limit"))
	if lim <= 0 || lim > 2000 {
		lim = 300
	}
	writeJSON(w, 200, map[string]any{"events": s.L.Query(q.Get("kind"), q.Get("q"), lim), "stats": s.L.Stats()})
}

func (s *Server) ledgerVerify(w http.ResponseWriter, r *http.Request, u *iam.User) {
	res := s.L.Verify()
	s.audit(u, "ledger.verified", "ledger", map[string]any{"ok": res.OK, "checked": res.Checked})
	writeJSON(w, 200, res)
}

func (s *Server) ledgerTamper(w http.ResponseWriter, r *http.Request, u *iam.User) {
	seq, ok := s.L.TamperDemo()
	if !ok {
		bad(w, "not enough events yet")
		return
	}
	s.audit(u, "ledger.tamper_demo", "ledger", map[string]any{"editedSeq": seq})
	writeJSON(w, 200, map[string]any{"editedSeq": seq})
}

func (s *Server) ledgerRepair(w http.ResponseWriter, r *http.Request, u *iam.User) {
	s.L.Repair()
	s.audit(u, "ledger.repaired", "ledger", nil)
	writeJSON(w, 200, map[string]any{"ok": true})
}

func (s *Server) invariant(w http.ResponseWriter, r *http.Request, u *iam.User) {
	res := s.E.Audit()
	s.audit(u, "audit.invariant", "inventory", map[string]any{"ok": res.OK, "runs": res.Runs, "passengers": res.Passengers})
	writeJSON(w, 200, res)
}

func (s *Server) health(w http.ResponseWriter, r *http.Request, u *iam.User) {
	var ms runtime.MemStats
	runtime.ReadMemStats(&ms)
	runs := s.E.Runs()
	deep := 0
	for _, rn := range runs {
		if d := rn.Summary().Inbox; d > deep {
			deep = d
		}
	}
	writeJSON(w, 200, map[string]any{"goroutines": runtime.NumGoroutine(), "heapMB": float64(ms.HeapAlloc) / 1e6, "sysMB": float64(ms.Sys) / 1e6,
		"gcCycles": ms.NumGC, "actors": len(runs), "deepestInbox": deep, "cpus": runtime.NumCPU(), "goVersion": runtime.Version(),
		"uptimeSec": int(s.E.Uptime().Seconds()), "ledger": s.L.Stats(), "sessions": s.IAM.SessionCount()})
}

func (s *Server) floodGet(w http.ResponseWriter, r *http.Request, u *iam.User) {
	cur, hist := s.Lab.Current()
	writeJSON(w, 200, map[string]any{"current": cur, "history": hist})
}

func (s *Server) floodStart(w http.ResponseWriter, r *http.Request, u *iam.User) {
	var cfg flood.Config
	if err := decode(r, &cfg); err != nil {
		bad(w, err.Error())
		return
	}
	rep, err := s.Lab.Start(u.Username, cfg)
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, 202, rep)
}

func (s *Server) floodStop(w http.ResponseWriter, r *http.Request, u *iam.User) {
	s.Lab.Stop()
	s.audit(u, "flood.stop_requested", "flood", nil)
	writeJSON(w, 200, map[string]any{"ok": true})
}

// ======================================================= IRCTC-style extras

func (s *Server) calendar(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	days, _ := strconv.Atoi(q.Get("days"))
	out, err := s.E.Calendar(r.PathValue("no"), strings.ToUpper(q.Get("from")), strings.ToUpper(q.Get("to")), q.Get("date"), strings.ToUpper(q.Get("quota")), days)
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, 200, out)
}

func (s *Server) vacancy(w http.ResponseWriter, r *http.Request) {
	v, err := s.E.Vacancy(r.PathValue("no"), r.PathValue("date"))
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, 200, v)
}

func (s *Server) getMaster(w http.ResponseWriter, r *http.Request, u *iam.User) {
	writeJSON(w, 200, s.IAM.MasterList(u.ID))
}

func (s *Server) putMaster(w http.ResponseWriter, r *http.Request, u *iam.User) {
	var l []iam.SavedPax
	if err := decode(r, &l); err != nil {
		bad(w, err.Error())
		return
	}
	if err := s.IAM.SetMasterList(u.ID, l); err != nil {
		bad(w, err.Error())
		return
	}
	writeJSON(w, 200, s.IAM.MasterList(u.ID))
}

func (s *Server) myTDRs(w http.ResponseWriter, r *http.Request, u *iam.User) {
	writeJSON(w, 200, s.E.TDRs(u.ID, ""))
}

func (s *Server) fileTDR(w http.ResponseWriter, r *http.Request, u *iam.User) {
	var in struct{ Reason, Detail string }
	if err := decode(r, &in); err != nil {
		bad(w, err.Error())
		return
	}
	t, err := s.E.FileTDR(u.ID, u.Username, r.PathValue("pnr"), in.Reason, in.Detail)
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, 201, t)
}

func (s *Server) adminTDRs(w http.ResponseWriter, r *http.Request, u *iam.User) {
	writeJSON(w, 200, s.E.TDRs("", r.URL.Query().Get("status")))
}

func (s *Server) resolveTDR(w http.ResponseWriter, r *http.Request, u *iam.User) {
	var in struct {
		Approve bool   `json:"approve"`
		Amount  int    `json:"amount"`
		Note    string `json:"note"`
	}
	if err := decode(r, &in); err != nil {
		bad(w, err.Error())
		return
	}
	t, err := s.E.ResolveTDR(u.Username, r.PathValue("id"), in.Approve, in.Amount, in.Note)
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, 200, t)
}
