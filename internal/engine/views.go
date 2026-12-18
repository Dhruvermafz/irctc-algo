package engine

import (
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/example/railsutra/internal/core"
)

type PaxView struct {
	No       int    `json:"no"`
	Name     string `json:"name"`
	Age      int    `json:"age"`
	Gender   string `json:"gender"`
	Pref     string `json:"berthPref"`
	Food     string `json:"food"`
	AtBook   string `json:"bookingStatus"`
	Current  string `json:"currentStatus"`
	Refund   int    `json:"refund"`
	Promoted int    `json:"promotions"`
}

type BookingView struct {
	PNR         string    `json:"pnr"`
	UserID      string    `json:"userId"`
	Username    string    `json:"username"`
	Train       string    `json:"train"`
	TrainName   string    `json:"trainName"`
	Date        string    `json:"date"`
	From        string    `json:"from"`
	To          string    `json:"to"`
	FromName    string    `json:"fromName"`
	ToName      string    `json:"toName"`
	Departs     string    `json:"departs"`
	Arrives     string    `json:"arrives"`
	Class       string    `json:"class"`
	Quota       string    `json:"quota"`
	Channel     string    `json:"channel"`
	Status      string    `json:"status"`
	PayStatus   string    `json:"paymentStatus"`
	PaymentID   string    `json:"paymentId"`
	FarePer     core.Fare `json:"farePerPassenger"`
	Total       int       `json:"total"`
	Refund      int       `json:"refund"`
	CreatedAt   time.Time `json:"createdAt"`
	ExpiresAt   time.Time `json:"holdExpiresAt"`
	ConfirmedAt time.Time `json:"confirmedAt"`
	Passengers  []PaxView `json:"passengers"`
	History     []Hist    `json:"history"`
	Chart       bool      `json:"chartPrepared"`
	RunCanceled bool      `json:"runCancelled"`
	DelayMin    int       `json:"delayMinutes"`
	Mobile      string    `json:"mobile"`
	DepartsAt   time.Time `json:"departsAt"`
	ArrivesAt   time.Time `json:"arrivesAt"`
	Insurance   int       `json:"insurance"`
	AutoUpgrade bool      `json:"autoUpgrade"`
	Concession  string    `json:"concession"`
	TrainType   string    `json:"trainType"`
}

func (r *Run) view(b *Booking) *BookingView {
	s := r.st
	t := r.train
	d, _ := ParseDate(b.Date)
	fn, _ := r.e.Cat.Station(b.From)
	tn, _ := r.e.Cat.Station(b.To)
	v := &BookingView{PNR: b.PNR, UserID: b.UserID, Username: b.Username, Train: b.Train, TrainName: b.TrainName, Date: b.Date,
		From: b.From, To: b.To, FromName: fn.Name, ToName: tn.Name,
		Departs: departure(t, d, b.FromIdx).Format("Mon 02 Jan 15:04"), Arrives: departure(t, d, b.ToIdx).Format("Mon 02 Jan 15:04"),
		Class: b.Class, Quota: b.Quota, Channel: b.Channel, Status: b.Status, PayStatus: b.PayStatus, PaymentID: b.PaymentID,
		FarePer: b.FarePer, Total: b.Total, Refund: b.Refund, CreatedAt: b.CreatedAt, ExpiresAt: b.ExpiresAt, ConfirmedAt: b.ConfirmedAt,
		History: append([]Hist{}, b.History...), Chart: s.chart, RunCanceled: s.cancelled, DelayMin: s.delay, Mobile: b.Mobile,
		DepartsAt: departure(t, d, b.FromIdx), ArrivesAt: departure(t, d, b.ToIdx), Insurance: b.Insurance, AutoUpgrade: b.AutoUpgrade, Concession: b.Concession, TrainType: t.Type}
	for i, p := range b.Pax {
		v.Passengers = append(v.Passengers, PaxView{i + 1, p.Name, p.Age, p.Gender, p.Pref, p.Food, p.AtBook, s.statusString(p), p.Refund, p.promoted})
	}
	return v
}

// --------------------------------------------------------- availability

type Avail struct {
	Class    string    `json:"class"`
	Name     string    `json:"name"`
	Status   string    `json:"status"`
	Free     int       `json:"free"`
	RACFree  int       `json:"racFree"`
	WL       int       `json:"wl"`
	Fare     core.Fare `json:"fare"`
	Bookable bool      `json:"bookable"`
}

func (r *Run) Availability(fi, ti int, quota string, wlLimit int) []Avail {
	out := []Avail{}
	mask := segMask(fi, ti)
	r.Do(func(s *runState) {
		for _, cls := range core.ClassOrder {
			idx := s.byClass[cls]
			if len(idx) == 0 {
				continue
			}
			a := Avail{Class: cls, Name: core.Classes[cls].Name, Fare: core.ComputeFare(r.train, cls, quota, fi, ti)}
			for _, i := range idx {
				b := s.berths[i]
				if b.RAC {
					for sl := 0; sl < 2; sl++ {
						if b.Slot[sl]&mask == 0 {
							a.RACFree++
						}
					}
				} else if quotaAllows(quota, b.Quota) && b.Occ&mask == 0 {
					a.Free++
				}
			}
			a.WL = len(s.wlQ[cls])
			switch {
			case s.cancelled:
				a.Status = "TRAIN CANCELLED"
			case a.Free > 0 && s.chart:
				a.Status = fmt.Sprintf("CURR_AVBL-%04d", a.Free)
				a.Bookable = true
			case s.chart:
				a.Status = "CHART PREPARED"
			case a.Free > 0:
				a.Status = fmt.Sprintf("AVAILABLE-%04d", a.Free)
				a.Bookable = true
			case a.RACFree > 0:
				a.Status = fmt.Sprintf("RAC %d", len(s.racQ[cls])+1)
				a.Bookable = true
			case a.WL < wlLimit:
				pfx := "GNWL"
				if quota == "TQ" {
					pfx = "TQWL"
				}
				a.Status = fmt.Sprintf("%s %d", pfx, a.WL+1)
				a.Bookable = true
			default:
				a.Status = "REGRET"
			}
			out = append(out, a)
		}
	})
	return out
}

type SearchResult struct {
	Train    *core.Train `json:"train"`
	Days     string      `json:"days"`
	FromIdx  int         `json:"fromIdx"`
	ToIdx    int         `json:"toIdx"`
	Departs  string      `json:"departs"`
	Arrives  string      `json:"arrives"`
	Duration string      `json:"duration"`
	DurMin   int         `json:"durationMin"`
	DepHHMM  string      `json:"depTime"`
	ArrHHMM  string      `json:"arrTime"`
	Km       int         `json:"km"`
	Avail    []Avail     `json:"availability"`
	Delay    int         `json:"delayMinutes"`
	RunDate  string      `json:"runDate"`
	Note     string      `json:"note,omitempty"`
}

func (e *Engine) Search(from, to, date, quota string) ([]SearchResult, error) {
	d, err := ParseDate(date)
	if err != nil {
		return nil, errf(400, "BAD_DATE", "date must be YYYY-MM-DD")
	}
	if quota == "" {
		quota = "GN"
	}
	out := []SearchResult{}
	st := e.Settings()
	now := time.Now()
	for _, t := range e.Cat.Trains() {
		fi, ti := t.StopIndex(from), t.StopIndex(to)
		if fi < 0 || ti < 0 || fi >= ti {
			continue
		}
		// run date = date the train left origin such that it reaches `from` on d
		runDate := d.AddDate(0, 0, -(t.Stops[fi].Day - 1))
		if !t.RunsOnDate(runDate) {
			continue
		}
		dep := departure(t, runDate, fi)
		arr := departure(t, runDate, ti)
		res := SearchResult{Train: t, Days: t.DaysLabel(), FromIdx: fi, ToIdx: ti, Departs: dep.Format("15:04 Mon 02 Jan"),
			Arrives: arr.Format("15:04 Mon 02 Jan"), Duration: fmtDur(arr.Sub(dep)), Km: t.Stops[ti].Km - t.Stops[fi].Km,
			DurMin: int(arr.Sub(dep).Minutes()), DepHHMM: dep.Format("15:04"), ArrHHMM: arr.Format("15:04")}
		rd := runDate.Format("2006-01-02")
		res.RunDate = rd
		if dep.Before(now) {
			res.Note = "Departed"
		}
		r, er := e.Run(t.Number, rd)
		if er != nil {
			continue
		}
		res.Avail = r.Availability(fi, ti, quota, st.WLLimit)
		r.Do(func(s *runState) { res.Delay = s.delay })
		if res.Note != "" {
			for i := range res.Avail {
				res.Avail[i].Bookable = false
			}
		}
		out = append(out, res)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Departs < out[j].Departs })
	return out, nil
}

func fmtDur(d time.Duration) string {
	h := int(d.Hours())
	m := int(d.Minutes()) % 60
	return fmt.Sprintf("%02dh %02dm", h, m)
}

// RunDateFor converts a boarding date to the run (origin) date.
func (e *Engine) RunDateFor(trainNo, from, boardDate string) string {
	t, ok := e.Cat.Train(trainNo)
	if !ok {
		return boardDate
	}
	fi := t.StopIndex(from)
	d, err := ParseDate(boardDate)
	if fi < 0 || err != nil {
		return boardDate
	}
	return d.AddDate(0, 0, -(t.Stops[fi].Day - 1)).Format("2006-01-02")
}

// ---------------------------------------------------------- admin views

type RunSummary struct {
	Train     string         `json:"train"`
	Name      string         `json:"name"`
	Date      string         `json:"date"`
	Departs   string         `json:"departs"`
	Berths    int            `json:"berths"`
	Bookings  int            `json:"bookings"`
	Held      int            `json:"held"`
	CNF       int            `json:"cnf"`
	RAC       int            `json:"rac"`
	WL        int            `json:"wl"`
	Load      float64        `json:"loadFactor"` // share of berth-segments sold
	Cancelled bool           `json:"cancelled"`
	Chart     bool           `json:"chart"`
	Delay     int            `json:"delay"`
	Ops       int64          `json:"actorOps"`
	Inbox     int            `json:"inboxDepth"`
	ByClass   map[string]int `json:"cnfByClass"`
}

func (r *Run) Summary() RunSummary {
	rs := RunSummary{Train: r.TrainNo, Name: r.train.Name, Date: r.Date, Departs: r.departs.Format("02 Jan 15:04"), ByClass: map[string]int{}}
	rs.Inbox = len(r.inbox)
	segs := len(r.train.Stops) - 1
	r.Do(func(s *runState) {
		rs.Berths = len(s.berths)
		used, total := 0, 0
		for _, b := range s.berths {
			if b.RAC {
				continue
			}
			total += segs
			used += popcount(b.Occ)
		}
		if total > 0 {
			rs.Load = float64(used) / float64(total)
		}
		for _, b := range s.bookings {
			rs.Bookings++
			if b.Status == "HELD" {
				rs.Held++
			}
			if b.Status != "HELD" && b.Status != "CONFIRMED" {
				continue
			}
			for _, p := range b.Pax {
				switch p.Status {
				case "CNF":
					rs.CNF++
					rs.ByClass[b.Class]++
				case "RAC":
					rs.RAC++
				case "WL":
					rs.WL++
				}
			}
		}
		rs.Cancelled, rs.Chart, rs.Delay, rs.Ops = s.cancelled, s.chart, s.delay, s.ops
	})
	return rs
}

func popcount(x uint64) int {
	n := 0
	for x != 0 {
		x &= x - 1
		n++
	}
	return n
}

type BerthCell struct {
	No      int      `json:"no"`
	Type    string   `json:"type"`
	Quota   string   `json:"quota"`
	RAC     bool     `json:"rac"`
	Occ     string   `json:"occ"`  // per segment: '#' taken '.' free
	Occ2    string   `json:"occ2"` // RAC slot 2
	Holders []string `json:"holders"`
}

type CoachView struct {
	Coach  string      `json:"coach"`
	Class  string      `json:"class"`
	Berths []BerthCell `json:"berths"`
}

type QueueEntry struct {
	PNR    string `json:"pnr"`
	Name   string `json:"name"`
	Status string `json:"status"`
	From   string `json:"from"`
	To     string `json:"to"`
}

type RunDetail struct {
	Summary  RunSummary              `json:"summary"`
	Stops    []core.Stop             `json:"stops"`
	Coaches  []CoachView             `json:"coaches"`
	RACQueue map[string][]QueueEntry `json:"racQueue"`
	WLQueue  map[string][]QueueEntry `json:"wlQueue"`
}

func occString(x uint64, segs int) string {
	var b strings.Builder
	for i := 0; i < segs; i++ {
		if x&(uint64(1)<<uint(i)) != 0 {
			b.WriteByte('#')
		} else {
			b.WriteByte('.')
		}
	}
	return b.String()
}

func (r *Run) Detail() RunDetail {
	d := RunDetail{Summary: r.Summary(), Stops: r.train.Stops, RACQueue: map[string][]QueueEntry{}, WLQueue: map[string][]QueueEntry{}}
	segs := len(r.train.Stops) - 1
	r.Do(func(s *runState) {
		holders := map[int][]string{}
		for _, b := range s.bookings {
			for _, p := range b.Pax {
				if p.Status == "CNF" || p.Status == "RAC" {
					holders[p.Berth] = append(holders[p.Berth], fmt.Sprintf("%s %s %s-%s %s", b.PNR, p.Name, b.From, b.To, p.Status))
				}
			}
		}
		for _, cls := range core.ClassOrder {
			for _, cn := range s.coaches[cls] {
				cv := CoachView{Coach: cn, Class: cls}
				for _, i := range s.byClass[cls] {
					b := s.berths[i]
					if b.Coach != cn {
						continue
					}
					c := BerthCell{No: b.No, Type: b.Type, Quota: b.Quota, RAC: b.RAC, Holders: holders[i]}
					if b.RAC {
						c.Occ, c.Occ2 = occString(b.Slot[0], segs), occString(b.Slot[1], segs)
					} else {
						c.Occ = occString(b.Occ, segs)
					}
					cv.Berths = append(cv.Berths, c)
				}
				d.Coaches = append(d.Coaches, cv)
			}
			for _, p := range s.racQ[cls] {
				d.RACQueue[cls] = append(d.RACQueue[cls], QueueEntry{p.b.PNR, p.Name, s.statusString(p), p.b.From, p.b.To})
			}
			for _, p := range s.wlQ[cls] {
				d.WLQueue[cls] = append(d.WLQueue[cls], QueueEntry{p.b.PNR, p.Name, s.statusString(p), p.b.From, p.b.To})
			}
		}
	})
	return d
}

// RunAction applies an operational action to a run.
func (e *Engine) RunAction(actor, train, date, action, value string) (string, error) {
	r, er := e.Run(train, date)
	if er != nil {
		return "", er
	}
	msg := ""
	var aerr *Err
	var toCancel []string
	r.Do(func(s *runState) {
		switch action {
		case "cancel-run":
			if s.cancelled {
				aerr = errf(409, "ALREADY", "run already cancelled")
				return
			}
			s.cancelled = true
			for pnr, b := range s.bookings {
				if b.Status == "HELD" || b.Status == "CONFIRMED" {
					toCancel = append(toCancel, pnr)
				}
			}
			msg = fmt.Sprintf("run cancelled; %d bookings will be auto-cancelled with full refund", len(toCancel))
		case "restore-run":
			s.cancelled = false
			msg = "run restored (previous cancellations stand)"
		case "delay":
			var m int
			fmt.Sscanf(value, "%d", &m)
			if m < 0 || m > 1440 {
				aerr = errf(400, "BAD_DELAY", "delay must be 0..1440 minutes")
				return
			}
			s.delay = m
			msg = fmt.Sprintf("delay set to %d min", m)
		case "chart":
			if s.chart {
				aerr = errf(409, "ALREADY", "chart already prepared")
				return
			}
			s.chart = true
			// waitlisted passengers drop off with full refund
			dropped := 0
			for _, cls := range core.ClassOrder {
				for _, p := range append([]*Pax(nil), s.wlQ[cls]...) {
					b := p.b
					s.release(p)
					if b.Status == "CONFIRMED" {
						p.Refund = b.FarePer.Total - 60
						b.Refund += p.Refund
						b.PayStatus = "PARTIAL_REFUND"
					}
					b.log("%s remained waitlisted at charting; auto-cancelled", p.Name)
					all := true
					for _, x := range b.Pax {
						all = all && x.Status == "CAN"
					}
					if all {
						b.Status = "CANCELLED"
						if b.PayStatus == "PARTIAL_REFUND" {
							b.PayStatus = "REFUNDED"
						}
					}
					dropped++
				}
			}
			msg = fmt.Sprintf("chart prepared; %d waitlisted passengers dropped", dropped)
		case "unchart":
			s.chart = false
			msg = "chart flag cleared"
		case "release-quota":
			n := 0
			for _, b := range s.berths {
				if !b.RAC && b.Quota != "GN" {
					b.Quota = "GN"
					n++
				}
			}
			for _, cls := range core.ClassOrder {
				r.promoteAll(cls)
			}
			msg = fmt.Sprintf("%d quota berths released to general pool", n)
		case "add-coach":
			cls := strings.ToUpper(value)
			if core.Classes[cls] == nil || len(s.coaches[cls]) == 0 {
				aerr = errf(400, "BAD_CLASS", "train has no %s class to extend", value)
				return
			}
			name := s.addCoach(cls)
			r.promoteAll(cls)
			msg = fmt.Sprintf("coach %s added (%d berths)", name, core.Classes[cls].Berths)
		default:
			aerr = errf(400, "BAD_ACTION", "unknown action %s", action)
		}
	})
	if aerr != nil {
		return "", aerr
	}
	for _, pnr := range toCancel {
		e.cancelForRun(actor, pnr)
	}
	e.Ledger.Append("run."+action, actor, train+"/"+date, map[string]any{"value": value, "result": msg})
	return msg, nil
}

func (e *Engine) cancelForRun(actor, pnr string) {
	r, _ := e.runOf(pnr)
	if r == nil {
		return
	}
	refund := 0
	r.Do(func(s *runState) {
		b := s.bookings[pnr]
		if b == nil {
			return
		}
		paid := b.Status == "CONFIRMED"
		for _, p := range b.Pax {
			if p.Status != "CAN" {
				s.release(p)
				if paid {
					p.Refund = b.FarePer.Total
					refund += p.Refund
				}
			}
		}
		delete(s.held, pnr)
		b.Status, b.CancelledAt = "CANCELLED", time.Now()
		if paid {
			b.Refund += refund
			b.PayStatus = "REFUNDED"
		}
		b.log("Train run cancelled by railway; full refund ₹%d", refund)
	})
	e.metrics.cancelled.Add(1)
	e.metrics.refunds.Add(int64(refund))
}

// Bookings scans all runs (admin search).
type BookingFilter struct {
	Q, Status, Train, Date, User, Channel string
	Limit                                 int
}

func (e *Engine) Bookings(f BookingFilter) []BookingView {
	if f.Limit <= 0 || f.Limit > 1000 {
		f.Limit = 200
	}
	if f.Q != "" {
		if v, err := e.Get(f.Q); err == nil {
			return []BookingView{*v}
		}
	}
	out := []BookingView{}
	for _, r := range e.Runs() {
		if f.Train != "" && r.TrainNo != f.Train {
			continue
		}
		if f.Date != "" && r.Date != f.Date {
			continue
		}
		r.Do(func(s *runState) {
			for _, b := range s.bookings {
				if f.Status != "" && b.Status != f.Status {
					continue
				}
				if f.User != "" && b.UserID != f.User && b.Username != f.User {
					continue
				}
				if f.Channel != "" && b.Channel != f.Channel {
					continue
				}
				if f.Q != "" {
					hit := strings.Contains(b.PNR, f.Q) || strings.Contains(strings.ToLower(b.Username), strings.ToLower(f.Q))
					for _, p := range b.Pax {
						hit = hit || strings.Contains(strings.ToLower(p.Name), strings.ToLower(f.Q))
					}
					if !hit {
						continue
					}
				}
				out = append(out, *r.view(b))
			}
		})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].CreatedAt.After(out[j].CreatedAt) })
	if len(out) > f.Limit {
		out = out[:f.Limit]
	}
	return out
}

// ------------------------------------------------------------ invariant

type AuditResult struct {
	OK         bool     `json:"ok"`
	Runs       int      `json:"runs"`
	Berths     int      `json:"berths"`
	Passengers int      `json:"activePassengers"`
	Violations []string `json:"violations"`
	TookMs     int64    `json:"tookMs"`
}

// Audit rebuilds every berth's occupancy from passenger records and checks
// (1) no two live passengers overlap on one berth/slot, (2) the rebuilt
// bitmap equals the stored one, (3) queue membership matches status.
func (e *Engine) Audit() AuditResult {
	start := time.Now()
	res := AuditResult{OK: true, Violations: []string{}}
	for _, r := range e.Runs() {
		res.Runs++
		r.Do(func(s *runState) {
			res.Berths += len(s.berths)
			occ := make([]uint64, len(s.berths))
			slot := make([][2]uint64, len(s.berths))
			inRAC, inWL := map[*Pax]bool{}, map[*Pax]bool{}
			for _, q := range s.racQ {
				for _, p := range q {
					inRAC[p] = true
				}
			}
			for _, q := range s.wlQ {
				for _, p := range q {
					inWL[p] = true
				}
			}
			for _, b := range s.bookings {
				for _, p := range b.Pax {
					switch p.Status {
					case "CNF":
						res.Passengers++
						if occ[p.Berth]&b.mask != 0 {
							res.Violations = append(res.Violations, fmt.Sprintf("%s: DOUBLE BOOKING on %s/%d (PNR %s)", r.Key, s.berths[p.Berth].Coach, s.berths[p.Berth].No, b.PNR))
						}
						occ[p.Berth] |= b.mask
					case "RAC":
						res.Passengers++
						if slot[p.Berth][p.Slot]&b.mask != 0 {
							res.Violations = append(res.Violations, fmt.Sprintf("%s: RAC slot overlap (PNR %s)", r.Key, b.PNR))
						}
						slot[p.Berth][p.Slot] |= b.mask
						if !inRAC[p] {
							res.Violations = append(res.Violations, fmt.Sprintf("%s: RAC pax missing from queue (PNR %s)", r.Key, b.PNR))
						}
					case "WL":
						res.Passengers++
						if !inWL[p] {
							res.Violations = append(res.Violations, fmt.Sprintf("%s: WL pax missing from queue (PNR %s)", r.Key, b.PNR))
						}
					}
				}
			}
			for i, b := range s.berths {
				if b.Occ != occ[i] {
					res.Violations = append(res.Violations, fmt.Sprintf("%s: berth %s/%d bitmap drift", r.Key, b.Coach, b.No))
				}
				if b.Slot != slot[i] {
					res.Violations = append(res.Violations, fmt.Sprintf("%s: RAC berth %s/%d slot drift", r.Key, b.Coach, b.No))
				}
			}
		})
	}
	res.OK = len(res.Violations) == 0
	if len(res.Violations) > 50 {
		res.Violations = res.Violations[:50]
	}
	res.TookMs = time.Since(start).Milliseconds()
	return res
}
