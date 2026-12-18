package engine

import "sort"

// quotaAllows says whether a booking made under quota bq may sit on a
// berth carrying quota label berthQ.
func quotaAllows(bq, berthQ string) bool {
	switch bq {
	case "GN":
		return berthQ == "GN"
	case "TQ":
		return berthQ == "TQ"
	case "LD":
		return berthQ == "LD" || berthQ == "GN"
	case "SS":
		return berthQ == "SS" || berthQ == "GN"
	}
	return false
}

type placement struct {
	kind  string // CNF RAC WL
	berth int
	slot  int
}

type paxIn struct {
	Name   string
	Age    int
	Gender string
	Pref   string
}

func wantsLower(p paxIn) bool { return p.Age >= 60 || (p.Gender == "F" && p.Age >= 45) }

// score ranks a candidate berth for one passenger. Highlights of the
// "berth Tetris" heuristic: prefer berths whose existing occupancy
// touches the requested journey on either side (packing short journeys
// end-to-end), and avoid nibbling the middle out of pristine berths so
// long end-to-end journeys stay bookable.
func (s *runState) score(b *Berth, occ uint64, from, to int, full uint64, mask uint64, p paxIn, anchorCoach string, anchorBay int) int {
	sc := 0
	if b.Coach == anchorCoach {
		sc += 50
		if anchorBay >= 0 && b.Bay == anchorBay {
			sc += 20
		}
	}
	if p.Pref != "" && p.Pref != "NP" && b.Type == p.Pref {
		sc += 15
	}
	if wantsLower(p) && (b.Type == "LB" || b.Type == "SL") {
		sc += 25
	}
	if mask != full {
		touch := false
		if from > 0 && occ&(uint64(1)<<uint(from-1)) != 0 {
			sc += 8
			touch = true
		}
		if occ&(uint64(1)<<uint(to)) != 0 {
			sc += 8
			touch = true
		}
		if occ == 0 {
			sc -= 6
		} else if !touch {
			sc -= 2
		}
	}
	return sc
}

// plan decides placements for all passengers without mutating state.
// Returns ok=false when even the waitlist cannot absorb the party
// (REGRET).
func (s *runState) plan(cls, quota string, from, to, nStops int, ps []paxIn, wlLimit int) ([]placement, bool) {
	mask := segMask(from, to)
	full := segMask(0, nStops-1)
	tmp := map[int]uint64{}
	out := make([]placement, len(ps))

	// anchor coach: the one with most eligible free berths, so families sit together
	counts := map[string]int{}
	for _, i := range s.byClass[cls] {
		b := s.berths[i]
		if !b.RAC && quotaAllows(quota, b.Quota) && b.Occ&mask == 0 {
			counts[b.Coach]++
		}
	}
	anchor, best := "", -1
	for _, c := range s.coaches[cls] {
		if counts[c] > best || (counts[c] >= len(ps) && best < len(ps)) {
			anchor, best = c, counts[c]
		}
	}
	anchorBay := -1
	remaining := []int{}
	for pi, p := range ps {
		bi, bs := -1, -1<<30
		for _, i := range s.byClass[cls] {
			b := s.berths[i]
			if b.RAC || !quotaAllows(quota, b.Quota) {
				continue
			}
			occ := b.Occ | tmp[i]
			if occ&mask != 0 {
				continue
			}
			sc := s.score(b, b.Occ, from, to, full, mask, p, anchor, anchorBay)
			if sc > bs {
				bi, bs = i, sc
			}
		}
		if bi < 0 {
			remaining = append(remaining, pi)
			continue
		}
		tmp[bi] |= mask
		out[pi] = placement{"CNF", bi, 0}
		if anchorBay < 0 {
			anchorBay = s.berths[bi].Bay
			anchor = s.berths[bi].Coach
		}
	}
	if len(remaining) == 0 {
		return out, true
	}
	if s.chart {
		return nil, false // after charting only confirmed current-booking berths
	}
	tmpSlot := map[[2]int]bool{}
	wlUsed := 0
	for _, pi := range remaining {
		placed := false
		for _, i := range s.byClass[cls] {
			b := s.berths[i]
			if !b.RAC {
				continue
			}
			for sl := 0; sl < 2 && !placed; sl++ {
				if b.Slot[sl]&mask == 0 && !tmpSlot[[2]int{i, sl}] {
					tmpSlot[[2]int{i, sl}] = true
					out[pi] = placement{"RAC", i, sl}
					placed = true
				}
			}
			if placed {
				break
			}
		}
		if !placed {
			if len(s.wlQ[cls])+wlUsed >= wlLimit {
				return nil, false
			}
			wlUsed++
			out[pi] = placement{"WL", -1, 0}
		}
	}
	return out, true
}

// apply commits a plan.
func (s *runState) apply(b *Booking, ps []paxIn, pl []placement) {
	for i, p := range ps {
		s.seq++
		x := &Pax{Name: p.Name, Age: p.Age, Gender: p.Gender, Pref: p.Pref, Berth: -1, b: b, seq: s.seq}
		switch pl[i].kind {
		case "CNF":
			x.Status, x.Berth = "CNF", pl[i].berth
			s.berths[x.Berth].Occ |= b.mask
		case "RAC":
			x.Status, x.Berth, x.Slot = "RAC", pl[i].berth, pl[i].slot
			s.berths[x.Berth].Slot[x.Slot] |= b.mask
			s.racQ[b.Class] = append(s.racQ[b.Class], x)
		case "WL":
			x.Status = "WL"
			s.wlQ[b.Class] = append(s.wlQ[b.Class], x)
		}
		b.Pax = append(b.Pax, x)
	}
	for _, x := range b.Pax {
		x.AtBook = s.statusString(x)
	}
}

// findCNF looks for the best free non-RAC berth for an existing passenger.
func (s *runState) findCNF(p *Pax, nStops int) int {
	b := p.b
	full := segMask(0, nStops-1)
	bi, bs := -1, -1<<30
	pin := paxIn{p.Name, p.Age, p.Gender, p.Pref}
	for _, i := range s.byClass[b.Class] {
		be := s.berths[i]
		if be.RAC || !(quotaAllows(b.Quota, be.Quota) || be.Quota == "GN") || be.Occ&b.mask != 0 {
			continue
		}
		sc := s.score(be, be.Occ, b.FromIdx, b.ToIdx, full, b.mask, pin, "", -1)
		if sc > bs {
			bi, bs = i, sc
		}
	}
	return bi
}

type promotion struct {
	PNR, Name, From, To string
}

// promote runs RAC->CNF, then WL->CNF/RAC, until nothing moves. It is
// segment-aware: a WL passenger for a short hop can leapfrog the queue
// only when no one ahead of them fits the freed segment.
func (s *runState) promote(cls string, nStops int) []promotion {
	if s.chart || s.cancelled {
		return nil
	}
	var out []promotion
	for changed := true; changed; {
		changed = false
		for _, p := range append([]*Pax(nil), s.racQ[cls]...) {
			if bi := s.findCNF(p, nStops); bi >= 0 {
				from := s.statusString(p)
				s.berths[p.Berth].Slot[p.Slot] &^= p.b.mask
				s.racQ[cls] = removePax(s.racQ[cls], p)
				p.Status, p.Berth, p.Slot = "CNF", bi, 0
				s.berths[bi].Occ |= p.b.mask
				p.promoted++
				to := s.statusString(p)
				p.b.log("%s promoted %s -> %s", p.Name, from, to)
				out = append(out, promotion{p.b.PNR, p.Name, from, to})
				changed = true
			}
		}
		for _, p := range append([]*Pax(nil), s.wlQ[cls]...) {
			from := s.statusString(p)
			if bi := s.findCNF(p, nStops); bi >= 0 {
				s.wlQ[cls] = removePax(s.wlQ[cls], p)
				p.Status, p.Berth = "CNF", bi
				s.berths[bi].Occ |= p.b.mask
			} else {
				placed := false
				for _, i := range s.byClass[cls] {
					b := s.berths[i]
					if !b.RAC {
						continue
					}
					for sl := 0; sl < 2; sl++ {
						if b.Slot[sl]&p.b.mask == 0 {
							s.wlQ[cls] = removePax(s.wlQ[cls], p)
							p.Status, p.Berth, p.Slot = "RAC", i, sl
							b.Slot[sl] |= p.b.mask
							s.racQ[cls] = append(s.racQ[cls], p)
							sort.SliceStable(s.racQ[cls], func(a, c int) bool { return s.racQ[cls][a].seq < s.racQ[cls][c].seq })
							placed = true
							break
						}
					}
					if placed {
						break
					}
				}
				if !placed {
					continue
				}
			}
			p.promoted++
			to := s.statusString(p)
			p.b.log("%s promoted %s -> %s", p.Name, from, to)
			out = append(out, promotion{p.b.PNR, p.Name, from, to})
			changed = true
		}
	}
	return out
}

func (r *Run) promoteAll(cls string) {
	ps := r.st.promote(cls, len(r.train.Stops))
	for _, p := range ps {
		r.e.Ledger.Append("pax.promoted", "system", p.PNR, map[string]any{"name": p.Name, "from": p.From, "to": p.To, "train": r.TrainNo, "date": r.Date})
	}
	r.e.metrics.promotions.Add(int64(len(ps)))
}
