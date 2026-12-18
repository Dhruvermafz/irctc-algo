package engine

import (
	"fmt"
	"math/rand"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/example/railsutra/internal/core"
	"github.com/example/railsutra/internal/ledger"
)

func nextRunDate(t *core.Train) string {
	d := time.Now().In(IST).AddDate(0, 0, 2)
	for !t.RunsOnDate(d) {
		d = d.AddDate(0, 0, 1)
	}
	return d.Format("2006-01-02")
}

func pax(n int) []PaxReq {
	out := make([]PaxReq, n)
	for i := range out {
		out[i] = PaxReq{Name: fmt.Sprintf("P%d", i), Age: 30, Gender: "M"}
	}
	return out
}

func TestSegmentMask(t *testing.T) {
	if segMask(0, 3)&segMask(3, 5) != 0 {
		t.Fatal("[0,3) and [3,5) must not overlap")
	}
	if segMask(0, 3)&segMask(2, 4) == 0 {
		t.Fatal("[0,3) and [2,4) must overlap")
	}
}

// Thousands of concurrent bookers + cancellers on ONE run: the audit must
// find zero double bookings and zero bitmap drift.
func TestFloodOneRunPreservesInvariant(t *testing.T) {
	e := New(core.NewCatalog(), ledger.New(10000))
	s := e.Settings()
	s.WLLimit = 200
	e.SetSettings(s)
	tr, _ := e.Cat.Train("22401")
	date := nextRunDate(tr)
	var wg sync.WaitGroup
	var ok, regret atomic.Int64
	for w := 0; w < 200; w++ {
		wg.Add(1)
		go func(w int) {
			defer wg.Done()
			rng := rand.New(rand.NewSource(int64(w)))
			for i := 0; i < 25; i++ {
				fi := rng.Intn(len(tr.Stops) - 1)
				ti := fi + 1 + rng.Intn(len(tr.Stops)-1-fi)
				cls := []string{"SL", "3A", "2A", "1A"}[rng.Intn(4)]
				v, _, err := e.Book(Actor{UserID: fmt.Sprint(w), Username: "t", Channel: "test", Exempt: true},
					BookReq{Train: "22401", Date: date, From: tr.Stops[fi].Station, To: tr.Stops[ti].Station, Class: cls, Quota: "GN", Passengers: pax(1 + rng.Intn(4))}, "")
				if err != nil {
					regret.Add(1)
					continue
				}
				ok.Add(1)
				if rng.Intn(3) == 0 {
					e.Pay("t", v.PNR, "success", "x", false)
				}
				if rng.Intn(4) == 0 {
					e.Cancel("t", v.PNR, nil, "")
				}
			}
		}(w)
	}
	wg.Wait()
	a := e.Audit()
	if !a.OK {
		t.Fatalf("invariant broken: %v", a.Violations)
	}
	t.Logf("booked=%d regret=%d activePax=%d", ok.Load(), regret.Load(), a.Passengers)
}

// 1000 concurrent bookers for a run with a single berth.
func TestSingleBerthContention(t *testing.T) {
	cat := core.NewCatalog()
	tr := &core.Train{Number: "99001", Name: "Single Seat Special", RunsOn: [7]bool{true, true, true, true, true, true, true},
		Stops:   []core.Stop{{Station: "NDLS", Dep: "10:00", Arr: "--", Day: 1}, {Station: "AGC", Arr: "12:00", Dep: "--", Day: 1, Km: 200}},
		Coaches: []core.CoachSpec{{Class: "1A", Count: 1}}}
	if err := cat.AddTrain(tr); err != nil {
		t.Fatal(err)
	}
	e := New(cat, ledger.New(10000))
	s := e.Settings()
	s.WLLimit = 0
	e.SetSettings(s)
	date := nextRunDate(tr)
	run, _ := e.Run("99001", date)
	want := int64(run.Availability(0, 1, "GN", 0)[0].Free)
	var wg sync.WaitGroup
	var cnf atomic.Int64
	for i := 0; i < 1000; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			v, _, err := e.Book(Actor{UserID: fmt.Sprint(i), Exempt: true}, BookReq{Train: "99001", Date: date, From: "NDLS", To: "AGC", Class: "1A", Passengers: pax(1)}, "")
			if err == nil && v.Passengers[0].Current[:3] == "CNF" {
				cnf.Add(1)
			}
		}(i)
	}
	wg.Wait()
	// exactly as many confirmations as there were free GN berths, never more
	if cnf.Load() != want {
		t.Fatalf("expected exactly %d confirmations, got %d", want, cnf.Load())
	}
	if a := e.Audit(); !a.OK {
		t.Fatal(a.Violations)
	}
}

func TestIdempotencyUnderConcurrency(t *testing.T) {
	e := New(core.NewCatalog(), ledger.New(1000))
	tr, _ := e.Cat.Train("12077")
	date := nextRunDate(tr)
	var wg sync.WaitGroup
	pnrs := sync.Map{}
	for i := 0; i < 50; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			v, _, err := e.Book(Actor{UserID: "u1", Exempt: true}, BookReq{Train: "12077", Date: date, From: "CSMT", To: "PUNE", Class: "CC", Passengers: pax(2)}, "same-key")
			if err == nil {
				pnrs.Store(v.PNR, true)
			}
		}()
	}
	wg.Wait()
	n := 0
	pnrs.Range(func(k, v any) bool { n++; return true })
	if n != 1 {
		t.Fatalf("expected 1 PNR for 50 identical requests, got %d", n)
	}
}

// Cancelling a confirmed berth must promote RAC -> CNF and WL -> RAC.
func TestPromotionChain(t *testing.T) {
	cat := core.NewCatalog()
	tr := &core.Train{Number: "99002", Name: "Promo Test", RunsOn: [7]bool{true, true, true, true, true, true, true},
		Stops:   []core.Stop{{Station: "NDLS", Dep: "10:00", Arr: "--", Day: 1}, {Station: "AGC", Arr: "12:00", Dep: "--", Day: 1, Km: 200}},
		Coaches: []core.CoachSpec{{Class: "2A", Count: 1}}}
	cat.AddTrain(tr)
	e := New(cat, ledger.New(1000))
	date := nextRunDate(tr)
	a := Actor{UserID: "u", Exempt: true}
	var first string
	// 2A coach: 48 berths, 2 RAC berths -> 46 non-RAC; GN = those without TQ label
	for i := 0; ; i++ {
		v, _, err := e.Book(a, BookReq{Train: "99002", Date: date, From: "NDLS", To: "AGC", Class: "2A", Passengers: pax(1)}, "")
		if err != nil {
			t.Fatal(err)
		}
		if i == 0 {
			first = v.PNR
		}
		if v.Passengers[0].Current[:2] == "WL" || v.Passengers[0].Current[:4] == "GNWL" {
			break
		}
	}
	if _, err := e.Cancel("u", first, nil, ""); err != nil {
		t.Fatal(err)
	}
	if e.Metrics()["promotions"] < 2 {
		t.Fatalf("expected RAC->CNF and WL->RAC promotions, got %d", e.Metrics()["promotions"])
	}
	if au := e.Audit(); !au.OK {
		t.Fatal(au.Violations)
	}
}
