// Package ledger is an append-only, SHA-256 hash-chained event journal.
// Every booking, payment, promotion and admin action lands here. Each
// event commits to the previous event's hash, so editing or deleting any
// historical entry breaks the chain and Verify() reports exactly where.
// It also fans events out to live subscribers (the admin console's SSE
// stream).
package ledger

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"strconv"
	"sync"
	"time"
)

type Event struct {
	Seq     uint64         `json:"seq"`
	Time    time.Time      `json:"time"`
	Kind    string         `json:"kind"`
	Actor   string         `json:"actor"`
	Subject string         `json:"subject"`
	Data    map[string]any `json:"data,omitempty"`
	Prev    string         `json:"prev"`
	Hash    string         `json:"hash"`
}

type Ledger struct {
	mu       sync.Mutex
	events   []Event // ring window
	max      int
	seq      uint64
	head     string
	subsMu   sync.RWMutex
	subs     map[chan Event]struct{}
	dropped  uint64
	tampered bool
}

func New(retain int) *Ledger {
	return &Ledger{max: retain, head: "GENESIS", subs: map[chan Event]struct{}{}}
}

func hashOf(e *Event) string {
	h := sha256.New()
	h.Write([]byte(e.Prev))
	h.Write([]byte(strconv.FormatUint(e.Seq, 10)))
	h.Write([]byte(e.Time.UTC().Format(time.RFC3339Nano)))
	h.Write([]byte(e.Kind))
	h.Write([]byte(e.Actor))
	h.Write([]byte(e.Subject))
	if e.Data != nil {
		b, _ := json.Marshal(e.Data) // map keys are sorted -> deterministic
		h.Write(b)
	}
	return hex.EncodeToString(h.Sum(nil))
}

// Append records an event and returns it with its hash filled in.
func (l *Ledger) Append(kind, actor, subject string, data map[string]any) Event {
	l.mu.Lock()
	l.seq++
	e := Event{Seq: l.seq, Time: time.Now(), Kind: kind, Actor: actor, Subject: subject, Data: data, Prev: l.head}
	e.Hash = hashOf(&e)
	l.head = e.Hash
	l.events = append(l.events, e)
	if len(l.events) > l.max {
		// drop oldest 10% in one go to amortise the copy
		cut := l.max / 10
		l.events = append(l.events[:0:0], l.events[cut:]...)
	}
	l.mu.Unlock()

	l.subsMu.RLock()
	for ch := range l.subs {
		select {
		case ch <- e:
		default:
			l.dropped++ // slow consumer: never block the booking path
		}
	}
	l.subsMu.RUnlock()
	return e
}

func (l *Ledger) Subscribe(buf int) chan Event {
	ch := make(chan Event, buf)
	l.subsMu.Lock()
	l.subs[ch] = struct{}{}
	l.subsMu.Unlock()
	return ch
}

func (l *Ledger) Unsubscribe(ch chan Event) {
	l.subsMu.Lock()
	delete(l.subs, ch)
	l.subsMu.Unlock()
}

// Query returns newest-first events, filtered by kind prefix / text.
func (l *Ledger) Query(kindPrefix, contains string, limit int) []Event {
	l.mu.Lock()
	defer l.mu.Unlock()
	out := []Event{}
	for i := len(l.events) - 1; i >= 0 && len(out) < limit; i-- {
		e := l.events[i]
		if kindPrefix != "" && (len(e.Kind) < len(kindPrefix) || e.Kind[:len(kindPrefix)] != kindPrefix) {
			continue
		}
		if contains != "" && e.Subject != contains && e.Actor != contains {
			continue
		}
		out = append(out, e)
	}
	return out
}

type VerifyResult struct {
	OK          bool   `json:"ok"`
	Checked     int    `json:"checked"`
	FirstSeq    uint64 `json:"firstSeq"`
	LastSeq     uint64 `json:"lastSeq"`
	Head        string `json:"head"`
	BrokenAtSeq uint64 `json:"brokenAtSeq,omitempty"`
	Reason      string `json:"reason,omitempty"`
}

// Verify recomputes every hash in the retained window.
func (l *Ledger) Verify() VerifyResult {
	l.mu.Lock()
	defer l.mu.Unlock()
	r := VerifyResult{OK: true, Checked: len(l.events), Head: l.head}
	if len(l.events) == 0 {
		return r
	}
	r.FirstSeq, r.LastSeq = l.events[0].Seq, l.events[len(l.events)-1].Seq
	for i := range l.events {
		e := &l.events[i]
		if i > 0 && e.Prev != l.events[i-1].Hash {
			return VerifyResult{OK: false, Checked: i, FirstSeq: r.FirstSeq, LastSeq: r.LastSeq, Head: l.head, BrokenAtSeq: e.Seq, Reason: "prev-hash link broken"}
		}
		if hashOf(e) != e.Hash {
			return VerifyResult{OK: false, Checked: i, FirstSeq: r.FirstSeq, LastSeq: r.LastSeq, Head: l.head, BrokenAtSeq: e.Seq, Reason: "event content does not match its hash"}
		}
	}
	return r
}

// TamperDemo rewrites one historical event's subject in place (without
// re-hashing) so admins can watch Verify() catch it. Only exposed to
// SUPER_ADMIN.
func (l *Ledger) TamperDemo() (uint64, bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if len(l.events) < 3 {
		return 0, false
	}
	i := len(l.events) / 2
	l.events[i].Subject = l.events[i].Subject + "-EDITED"
	l.tampered = true
	return l.events[i].Seq, true
}

// Repair re-hashes the window from the first retained event (an explicit,
// audited operation to clear a tamper demo).
func (l *Ledger) Repair() {
	l.mu.Lock()
	defer l.mu.Unlock()
	for i := range l.events {
		if i > 0 {
			l.events[i].Prev = l.events[i-1].Hash
		}
		l.events[i].Hash = hashOf(&l.events[i])
	}
	if n := len(l.events); n > 0 {
		l.head = l.events[n-1].Hash
	}
	l.tampered = false
}

func (l *Ledger) Stats() map[string]any {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.subsMu.RLock()
	defer l.subsMu.RUnlock()
	return map[string]any{"total": l.seq, "retained": len(l.events), "head": l.head, "subscribers": len(l.subs), "droppedToSlowSubscribers": l.dropped}
}
