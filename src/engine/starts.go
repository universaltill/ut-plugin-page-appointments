package engine

import "time"

// StartSearch answers only "at which times can this person start any of these
// services": the free slots of the calendar grid. It decides exactly as
// VisitAvailability does for staff (a property test holds the two equal), but
// lays out the day once for every person and service and builds no holds. The
// grid asks for each person, day and service, and doing that with
// VisitAvailability was a large part of a week view (ut-docs#8351).
type StartSearch struct {
	loc  *time.Location
	day  Date
	p    Policy
	now  int64
	busy map[string][]nano
	wins map[string][]nano
	done map[string][][]part // plans searched, by lead
}

// nano is a half-open interval in Unix nanoseconds, part a hold of a visit as
// the distance from its start.
type nano struct{ from, to int64 }

type part struct {
	nano
	buffer bool
}

func (a nano) meets(b nano) bool { return a.from < b.to && b.from < a.to }

// Visits are the visits that hold time, laid out once for all days of a view.
type Visits []laidVisit

type laidVisit struct {
	nano  // the lead's time, buffer included
	holds []laidHold
}

type laidHold struct {
	nano
	resource string
}

// LayVisits lays out the visits that are current and hold their time.
func LayVisits(existing []Appointment) Visits {
	out := make(Visits, 0, len(existing))
	for _, a := range Current(existing) {
		if !a.State.Holds() {
			continue
		}
		hs := HoldsOf(a)
		v := laidVisit{nano{a.Start.UnixNano(), a.holdEnd().UnixNano()}, make([]laidHold, len(hs))}
		for i, h := range hs {
			v.holds[i] = laidHold{nano{h.Start.UnixNano(), h.End.UnixNano()}, h.ResourceID}
		}
		out = append(out, v)
	}
	return out
}

// NewStartSearch lays out day with the visits that meet [from, to), its span.
func NewStartSearch(loc *time.Location, day Date, vs Visits, from, to time.Time, p Policy, now time.Time) *StartSearch {
	d := &StartSearch{loc: loc, day: day, p: p, now: now.UnixNano(), busy: map[string][]nano{}, wins: map[string][]nano{}, done: map[string][][]part{}}
	span := nano{from.UnixNano(), to.UnixNano()}
	for _, v := range vs {
		if !v.meets(span) {
			continue
		}
		for _, h := range v.holds {
			d.busy[h.resource] = append(d.busy[h.resource], h.nano)
		}
	}
	return d
}

// StartRequest is a visit to search for, worked out once for every person and
// day.
type StartRequest struct {
	services []Service
	segs     []Segment
	err      error
	plans    map[string][]part // by kind of resource
}

// NewStartRequest prepares rq. An error in it is Add's.
func NewStartRequest(rq Request) *StartRequest {
	q := &StartRequest{services: rq.Services, plans: map[string][]part{}}
	if _, _, q.err = rq.shape(); q.err == nil {
		q.segs, q.err = visitSegments(rq.Lines)
	}
	return q
}

func (q *StartRequest) plan(kind string) []part {
	ps, ok := q.plans[kind]
	if !ok {
		ps = plan(q.segs, kind)
		q.plans[kind] = ps
	}
	return ps
}

func (d *StartSearch) windows(r Resource) []nano {
	ws, ok := d.wins[r.ID]
	if !ok {
		for _, w := range windowsOn(d.loc, d.day, r) {
			ws = append(ws, nano{w.start.UnixNano(), w.end.UnixNano()})
		}
		d.wins[r.ID] = ws
	}
	return ws
}

// plan is PlanHolds for one resource, relative to the start.
func plan(segs []Segment, kind string) []part {
	out := make([]part, 0, len(segs))
	at := int64(0)
	for _, s := range segs {
		end := at + int64(minutes(s.Min))
		if s.Kind != SegmentProcessing || !isPerson(kind) {
			out = append(out, part{nano{at, end}, s.Kind == SegmentBuffer})
		}
		at = end
	}
	return out
}

// clash is fits for a plan starting at s: 0 when r is free, else a later
// start, before which every start clashes too (with the same visit).
func (d *StartSearch) clash(r *Resource, wins, busy []nano, ps []part, s int64) int64 {
	for _, x := range ps {
		h := nano{s + x.from, s + x.to}
		if !x.buffer {
			in := false
			for _, w := range wins {
				if w.from <= h.from && h.to <= w.to {
					in = true
					break
				}
			}
			if !in {
				return s + 1
			}
			for _, o := range r.TimeOff {
				if h.meets(nano{o.From.UnixNano(), o.To.UnixNano()}) {
					return s + 1
				}
			}
		}
		for _, b := range busy {
			if h.from < b.to && b.from < h.to {
				return b.to - x.from
			}
		}
	}
	return 0
}

func (d *StartSearch) searched(leadID string, ps []part) bool {
	for _, o := range d.done[leadID] {
		same := len(o) == len(ps)
		for i := 0; same && i < len(o); i++ {
			same = o[i] == ps[i]
		}
		if same {
			return true
		}
	}
	return false
}

// needs is visitNeeds, cut short for the common visit: one service that asks
// for no kinds needs one resource, and only leadID is of interest.
func (d *StartSearch) needs(svcs []Service, resources []Resource, leadID string) ([]need, error) {
	if len(svcs) != 1 || len(svcs[0].Requires) > 0 {
		return visitNeeds(svcs, resources)
	}
	n := need{}
	for i, r := range resources {
		if r.ID == leadID && r.Active && DoneBy(svcs[0], leadID) {
			n.cands = resources[i : i+1]
		}
	}
	return []need{n}, nil
}

// Add puts into starts (Unix seconds) every start at which leadID can lead rq
// with resources. The errors are VisitAvailability's.
func (d *StartSearch) Add(starts map[int64]bool, leadID string, resources []Resource, rq *StartRequest) error {
	if err := d.p.Validate(); err != nil {
		return err
	}
	if rq.err != nil {
		return rq.err
	}
	needs, err := d.needs(rq.services, resources, leadID)
	if err != nil {
		return err
	}
	for _, n := range needs {
		if len(n.cands) == 0 {
			return nil
		}
	}
	step := int64(minutes(d.p.SlotStepMin))
	for _, lead := range needs[0].cands {
		if lead.ID != leadID {
			continue
		}
		ps := rq.plan(lead.Kind)
		if len(needs) == 1 {
			// another service with the same timing has the same starts
			if d.searched(leadID, ps) {
				continue
			}
			d.done[leadID] = append(d.done[leadID], ps)
		}
		wins, busy := d.windows(lead), d.busy[lead.ID]
		for _, w := range wins {
			s := w.from
			if s < d.now {
				s += (d.now - s + step - 1) / step * step
			}
			for s < w.to {
				if later := d.clash(&lead, wins, busy, ps, s); later > s {
					s += (later - s + step - 1) / step * step
					continue
				}
				if d.rest(leadID, rq, needs[1:], s) {
					starts[s/int64(time.Second)] = true
				}
				s += step
			}
		}
	}
	return nil
}

// rest reports whether each further requirement finds a free resource, chosen
// as assign chooses it.
func (d *StartSearch) rest(leadID string, rq *StartRequest, needs []need, s int64) bool {
	if len(needs) == 0 {
		return true
	}
	used := map[string]bool{leadID: true}
	for _, n := range needs {
		placed := false
		for _, r := range n.cands {
			if !used[r.ID] && d.clash(&r, d.windows(r), d.busy[r.ID], rq.plan(r.Kind), s) == 0 {
				used[r.ID], placed = true, true
				break
			}
		}
		if !placed {
			return false
		}
	}
	return true
}
