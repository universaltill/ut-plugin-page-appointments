package engine

import (
	"sort"
	"time"
)

// EstimateVisit is EstimateNearestFree for an engine-v2 visit (hand test
// 2026-12-16, round 3): the earliest start, from now rounded up to the
// minute, at which the whole visit fits: a lead person and every room, chair
// or piece of equipment the service needs, each segment inside working
// hours, off breaks and time off, and off every hold already taken. So a
// walk-in is never estimated "now with Alex" while the room it needs is busy.
//
// resources are the candidates (the caller narrows the people to whoever may
// serve this walk-in). existing should include the queue ahead, placed as
// appointments. An in_service visit past its planned end holds what it holds
// at that end until now + OverrunMin, as EstimateNearestFree does. The search
// covers 8 civil days. A start can only begin at now, or where a hold of the
// visit starts at a window start, a hold end or a time-off end (minus that
// hold's offset in the visit), so only those starts are tried: the answer is
// exact, and may sit off the slot grid.
//
// ok false: nothing fits in the search (or a requirement has no candidate).
// Errors as VisitAt.
func EstimateVisit(loc *time.Location, resources []Resource, rq Request, existing []Appointment,
	p Policy, now time.Time) (VisitSlot, bool, error) {
	if _, _, err := rq.shape(); err != nil {
		return VisitSlot{}, false, err
	}
	segs, err := visitSegments(rq.Lines)
	if err != nil {
		return VisitSlot{}, false, err
	}
	needs, err := visitNeeds(rq.Services, resources)
	if err != nil {
		return VisitSlot{}, false, err
	}
	for _, n := range needs {
		if len(n.cands) == 0 {
			return VisitSlot{}, false, nil
		}
	}
	now = ceilMinute(now.UTC())
	busy := map[string][]span{}
	for _, a := range Current(existing) {
		if !a.State.Holds() {
			continue
		}
		overrun := a.State == InService && !a.holdEnd().After(now)
		for _, h := range HoldsOf(a) {
			end := h.End
			if overrun && end.Equal(a.holdEnd()) {
				end = now.Add(minutes(p.OverrunMin))
			}
			busy[h.ResourceID] = append(busy[h.ResourceID], span{h.Start, end})
		}
	}
	today := civilDate(loc, now)
	horizon := time.Date(today.Y, today.M, today.D+horizonDays, 0, 0, 0, 0, loc).UTC()
	wins := map[string][]span{}
	var edges []time.Time
	for _, n := range needs {
		for _, r := range n.cands {
			var ws []span
			for d := 0; d < horizonDays; d++ {
				day := time.Date(today.Y, today.M, today.D+d, 12, 0, 0, 0, loc)
				ws = append(ws, windowsOn(loc, civilDate(loc, day), r)...)
			}
			wins[r.ID] = ws
			for _, w := range ws {
				edges = append(edges, w.start)
			}
			for _, b := range busy[r.ID] {
				edges = append(edges, b.end)
			}
			for _, to := range r.TimeOff {
				edges = append(edges, to.To)
			}
		}
	}
	// offsets: where each segment starts, from the visit start
	offsets := []time.Duration{0}
	at := time.Duration(0)
	for _, s := range segs {
		at += minutes(s.Min)
		offsets = append(offsets, at)
	}
	cands := []time.Time{now}
	for _, e := range edges {
		for _, off := range offsets {
			cands = append(cands, e.Add(-off))
		}
	}
	sort.Slice(cands, func(i, j int) bool { return cands[i].Before(cands[j]) })
	var last time.Time
	for i, c := range cands {
		if c.Before(now) || !c.Before(horizon) || (i > 0 && c.Equal(last)) {
			continue
		}
		last = c
		for _, lead := range needs[0].cands {
			if slot, ok := assign(c, segs, lead, needs[1:], wins, busy); ok {
				slot.End, slot.BufferMin = VisitShape(c, segs)
				return slot, true, nil
			}
		}
	}
	return VisitSlot{}, false, nil
}
