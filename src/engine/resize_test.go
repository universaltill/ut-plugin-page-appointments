package engine

import (
	"errors"
	"testing"
	"time"
)

// Per-booking length (owner 2026-12-16: "depending on the service it should
// block the time, they can change it and customise it"). Values are named in
// each case: the person works 09:00-17:00 on Wednesday 2026-01-14 (GMT, so
// London wall clock == UTC).

func TestResizedChangesOnlyTheServiceTime(t *testing.T) {
	// a 0.4 row: 30 min + 10 min buffer at 10:00 -> 45 min keeps the buffer
	a := appt("a1", "p1", Booked, jan14(t, 10, 0), 30, 10)
	a.Lines = []Line{{SKU: "s", Qty: 1, DurationMin: 30, BufferMin: 10}}
	got, err := Resized(a, 45)
	if err != nil {
		t.Fatal(err)
	}
	if want := jan14(t, 10, 45); !got.End.Equal(want) || got.BufferMin != 10 {
		t.Fatalf("end %v buffer %d, want %v buffer 10", got.End, got.BufferMin, want)
	}
	if got.Lines[0].DurationMin != 45 || got.Lines[0].BufferMin != 10 {
		t.Fatalf("line %+v, want 45 + 10", got.Lines[0])
	}
	if a.Lines[0].DurationMin != 30 || !a.End.Equal(jan14(t, 10, 30)) {
		t.Fatal("Resized changed its input")
	}
}

func TestResizedV2PutsTheChangeOnTheLastServicePart(t *testing.T) {
	// colour: 30 active + 30 processing + 15 finish + 10 buffer = 75 + 10
	segs := []Segment{seg(SegmentActive, 30), seg(SegmentProcessing, 30), seg(SegmentActive, 15), seg(SegmentBuffer, 10)}
	p, room := person("p1"), place("r1", ResourceRoom)
	a := booked(t, "a1", jan14(t, 10, 0), segs, p, room)
	a.Lines = []Line{{SKU: "v", Qty: 1, DurationMin: 75, Segments: segs}}
	got, err := Resized(a, 90) // finish 15 -> 30
	if err != nil {
		t.Fatal(err)
	}
	want := []Segment{seg(SegmentActive, 30), seg(SegmentProcessing, 30), seg(SegmentActive, 30), seg(SegmentBuffer, 10)}
	for i, s := range got.Lines[0].Segments {
		if s != want[i] {
			t.Fatalf("segments %v, want %v", got.Lines[0].Segments, want)
		}
	}
	if !got.End.Equal(jan14(t, 11, 30)) || got.BufferMin != 10 || got.Lines[0].DurationMin != 90 {
		t.Fatalf("end %v buffer %d dur %d, want 11:30, 10, 90", got.End, got.BufferMin, got.Lines[0].DurationMin)
	}
	// holds planned again on the same resources: the person's finish now
	// runs 11:00-11:30, the room is held 10:00-11:40 (buffer included)
	var personFinish, roomEnd time.Time
	for _, h := range got.Holds {
		if h.ResourceID == "p1" && h.Segment == SegmentActive && h.Start.Equal(jan14(t, 11, 0)) {
			personFinish = h.End
		}
		if h.ResourceID == "r1" && h.End.After(roomEnd) {
			roomEnd = h.End
		}
	}
	if !personFinish.Equal(jan14(t, 11, 30)) || !roomEnd.Equal(jan14(t, 11, 40)) {
		t.Fatalf("person finish ends %v, room ends %v; want 11:30 and 11:40 (%+v)", personFinish, roomEnd, got.Holds)
	}
	// shorter than the parts before the last one: refused
	if _, err := Resized(a, 60); !errors.Is(err, ErrInvalid) {
		t.Fatalf("60 min (finish 0): err %v, want ErrInvalid", err)
	}
}

func TestResizedRefusesWhatCannotChange(t *testing.T) {
	a := appt("a1", "p1", Completed, jan14(t, 10, 0), 30, 0)
	a.Lines = []Line{{SKU: "s", Qty: 1, DurationMin: 30}}
	if _, err := Resized(a, 45); !errors.Is(err, ErrTransitionNotAllowed) {
		t.Fatalf("completed: err %v, want ErrTransitionNotAllowed", err)
	}
	a.State = Booked
	for _, n := range []int{0, -5, MaxVisitMin + 5} {
		if _, err := Resized(a, n); !errors.Is(err, ErrInvalid) {
			t.Fatalf("%d min: err %v, want ErrInvalid", n, err)
		}
	}
	a.Lines = append(a.Lines, Line{SKU: "t", Qty: 1, DurationMin: 15})
	if _, err := Resized(a, 45); !errors.Is(err, ErrInvalid) {
		t.Fatalf("two lines: err %v, want ErrInvalid", err)
	}
}

func TestLongestVisitStopsAtTheNextBooking(t *testing.T) {
	loc := london(t)
	p := person("p1")
	a := appt("a1", "p1", Booked, jan14(t, 13, 30), 30, 10) // 13:30-14:00 + 10 buffer
	a.Lines = []Line{{SKU: "s", Qty: 1, DurationMin: 30, BufferMin: 10}}
	next := appt("b1", "p1", Booked, jan14(t, 14, 30), 30, 0)
	lim := LongestVisit(loc, a, []Resource{p}, []Appointment{a, next}, 5)
	// the buffer must end by 14:30, so the service ends by 14:20: 50 min
	if lim.MaxMin != 50 || lim.Kind != LimitBooking || !lim.At.Equal(jan14(t, 14, 30)) {
		t.Fatalf("limit %+v, want 50 min, booking at 14:30", lim)
	}
	// a cancelled or superseded row frees its time
	next.State = CancelledByShop
	lim = LongestVisit(loc, a, []Resource{p}, []Appointment{a, next}, 5)
	if lim.Kind != LimitClosing || !lim.At.Equal(jan14(t, 17, 0)) || lim.MaxMin != 210 {
		t.Fatalf("limit %+v, want closing at 17:00 and 210 min (13:30-17:00)", lim)
	}
}

func TestLongestVisitStopsAtABreakOrTimeOff(t *testing.T) {
	loc := london(t)
	p := person("p1")
	p.Breaks = map[time.Weekday][]Window{time.Wednesday: {{StartMin: 13 * 60, EndMin: 13*60 + 30}}}
	a := appt("a1", "p1", Booked, jan14(t, 12, 0), 30, 0)
	a.Lines = []Line{{SKU: "s", Qty: 1, DurationMin: 30}}
	lim := LongestVisit(loc, a, []Resource{p}, []Appointment{a}, 5)
	if lim.MaxMin != 60 || lim.Kind != LimitBreak || !lim.At.Equal(jan14(t, 13, 0)) {
		t.Fatalf("limit %+v, want 60 min, break at 13:00", lim)
	}
	p.Breaks = nil
	p.TimeOff = []TimeOff{{From: jan14(t, 15, 0), To: jan14(t, 16, 0)}}
	lim = LongestVisit(loc, a, []Resource{p}, []Appointment{a}, 5)
	if lim.MaxMin != 180 || lim.Kind != LimitTimeOff || !lim.At.Equal(jan14(t, 15, 0)) {
		t.Fatalf("limit %+v, want 180 min, time off at 15:00", lim)
	}
}

func TestLongestVisitV2RoomBusyAndPersonFreeInGap(t *testing.T) {
	loc := london(t)
	// 30 active + 30 processing + 15 finish at 10:00 in room r1; another
	// visit holds the room from 11:30: the finish can grow to 11:30 (60+30)
	segs := []Segment{seg(SegmentActive, 30), seg(SegmentProcessing, 30), seg(SegmentActive, 15)}
	p, room := person("p1"), place("r1", ResourceRoom)
	a := booked(t, "a1", jan14(t, 10, 0), segs, p, room)
	a.Lines = []Line{{SKU: "v", Qty: 1, DurationMin: 75, Segments: segs}}
	other := booked(t, "b1", jan14(t, 11, 30), []Segment{seg(SegmentActive, 30)}, person("p2"), room)
	// a third visit with the same person during the processing gap is fine
	gap := booked(t, "c1", jan14(t, 10, 30), []Segment{seg(SegmentActive, 30)}, p)
	lim := LongestVisit(loc, a, []Resource{p, room}, []Appointment{a, other, gap}, 5)
	if lim.MaxMin != 90 || lim.Kind != LimitBooking || !lim.At.Equal(jan14(t, 11, 30)) {
		t.Fatalf("limit %+v, want 90 min, booking at 11:30", lim)
	}
}

// Who does a service (owner 2026-12-16: "not everyone can do all the
// services"): a 0.4 service by All / ResourceIDs, an engine-v2 one by its
// person requirement's ids (none: every person).
func TestDoneBy(t *testing.T) {
	cases := []struct {
		s    Service
		id   string
		want bool
	}{
		{Service{All: true}, "p1", true},
		{Service{ResourceIDs: []string{"p1"}}, "p1", true},
		{Service{ResourceIDs: []string{"p1"}}, "p2", false},
		{Service{}, "p1", false},
		{Service{Requires: []Requirement{{Kind: ResourcePractitioner}}}, "p2", true},
		{Service{Requires: []Requirement{{Kind: ResourcePractitioner, ResourceIDs: []string{"p1"}}, {Kind: ResourceRoom}}}, "p2", false},
		{Service{Requires: []Requirement{{Kind: ResourceStaff, ResourceIDs: []string{"p1"}}}}, "p1", true},
		{Service{Requires: []Requirement{{Kind: ResourceRoom}}}, "p1", false},
	}
	for i, c := range cases {
		if got := DoneBy(c.s, c.id); got != c.want {
			t.Errorf("case %d: DoneBy(%s) = %v, want %v", i, c.id, got, c.want)
		}
	}
}
