// Package engine is the booking core: a registry of train-run actors,
// PNR index, idempotency, rate limiting, payments (mock), metrics and
// the invariant auditor.
package engine

import (
	"fmt"
	"math/rand"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/example/railsutra/internal/core"
	"github.com/example/railsutra/internal/ledger"
)

var IST *time.Location

func init() {
	var err error
	IST, err = time.LoadLocation("Asia/Kolkata")
	if err != nil {
		IST = time.FixedZone("IST", 5*3600+1800)
	}
}

type Err struct {
	Code   string `json:"code"`
	Msg    string `json:"message"`
	Status int    `json:"-"`
}

func (e *Err) Error() string { return e.Msg }

func errf(status int, code, f string, a ...any) *Err {
	return &Err{Code: code, Msg: fmt.Sprintf(f, a...), Status: status}
}

type Settings struct {
	BookingOpen     bool   `json:"bookingOpen"`
	TatkalOpen      bool   `json:"tatkalOpen"`
	Maintenance     bool   `json:"maintenance"`
	Announcement    string `json:"announcement"`
	HoldTTLSeconds  int    `json:"holdTtlSeconds"`
	RateLimitPerMin int    `json:"rateLimitPerMin"`
	WLLimit         int    `json:"wlLimit"`
	MaxPassengers   int    `json:"maxPassengers"`
	ARPDays         int    `json:"arpDays"`
	FraudThreshold  int    `json:"fraudThreshold"`
}

type metrics struct {
	attempts, cnf, rac, wl, regret, rejected, rateLimited atomic.Int64
	paid, failedPay, cancelled, expired, promotions       atomic.Int64
	revenue, refunds                                      atomic.Int64
	replays                                               atomic.Int64
}

type idem struct {
	done chan struct{}
	view *BookingView
	err  error
}

type Payment struct {
	ID      string    `json:"id"`
	PNR     string    `json:"pnr"`
	User    string    `json:"user"`
	Amount  int       `json:"amount"`
	Status  string    `json:"status"`
	Method  string    `json:"method"`
	Time    time.Time `json:"time"`
	Refund  int       `json:"refund"`
	Channel string    `json:"channel"`
}

type Engine struct {
	Cat    *core.Catalog
	Ledger *ledger.Ledger

	setMu    sync.RWMutex
	settings Settings

	runsMu sync.Mutex
	runs   map[string]*Run

	pnrIdx  sync.Map // pnr -> *Run
	pnrNext atomic.Int64

	idemMu sync.Mutex
	idem   map[string]*idem

	userMu    sync.Mutex
	userPNRs  map[string][]string
	userTimes map[string][]time.Time

	payMu    sync.Mutex
	payments []*Payment
	payByPNR map[string]*Payment

	metrics metrics
	rateMu  sync.Mutex
	series  []Sample
	started time.Time
}

type Sample struct {
	T        int64 `json:"t"`
	Bookings int64 `json:"bookings"`
	Paid     int64 `json:"paid"`
	Cancels  int64 `json:"cancels"`
}

func New(cat *core.Catalog, l *ledger.Ledger) *Engine {
	e := &Engine{Cat: cat, Ledger: l, runs: map[string]*Run{}, idem: map[string]*idem{},
		userPNRs: map[string][]string{}, userTimes: map[string][]time.Time{}, payByPNR: map[string]*Payment{}, started: time.Now(),
		settings: Settings{BookingOpen: true, TatkalOpen: true, HoldTTLSeconds: 300, RateLimitPerMin: 20, WLLimit: 120, MaxPassengers: 6, ARPDays: 60, FraudThreshold: 15,
			Announcement: "This is a MOCK booking site with simulated trains, fares and payments. No real tickets are issued."}}
	e.pnrNext.Store(4100000000 + rand.Int63n(800000000))
	go e.sampler()
	return e
}

func (e *Engine) Settings() Settings {
	e.setMu.RLock()
	defer e.setMu.RUnlock()
	return e.settings
}

func (e *Engine) SetSettings(s Settings) error {
	if s.HoldTTLSeconds < 10 || s.HoldTTLSeconds > 3600 {
		return fmt.Errorf("hold TTL must be 10..3600 seconds")
	}
	if s.WLLimit < 0 || s.WLLimit > 1000 || s.MaxPassengers < 1 || s.MaxPassengers > 6 || s.ARPDays < 1 || s.ARPDays > 120 {
		return fmt.Errorf("limits out of range")
	}
	e.setMu.Lock()
	e.settings = s
	e.setMu.Unlock()
	return nil
}

func (e *Engine) sampler() {
	t := time.NewTicker(time.Second)
	var lb, lp, lc int64
	for now := range t.C {
		b, p, c := e.metrics.attempts.Load(), e.metrics.paid.Load(), e.metrics.cancelled.Load()
		e.rateMu.Lock()
		e.series = append(e.series, Sample{now.Unix(), b - lb, p - lp, c - lc})
		if len(e.series) > 180 {
			e.series = e.series[len(e.series)-180:]
		}
		e.rateMu.Unlock()
		lb, lp, lc = b, p, c
	}
}

func (e *Engine) Series() []Sample {
	e.rateMu.Lock()
	defer e.rateMu.Unlock()
	return append([]Sample{}, e.series...)
}

// departure of a train from a given stop on a run date.
func departure(t *core.Train, date time.Time, idx int) time.Time {
	s := t.Stops[idx]
	hm := s.Dep
	if hm == "--" {
		hm = s.Arr
	}
	var h, m int
	fmt.Sscanf(hm, "%d:%d", &h, &m)
	return time.Date(date.Year(), date.Month(), date.Day(), h, m, 0, 0, IST).AddDate(0, 0, s.Day-1)
}

func ParseDate(d string) (time.Time, error) { return time.ParseInLocation("2006-01-02", d, IST) }

// Run returns (creating lazily) the actor for a train on a date.
func (e *Engine) Run(trainNo, date string) (*Run, *Err) {
	t, ok := e.Cat.Train(trainNo)
	if !ok {
		return nil, errf(404, "NO_TRAIN", "train %s not found", trainNo)
	}
	d, err := ParseDate(date)
	if err != nil {
		return nil, errf(400, "BAD_DATE", "date must be YYYY-MM-DD")
	}
	if !t.RunsOnDate(d) {
		return nil, errf(400, "NOT_RUNNING", "train %s does not run on %s", trainNo, d.Weekday())
	}
	key := trainNo + "|" + date
	e.runsMu.Lock()
	defer e.runsMu.Unlock()
	if r, ok := e.runs[key]; ok {
		return r, nil
	}
	r := newRun(e, t, date, departure(t, d, 0))
	e.runs[key] = r
	return r, nil
}

func (e *Engine) existingRun(trainNo, date string) *Run {
	e.runsMu.Lock()
	defer e.runsMu.Unlock()
	return e.runs[trainNo+"|"+date]
}

func (e *Engine) Runs() []*Run {
	e.runsMu.Lock()
	defer e.runsMu.Unlock()
	out := make([]*Run, 0, len(e.runs))
	for _, r := range e.runs {
		out = append(out, r)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Date != out[j].Date {
			return out[i].Date < out[j].Date
		}
		return out[i].TrainNo < out[j].TrainNo
	})
	return out
}

// ------------------------------------------------------------ booking

type PaxReq struct {
	Name   string `json:"name"`
	Age    int    `json:"age"`
	Gender string `json:"gender"`
	Pref   string `json:"berthPref"`
	Food   string `json:"food,omitempty"`
}

type BookReq struct {
	Train      string   `json:"train"`
	Date       string   `json:"date"`
	From       string   `json:"from"`
	To         string   `json:"to"`
	Class      string   `json:"class"`
	Quota      string   `json:"quota"`
	Passengers []PaxReq `json:"passengers"`
	Mobile     string   `json:"mobile"`
	// IRCTC-style booking options
	OnlyConfirmed bool   `json:"onlyConfirmed"`
	LowerOnly     bool   `json:"lowerBerthOnly"`
	SameCoach     bool   `json:"sameCoach"`
	AutoUpgrade   bool   `json:"autoUpgrade"`
	Insurance     bool   `json:"insurance"`
	Concession    string `json:"concession"`
	AutoPay       bool   `json:"-"`
}

// InsurancePerPax is the mock travel-insurance premium (whole rupees).
const InsurancePerPax = 1

type Actor struct {
	UserID, Username, Channel string
	Exempt                    bool // bots/staff skip the per-user rate limit
}

func (e *Engine) Book(a Actor, req BookReq, idemKey string) (*BookingView, bool, error) {
	e.metrics.attempts.Add(1)
	if idemKey != "" {
		k := a.UserID + "|" + idemKey
		e.idemMu.Lock()
		if ent, ok := e.idem[k]; ok {
			e.idemMu.Unlock()
			<-ent.done
			e.metrics.replays.Add(1)
			return ent.view, true, ent.err
		}
		ent := &idem{done: make(chan struct{})}
		e.idem[k] = ent
		e.idemMu.Unlock()
		ent.view, ent.err = e.book(a, req)
		if ent.err != nil {
			if er, ok := ent.err.(*Err); ok && (er.Code == "RATE_LIMITED") {
				// transient: let a retry with the same key try again
				e.idemMu.Lock()
				delete(e.idem, k)
				e.idemMu.Unlock()
			}
		}
		close(ent.done)
		return ent.view, false, ent.err
	}
	v, err := e.book(a, req)
	return v, false, err
}

func (e *Engine) book(a Actor, req BookReq) (*BookingView, error) {
	st := e.Settings()
	if st.Maintenance {
		e.metrics.rejected.Add(1)
		return nil, errf(503, "MAINTENANCE", "booking is paused for maintenance")
	}
	if !st.BookingOpen {
		e.metrics.rejected.Add(1)
		return nil, errf(403, "BOOKING_CLOSED", "booking window is closed by the administrator")
	}
	req.Quota = strings.ToUpper(req.Quota)
	if req.Quota == "" {
		req.Quota = "GN"
	}
	req.Class = strings.ToUpper(req.Class)
	if req.Quota != "GN" && req.Quota != "TQ" && req.Quota != "LD" && req.Quota != "SS" {
		return nil, errf(400, "BAD_QUOTA", "unknown quota %s", req.Quota)
	}
	if req.Quota == "TQ" && !st.TatkalOpen {
		e.metrics.rejected.Add(1)
		return nil, errf(403, "TATKAL_CLOSED", "Tatkal window is not open")
	}
	t, ok := e.Cat.Train(req.Train)
	if !ok {
		return nil, errf(404, "NO_TRAIN", "train %s not found", req.Train)
	}
	if !t.HasClass(req.Class) {
		return nil, errf(400, "NO_CLASS", "class %s not available on %s", req.Class, t.Number)
	}
	fi, ti := t.StopIndex(req.From), t.StopIndex(req.To)
	if fi < 0 || ti < 0 || fi >= ti {
		return nil, errf(400, "BAD_ROUTE", "train %s does not run %s -> %s", t.Number, req.From, req.To)
	}
	req.Concession = strings.ToUpper(req.Concession)
	if req.Concession == "NONE" {
		req.Concession = ""
	}
	if req.Concession != "" {
		if _, ok := core.Concessions[req.Concession]; !ok {
			return nil, errf(400, "BAD_CONCESSION", "unknown concession %s", req.Concession)
		}
		if req.Quota != "GN" {
			return nil, errf(400, "BAD_CONCESSION", "concessions are only available in General quota")
		}
	}
	n := len(req.Passengers)
	maxP := st.MaxPassengers
	if req.Quota == "TQ" && maxP > 4 {
		maxP = 4
	}
	if n < 1 || n > maxP {
		return nil, errf(400, "BAD_PAX", "between 1 and %d passengers allowed for quota %s", maxP, req.Quota)
	}
	ps := make([]paxIn, n)
	foods := make([]string, n)
	for i, p := range req.Passengers {
		p.Name = strings.TrimSpace(p.Name)
		p.Gender = strings.ToUpper(p.Gender)
		if len(p.Name) < 2 || p.Age < 1 || p.Age > 125 || (p.Gender != "M" && p.Gender != "F" && p.Gender != "T") {
			return nil, errf(400, "BAD_PAX", "passenger %d: name, age (1-125) and gender (M/F/T) are required", i+1)
		}
		if req.Quota == "LD" && p.Gender != "F" {
			return nil, errf(400, "BAD_PAX", "Ladies quota is for female passengers only")
		}
		if req.Quota == "SS" && !(p.Age >= 60 || (p.Gender == "F" && p.Age >= 45)) {
			return nil, errf(400, "BAD_PAX", "Senior/lower-berth quota needs age 60+ (or women 45+)")
		}
		ps[i] = paxIn{p.Name, p.Age, p.Gender, strings.ToUpper(p.Pref)}
		foods[i] = strings.ToUpper(p.Food)
	}
	d, err := ParseDate(req.Date)
	if err != nil {
		return nil, errf(400, "BAD_DATE", "date must be YYYY-MM-DD")
	}
	now := time.Now().In(IST)
	today := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, IST)
	if d.After(today.AddDate(0, 0, st.ARPDays)) {
		return nil, errf(400, "ARP", "advance reservation period is %d days", st.ARPDays)
	}
	if departure(t, d, fi).Before(now) {
		return nil, errf(400, "DEPARTED", "train has already left %s on this date", req.From)
	}
	if !a.Exempt && st.RateLimitPerMin > 0 && !e.allowRate(a.UserID, st.RateLimitPerMin) {
		e.metrics.rateLimited.Add(1)
		return nil, errf(429, "RATE_LIMITED", "too many booking attempts; slow down (limit %d/min)", st.RateLimitPerMin)
	}
	run, er := e.Run(req.Train, req.Date)
	if er != nil {
		return nil, er
	}

	pnr := fmt.Sprintf("%010d", e.pnrNext.Add(1))
	var view *BookingView
	var bookErr *Err
	run.Do(func(s *runState) {
		if s.cancelled {
			bookErr = errf(409, "RUN_CANCELLED", "this train run has been cancelled")
			return
		}
		pl, ok := s.plan(req.Class, req.Quota, fi, ti, len(t.Stops), ps, st.WLLimit)
		if !ok {
			bookErr = errf(409, "REGRET", "no berths, RAC or waitlist left in %s (REGRET)", req.Class)
			return
		}
		lower, coaches := false, map[string]bool{}
		for _, x := range pl {
			if x.kind != "CNF" {
				if req.OnlyConfirmed {
					bookErr = errf(409, "NOT_ALL_CONFIRMED", "not all passengers can get confirmed berths; nothing was booked (you chose 'book only if confirmed')")
					return
				}
				continue
			}
			bt := s.berths[x.berth].Type
			lower = lower || bt == "LB" || bt == "SL" || bt == "WS"
			coaches[s.berths[x.berth].Coach] = true
		}
		if req.LowerOnly && !lower {
			bookErr = errf(409, "NO_LOWER", "no lower berth could be allotted; nothing was booked (you chose 'book only if at least one lower berth')")
			return
		}
		if req.SameCoach && len(coaches) > 1 {
			bookErr = errf(409, "SPLIT_COACH", "passengers would be split across coaches; nothing was booked (you chose 'all in same coach')")
			return
		}
		fare := core.ComputeFareC(t, req.Class, req.Quota, fi, ti, req.Concession)
		ins := 0
		if req.Insurance {
			ins = InsurancePerPax * n
		}
		b := &Booking{PNR: pnr, UserID: a.UserID, Username: a.Username, Train: t.Number, TrainName: t.Name, Date: req.Date,
			From: req.From, To: req.To, FromIdx: fi, ToIdx: ti, mask: segMask(fi, ti), Class: req.Class, Quota: req.Quota,
			Channel: a.Channel, Mobile: req.Mobile, Status: "HELD", FarePer: fare, Total: fare.Total*n + ins, Insurance: ins,
			AutoUpgrade: req.AutoUpgrade, Concession: req.Concession,
			CreatedAt: time.Now(), ExpiresAt: time.Now().Add(time.Duration(st.HoldTTLSeconds) * time.Second), PayStatus: "PENDING"}
		s.apply(b, ps, pl)
		for i, x := range b.Pax {
			x.Food = foods[i]
		}
		s.bookings[pnr] = b
		s.held[pnr] = b
		b.seq = s.seq
		b.log("Booked via %s; berths held for %ds pending payment", a.Channel, st.HoldTTLSeconds)
		view = run.view(b)
	})
	if bookErr != nil {
		if bookErr.Code == "REGRET" {
			e.metrics.regret.Add(1)
		} else {
			e.metrics.rejected.Add(1)
		}
		return nil, bookErr
	}
	e.pnrIdx.Store(pnr, run)
	e.userMu.Lock()
	e.userPNRs[a.UserID] = append(e.userPNRs[a.UserID], pnr)
	e.userMu.Unlock()
	for _, p := range view.Passengers {
		switch {
		case strings.HasPrefix(p.Current, "CNF"):
			e.metrics.cnf.Add(1)
		case strings.HasPrefix(p.Current, "RAC"):
			e.metrics.rac.Add(1)
		default:
			e.metrics.wl.Add(1)
		}
	}
	e.Ledger.Append("booking.held", a.Username, pnr, map[string]any{"train": t.Number, "date": req.Date, "class": req.Class, "quota": req.Quota,
		"from": req.From, "to": req.To, "pax": n, "amount": view.Total, "channel": a.Channel, "status": view.Passengers[0].Current})
	return view, nil
}

func (e *Engine) allowRate(uid string, perMin int) bool {
	e.userMu.Lock()
	defer e.userMu.Unlock()
	now := time.Now()
	ts := e.userTimes[uid]
	cut := 0
	for cut < len(ts) && now.Sub(ts[cut]) > 10*time.Minute {
		cut++
	}
	ts = ts[cut:]
	recent := 0
	for _, t := range ts {
		if now.Sub(t) <= time.Minute {
			recent++
		}
	}
	if recent >= perMin {
		e.userTimes[uid] = ts
		return false
	}
	e.userTimes[uid] = append(ts, now)
	return true
}

func (e *Engine) runOf(pnr string) (*Run, *Err) {
	v, ok := e.pnrIdx.Load(pnr)
	if !ok {
		return nil, errf(404, "NO_PNR", "PNR %s not found", pnr)
	}
	return v.(*Run), nil
}

// Get returns a booking view; owner check is done by the caller.
func (e *Engine) Get(pnr string) (*BookingView, error) {
	r, er := e.runOf(pnr)
	if er != nil {
		return nil, er
	}
	var v *BookingView
	r.Do(func(s *runState) {
		if b := s.bookings[pnr]; b != nil {
			v = r.view(b)
		}
	})
	if v == nil {
		return nil, errf(404, "NO_PNR", "PNR %s not found", pnr)
	}
	return v, nil
}

func (e *Engine) UserPNRs(uid string) []string {
	e.userMu.Lock()
	defer e.userMu.Unlock()
	return append([]string(nil), e.userPNRs[uid]...)
}

// Pay simulates the payment gateway callback. outcome: success|fail.
func (e *Engine) Pay(actor, pnr, outcome, method string, force bool) (*BookingView, error) {
	r, er := e.runOf(pnr)
	if er != nil {
		return nil, er
	}
	var v *BookingView
	var perr *Err
	r.Do(func(s *runState) {
		b := s.bookings[pnr]
		if b == nil {
			perr = errf(404, "NO_PNR", "PNR not found")
			return
		}
		if b.Status != "HELD" {
			perr = errf(409, "NOT_HELD", "booking is %s, not awaiting payment", b.Status)
			return
		}
		if time.Now().After(b.ExpiresAt) {
			perr = errf(409, "HOLD_EXPIRED", "hold expired before payment")
			return
		}
		delete(s.held, pnr)
		if outcome == "success" {
			b.Status, b.PayStatus, b.ConfirmedAt = "CONFIRMED", "PAID", time.Now()
			b.PaymentID = fmt.Sprintf("MOCKPAY%010d", rand.Int63n(1e10))
			if force {
				b.log("Force-confirmed by %s (counter/cash)", actor)
			} else {
				b.log("Payment %s received via %s (simulated)", b.PaymentID, method)
			}
		} else {
			b.Status, b.PayStatus = "FAILED", "FAILED"
			b.log("Payment failed (simulated); berths released")
			for _, p := range b.Pax {
				s.release(p)
			}
			r.promoteAll(b.Class)
		}
		v = r.view(b)
	})
	if perr != nil {
		return nil, perr
	}
	p := &Payment{ID: v.PaymentID, PNR: pnr, User: v.Username, Amount: v.Total, Method: method, Time: time.Now(), Channel: v.Channel}
	if outcome == "success" {
		p.Status = "CAPTURED"
		if force {
			p.Method = "COUNTER-CASH"
			p.ID = "CASH" + pnr
		}
		e.metrics.paid.Add(1)
		e.metrics.revenue.Add(int64(v.Total))
		e.Ledger.Append("payment.captured", actor, pnr, map[string]any{"amount": v.Total, "method": p.Method})
	} else {
		p.Status = "FAILED"
		p.ID = "FAIL" + pnr
		e.metrics.failedPay.Add(1)
		e.Ledger.Append("payment.failed", actor, pnr, map[string]any{"amount": v.Total})
	}
	e.payMu.Lock()
	e.payments = append(e.payments, p)
	if len(e.payments) > 100000 {
		e.payments = e.payments[10000:]
	}
	e.payByPNR[pnr] = p
	e.payMu.Unlock()
	return v, nil
}

// Cancel cancels some or all passengers. idx nil = all.
func (e *Engine) Cancel(actor, pnr string, idx []int, reason string) (*BookingView, error) {
	r, er := e.runOf(pnr)
	if er != nil {
		return nil, er
	}
	var v *BookingView
	var cerr *Err
	refund := 0
	r.Do(func(s *runState) {
		b := s.bookings[pnr]
		if b == nil {
			cerr = errf(404, "NO_PNR", "PNR not found")
			return
		}
		if b.Status != "HELD" && b.Status != "CONFIRMED" {
			cerr = errf(409, "NOT_CANCELLABLE", "booking is %s", b.Status)
			return
		}
		if s.chart && reason == "" {
			cerr = errf(409, "CHARTED", "chart prepared; online cancellation closed (file TDR)")
			return
		}
		sel := map[int]bool{}
		if len(idx) == 0 {
			for i := range b.Pax {
				sel[i] = true
			}
		}
		for _, i := range idx {
			if i < 0 || i >= len(b.Pax) {
				cerr = errf(400, "BAD_PAX", "no passenger #%d", i+1)
				return
			}
			sel[i] = true
		}
		ci := core.Classes[b.Class]
		touched := 0
		for i, p := range b.Pax {
			if !sel[i] || p.Status == "CAN" {
				continue
			}
			if b.Status == "CONFIRMED" {
				rf := b.FarePer.Total
				switch {
				case reason != "":
					// railway-initiated: full refund
				case p.Status == "CNF" && b.Quota == "TQ":
					rf = 0
				case p.Status == "CNF":
					rf -= ci.CanCharge
				default:
					rf -= 60 // clerkage for RAC/WL
				}
				if rf < 0 {
					rf = 0
				}
				p.Refund = rf
				refund += rf
			}
			s.release(p)
			touched++
		}
		if touched == 0 {
			cerr = errf(409, "NOTHING", "selected passengers already cancelled")
			return
		}
		b.Refund += refund
		all := true
		for _, p := range b.Pax {
			all = all && p.Status == "CAN"
		}
		why := "by " + actor
		if reason != "" {
			why = reason
		}
		if all {
			if b.Status == "HELD" {
				delete(s.held, pnr)
			}
			b.Status, b.CancelledAt = "CANCELLED", time.Now()
		}
		if refund > 0 {
			b.PayStatus = "REFUNDED"
			if !all {
				b.PayStatus = "PARTIAL_REFUND"
			}
		}
		b.log("%d passenger(s) cancelled %s; refund ₹%d", touched, why, refund)
		r.promoteAll(b.Class)
		v = r.view(b)
	})
	if cerr != nil {
		return nil, cerr
	}
	e.metrics.cancelled.Add(1)
	e.metrics.refunds.Add(int64(refund))
	e.payMu.Lock()
	if p := e.payByPNR[pnr]; p != nil {
		p.Refund += refund
		if refund > 0 {
			p.Status = "REFUNDED"
		}
	}
	e.payMu.Unlock()
	e.Ledger.Append("booking.cancelled", actor, pnr, map[string]any{"refund": refund, "passengers": len(idx), "reason": reason})
	return v, nil
}

// Refund issues a manual goodwill/TDR refund (admin).
func (e *Engine) Refund(actor, pnr string, amount int, note string) (*BookingView, error) {
	r, er := e.runOf(pnr)
	if er != nil {
		return nil, er
	}
	var v *BookingView
	var rerr *Err
	r.Do(func(s *runState) {
		b := s.bookings[pnr]
		if b == nil || b.PayStatus == "PENDING" || b.PayStatus == "FAILED" || b.PayStatus == "ABANDONED" {
			rerr = errf(409, "NOT_PAID", "nothing was paid on this PNR")
			return
		}
		if amount <= 0 || b.Refund+amount > b.Total {
			rerr = errf(400, "BAD_AMOUNT", "refund must be 1..₹%d", b.Total-b.Refund)
			return
		}
		b.Refund += amount
		b.PayStatus = "PARTIAL_REFUND"
		if b.Refund == b.Total {
			b.PayStatus = "REFUNDED"
		}
		b.log("Manual refund ₹%d by %s: %s", amount, actor, note)
		v = r.view(b)
	})
	if rerr != nil {
		return nil, rerr
	}
	e.metrics.refunds.Add(int64(amount))
	e.Ledger.Append("refund.manual", actor, pnr, map[string]any{"amount": amount, "note": note})
	return v, nil
}

func (e *Engine) onExpired(b *Booking) {
	e.metrics.expired.Add(1)
	e.Ledger.Append("booking.expired", "system", b.PNR, map[string]any{"train": b.Train, "date": b.Date})
}

func (e *Engine) Payments(limit int, status string) []Payment {
	e.payMu.Lock()
	defer e.payMu.Unlock()
	out := []Payment{}
	for i := len(e.payments) - 1; i >= 0 && len(out) < limit; i-- {
		if status == "" || e.payments[i].Status == status {
			out = append(out, *e.payments[i])
		}
	}
	return out
}

// Fraud lists users whose booking velocity in the last 10 minutes is over
// the configured threshold.
type Suspect struct {
	UserID   string `json:"userId"`
	Last10m  int    `json:"last10m"`
	LastMin  int    `json:"lastMinute"`
	TotalPNR int    `json:"totalPnrs"`
}

func (e *Engine) Suspects() []Suspect {
	th := e.Settings().FraudThreshold
	e.userMu.Lock()
	defer e.userMu.Unlock()
	now := time.Now()
	out := []Suspect{}
	for uid, ts := range e.userTimes {
		n10, n1 := 0, 0
		for _, t := range ts {
			if now.Sub(t) <= 10*time.Minute {
				n10++
			}
			if now.Sub(t) <= time.Minute {
				n1++
			}
		}
		if n10 >= th {
			out = append(out, Suspect{uid, n10, n1, len(e.userPNRs[uid])})
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Last10m > out[j].Last10m })
	return out
}

func (e *Engine) Metrics() map[string]int64 {
	m := &e.metrics
	return map[string]int64{
		"attempts": m.attempts.Load(), "cnf": m.cnf.Load(), "rac": m.rac.Load(), "wl": m.wl.Load(), "regret": m.regret.Load(),
		"rejected": m.rejected.Load(), "rateLimited": m.rateLimited.Load(), "paid": m.paid.Load(), "paymentFailed": m.failedPay.Load(),
		"cancelled": m.cancelled.Load(), "expired": m.expired.Load(), "promotions": m.promotions.Load(), "revenue": m.revenue.Load(),
		"refunds": m.refunds.Load(), "idempotentReplays": m.replays.Load(),
	}
}

func (e *Engine) Uptime() time.Duration { return time.Since(e.started) }
