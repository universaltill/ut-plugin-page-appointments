package engine

import (
	"sort"
	"time"
)

// Requirement is one resource a service needs at the same time as the
// others (ut-docs#8341): a Kind, optionally limited to ResourceIDs. An empty
// Kind matches any kind (the 0.4 rule).
type Requirement struct {
	Kind        string   `json:"kind"`
	ResourceIDs []string `json:"resource_ids,omitempty"`
}

// VisitSlot is a bookable start for a whole visit: the holds it would take
// (the lead resource first) and, for staff only, whether it sits in a
// protected block still locked for other types (Protected, ProtectedType).
type VisitSlot struct {
	Start         time.Time `json:"start"`
	End           time.Time `json:"end"` // service end, buffer excluded
	BufferMin     int       `json:"buffer_min"`
	Holds         []Hold    `json:"holds"`
	Protected     bool      `json:"protected,omitempty"`
	ProtectedType string    `json:"protected_type,omitempty"`
}

// need is one requirement of the visit with its candidates, sorted by id.
type need struct {
	kind  string
	cands []Resource
}

func idSet(ids []string) map[string]bool {
	m := make(map[string]bool, len(ids))
	for _, id := range ids {
		m[id] = true
	}
	return m
}

// kindMatches: "" matches anything, practitioner and staff match each other.
func kindMatches(want, have string) bool {
	if want == "" || want == have {
		return true
	}
	return isPerson(want) && isPerson(have)
}

// visitNeeds joins the services' requirements by kind (a resource must suit
// every service of the visit, as in 0.4). A service without Requires adds its
// 0.4 eligibility (ResourceIDs unless All) to the lead requirement. One kind
// twice in one service is ErrInvalid.
func visitNeeds(svcs []Service, resources []Resource) ([]need, error) {
	type acc struct {
		kind  string
		lists [][]string
	}
	var order []string
	byKind := map[string]*acc{}
	var legacy [][]string
	for _, s := range svcs {
		if len(s.Requires) == 0 {
			if !s.All {
				legacy = append(legacy, s.ResourceIDs)
			}
			continue
		}
		seen := map[string]bool{}
		for _, r := range s.Requires {
			k := r.Kind
			if k == "" {
				// "" matches any kind and could take a resource another
				// requirement already holds (review R1).
				return nil, ErrInvalid
			}
			if k == ResourceStaff {
				k = ResourcePractitioner
			}
			if seen[k] {
				return nil, ErrInvalid
			}
			seen[k] = true
			a := byKind[k]
			if a == nil {
				a = &acc{kind: k}
				byKind[k] = a
				order = append(order, k)
			}
			if len(r.ResourceIDs) > 0 {
				a.lists = append(a.lists, r.ResourceIDs)
			}
		}
	}
	if len(order) == 0 {
		order = []string{""}
		byKind[""] = &acc{}
	}
	sort.SliceStable(order, func(i, j int) bool { return kindRank(order[i]) < kindRank(order[j]) })
	if len(legacy) > 0 {
		// A 0.4 service names people or chairs by id; its list joins the
		// person need. Without one, the ids have nowhere sound to go (R2).
		if order[0] != "" && !isPerson(order[0]) {
			return nil, ErrInvalid
		}
		byKind[order[0]].lists = append(byKind[order[0]].lists, legacy...)
	}

	rs := append([]Resource(nil), resources...)
	sort.SliceStable(rs, func(i, j int) bool { return rs[i].ID < rs[j].ID })
	out := make([]need, 0, len(order))
	for _, k := range order {
		a := byKind[k]
		sets := make([]map[string]bool, len(a.lists))
		for i, l := range a.lists {
			sets[i] = idSet(l)
		}
		n := need{kind: k}
		for _, r := range rs {
			if !r.Active || !kindMatches(k, r.Kind) {
				continue
			}
			ok := true
			for _, s := range sets {
				ok = ok && s[r.ID]
			}
			if ok {
				n.cands = append(n.cands, r)
			}
		}
		out = append(out, n)
	}
	return out, nil
}

// fits reports whether res can take its holds: each non-buffer hold inside
// one working window of the day and off any time off, and no hold (buffer
// included) over a hold already on the resource. A buffer may run past
// closing, as in 0.4.
func fits(wins []span, res Resource, hs []Hold, busy []span) bool {
	for _, h := range hs {
		if h.Segment != SegmentBuffer {
			in := false
			for _, w := range wins {
				if !h.Start.Before(w.start) && !h.End.After(w.end) {
					in = true
					break
				}
			}
			if !in || onTimeOff(res, h.Start, h.End) {
				return false
			}
		}
		for _, b := range busy {
			if overlaps(h.Start, h.End, b.start, b.end) {
				return false
			}
		}
	}
	return true
}

// VisitAvailability lists the bookable starts of a visit on a civil date
// (engine v2, ut-docs#8341, #8342): every requirement needs a free resource
// for its segments at once. Starts follow each lead candidate's own windows
// and the slot step, one slot per (start, lead resource), sorted by start
// then lead id; the other requirements take the lowest free id. excludeID
// (a row being moved) holds no time. rules adds protected blocks and, for the
// online channel, the lead time and horizon. Error precedence as in 0.4:
// invalid policy, no services, invalid request, inactive service; a
// requirement nobody can meet gives no slots, not an error.
func VisitAvailability(loc *time.Location, day Date, resources []Resource, rq Request,
	existing []Appointment, excludeID string, rules SlotRules, p Policy, now time.Time) ([]VisitSlot, error) {
	if err := p.Validate(); err != nil {
		return nil, err
	}
	if _, _, err := rq.shape(); err != nil {
		return nil, err
	}
	segs, err := visitSegments(rq.Lines)
	if err != nil {
		return nil, err
	}
	needs, err := visitNeeds(rq.Services, resources)
	if err != nil {
		return nil, err
	}
	out := []VisitSlot{}
	for _, n := range needs {
		if len(n.cands) == 0 {
			return out, nil
		}
	}
	busy := map[string][]span{}
	for _, a := range holdable(existing, excludeID) {
		if !a.State.Holds() {
			continue
		}
		for _, h := range HoldsOf(a) {
			busy[h.ResourceID] = append(busy[h.ResourceID], span{h.Start, h.End})
		}
	}
	wins := map[string][]span{}
	for _, n := range needs {
		for _, r := range n.cands {
			wins[r.ID] = windowsOn(loc, day, r)
		}
	}
	end0, buf := time.Time{}, 0
	for _, lead := range needs[0].cands {
		for _, w := range wins[lead.ID] {
			for s := w.start; s.Before(w.end); s = s.Add(minutes(p.SlotStepMin)) {
				if s.Before(now) || !rules.onlineAllows(s, now) {
					continue
				}
				slot, ok := assign(s, segs, lead, needs[1:], wins, busy)
				if !ok {
					continue
				}
				end0, buf = VisitShape(s, segs)
				slot.End, slot.BufferMin = end0, buf
				if typ, locked := rules.lockedBy(slot.Holds, now); locked {
					if rules.Channel == ChannelOnline {
						continue
					}
					slot.Protected, slot.ProtectedType = true, typ
				}
				out = append(out, slot)
			}
		}
	}
	sort.SliceStable(out, func(i, j int) bool {
		if !out[i].Start.Equal(out[j].Start) {
			return out[i].Start.Before(out[j].Start)
		}
		return out[i].Holds[0].ResourceID < out[j].Holds[0].ResourceID
	})
	return out, nil
}

// VisitAt places a visit at one exact start (a walk-in seated now, off the
// slot grid): the first lead candidate that fits, then the lowest free id of
// each further requirement, as VisitAvailability does. ok false: nothing
// fits at that start. Errors as VisitAvailability (invalid request, invalid
// segments, a requirement shape that cannot be met). Working hours, breaks,
// time off and existing holds apply; protected blocks and online rules do
// not (a walk-in seated at the desk, as the 0.4 seat never checked them;
// review M2, owner decision open).
func VisitAt(loc *time.Location, day Date, resources []Resource, rq Request,
	existing []Appointment, start time.Time) (VisitSlot, bool, error) {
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
	busy := map[string][]span{}
	for _, a := range Current(existing) {
		if !a.State.Holds() {
			continue
		}
		for _, h := range HoldsOf(a) {
			busy[h.ResourceID] = append(busy[h.ResourceID], span{h.Start, h.End})
		}
	}
	wins := map[string][]span{}
	for _, n := range needs {
		for _, r := range n.cands {
			wins[r.ID] = windowsOn(loc, day, r)
		}
	}
	for _, lead := range needs[0].cands {
		if slot, ok := assign(start, segs, lead, needs[1:], wins, busy); ok {
			slot.End, slot.BufferMin = VisitShape(start, segs)
			return slot, true, nil
		}
	}
	return VisitSlot{}, false, nil
}

// assign places the lead and then each further requirement on its first
// free candidate. Requirements have distinct, non-empty kinds (visitNeeds),
// so their candidate sets are disjoint and greedy choice is exact; the used
// set guards that anyway.
func assign(s time.Time, segs []Segment, lead Resource, rest []need,
	wins map[string][]span, busy map[string][]span) (VisitSlot, bool) {
	hs := PlanHolds(s, segs, []Resource{lead})
	if !fits(wins[lead.ID], lead, hs, busy[lead.ID]) {
		return VisitSlot{}, false
	}
	all := hs
	used := map[string]bool{lead.ID: true}
	for _, n := range rest {
		placed := false
		for _, r := range n.cands {
			if used[r.ID] {
				continue
			}
			rh := PlanHolds(s, segs, []Resource{r})
			if fits(wins[r.ID], r, rh, busy[r.ID]) {
				all = append(all, rh...)
				used[r.ID] = true
				placed = true
				break
			}
		}
		if !placed {
			return VisitSlot{}, false
		}
	}
	return VisitSlot{Start: s, Holds: all}, true
}
