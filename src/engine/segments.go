package engine

import (
	"sort"
	"time"
)

// Resource kinds (ut-docs#8341). The names are vertical-neutral; what a
// shop calls them is a label pack's job, never the engine's. ResourceStaff is
// the 0.4 name and behaves as a practitioner.
const (
	ResourcePractitioner = "practitioner"
	ResourceStaff        = "staff"
	ResourceRoom         = "room"
	ResourceChair        = "chair"
	ResourceEquipment    = "equipment"
)

// isPerson reports whether a resource kind is a person, who is free while a
// processing segment runs (the person served, room and chair stay held).
func isPerson(kind string) bool { return kind == ResourcePractitioner || kind == ResourceStaff }

// IsPerson is the kind rule for screens: only a practitioner (or the 0.4
// staff kind) is "who" serves. A chair, room, piece of equipment or any other
// kind is a place or a thing, never "who" (hand test 2026-12-16).
func IsPerson(kind string) bool { return isPerson(kind) }

// LedByPerson reports whether a person can lead a visit of the service: a
// 0.4 service (no requirements) is led by whoever is chosen; an engine-v2
// service must name a person among its requirements. A service that needs
// only places can never be booked from a person's calendar.
func LedByPerson(s Service) bool {
	if len(s.Requires) == 0 {
		return true
	}
	for _, q := range s.Requires {
		if isPerson(q.Kind) {
			return true
		}
	}
	return false
}

// kindRank orders requirement kinds: people first (they lead a slot), then
// rooms, chairs, equipment, then anything else.
func kindRank(kind string) int {
	switch kind {
	case ResourcePractitioner, ResourceStaff:
		return 0
	case ResourceRoom:
		return 1
	case ResourceChair:
		return 2
	case ResourceEquipment:
		return 3
	}
	return 4
}

// ConflictReason is the stable wire reason for a refused write whose clash
// is on a resource of this kind ("room_busy"). A 0.4 row, whose holds carry
// no kind, gives the v1 reason "conflict".
func ConflictReason(kind string) string {
	switch kind {
	case ResourcePractitioner, ResourceStaff:
		return "practitioner_busy"
	case ResourceRoom:
		return "room_busy"
	case ResourceChair:
		return "chair_busy"
	case ResourceEquipment:
		return "equipment_busy"
	}
	return "conflict"
}

// SegmentKind is one part of a service's timing.
type SegmentKind string

// Segment kinds: active (everyone held), processing (practitioners free, the
// person served and the place still held, e.g. a product taking effect),
// buffer (cleanup after;
// held, but may run past closing like the 0.4 buffer).
const (
	SegmentActive     SegmentKind = "active"
	SegmentProcessing SegmentKind = "processing"
	SegmentBuffer     SegmentKind = "buffer"
)

// Segment is a run of minutes of one kind.
type Segment struct {
	Kind SegmentKind `json:"kind"`
	Min  int         `json:"min"`
}

// MaxVisitMin bounds a visit's total length (a visit never spans two days).
const MaxVisitMin = 1440

func validSegments(segs []Segment) bool {
	if len(segs) == 0 || segs[0].Kind != SegmentActive {
		return false
	}
	total := 0
	for _, s := range segs {
		switch s.Kind {
		case SegmentActive, SegmentProcessing, SegmentBuffer:
		default:
			return false
		}
		if s.Min <= 0 {
			return false
		}
		total += s.Min
	}
	return total <= MaxVisitMin
}

// ServiceSegments resolves a service's timing. Precedence: the shop's own
// Segments; else one active segment of the catalogue item duration (#8298);
// else the 0.4 DurationMin. Outside own segments, BufferMin follows as a
// buffer segment. ErrInvalid when nothing gives a valid timing.
func ServiceSegments(s Service) ([]Segment, error) {
	if len(s.Segments) > 0 {
		if !validSegments(s.Segments) {
			return nil, ErrInvalid
		}
		return append([]Segment(nil), s.Segments...), nil
	}
	d := s.DurationMin
	if s.CatalogueDurationMin > 0 {
		d = s.CatalogueDurationMin
	}
	out := []Segment{{SegmentActive, d}}
	if s.BufferMin > 0 {
		out = append(out, Segment{SegmentBuffer, s.BufferMin})
	}
	if s.BufferMin < 0 || !validSegments(out) {
		return nil, ErrInvalid
	}
	return out, nil
}

// TypedService applies an appointment type's default duration (ut-docs#8342)
// to a service that has no own segments: the type's duration beats the
// catalogue and the 0.4 duration. A type without a duration changes nothing.
func TypedService(s Service, t AppointmentType) Service {
	if t.DurationMin > 0 && len(s.Segments) == 0 {
		s.DurationMin, s.CatalogueDurationMin = t.DurationMin, 0
	}
	return s
}

// lineSegments is a line's timing: its snapshot, or the 0.4 shape (only the
// last line's buffer counts, appointment-v1 section 1).
func lineSegments(l Line, last bool) []Segment {
	if len(l.Segments) > 0 {
		return l.Segments
	}
	out := []Segment{{SegmentActive, l.DurationMin}}
	if last && l.BufferMin > 0 {
		out = append(out, Segment{SegmentBuffer, l.BufferMin})
	}
	return out
}

// visitSegments joins the lines' timing in order.
func visitSegments(lines []Line) ([]Segment, error) {
	var out []Segment
	for i, l := range lines {
		if l.BufferMin < 0 {
			return nil, ErrInvalid
		}
		out = append(out, lineSegments(l, i == len(lines)-1)...)
	}
	if !validSegments(out) {
		return nil, ErrInvalid
	}
	return out, nil
}

// VisitShape gives the 0.4 fields of a visit: End is start plus every
// segment but the trailing buffer ones, BufferMin the trailing buffer.
func VisitShape(start time.Time, segs []Segment) (end time.Time, bufferMin int) {
	total := 0
	for _, s := range segs {
		total += s.Min
	}
	for i := len(segs) - 1; i >= 0 && segs[i].Kind == SegmentBuffer; i-- {
		bufferMin += segs[i].Min
	}
	return start.Add(minutes(total - bufferMin)), bufferMin
}

// Hold is one resource held for one segment, half-open [Start, End) UTC.
type Hold struct {
	ResourceID string      `json:"resource_id"`
	Kind       string      `json:"kind,omitempty"`
	Segment    SegmentKind `json:"segment"`
	Start      time.Time   `json:"start"`
	End        time.Time   `json:"end"`
}

// PlanHolds lays segs from start over the resources: a person is not held
// during processing; every other kind is held throughout. Output order:
// resources as given, then time.
func PlanHolds(start time.Time, segs []Segment, rs []Resource) []Hold {
	var out []Hold
	for _, r := range rs {
		at := start
		for _, s := range segs {
			end := at.Add(minutes(s.Min))
			if !(s.Kind == SegmentProcessing && isPerson(r.Kind)) {
				out = append(out, Hold{ResourceID: r.ID, Kind: r.Kind, Segment: s.Kind, Start: at, End: end})
			}
			at = end
		}
	}
	return out
}

// HoldsOf is what an appointment occupies, for every reader: its Holds, or
// for a 0.4 row its resource over [Start, End) active plus the buffer.
func HoldsOf(a Appointment) []Hold {
	if len(a.Holds) > 0 {
		return a.Holds
	}
	out := []Hold{{ResourceID: a.ResourceID, Segment: SegmentActive, Start: a.Start, End: a.End}}
	if a.BufferMin > 0 {
		out = append(out, Hold{ResourceID: a.ResourceID, Segment: SegmentBuffer, Start: a.End, End: a.holdEnd()})
	}
	return out
}

// HoldsResource reports whether the appointment holds the resource at any
// time (a room's column lists the visits that use the room).
func HoldsResource(a Appointment, resourceID string) bool {
	for _, h := range HoldsOf(a) {
		if h.ResourceID == resourceID {
			return true
		}
	}
	return false
}

// Overlap reports whether two appointments share a resource at any instant,
// whatever their states (callers filter on State.Holds).
func Overlap(a, b Appointment) bool {
	for _, x := range HoldsOf(a) {
		for _, y := range HoldsOf(b) {
			if x.ResourceID == y.ResourceID && overlaps(x.Start, x.End, y.Start, y.End) {
				return true
			}
		}
	}
	return false
}

// ProcessingSpans lists the distinct processing intervals of a visit, sorted
// (the calendar shows them as "processing, practitioner free").
func ProcessingSpans(a Appointment) [][2]time.Time {
	seen := map[[2]int64]bool{}
	var out [][2]time.Time
	for _, h := range HoldsOf(a) {
		k := [2]int64{h.Start.UnixNano(), h.End.UnixNano()}
		if h.Segment == SegmentProcessing && !seen[k] {
			seen[k] = true
			out = append(out, [2]time.Time{h.Start, h.End})
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i][0].Before(out[j][0]) })
	return out
}

// DoneBy reports whether the person id does the service (who does what,
// owner 2026-12-16): a 0.4 service by All or its ResourceIDs; an engine-v2
// service by its person requirement's ids (none listed: every person). A
// service that needs no person is done by no one.
func DoneBy(s Service, id string) bool {
	if len(s.Requires) == 0 {
		if s.All {
			return true
		}
		for _, r := range s.ResourceIDs {
			if r == id {
				return true
			}
		}
		return false
	}
	for _, q := range s.Requires {
		if !isPerson(q.Kind) {
			continue
		}
		if len(q.ResourceIDs) == 0 {
			return true
		}
		for _, r := range q.ResourceIDs {
			if r == id {
				return true
			}
		}
		return false
	}
	return false
}
