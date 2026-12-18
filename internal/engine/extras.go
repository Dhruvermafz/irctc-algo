package engine

import (
	"fmt"
	"sync"
	"time"
)

// ------------------------------------------------- availability calendar

type DayAvail struct {
	Date    string  `json:"date"`    // boarding date
	RunDate string  `json:"runDate"` // origin date (what booking needs)
	Runs    bool    `json:"runs"`
	Note    string  `json:"note,omitempty"`
	Avail   []Avail `json:"availability"`
}

// Calendar returns availability for `days` consecutive boarding dates.
func (e *Engine) Calendar(trainNo, from, to, boardDate, quota string, days int) ([]DayAvail, error) {
	t, ok := e.Cat.Train(trainNo)
	if !ok {
		return nil, errf(404, "NO_TRAIN", "train not found")
	}
	fi, ti := t.StopIndex(from), t.StopIndex(to)
	if fi < 0 || ti < 0 || fi >= ti {
		return nil, errf(400, "BAD_ROUTE", "train %s does not run %s -> %s", trainNo, from, to)
	}
	d0, err := ParseDate(boardDate)
	if err != nil {
		return nil, errf(400, "BAD_DATE", "date must be YYYY-MM-DD")
	}
	if days < 1 || days > 14 {
		days = 6
	}
	if quota == "" {
		quota = "GN"
	}
	st := e.Settings()
	now := time.Now()
	out := []DayAvail{}
	for i := 0; i < days; i++ {
		bd := d0.AddDate(0, 0, i)
		rd := bd.AddDate(0, 0, -(t.Stops[fi].Day - 1))
		da := DayAvail{Date: bd.Format("2006-01-02"), RunDate: rd.Format("2006-01-02"), Avail: []Avail{}}
		if !t.RunsOnDate(rd) {
			da.Note = "Not running"
			out = append(out, da)
			continue
		}
		da.Runs = true
		if rd.After(now.AddDate(0, 0, st.ARPDays)) {
			da.Note = "Beyond booking window"
			out = append(out, da)
			continue
		}
		r, er := e.Run(trainNo, da.RunDate)
		if er != nil {
			da.Note = er.Msg
			out = append(out, da)
			continue
		}
		da.Avail = r.Availability(fi, ti, quota, st.WLLimit)
		if departure(t, rd, fi).Before(now) {
			da.Note = "Departed"
			for j := range da.Avail {
				da.Avail[j].Bookable = false
			}
		}
		out = append(out, da)
	}
	return out, nil
}

// --------------------------------------------------------- chart vacancy

type VacantBerth struct {
	Coach string     `json:"coach"`
	Class string     `json:"class"`
	No    int        `json:"no"`
	Type  string     `json:"type"`
	Free  [][]string `json:"free"` // list of [fromStation, toStation]
}

type Vacancy struct {
	Train   string         `json:"train"`
	Name    string         `json:"name"`
	Date    string         `json:"date"`
	Charted bool           `json:"chartPrepared"`
	Stops   []string       `json:"stops"`
	Berths  []VacantBerth  `json:"berths"`
	ByClass map[string]int `json:"fullyVacantByClass"`
}

// Vacancy lists berths with free hops after the chart is prepared.
func (e *Engine) Vacancy(trainNo, date string) (*Vacancy, error) {
	r, er := e.Run(trainNo, date)
	if er != nil {
		return nil, er
	}
	v := &Vacancy{Train: trainNo, Name: r.train.Name, Date: date, Berths: []VacantBerth{}, ByClass: map[string]int{}}
	for _, s := range r.train.Stops {
		v.Stops = append(v.Stops, s.Station)
	}
	segs := len(r.train.Stops) - 1
	full := segMask(0, segs)
	r.Do(func(s *runState) {
		v.Charted = s.chart
		if !s.chart {
			return
		}
		for _, b := range s.berths {
			if b.RAC || b.Occ&full == full {
				continue
			}
			if b.Occ == 0 {
				v.ByClass[b.Class]++
			}
			vb := VacantBerth{Coach: b.Coach, Class: b.Class, No: b.No, Type: b.Type}
			for i := 0; i < segs; {
				if b.Occ&(uint64(1)<<uint(i)) != 0 {
					i++
					continue
				}
				j := i
				for j < segs && b.Occ&(uint64(1)<<uint(j)) == 0 {
					j++
				}
				vb.Free = append(vb.Free, []string{r.train.Stops[i].Station, r.train.Stops[j].Station})
				i = j
			}
			if len(v.Berths) < 3000 {
				v.Berths = append(v.Berths, vb)
			}
		}
	})
	return v, nil
}

// ------------------------------------------------------------------- TDR

type TDR struct {
	ID         string    `json:"id"`
	PNR        string    `json:"pnr"`
	UserID     string    `json:"userId"`
	Username   string    `json:"username"`
	Reason     string    `json:"reason"`
	Detail     string    `json:"detail"`
	Status     string    `json:"status"` // PENDING APPROVED REJECTED
	Amount     int       `json:"amount"`
	Filed      time.Time `json:"filed"`
	Resolved   time.Time `json:"resolved"`
	ResolvedBy string    `json:"resolvedBy"`
	Note       string    `json:"note"`
}

var TDRReasons = []string{
	"Train late by more than 3 hours and passenger not travelled",
	"Passenger not travelled as ticket was waitlisted after chart",
	"AC failure / travelled in lower class",
	"Party partially travelled",
	"Passenger not travelled due to train route diversion",
	"Other",
}

type tdrStore struct {
	mu   sync.Mutex
	list []*TDR
	seq  int
}

var tdrs = &tdrStore{}

func (e *Engine) FileTDR(userID, username, pnr, reason, detail string) (*TDR, error) {
	v, err := e.Get(pnr)
	if err != nil {
		return nil, err
	}
	if v.UserID != userID {
		return nil, errf(404, "NO_PNR", "PNR not found in your account")
	}
	if v.PayStatus != "PAID" && v.PayStatus != "PARTIAL_REFUND" {
		return nil, errf(409, "NOT_ELIGIBLE", "TDR can only be filed for a paid ticket that isn't fully refunded")
	}
	valid := false
	for _, r := range TDRReasons {
		valid = valid || r == reason
	}
	if !valid {
		return nil, errf(400, "BAD_REASON", "choose one of the listed TDR reasons")
	}
	tdrs.mu.Lock()
	defer tdrs.mu.Unlock()
	for _, t := range tdrs.list {
		if t.PNR == pnr && t.Status == "PENDING" {
			return nil, errf(409, "DUPLICATE", "a TDR for this PNR is already pending")
		}
	}
	tdrs.seq++
	t := &TDR{ID: fmt.Sprintf("TDR%06d", tdrs.seq), PNR: pnr, UserID: userID, Username: username, Reason: reason, Detail: detail, Status: "PENDING", Filed: time.Now()}
	tdrs.list = append(tdrs.list, t)
	e.Ledger.Append("tdr.filed", username, pnr, map[string]any{"id": t.ID, "reason": reason})
	cp := *t
	return &cp, nil
}

func (e *Engine) TDRs(userID, status string) []TDR {
	tdrs.mu.Lock()
	defer tdrs.mu.Unlock()
	out := []TDR{}
	for i := len(tdrs.list) - 1; i >= 0; i-- {
		t := tdrs.list[i]
		if (userID == "" || t.UserID == userID) && (status == "" || t.Status == status) {
			out = append(out, *t)
		}
	}
	return out
}

func (e *Engine) ResolveTDR(actor, id string, approve bool, amount int, note string) (*TDR, error) {
	tdrs.mu.Lock()
	var t *TDR
	for _, x := range tdrs.list {
		if x.ID == id {
			t = x
		}
	}
	if t == nil {
		tdrs.mu.Unlock()
		return nil, errf(404, "NO_TDR", "TDR not found")
	}
	if t.Status != "PENDING" {
		tdrs.mu.Unlock()
		return nil, errf(409, "RESOLVED", "TDR already %s", t.Status)
	}
	tdrs.mu.Unlock()
	if approve {
		if _, err := e.Refund(actor, t.PNR, amount, "TDR "+t.ID+": "+note); err != nil {
			return nil, err
		}
	}
	tdrs.mu.Lock()
	defer tdrs.mu.Unlock()
	t.Status, t.Resolved, t.ResolvedBy, t.Note = "REJECTED", time.Now(), actor, note
	if approve {
		t.Status, t.Amount = "APPROVED", amount
	}
	e.Ledger.Append("tdr."+map[bool]string{true: "approved", false: "rejected"}[approve], actor, t.PNR, map[string]any{"id": t.ID, "amount": amount})
	cp := *t
	return &cp, nil
}
