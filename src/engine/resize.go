package engine

import (
	"time"
)

// Per-booking length (owner 2026-12-16: a booking's time follows its
// service, and the desk can change it for one booking). The length is the
// service time: every segment but the trailing buffer, which never changes.
// A service's own length is read once, when a visit is booked (the line keeps
// its snapshot), so changing a service never moves existing bookings.

// What stops a visit from being longer (LengthLimit.Kind).
const (
	LimitBooking = "booking"  // another visit holds a resource from At
	LimitBreak   = "break"    // a break starts at At
	LimitClosing = "closing"  // the working hours end at At
	LimitTimeOff = "time_off" // time off starts at At
	LimitMax     = "max"      // MaxVisitMin
)

// LengthLimit is the longest service time a visit can have at its start.
// MaxMin is 0 when not even the shortest length fits (the visit already
// clashes); Kind and At say what stops a longer one.
type LengthLimit struct {
	MaxMin int
	Kind   string
	At     time.Time
}

// resizable states: the same as a move (Supersede).
func resizable(s State) bool { return s == Booked || s == Confirmed || s == CheckedIn }

// Resized returns a copy of a (same id; the caller gives the replacement
// row its own id and SupersedesID, as for a move) whose service time is
// lenMin. The change goes to the last non-buffer segment of its one line; the
// holds are planned again on the same resources from the same start.
// ErrTransitionNotAllowed: the state cannot change (as Supersede).
// ErrInvalid: not one line, a length out of 1..MaxVisitMin, or shorter than
// the parts before the last one.
func Resized(a Appointment, lenMin int) (Appointment, error) {
	if !resizable(a.State) {
		return Appointment{}, ErrTransitionNotAllowed
	}
	if len(a.Lines) != 1 || lenMin <= 0 || lenMin > MaxVisitMin {
		return Appointment{}, ErrInvalid
	}
	l := a.Lines[0]
	segs := append([]Segment(nil), lineSegments(l, true)...)
	last, cur := -1, 0
	for i, s := range segs {
		if s.Kind != SegmentBuffer {
			last, cur = i, cur+s.Min
		}
	}
	if last < 0 {
		return Appointment{}, ErrInvalid
	}
	segs[last].Min += lenMin - cur
	if !validSegments(segs) {
		return Appointment{}, ErrInvalid
	}
	n := a
	nl := l
	nl.DurationMin = lenMin
	if len(l.Segments) > 0 {
		nl.Segments = segs
	}
	n.Lines = []Line{nl}
	n.End, n.BufferMin = VisitShape(a.Start, segs)
	if len(a.Holds) > 0 {
		var rs []Resource
		seen := map[string]bool{}
		for _, h := range a.Holds {
			if !seen[h.ResourceID] {
				seen[h.ResourceID] = true
				rs = append(rs, Resource{ID: h.ResourceID, Kind: h.Kind})
			}
		}
		n.Holds = PlanHolds(a.Start, segs, rs)
	}
	return n, nil
}

// LongestVisit finds the longest service time, in steps of stepMin, that a
// visit can have at its own start: every hold inside its resource's working
// windows of that day (the buffer may run past closing) and off time off, and
// no hold over another visit's (existing, a itself and released rows left
// out). resources are the visit's resources with their hours; a resource the
// visit holds that is not given is only checked against other visits.
func LongestVisit(loc *time.Location, a Appointment, resources []Resource, existing []Appointment, stepMin int) LengthLimit {
	if stepMin <= 0 {
		stepMin = 5
	}
	day := civilDate(loc, a.Start)
	byID := map[string]Resource{}
	for _, r := range resources {
		byID[r.ID] = r
	}
	busy := map[string][]span{}
	for _, o := range holdable(existing, a.ID) {
		if o.ID == a.ID || o.ID == a.SupersedesID || !o.State.Holds() {
			continue
		}
		for _, h := range HoldsOf(o) {
			busy[h.ResourceID] = append(busy[h.ResourceID], span{h.Start, h.End})
		}
	}
	wins := map[string][]span{}
	for id, r := range byID {
		wins[id] = windowsOn(loc, day, r)
	}
	out := LengthLimit{Kind: LimitMax}
	for n := stepMin; n <= MaxVisitMin; n += stepMin {
		c, err := Resized(a, n)
		if err != nil {
			continue // shorter than the parts before the last one
		}
		kind, at, ok := lengthFits(loc, day, c, byID, wins, busy)
		if !ok {
			out.Kind, out.At = kind, at
			return out
		}
		out.MaxMin = n
	}
	return out
}

// lengthFits checks c's holds; when one does not fit it names the first
// obstacle after the visit's start.
func lengthFits(loc *time.Location, day Date, c Appointment, byID map[string]Resource, wins, busy map[string][]span) (string, time.Time, bool) {
	kind, at, ok := "", time.Time{}, true
	worse := func(k string, t time.Time) {
		if ok || t.Before(at) {
			kind, at, ok = k, t, false
		}
	}
	for _, h := range HoldsOf(c) {
		for _, b := range busy[h.ResourceID] {
			if overlaps(h.Start, h.End, b.start, b.end) {
				t := b.start
				if t.Before(c.Start) {
					t = c.Start
				}
				worse(LimitBooking, t)
			}
		}
		r, known := byID[h.ResourceID]
		if !known || h.Segment == SegmentBuffer {
			continue
		}
		for _, to := range r.TimeOff {
			if overlaps(h.Start, h.End, to.From, to.To) {
				worse(LimitTimeOff, to.From)
			}
		}
		in := false
		var end time.Time
		for _, w := range wins[h.ResourceID] {
			if !h.Start.Before(w.start) && h.Start.Before(w.end) {
				end = w.end
				in = !h.End.After(w.end)
			}
		}
		if !in {
			if end.IsZero() {
				end = h.Start
			}
			worse(windowEndKind(loc, day, r, end), end)
		}
	}
	return kind, at, ok
}

// windowEndKind says whether a working window ending at end ends for a break
// (a break of that weekday starts there) or because the day's hours end.
func windowEndKind(loc *time.Location, day Date, r Resource, end time.Time) string {
	l := end.In(loc)
	m := l.Hour()*60 + l.Minute()
	for _, b := range r.Breaks[weekdayOf(day)] {
		if validWindow(b) && b.StartMin == m {
			return LimitBreak
		}
	}
	return LimitClosing
}
