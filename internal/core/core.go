// Package core holds the static railway domain: stations, trains, coach
// classes, berth layouts, quotas and fare rules. Everything here is MOCK
// data invented for this demo; train numbers, names and timings do not
// describe any real service.
package core

import (
	"fmt"
	"math"
	"sort"
	"strings"
	"sync"
	"time"
)

type Station struct {
	Code  string `json:"code"`
	Name  string `json:"name"`
	State string `json:"state"`
}

type Stop struct {
	Station string `json:"station"`
	Arr     string `json:"arr"` // HH:MM, "--" for origin
	Dep     string `json:"dep"` // HH:MM, "--" for destination
	Day     int    `json:"day"` // 1-based day of journey
	Km      int    `json:"km"`
}

type CoachSpec struct {
	Class string `json:"class"`
	Count int    `json:"count"`
}

type Train struct {
	Number  string      `json:"number"`
	Name    string      `json:"name"`
	Type    string      `json:"type"`
	Stops   []Stop      `json:"stops"`
	RunsOn  [7]bool     `json:"runsOn"` // Sunday..Saturday
	Coaches []CoachSpec `json:"coaches"`
	Pantry  bool        `json:"pantry"`
}

// StopIndex returns the position of a station on the route, or -1.
func (t *Train) StopIndex(code string) int {
	for i, s := range t.Stops {
		if s.Station == code {
			return i
		}
	}
	return -1
}

func (t *Train) Classes() []string {
	out := []string{}
	for _, c := range t.Coaches {
		out = append(out, c.Class)
	}
	return out
}

func (t *Train) HasClass(cls string) bool {
	for _, c := range t.Coaches {
		if c.Class == cls {
			return true
		}
	}
	return false
}

// RunsOnDate reports whether the train departs its origin on date d.
func (t *Train) RunsOnDate(d time.Time) bool { return t.RunsOn[int(d.Weekday())] }

// DaysLabel renders RunsOn as "S M T W T F S" style string.
func (t *Train) DaysLabel() string {
	n := []string{"S", "M", "T", "W", "T", "F", "S"}
	var b strings.Builder
	for i, ok := range t.RunsOn {
		if ok {
			b.WriteString(n[i])
		} else {
			b.WriteString("-")
		}
	}
	return b.String()
}

type ClassInfo struct {
	Code        string  `json:"code"`
	Name        string  `json:"name"`
	Prefix      string  `json:"prefix"` // coach prefix, e.g. S for SL -> S1, S2
	Berths      int     `json:"berths"`
	AC          bool    `json:"ac"`
	PerKm       float64 `json:"perKm"`
	MinFare     int     `json:"minFare"`
	ResCharge   int     `json:"resCharge"`
	Superfast   int     `json:"superfast"`
	CanCharge   int     `json:"canCharge"`
	TatkalPct   float64 `json:"tatkalPct"`
	TatkalMin   int     `json:"tatkalMin"`
	TatkalMax   int     `json:"tatkalMax"`
	RACPerCoach int     `json:"racPerCoach"` // side-lower berths reserved for RAC (2 passengers each)
	Sleeper     bool    `json:"sleeper"`
}

var Classes = map[string]*ClassInfo{
	"1A": {Code: "1A", Name: "AC First Class", Prefix: "H", Berths: 24, AC: true, PerKm: 3.9, MinFare: 1100, ResCharge: 60, Superfast: 75, CanCharge: 240, TatkalPct: 0.30, TatkalMin: 400, TatkalMax: 500, RACPerCoach: 0, Sleeper: true},
	"2A": {Code: "2A", Name: "AC 2 Tier", Prefix: "A", Berths: 48, AC: true, PerKm: 2.3, MinFare: 650, ResCharge: 50, Superfast: 45, CanCharge: 200, TatkalPct: 0.30, TatkalMin: 400, TatkalMax: 500, RACPerCoach: 2, Sleeper: true},
	"3A": {Code: "3A", Name: "AC 3 Tier", Prefix: "B", Berths: 64, AC: true, PerKm: 1.65, MinFare: 450, ResCharge: 40, Superfast: 45, CanCharge: 180, TatkalPct: 0.30, TatkalMin: 300, TatkalMax: 400, RACPerCoach: 2, Sleeper: true},
	"SL": {Code: "SL", Name: "Sleeper Class", Prefix: "S", Berths: 72, AC: false, PerKm: 0.62, MinFare: 180, ResCharge: 20, Superfast: 30, CanCharge: 120, TatkalPct: 0.30, TatkalMin: 100, TatkalMax: 200, RACPerCoach: 4, Sleeper: true},
	"CC": {Code: "CC", Name: "AC Chair Car", Prefix: "C", Berths: 78, AC: true, PerKm: 1.25, MinFare: 250, ResCharge: 40, Superfast: 45, CanCharge: 90, TatkalPct: 0.30, TatkalMin: 125, TatkalMax: 225, RACPerCoach: 0, Sleeper: false},
	"2S": {Code: "2S", Name: "Second Sitting", Prefix: "D", Berths: 108, AC: false, PerKm: 0.38, MinFare: 90, ResCharge: 15, Superfast: 15, CanCharge: 60, TatkalPct: 0.10, TatkalMin: 10, TatkalMax: 15, RACPerCoach: 0, Sleeper: false},
}

var ClassOrder = []string{"1A", "2A", "3A", "SL", "CC", "2S"}

var Quotas = []struct {
	Code string `json:"code"`
	Name string `json:"name"`
}{
	{"GN", "General"},
	{"TQ", "Tatkal"},
	{"LD", "Ladies"},
	{"SS", "Senior Citizen / Lower Berth"},
}

// BerthType returns the berth/seat label for 1-based berth number n.
func BerthType(cls string, n int) string {
	i := n - 1
	switch cls {
	case "1A":
		return []string{"LB", "UB"}[i%2]
	case "2A":
		return []string{"LB", "UB", "LB", "UB", "SL", "SU"}[i%6]
	case "3A", "SL":
		return []string{"LB", "MB", "UB", "LB", "MB", "UB", "SL", "SU"}[i%8]
	case "CC":
		return []string{"WS", "MS", "AS", "AS", "WS"}[i%5]
	case "2S":
		return []string{"WS", "MS", "AS", "AS", "MS", "WS"}[i%6]
	}
	return "NA"
}

// BayOf groups berths into bays/rows for family seating.
func BayOf(cls string, n int) int {
	i := n - 1
	switch cls {
	case "1A":
		return i / 4
	case "2A":
		return i / 6
	case "3A", "SL":
		return i / 8
	case "CC":
		return i / 5
	case "2S":
		return i / 6
	}
	return i
}

// Fare is the broken-down ticket price for one passenger.
type Fare struct {
	Base       int `json:"base"`
	Reserve    int `json:"reservation"`
	Superfast  int `json:"superfast"`
	Tatkal     int `json:"tatkal"`
	Concession int `json:"concession"`
	GST        int `json:"gst"`
	Total      int `json:"total"`
}

// Concessions (mock rates) reduce the base fare. Only valid on GN quota.
var Concessions = map[string]float64{"DIVYANG": 0.50, "STUDENT": 0.25, "PATIENT": 0.40}

func ComputeFare(t *Train, cls, quota string, fromIdx, toIdx int) Fare {
	return ComputeFareC(t, cls, quota, fromIdx, toIdx, "")
}

func ComputeFareC(t *Train, cls, quota string, fromIdx, toIdx int, concession string) Fare {
	ci := Classes[cls]
	km := t.Stops[toIdx].Km - t.Stops[fromIdx].Km
	base := int(math.Round(float64(km) * ci.PerKm))
	if base < ci.MinFare {
		base = ci.MinFare
	}
	f := Fare{Base: base, Reserve: ci.ResCharge}
	if pct, ok := Concessions[concession]; ok && quota == "GN" {
		f.Concession = int(math.Round(float64(base) * pct))
	}
	if t.Type == "Superfast" || t.Type == "Premium" {
		f.Superfast = ci.Superfast
	}
	if quota == "TQ" {
		tq := int(float64(base) * ci.TatkalPct)
		if tq < ci.TatkalMin {
			tq = ci.TatkalMin
		}
		if tq > ci.TatkalMax {
			tq = ci.TatkalMax
		}
		f.Tatkal = tq
	}
	sub := f.Base - f.Concession + f.Reserve + f.Superfast + f.Tatkal
	if ci.AC {
		f.GST = int(math.Round(float64(sub) * 0.05))
	}
	f.Total = sub + f.GST
	return f
}

// Catalog is the mutable registry of stations and trains (admins can add
// trains at runtime).
type Catalog struct {
	mu       sync.RWMutex
	stations map[string]Station
	trains   map[string]*Train
}

func NewCatalog() *Catalog {
	c := &Catalog{stations: map[string]Station{}, trains: map[string]*Train{}}
	for _, s := range mockStations {
		c.stations[s.Code] = s
	}
	for _, t := range mockTrains() {
		c.trains[t.Number] = t
	}
	return c
}

func (c *Catalog) Station(code string) (Station, bool) {
	c.mu.RLock()
	defer c.mu.RUnlock()
	s, ok := c.stations[code]
	return s, ok
}

func (c *Catalog) Stations() []Station {
	c.mu.RLock()
	defer c.mu.RUnlock()
	out := make([]Station, 0, len(c.stations))
	for _, s := range c.stations {
		out = append(out, s)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

func (c *Catalog) Train(no string) (*Train, bool) {
	c.mu.RLock()
	defer c.mu.RUnlock()
	t, ok := c.trains[no]
	return t, ok
}

func (c *Catalog) Trains() []*Train {
	c.mu.RLock()
	defer c.mu.RUnlock()
	out := make([]*Train, 0, len(c.trains))
	for _, t := range c.trains {
		out = append(out, t)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Number < out[j].Number })
	return out
}

// AddTrain validates and registers a new train definition.
func (c *Catalog) AddTrain(t *Train) error {
	if len(t.Number) < 4 || t.Name == "" {
		return fmt.Errorf("train number and name are required")
	}
	if len(t.Stops) < 2 || len(t.Stops) > 60 {
		return fmt.Errorf("a train needs 2..60 stops")
	}
	if len(t.Coaches) == 0 {
		return fmt.Errorf("a train needs at least one coach class")
	}
	for _, co := range t.Coaches {
		if Classes[co.Class] == nil || co.Count < 1 || co.Count > 24 {
			return fmt.Errorf("bad coach spec %s x%d", co.Class, co.Count)
		}
	}
	any := false
	for _, r := range t.RunsOn {
		any = any || r
	}
	if !any {
		return fmt.Errorf("train must run on at least one weekday")
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	seen := map[string]bool{}
	for i, s := range t.Stops {
		if _, ok := c.stations[s.Station]; !ok {
			return fmt.Errorf("unknown station %q", s.Station)
		}
		if seen[s.Station] {
			return fmt.Errorf("station %s repeats on route", s.Station)
		}
		seen[s.Station] = true
		if i > 0 && s.Km <= t.Stops[i-1].Km {
			return fmt.Errorf("distance must increase along the route")
		}
	}
	if _, exists := c.trains[t.Number]; exists {
		return fmt.Errorf("train %s already exists", t.Number)
	}
	if t.Type == "" {
		t.Type = "Express"
	}
	c.trains[t.Number] = t
	return nil
}
