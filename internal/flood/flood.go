// Package flood is the admin "Flood Lab": it fires large numbers of
// concurrent mock bookings at the system (over real HTTP, or straight
// into the engine) and reports throughput, latency percentiles, outcome
// mix, idempotency behaviour, and finally runs the invariant auditor to
// prove no berth was sold twice.
package flood

import (
	"bytes"
	"encoding/json"
	"fmt"
	"math/rand"
	"net/http"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/example/railsutra/internal/core"
	"github.com/example/railsutra/internal/engine"
	"github.com/example/railsutra/internal/ledger"
)

type Config struct {
	Mode        string `json:"mode"` // storm | rush | retry-storm | churn
	Via         string `json:"via"`  // http | engine
	Total       int    `json:"total"`
	Concurrency int    `json:"concurrency"`
	Train       string `json:"train"`
	Date        string `json:"date"`
	Class       string `json:"class"`
	Quota       string `json:"quota"`
	PaxMin      int    `json:"paxMin"`
	PaxMax      int    `json:"paxMax"`
	PayPct      int    `json:"payPct"`
	FailPayPct  int    `json:"failPayPct"`
	CancelPct   int    `json:"cancelPct"`
	DaysAhead   int    `json:"daysAhead"`
}

type Latency struct {
	P50 float64 `json:"p50"`
	P90 float64 `json:"p90"`
	P99 float64 `json:"p99"`
	Max float64 `json:"max"`
	Avg float64 `json:"avg"`
}

type Point struct {
	T    float64 `json:"t"`
	Done int64   `json:"done"`
}

type Report struct {
	ID          string              `json:"id"`
	Status      string              `json:"status"`
	Config      Config              `json:"config"`
	Started     time.Time           `json:"started"`
	Finished    time.Time           `json:"finished"`
	Elapsed     float64             `json:"elapsedSec"`
	Sent        int64               `json:"sent"`
	Done        int64               `json:"done"`
	Throughput  float64             `json:"bookingsPerSec"`
	Outcomes    map[string]int64    `json:"outcomes"`
	Latency     Latency             `json:"latencyMs"`
	Paid        int64               `json:"paid"`
	PayFailed   int64               `json:"payFailed"`
	Cancelled   int64               `json:"cancelled"`
	UniquePNRs  int64               `json:"uniquePnrs"`
	Logical     int64               `json:"logicalRequests"`
	Replays     int64               `json:"idempotentReplays"`
	IdemOK      *bool               `json:"idempotencyHeld,omitempty"`
	Audit       *engine.AuditResult `json:"audit,omitempty"`
	Errors      []string            `json:"errorSamples"`
	Series      []Point             `json:"series"`
	TouchedRuns []string            `json:"touchedRuns"`
}

type Lab struct {
	E       *engine.Engine
	L       *ledger.Ledger
	BaseURL string
	Token   func() string
	Bot     engine.Actor

	mu      sync.Mutex
	cur     *Report
	history []Report
	stop    atomic.Bool
	seq     int
}

type result struct {
	pnr     string
	outcome string
	err     string
}

type target interface {
	book(req engine.BookReq, idem string) result
	pay(pnr, outcome string) error
	cancel(pnr string) error
}

// ---------------------------------------------------------------- engine

type engineTarget struct {
	e *engine.Engine
	a engine.Actor
}

func classify(v *engine.BookingView) string {
	if v == nil || len(v.Passengers) == 0 {
		return "UNKNOWN"
	}
	s := v.Passengers[0].Current
	switch {
	case strings.HasPrefix(s, "CNF"):
		return "CNF"
	case strings.HasPrefix(s, "RAC"):
		return "RAC"
	}
	return "WL"
}

func (t engineTarget) book(req engine.BookReq, idem string) result {
	v, _, err := t.e.Book(t.a, req, idem)
	if err != nil {
		if e, ok := err.(*engine.Err); ok {
			return result{outcome: e.Code, err: e.Msg}
		}
		return result{outcome: "ERROR", err: err.Error()}
	}
	return result{pnr: v.PNR, outcome: classify(v)}
}
func (t engineTarget) pay(pnr, o string) error {
	_, err := t.e.Pay(t.a.Username, pnr, o, "MOCK-UPI", false)
	return err
}
func (t engineTarget) cancel(pnr string) error {
	_, err := t.e.Cancel(t.a.Username, pnr, nil, "")
	return err
}

// ------------------------------------------------------------------ http

type httpTarget struct {
	base, token string
	c           *http.Client
}

func (t httpTarget) do(method, path string, body any, idem string, out any) (int, error) {
	var buf bytes.Buffer
	if body != nil {
		json.NewEncoder(&buf).Encode(body)
	}
	req, _ := http.NewRequest(method, t.base+path, &buf)
	req.Header.Set("Authorization", "Bearer "+t.token)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Channel", "flood")
	if idem != "" {
		req.Header.Set("Idempotency-Key", idem)
	}
	resp, err := t.c.Do(req)
	if err != nil {
		return 0, err
	}
	defer resp.Body.Close()
	if out != nil {
		json.NewDecoder(resp.Body).Decode(out)
	}
	return resp.StatusCode, nil
}

func (t httpTarget) book(req engine.BookReq, idem string) result {
	var out struct {
		Booking *engine.BookingView `json:"booking"`
		Error   *engine.Err         `json:"error"`
	}
	code, err := t.do("POST", "/api/bookings", req, idem, &out)
	if err != nil {
		return result{outcome: "HTTP_ERROR", err: err.Error()}
	}
	if out.Error != nil {
		return result{outcome: out.Error.Code, err: out.Error.Msg}
	}
	if code >= 300 || out.Booking == nil {
		return result{outcome: fmt.Sprintf("HTTP_%d", code)}
	}
	return result{pnr: out.Booking.PNR, outcome: classify(out.Booking)}
}
func (t httpTarget) pay(pnr, o string) error {
	code, err := t.do("POST", "/api/bookings/"+pnr+"/pay", map[string]string{"outcome": o, "method": "MOCK-UPI"}, "", nil)
	if err == nil && code >= 300 {
		err = fmt.Errorf("pay http %d", code)
	}
	return err
}
func (t httpTarget) cancel(pnr string) error {
	code, err := t.do("POST", "/api/bookings/"+pnr+"/cancel", map[string]any{}, "", nil)
	if err == nil && code >= 300 {
		err = fmt.Errorf("cancel http %d", code)
	}
	return err
}

// ------------------------------------------------------------------- lab

var firstNames = []string{"Aarav", "Vivaan", "Aditya", "Ishaan", "Kabir", "Rohan", "Arjun", "Sai", "Ananya", "Diya", "Saanvi", "Aadhya", "Meera", "Kavya", "Priya", "Lakshmi", "Farhan", "Zoya", "Gurpreet", "Simran", "Tenzin", "Joseph", "Mary", "Rahul", "Neha", "Suresh", "Kamala", "Vikram", "Pooja", "Harish"}
var lastNames = []string{"Sharma", "Iyer", "Khan", "Singh", "Das", "Patel", "Reddy", "Nair", "Banerjee", "Gupta", "Menon", "Joshi", "Kulkarni", "Fernandes", "Bora", "Yadav"}

func RandomPax(rng *rand.Rand, n int) []engine.PaxReq {
	out := make([]engine.PaxReq, n)
	for i := range out {
		g := "M"
		if rng.Intn(2) == 0 {
			g = "F"
		}
		prefs := []string{"", "LB", "MB", "UB", "SL", "SU", "WS"}
		out[i] = engine.PaxReq{Name: firstNames[rng.Intn(len(firstNames))] + " " + lastNames[rng.Intn(len(lastNames))],
			Age: 5 + rng.Intn(78), Gender: g, Pref: prefs[rng.Intn(len(prefs))]}
	}
	return out
}

// RandomRequest builds a valid-looking random booking request.
func RandomRequest(rng *rand.Rand, cat *core.Catalog, daysAhead int) engine.BookReq {
	trains := cat.Trains()
	for tries := 0; ; tries++ {
		t := trains[rng.Intn(len(trains))]
		now := time.Now().In(engine.IST)
		d := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, engine.IST).AddDate(0, 0, 1+rng.Intn(daysAhead))
		if !t.RunsOnDate(d) && tries < 20 {
			continue
		}
		n := len(t.Stops)
		fi := rng.Intn(n - 1)
		ti := fi + 1 + rng.Intn(n-1-fi)
		if rng.Intn(3) == 0 { // a third travel end-to-end
			fi, ti = 0, n-1
		}
		cls := t.Coaches[rng.Intn(len(t.Coaches))].Class
		return engine.BookReq{Train: t.Number, Date: d.Format("2006-01-02"), From: t.Stops[fi].Station, To: t.Stops[ti].Station, Class: cls, Quota: "GN", Mobile: "9000000000"}
	}
}

func (l *Lab) Current() (*Report, []Report) {
	l.mu.Lock()
	defer l.mu.Unlock()
	var c *Report
	if l.cur != nil {
		cp := *l.cur
		cp.Outcomes = map[string]int64{}
		for k, v := range l.cur.Outcomes {
			cp.Outcomes[k] = v
		}
		cp.Series = append([]Point(nil), l.cur.Series...)
		c = &cp
	}
	return c, append([]Report{}, l.history...)
}

func (l *Lab) Stop() { l.stop.Store(true) }

func (l *Lab) Start(actor string, cfg Config) (*Report, error) {
	if cfg.Total < 1 || cfg.Total > 200000 {
		return nil, fmt.Errorf("total must be 1..200000")
	}
	if cfg.Concurrency < 1 || cfg.Concurrency > 1000 {
		return nil, fmt.Errorf("concurrency must be 1..1000")
	}
	if cfg.PaxMin < 1 {
		cfg.PaxMin = 1
	}
	if cfg.PaxMax < cfg.PaxMin {
		cfg.PaxMax = cfg.PaxMin
	}
	if cfg.PaxMax > 6 {
		cfg.PaxMax = 6
	}
	if cfg.DaysAhead < 1 || cfg.DaysAhead > 60 {
		cfg.DaysAhead = 14
	}
	if cfg.Via != "engine" {
		cfg.Via = "http"
	}
	if cfg.Quota == "" {
		cfg.Quota = "GN"
	}
	switch cfg.Mode {
	case "storm", "retry-storm", "churn":
	case "rush":
		t, ok := l.E.Cat.Train(cfg.Train)
		if !ok || !t.HasClass(cfg.Class) {
			return nil, fmt.Errorf("rush mode needs a valid train and class")
		}
		if _, er := l.E.Run(cfg.Train, cfg.Date); er != nil {
			return nil, er
		}
	default:
		return nil, fmt.Errorf("mode must be storm, rush, retry-storm or churn")
	}
	l.mu.Lock()
	if l.cur != nil && l.cur.Status == "running" {
		l.mu.Unlock()
		return nil, fmt.Errorf("a flood is already running")
	}
	l.seq++
	rep := &Report{ID: fmt.Sprintf("FLOOD-%03d", l.seq), Status: "running", Config: cfg, Started: time.Now(), Outcomes: map[string]int64{}, Errors: []string{}}
	l.cur = rep
	l.stop.Store(false)
	l.mu.Unlock()
	l.L.Append("flood.started", actor, rep.ID, map[string]any{"mode": cfg.Mode, "via": cfg.Via, "total": cfg.Total, "concurrency": cfg.Concurrency})
	cp := *rep
	cp.Outcomes = map[string]int64{}
	go l.run(actor, rep)
	return &cp, nil
}

func pct(sorted []float64, p float64) float64 {
	if len(sorted) == 0 {
		return 0
	}
	i := int(float64(len(sorted)-1) * p)
	return sorted[i]
}

func (l *Lab) run(actor string, rep *Report) {
	cfg := rep.Config
	var tg target
	if cfg.Via == "engine" {
		tg = engineTarget{l.E, l.Bot}
	} else {
		tr := &http.Transport{MaxIdleConns: cfg.Concurrency * 2, MaxIdleConnsPerHost: cfg.Concurrency * 2, IdleConnTimeout: 30 * time.Second}
		tg = httpTarget{base: l.BaseURL, token: l.Token(), c: &http.Client{Transport: tr, Timeout: 30 * time.Second}}
	}
	var next, sent, done, paid, payFailed, cancelled, logical, idemViol atomic.Int64
	pnrs := map[string]bool{}
	runs := map[string]bool{}
	lats := make([][]float64, cfg.Concurrency)
	var wg sync.WaitGroup

	// progress sampler
	stopTick := make(chan struct{})
	go func() {
		t := time.NewTicker(250 * time.Millisecond)
		defer t.Stop()
		for {
			select {
			case <-stopTick:
				return
			case <-t.C:
				l.mu.Lock()
				rep.Sent, rep.Done = sent.Load(), done.Load()
				rep.Elapsed = time.Since(rep.Started).Seconds()
				if rep.Elapsed > 0 {
					rep.Throughput = float64(rep.Done) / rep.Elapsed
				}
				rep.Paid, rep.PayFailed, rep.Cancelled = paid.Load(), payFailed.Load(), cancelled.Load()
				rep.Series = append(rep.Series, Point{rep.Elapsed, rep.Done})
				l.mu.Unlock()
			}
		}
	}()

	record := func(r result, req engine.BookReq) {
		l.mu.Lock()
		rep.Outcomes[r.outcome]++
		if r.pnr != "" {
			pnrs[r.pnr] = true
			runs[req.Train+"|"+req.Date] = true
		}
		if r.err != "" && len(rep.Errors) < 12 && r.outcome != "REGRET" {
			rep.Errors = append(rep.Errors, r.outcome+": "+r.err)
		}
		l.mu.Unlock()
	}

	for w := 0; w < cfg.Concurrency; w++ {
		wg.Add(1)
		go func(w int) {
			defer wg.Done()
			rng := rand.New(rand.NewSource(time.Now().UnixNano() + int64(w)*7919))
			for !l.stop.Load() {
				i := next.Add(1)
				if i > int64(cfg.Total) {
					return
				}
				var req engine.BookReq
				if cfg.Mode == "rush" {
					t, _ := l.E.Cat.Train(cfg.Train)
					req = engine.BookReq{Train: cfg.Train, Date: cfg.Date, From: t.Stops[0].Station, To: t.Stops[len(t.Stops)-1].Station, Class: cfg.Class, Mobile: "9000000000"}
					if rng.Intn(4) == 0 { // some partial-route riders
						n := len(t.Stops)
						fi := rng.Intn(n - 1)
						req.From, req.To = t.Stops[fi].Station, t.Stops[fi+1+rng.Intn(n-1-fi)].Station
					}
				} else {
					req = RandomRequest(rng, l.E.Cat, cfg.DaysAhead)
				}
				req.Quota = cfg.Quota
				if cfg.Mode == "storm" && rng.Intn(8) == 0 {
					req.Quota = "TQ"
				}
				np := cfg.PaxMin + rng.Intn(cfg.PaxMax-cfg.PaxMin+1)
				if req.Quota == "TQ" && np > 4 {
					np = 4
				}
				req.Passengers = RandomPax(rng, np)
				idem := fmt.Sprintf("%s-%d", rep.ID, i)
				logical.Add(1)

				t0 := time.Now()
				var r result
				if cfg.Mode == "retry-storm" {
					// same logical request fired 3x concurrently with one idempotency key
					var rw sync.WaitGroup
					rs := make([]result, 3)
					for k := 0; k < 3; k++ {
						rw.Add(1)
						go func(k int) { defer rw.Done(); rs[k] = tg.book(req, idem) }(k)
					}
					rw.Wait()
					sent.Add(3)
					r = rs[0]
					l.mu.Lock()
					for _, x := range rs {
						if x.pnr != "" && r.pnr == "" {
							r = x
						}
					}
					same := 0
					for _, x := range rs {
						if x.pnr != "" && x.pnr == r.pnr {
							same++
						}
						if x.pnr != "" && x.pnr != r.pnr {
							idemViol.Add(1)
						}
					}
					if same > 1 {
						rep.Replays += int64(same - 1)
					}
					l.mu.Unlock()
				} else {
					r = tg.book(req, idem)
					sent.Add(1)
				}
				lats[w] = append(lats[w], float64(time.Since(t0).Microseconds())/1000)
				record(r, req)
				done.Add(1)
				if r.pnr == "" {
					continue
				}
				roll := rng.Intn(100)
				switch {
				case roll < cfg.FailPayPct:
					if tg.pay(r.pnr, "fail") == nil {
						payFailed.Add(1)
					}
				case roll < cfg.FailPayPct+cfg.PayPct:
					if tg.pay(r.pnr, "success") == nil {
						paid.Add(1)
					}
				}
				cancelPct := cfg.CancelPct
				if cfg.Mode == "churn" && cancelPct < 40 {
					cancelPct = 40
				}
				if rng.Intn(100) < cancelPct {
					if tg.cancel(r.pnr) == nil {
						cancelled.Add(1)
					}
				}
			}
		}(w)
	}
	wg.Wait()
	close(stopTick)

	all := []float64{}
	for _, s := range lats {
		all = append(all, s...)
	}
	sort.Float64s(all)
	sum := 0.0
	for _, x := range all {
		sum += x
	}
	audit := l.E.Audit()

	l.mu.Lock()
	rep.Sent, rep.Done = sent.Load(), done.Load()
	rep.Paid, rep.PayFailed, rep.Cancelled = paid.Load(), payFailed.Load(), cancelled.Load()
	rep.Finished = time.Now()
	rep.Elapsed = rep.Finished.Sub(rep.Started).Seconds()
	if rep.Elapsed > 0 {
		rep.Throughput = float64(rep.Done) / rep.Elapsed
	}
	if len(all) > 0 {
		rep.Latency = Latency{P50: pct(all, .5), P90: pct(all, .9), P99: pct(all, .99), Max: all[len(all)-1], Avg: sum / float64(len(all))}
	}
	rep.UniquePNRs = int64(len(pnrs))
	rep.Logical = logical.Load()
	if cfg.Mode == "retry-storm" {
		ok := idemViol.Load() == 0 && rep.UniquePNRs <= rep.Logical
		rep.IdemOK = &ok
	}
	for k := range runs {
		if len(rep.TouchedRuns) < 40 {
			rep.TouchedRuns = append(rep.TouchedRuns, k)
		}
	}
	rep.Audit = &audit
	rep.Status = "done"
	if l.stop.Load() {
		rep.Status = "stopped"
	}
	final := *rep
	l.history = append([]Report{final}, l.history...)
	if len(l.history) > 10 {
		l.history = l.history[:10]
	}
	l.mu.Unlock()
	l.L.Append("flood.finished", actor, rep.ID, map[string]any{"done": rep.Done, "throughput": int(rep.Throughput), "p99ms": rep.Latency.P99, "auditOk": audit.OK})
}
