package engine

import (
	"fmt"
	"time"

	"github.com/example/railsutra/internal/core"
)

// ---------------------------------------------------------------------
// The unconventional bit: one goroutine ("conductor") owns each train
// run. All reads and writes for that run are closures sent down its
// inbox and executed one at a time, so the seat inventory needs no
// mutexes, no row locks and no lock-ordering discipline: serialisation
// is structural. Different runs proceed fully in parallel.
//
// Each berth stores its occupancy as a uint64 bitmask of route hops
// ("segments"). A booking from stop i to stop j needs bits [i, j); it
// fits iff occupancy & mask == 0. This is the original project's
// int4range + GiST exclusion constraint, collapsed into one AND
// instruction.
// ---------------------------------------------------------------------

type Berth struct {
	Idx   int
	Class string
	Coach string
	No    int
	Type  string
	Quota string // GN TQ LD SS RAC
	Bay   int
	RAC   bool
	Occ   uint64    // confirmed/held occupancy by segment
	Slot  [2]uint64 // RAC berths: two shared slots
}

type Pax struct {
	Name     string
	Age      int
	Gender   string
	Pref     string
	Food     string
	Status   string // CNF RAC WL CAN
	Berth    int    // -1 when none
	Slot     int
	AtBook   string // status string at time of booking
	Refund   int
	b        *Booking
	seq      int64
	promoted int
}

type Booking struct {
	PNR, UserID, Username, Train, TrainName, Date, From, To string
	FromIdx, ToIdx                                          int
	mask                                                    uint64
	Class, Quota, Channel, Mobile                           string
	Pax                                                     []*Pax
	Status                                                  string // HELD CONFIRMED CANCELLED EXPIRED FAILED
	FarePer                                                 core.Fare
	Total, Refund                                           int
	CreatedAt, ExpiresAt, ConfirmedAt, CancelledAt          time.Time
	PaymentID, PayStatus                                    string
	Insurance                                               int
	AutoUpgrade                                             bool
	Concession                                              string
	History                                                 []Hist
	seq                                                     int64
}

type Hist struct {
	Time time.Time `json:"time"`
	Text string    `json:"text"`
}

func (b *Booking) log(format string, a ...any) {
	b.History = append(b.History, Hist{time.Now(), fmt.Sprintf(format, a...)})
}

type runState struct {
	berths    []*Berth
	byClass   map[string][]int
	coaches   map[string][]string
	bookings  map[string]*Booking
	held      map[string]*Booking
	racQ      map[string][]*Pax
	wlQ       map[string][]*Pax
	cancelled bool
	chart     bool
	delay     int
	seq       int64
	ops       int64
}

type Run struct {
	Key, TrainNo, Date string
	train              *core.Train
	inbox              chan func()
	st                 *runState
	e                  *Engine
	departs            time.Time // origin departure
}

func newRun(e *Engine, t *core.Train, date string, dep time.Time) *Run {
	r := &Run{Key: t.Number + "|" + date, TrainNo: t.Number, Date: date, train: t, inbox: make(chan func(), 256), e: e, departs: dep}
	st := &runState{byClass: map[string][]int{}, coaches: map[string][]string{}, bookings: map[string]*Booking{}, held: map[string]*Booking{}, racQ: map[string][]*Pax{}, wlQ: map[string][]*Pax{}}
	r.st = st
	for _, cs := range t.Coaches {
		for k := 0; k < cs.Count; k++ {
			st.addCoach(cs.Class)
		}
	}
	go r.loop()
	return r
}

// addCoach appends one coach of a class and lays out quotas on it.
func (s *runState) addCoach(cls string) string {
	ci := core.Classes[cls]
	k := len(s.coaches[cls]) + 1
	name := fmt.Sprintf("%s%d", ci.Prefix, k)
	s.coaches[cls] = append(s.coaches[cls], name)
	racLeft := ci.RACPerCoach
	ssLeft := 0
	if ci.Sleeper {
		ssLeft = 2
	}
	for n := 1; n <= ci.Berths; n++ {
		bt := core.BerthType(cls, n)
		b := &Berth{Idx: len(s.berths), Class: cls, Coach: name, No: n, Type: bt, Quota: "GN", Bay: core.BayOf(cls, n)}
		switch {
		case racLeft > 0 && bt == "SL":
			b.RAC, b.Quota = true, "RAC"
			racLeft--
		case k == 1 && (cls == "SL" || cls == "3A") && n >= 9 && n <= 14:
			b.Quota = "LD"
		case ssLeft > 0 && bt == "LB" && n > 16:
			b.Quota = "SS"
			ssLeft--
		case n%4 == 0 && cls != "1A":
			b.Quota = "TQ"
		}
		s.berths = append(s.berths, b)
		s.byClass[cls] = append(s.byClass[cls], b.Idx)
	}
	return name
}

func (r *Run) loop() {
	tick := time.NewTicker(time.Second)
	defer tick.Stop()
	for {
		select {
		case fn := <-r.inbox:
			fn()
			r.st.ops++
		case <-tick.C:
			r.sweepExpired()
		}
	}
}

// Do runs fn on the conductor goroutine and waits for it.
func (r *Run) Do(fn func(s *runState)) {
	done := make(chan struct{})
	r.inbox <- func() { fn(r.st); close(done) }
	<-done
}

func (r *Run) sweepExpired() {
	now := time.Now()
	s := r.st
	for pnr, b := range s.held {
		if b.Status != "HELD" {
			delete(s.held, pnr)
			continue
		}
		if now.After(b.ExpiresAt) {
			delete(s.held, pnr)
			b.Status = "EXPIRED"
			b.PayStatus = "ABANDONED"
			b.log("Hold expired before payment; berths released")
			for _, p := range b.Pax {
				s.release(p)
			}
			r.e.onExpired(b)
			r.promoteAll(b.Class)
		}
	}
}

func segMask(from, to int) uint64 { return ((uint64(1) << uint(to-from)) - 1) << uint(from) }

func (s *runState) release(p *Pax) {
	switch p.Status {
	case "CNF":
		s.berths[p.Berth].Occ &^= p.b.mask
	case "RAC":
		s.berths[p.Berth].Slot[p.Slot] &^= p.b.mask
		s.racQ[p.b.Class] = removePax(s.racQ[p.b.Class], p)
	case "WL":
		s.wlQ[p.b.Class] = removePax(s.wlQ[p.b.Class], p)
	}
	p.Status = "CAN"
}

func removePax(q []*Pax, p *Pax) []*Pax {
	for i, x := range q {
		if x == p {
			return append(q[:i:i], q[i+1:]...)
		}
	}
	return q
}

func queuePos(q []*Pax, p *Pax) int {
	for i, x := range q {
		if x == p {
			return i + 1
		}
	}
	return 0
}

// statusString renders an IRCTC-style passenger status.
func (s *runState) statusString(p *Pax) string {
	switch p.Status {
	case "CNF":
		b := s.berths[p.Berth]
		return fmt.Sprintf("CNF/%s/%d/%s", b.Coach, b.No, b.Type)
	case "RAC":
		b := s.berths[p.Berth]
		return fmt.Sprintf("RAC %d/%s/%d/SL", queuePos(s.racQ[p.b.Class], p), b.Coach, b.No)
	case "WL":
		pfx := "GNWL"
		if p.b.Quota == "TQ" {
			pfx = "TQWL"
		}
		return fmt.Sprintf("%s %d", pfx, queuePos(s.wlQ[p.b.Class], p))
	}
	return "CAN"
}
