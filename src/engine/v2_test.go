package engine

import (
	"errors"
	"reflect"
	"testing"
	"time"
)

// Engine v2 (ut-docs#8341): service segments, several resources per visit,
// breaks and rotating weeks. Values are named in each case so a reader can
// check them by hand.

func seg(k SegmentKind, m int) Segment { return Segment{Kind: k, Min: m} }

func person(id string) Resource {
	r := res(id, 9*60, 17*60)
	r.Kind = ResourcePractitioner
	return r
}

func place(id, kind string) Resource {
	r := res(id, 9*60, 17*60)
	r.Kind = kind
	return r
}

// visitReq is a one-service request whose service needs the given kinds and
// is timed by segs.
func visitReq(segs []Segment, kinds ...string) Request {
	s := Service{SKU: "v", Active: true, All: true, Segments: segs}
	for _, k := range kinds {
		s.Requires = append(s.Requires, Requirement{Kind: k})
	}
	total := 0
	for _, x := range segs {
		if x.Kind != SegmentBuffer {
			total += x.Min
		}
	}
	l := Line{SKU: "v", Name: "V", Qty: 1, Amount: 1000, DurationMin: total, Segments: segs}
	return Request{Services: []Service{s}, Lines: []Line{l}}
}

// booked plans a visit at start on the given resources and returns it as a
// stored appointment.
func booked(t *testing.T, id string, start time.Time, segs []Segment, rs ...Resource) Appointment {
	t.Helper()
	hs := PlanHolds(start, segs, rs)
	end, buf := VisitShape(start, segs)
	return Appointment{ID: id, ResourceID: rs[0].ID, Source: "own", State: Booked,
		Start: start, End: end, BufferMin: buf, Holds: hs}
}

func starts(ss []VisitSlot, lead string) []string {
	var out []string
	for _, s := range ss {
		if s.Holds[0].ResourceID == lead {
			out = append(out, s.Start.Format("15:04"))
		}
	}
	return out
}

func contains(xs []string, x string) bool {
	for _, v := range xs {
		if v == x {
			return true
		}
	}
	return false
}

func TestServiceSegments(t *testing.T) {
	colour := []Segment{seg(SegmentActive, 30), seg(SegmentProcessing, 30), seg(SegmentActive, 15)}
	cases := []struct {
		name string
		svc  Service
		want []Segment
		err  error
	}{
		{"v1 duration and buffer", Service{DurationMin: 30, BufferMin: 5},
			[]Segment{seg(SegmentActive, 30), seg(SegmentBuffer, 5)}, nil},
		{"catalogue duration (#8298) beats the v1 duration", Service{DurationMin: 30, CatalogueDurationMin: 45},
			[]Segment{seg(SegmentActive, 45)}, nil},
		{"catalogue duration keeps the plugin buffer", Service{DurationMin: 30, BufferMin: 10, CatalogueDurationMin: 45},
			[]Segment{seg(SegmentActive, 45), seg(SegmentBuffer, 10)}, nil},
		{"own segments beat the catalogue", Service{DurationMin: 30, CatalogueDurationMin: 45, Segments: colour}, colour, nil},
		{"no duration at all", Service{}, nil, ErrInvalid},
		{"zero-length segment", Service{Segments: []Segment{seg(SegmentActive, 0)}}, nil, ErrInvalid},
		{"starts with processing", Service{Segments: []Segment{seg(SegmentProcessing, 10), seg(SegmentActive, 10)}}, nil, ErrInvalid},
		{"unknown segment kind", Service{Segments: []Segment{seg(SegmentActive, 10), seg("nap", 10)}}, nil, ErrInvalid},
		{"longer than a day", Service{Segments: []Segment{seg(SegmentActive, 1441)}}, nil, ErrInvalid},
	}
	for _, c := range cases {
		got, err := ServiceSegments(c.svc)
		if !errors.Is(err, c.err) || !reflect.DeepEqual(got, c.want) {
			t.Errorf("%s: got %v, %v want %v, %v", c.name, got, err, c.want, c.err)
		}
	}
}

func TestTypedService_TypeDurationIsTheDefault(t *testing.T) {
	emergency := AppointmentType{Code: "emergency", DurationMin: 20}
	got, _ := ServiceSegments(TypedService(Service{DurationMin: 30, CatalogueDurationMin: 45}, emergency))
	if !reflect.DeepEqual(got, []Segment{seg(SegmentActive, 20)}) {
		t.Fatalf("type duration: %v", got)
	}
	own := []Segment{seg(SegmentActive, 40)}
	got, _ = ServiceSegments(TypedService(Service{Segments: own}, emergency))
	if !reflect.DeepEqual(got, own) {
		t.Fatalf("own segments must win over the type: %v", got)
	}
	got, _ = ServiceSegments(TypedService(Service{DurationMin: 30}, AppointmentType{Code: "repeat"}))
	if !reflect.DeepEqual(got, []Segment{seg(SegmentActive, 30)}) {
		t.Fatalf("type without duration: %v", got)
	}
}

func TestPlanHolds_PractitionerFreeWhileProcessing(t *testing.T) {
	segs := []Segment{seg(SegmentActive, 30), seg(SegmentProcessing, 30), seg(SegmentActive, 15), seg(SegmentBuffer, 10)}
	p1, c1 := person("p1"), place("c1", ResourceChair)
	start := jan14(t, 10, 0)
	hs := PlanHolds(start, segs, []Resource{p1, c1})
	type h struct{ r, seg, s, e string }
	var got []h
	for _, x := range hs {
		got = append(got, h{x.ResourceID, string(x.Segment), x.Start.Format("15:04"), x.End.Format("15:04")})
	}
	want := []h{
		{"p1", "active", "10:00", "10:30"}, {"p1", "active", "11:00", "11:15"}, {"p1", "buffer", "11:15", "11:25"},
		{"c1", "active", "10:00", "10:30"}, {"c1", "processing", "10:30", "11:00"}, {"c1", "active", "11:00", "11:15"}, {"c1", "buffer", "11:15", "11:25"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("holds\n got %v\nwant %v", got, want)
	}
	end, buf := VisitShape(start, segs)
	if !end.Equal(jan14(t, 11, 15)) || buf != 10 {
		t.Fatalf("shape %v %d", end, buf)
	}
}

func TestHoldsOf_V1RowIsActivePlusBuffer(t *testing.T) {
	a := appt("a", "r1", Booked, jan14(t, 10, 0), 30, 5)
	hs := HoldsOf(a)
	if len(hs) != 2 || hs[0].Segment != SegmentActive || !hs[0].End.Equal(jan14(t, 10, 30)) ||
		hs[1].Segment != SegmentBuffer || !hs[1].End.Equal(jan14(t, 10, 35)) || hs[1].ResourceID != "r1" {
		t.Fatalf("%+v", hs)
	}
	if hs := HoldsOf(appt("b", "r1", Booked, jan14(t, 10, 0), 30, 0)); len(hs) != 1 {
		t.Fatalf("no buffer hold expected: %+v", hs)
	}
}

// AC #8341: a processing gap lets a second client start at minute 30.
func TestVisit_ProcessingGapLetsSecondClientStartAtMinute30(t *testing.T) {
	p1, c1, c2 := person("p1"), place("c1", ResourceChair), place("c2", ResourceChair)
	colour := []Segment{seg(SegmentActive, 30), seg(SegmentProcessing, 30), seg(SegmentActive, 15)}
	ex := []Appointment{booked(t, "colour", jan14(t, 9, 0), colour, p1, c1)}
	cut := visitReq([]Segment{seg(SegmentActive, 30)}, ResourcePractitioner, ResourceChair)
	ss, err := VisitAvailability(london(t), jan14Date, []Resource{p1, c1, c2}, cut, ex, "", SlotRules{}, DefaultPolicy(), jan14(t, 8, 0))
	if err != nil {
		t.Fatal(err)
	}
	got := starts(ss, "p1")
	for _, want := range []string{"09:30", "10:15"} {
		if !contains(got, want) {
			t.Errorf("%s missing from %v", want, got)
		}
	}
	for _, bad := range []string{"09:00", "09:15", "09:45", "10:00"} {
		if contains(got, bad) {
			t.Errorf("%s offered while the practitioner is busy: %v", bad, got)
		}
	}
	for _, s := range ss {
		if s.Start.Equal(jan14(t, 9, 30)) && s.Holds[len(s.Holds)-1].ResourceID != "c2" {
			t.Fatalf("09:30 must take the free chair c2: %+v", s.Holds)
		}
	}
	// The write path agrees: the 09:30 cut on p1 + c2 is not a conflict.
	second := booked(t, "cut", jan14(t, 9, 30), []Segment{seg(SegmentActive, 30)}, p1, c2)
	if _, err := CheckConflict(second, ex, DefaultPolicy(), nil, fakeClock{}, counterIDs("e")); err != nil {
		t.Fatalf("second client refused: %v", err)
	}
}

// AC #8341: two practitioners and one room: the second booking is refused
// with reason room_busy.
func TestVisit_TwoPractitionersOneRoom_RoomBusy(t *testing.T) {
	d1, d2, r1 := person("d1"), person("d2"), place("r1", ResourceRoom)
	exam := []Segment{seg(SegmentActive, 30)}
	first := booked(t, "first", jan14(t, 10, 0), exam, d1, r1)
	second := booked(t, "second", jan14(t, 10, 0), exam, d2, r1)
	res, err := CheckConflict(second, []Appointment{first}, DefaultPolicy(), nil, fakeClock{}, counterIDs("e"))
	if !errors.Is(err, ErrConflict) || !reflect.DeepEqual(res.Reasons, []string{"room_busy"}) ||
		!reflect.DeepEqual(res.ConflictingIDs, []string{"first"}) {
		t.Fatalf("got %+v %v", res, err)
	}
	ss, err := VisitAvailability(london(t), jan14Date, []Resource{d1, d2, r1},
		visitReq(exam, ResourcePractitioner, ResourceRoom), []Appointment{first}, "", SlotRules{}, DefaultPolicy(), jan14(t, 8, 0))
	if err != nil {
		t.Fatal(err)
	}
	if contains(starts(ss, "d2"), "10:00") || !contains(starts(ss, "d2"), "10:30") {
		t.Fatalf("d2 slots %v", starts(ss, "d2"))
	}
}

func TestConflictReason(t *testing.T) {
	cases := map[string]string{ResourcePractitioner: "practitioner_busy", ResourceStaff: "practitioner_busy",
		ResourceRoom: "room_busy", ResourceChair: "chair_busy", ResourceEquipment: "equipment_busy", "": "conflict", "boat": "conflict"}
	for k, want := range cases {
		if got := ConflictReason(k); got != want {
			t.Errorf("%q: %q want %q", k, got, want)
		}
	}
}

func TestCheckConflict_V1RowBlocksV2Candidate(t *testing.T) {
	c1 := place("c1", ResourceChair)
	old := appt("old", "c1", Booked, jan14(t, 10, 0), 30, 0) // a 0.4 row: no holds
	cand := booked(t, "new", jan14(t, 10, 15), []Segment{seg(SegmentActive, 30)}, person("p9"), c1)
	res, err := CheckConflict(cand, []Appointment{old}, DefaultPolicy(), nil, fakeClock{}, counterIDs("e"))
	if !errors.Is(err, ErrConflict) || !reflect.DeepEqual(res.Reasons, []string{"chair_busy"}) {
		t.Fatalf("%+v %v", res, err)
	}
}

func TestCheckConflict_RefusesBadHold(t *testing.T) {
	a := booked(t, "x", jan14(t, 10, 0), []Segment{seg(SegmentActive, 30)}, person("p1"))
	a.Holds[0].End = a.Holds[0].Start
	if _, err := CheckConflict(a, nil, DefaultPolicy(), nil, fakeClock{}, counterIDs("e")); !errors.Is(err, ErrInvalid) {
		t.Fatalf("zero-length hold: %v", err)
	}
	b := booked(t, "y", jan14(t, 10, 0), []Segment{seg(SegmentActive, 30)}, person("p1"))
	b.Holds[0].ResourceID = ""
	if _, err := CheckConflict(b, nil, DefaultPolicy(), nil, fakeClock{}, counterIDs("e")); !errors.Is(err, ErrInvalid) {
		t.Fatalf("hold without resource: %v", err)
	}
}

func TestOverlap(t *testing.T) {
	p1, c1, c2 := person("p1"), place("c1", ResourceChair), place("c2", ResourceChair)
	colour := []Segment{seg(SegmentActive, 30), seg(SegmentProcessing, 30), seg(SegmentActive, 15)}
	a := booked(t, "a", jan14(t, 9, 0), colour, p1, c1)
	if Overlap(a, booked(t, "b", jan14(t, 9, 30), []Segment{seg(SegmentActive, 30)}, p1, c2)) {
		t.Error("gap booking must not overlap")
	}
	if !Overlap(a, booked(t, "c", jan14(t, 9, 30), []Segment{seg(SegmentActive, 30)}, p1, c1)) {
		t.Error("same chair during processing must overlap")
	}
	if !Overlap(a, appt("d", "c1", Booked, jan14(t, 10, 0), 10, 0)) {
		t.Error("v1 row on the chair must overlap")
	}
}

// AC #8341: a break blocks slots.
func TestBreakBlocksSlots(t *testing.T) {
	r := res("r1", 9*60, 17*60)
	r.Breaks = map[time.Weekday][]Window{time.Wednesday: {{StartMin: 12 * 60, EndMin: 13 * 60}}}
	got := hm(avail(t, r, req(30, 0), nil, jan14(t, 8, 0)), time.UTC)
	for _, bad := range []string{"11:45", "12:00", "12:30"} {
		if contains(got, bad) {
			t.Errorf("%s inside the break: %v", bad, got)
		}
	}
	for _, ok := range []string{"11:30", "13:00"} {
		if !contains(got, ok) {
			t.Errorf("%s missing: %v", ok, got)
		}
	}
	if w := WindowsFor(r, jan14Date); !reflect.DeepEqual(w, []Window{{540, 720}, {780, 1020}}) {
		t.Fatalf("windows %v", w)
	}
	// A break that covers the whole window, or none of it.
	r.Breaks[time.Wednesday] = []Window{{StartMin: 8 * 60, EndMin: 18 * 60}}
	if w := WindowsFor(r, jan14Date); len(w) != 0 {
		t.Fatalf("all-day break %v", w)
	}
	r.Breaks[time.Wednesday] = []Window{{StartMin: 20 * 60, EndMin: 21 * 60}, {StartMin: 5, EndMin: 3}}
	if w := WindowsFor(r, jan14Date); !reflect.DeepEqual(w, []Window{{540, 1020}}) {
		t.Fatalf("outside/invalid break %v", w)
	}
}

// AC #8341: week B pattern, and every N weeks.
func TestRota_WeekAB(t *testing.T) {
	weekA := map[time.Weekday][]Window{time.Monday: {{StartMin: 9 * 60, EndMin: 17 * 60}}}
	weekB := map[time.Weekday][]Window{time.Monday: {{StartMin: 13 * 60, EndMin: 17 * 60}}}
	r := Resource{ID: "p1", Kind: ResourcePractitioner, Active: true,
		WorkingHours: hours(0, 60), // ignored when a rota is set
		Rota:         &Rota{Anchor: Date{2026, time.January, 7}, Weeks: []map[time.Weekday][]Window{weekA, weekB}}}
	cases := []struct {
		day  Date
		want []Window
	}{
		{Date{2026, time.January, 5}, []Window{{540, 1020}}},   // Monday of the anchor's week: A
		{Date{2026, time.January, 12}, []Window{{780, 1020}}},  // week B
		{Date{2026, time.January, 19}, []Window{{540, 1020}}},  // A again
		{Date{2025, time.December, 29}, []Window{{780, 1020}}}, // the week before the anchor: B
		{Date{2026, time.January, 13}, nil},                    // Tuesday: off in both weeks
	}
	for _, c := range cases {
		if got := WindowsFor(r, c.day); !reflect.DeepEqual(got, c.want) {
			t.Errorf("%v: %v want %v", c.day, got, c.want)
		}
	}
	every3 := Resource{ID: "p2", Active: true, Rota: &Rota{Anchor: Date{2026, time.January, 5},
		Weeks: []map[time.Weekday][]Window{weekA, {}, {}}}}
	for d, want := range map[int]bool{5: true, 12: false, 19: false, 26: true} {
		if got := len(WindowsFor(every3, Date{2026, time.January, d})) > 0; got != want {
			t.Errorf("every 3 weeks, Jan %d: working %v", d, got)
		}
	}
	// week B Monday through the engine: the first slot is 13:00.
	s, err := Availability(london(t), Date{2026, time.January, 12}, r, req(30, 0), nil, DefaultPolicy(), jan14(t, 0, 0).AddDate(0, 0, -10))
	if err != nil || hm(s, time.UTC)[0] != "13:00" {
		t.Fatalf("%v %v", hm(s, time.UTC), err)
	}
}

// AC #8341: both UK DST days. Hours 00:00-04:00 local, a 60 minute visit on
// a practitioner and a room, slot step 15.
func TestVisit_UKDSTDays(t *testing.T) {
	mk := func(id, kind string) Resource {
		r := res(id, 0, 4*60)
		r.Kind = kind
		return r
	}
	rs := []Resource{mk("p1", ResourcePractitioner), mk("r1", ResourceRoom)}
	rq := visitReq([]Segment{seg(SegmentActive, 60)}, ResourcePractitioner, ResourceRoom)
	cases := []struct {
		day         Date
		n           int
		first, last time.Time
	}{
		// 2026-03-29: 00:00 GMT to 04:00 BST is 3 hours: starts 00:00Z..02:00Z.
		{Date{2026, time.March, 29}, 9, time.Date(2026, 3, 29, 0, 0, 0, 0, time.UTC), time.Date(2026, 3, 29, 2, 0, 0, 0, time.UTC)},
		// 2026-10-25: 00:00 BST to 04:00 GMT is 5 hours: starts 23:00Z..03:00Z.
		{Date{2026, time.October, 25}, 17, time.Date(2026, 10, 24, 23, 0, 0, 0, time.UTC), time.Date(2026, 10, 25, 3, 0, 0, 0, time.UTC)},
		// the next year's UK changes (review 2026-12-20 nit): 2027-03-28 and
		// 2027-10-31, the same shapes.
		{Date{2027, time.March, 28}, 9, time.Date(2027, 3, 28, 0, 0, 0, 0, time.UTC), time.Date(2027, 3, 28, 2, 0, 0, 0, time.UTC)},
		{Date{2027, time.October, 31}, 17, time.Date(2027, 10, 30, 23, 0, 0, 0, time.UTC), time.Date(2027, 10, 31, 3, 0, 0, 0, time.UTC)},
	}
	for _, c := range cases {
		ss, err := VisitAvailability(london(t), c.day, rs, rq, nil, "", SlotRules{}, DefaultPolicy(), time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC))
		if err != nil {
			t.Fatal(err)
		}
		if len(ss) != c.n || !ss[0].Start.Equal(c.first) || !ss[len(ss)-1].Start.Equal(c.last) {
			t.Fatalf("%v: %d slots, %v..%v", c.day, len(ss), ss[0].Start, ss[len(ss)-1].Start)
		}
		for _, s := range ss {
			for _, h := range s.Holds {
				if h.End.Sub(h.Start) != time.Hour {
					t.Fatalf("%v: hold %v long", c.day, h.End.Sub(h.Start))
				}
			}
		}
	}
}

func TestVisit_PractitionerBreakDuringProcessing(t *testing.T) {
	// The stylist's break 10:30-11:00 falls inside the colour's processing:
	// the visit still fits, the chair is held throughout.
	p1, c1 := person("p1"), place("c1", ResourceChair)
	p1.Breaks = map[time.Weekday][]Window{time.Wednesday: {{StartMin: 630, EndMin: 660}}}
	colour := []Segment{seg(SegmentActive, 30), seg(SegmentProcessing, 30), seg(SegmentActive, 15)}
	ss, err := VisitAvailability(london(t), jan14Date, []Resource{p1, c1}, visitReq(colour, ResourcePractitioner, ResourceChair),
		nil, "", SlotRules{}, DefaultPolicy(), jan14(t, 8, 0))
	if err != nil {
		t.Fatal(err)
	}
	got := starts(ss, "p1")
	if !contains(got, "10:00") || contains(got, "10:15") {
		t.Fatalf("%v", got)
	}
}

func TestVisit_Requirements(t *testing.T) {
	p1, p2, c1 := person("p1"), person("p2"), place("c1", ResourceChair)
	inactive := place("c0", ResourceChair)
	inactive.Active = false
	rs := []Resource{p2, c1, p1, inactive}
	now := jan14(t, 8, 0)
	// A service limited to p2 offers p2 only.
	rq := visitReq([]Segment{seg(SegmentActive, 30)}, ResourcePractitioner, ResourceChair)
	rq.Services[0].Requires[0].ResourceIDs = []string{"p2"}
	ss, _ := VisitAvailability(london(t), jan14Date, rs, rq, nil, "", SlotRules{}, DefaultPolicy(), now)
	if len(starts(ss, "p1")) != 0 || len(starts(ss, "p2")) == 0 {
		t.Fatal("eligibility ignored")
	}
	// No equipment exists: no slot, no error.
	ss, err := VisitAvailability(london(t), jan14Date, rs, visitReq([]Segment{seg(SegmentActive, 30)}, ResourcePractitioner, ResourceEquipment),
		nil, "", SlotRules{}, DefaultPolicy(), now)
	if err != nil || len(ss) != 0 {
		t.Fatalf("%d %v", len(ss), err)
	}
	// One kind twice in one service is refused.
	if _, err := VisitAvailability(london(t), jan14Date, rs, visitReq([]Segment{seg(SegmentActive, 30)}, ResourceChair, ResourceChair),
		nil, "", SlotRules{}, DefaultPolicy(), now); !errors.Is(err, ErrInvalid) {
		t.Fatalf("duplicate kind: %v", err)
	}
	// Two services in one visit: the practitioner must suit both.
	a := visitReq([]Segment{seg(SegmentActive, 30)}, ResourcePractitioner)
	b := visitReq([]Segment{seg(SegmentActive, 15)}, ResourcePractitioner)
	b.Services[0].Requires[0].ResourceIDs = []string{"p1"}
	two := Request{Services: []Service{a.Services[0], b.Services[0]}, Lines: []Line{a.Lines[0], b.Lines[0]}}
	ss, _ = VisitAvailability(london(t), jan14Date, rs, two, nil, "", SlotRules{}, DefaultPolicy(), now)
	if len(starts(ss, "p2")) != 0 || len(starts(ss, "p1")) == 0 || !ss[0].End.Equal(ss[0].Start.Add(45*time.Minute)) {
		t.Fatalf("two services: %v", starts(ss, "p1"))
	}
	// A v1 service (no Requires) keeps its ResourceIDs list.
	v1 := Request{Services: []Service{{SKU: "s", DurationMin: 30, ResourceIDs: []string{"c1"}, Active: true}},
		Lines: []Line{{SKU: "s", Qty: 1, DurationMin: 30}}}
	ss, _ = VisitAvailability(london(t), jan14Date, rs, v1, nil, "", SlotRules{}, DefaultPolicy(), now)
	if len(ss) == 0 || len(starts(ss, "p1")) != 0 || len(starts(ss, "c1")) == 0 {
		t.Fatal("v1 eligibility")
	}
	// Errors keep the v1 precedence.
	if _, err := VisitAvailability(london(t), jan14Date, rs, Request{}, nil, "", SlotRules{}, DefaultPolicy(), now); !errors.Is(err, ErrNoServices) {
		t.Fatal(err)
	}
	if _, err := VisitAvailability(london(t), jan14Date, rs, rq, nil, "", SlotRules{}, Policy{}, now); !errors.Is(err, ErrInvalidPolicy) {
		t.Fatal(err)
	}
	off := visitReq([]Segment{seg(SegmentActive, 30)}, ResourcePractitioner)
	off.Services[0].Active = false
	if _, err := VisitAvailability(london(t), jan14Date, rs, off, nil, "", SlotRules{}, DefaultPolicy(), now); !errors.Is(err, ErrInactiveService) {
		t.Fatal(err)
	}
	bad := visitReq([]Segment{seg(SegmentProcessing, 30)}, ResourcePractitioner)
	if _, err := VisitAvailability(london(t), jan14Date, rs, bad, nil, "", SlotRules{}, DefaultPolicy(), now); !errors.Is(err, ErrInvalid) {
		t.Fatal(err)
	}
}

func TestVisit_ExcludeIDFreesTheMovedRow(t *testing.T) {
	p1 := person("p1")
	a := booked(t, "a", jan14(t, 10, 0), []Segment{seg(SegmentActive, 30)}, p1)
	rq := visitReq([]Segment{seg(SegmentActive, 30)}, ResourcePractitioner)
	ss, _ := VisitAvailability(london(t), jan14Date, []Resource{p1}, rq, []Appointment{a}, "", SlotRules{}, DefaultPolicy(), jan14(t, 8, 0))
	if contains(starts(ss, "p1"), "10:00") {
		t.Fatal("held")
	}
	ss, _ = VisitAvailability(london(t), jan14Date, []Resource{p1}, rq, []Appointment{a}, "a", SlotRules{}, DefaultPolicy(), jan14(t, 8, 0))
	if !contains(starts(ss, "p1"), "10:00") {
		t.Fatal("excluded row still holds")
	}
}
