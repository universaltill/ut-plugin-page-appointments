package engine

import (
	"errors"
	"testing"
	"time"
)

// Findings of the 2026-12-16 review (docs/code-reviews/2026-12-16-booking-engine-v2.md).

// R1: an empty kind in Requires could match the practitioner already taken
// and hold it twice over the same span.
func TestReview_EmptyKindInRequiresIsInvalid(t *testing.T) {
	rs := []Resource{person("p1"), place("c1", ResourceChair)}
	rq := visitReq([]Segment{seg(SegmentActive, 30)}, ResourcePractitioner, "")
	if _, err := VisitAvailability(london(t), jan14Date, rs, rq, nil, "", SlotRules{}, DefaultPolicy(), jan14(t, 8, 0)); !errors.Is(err, ErrInvalid) {
		t.Fatalf("empty kind: %v", err)
	}
}

// R2: a 0.4 service's resource list goes to the person need, and a visit
// mixing a 0.4 service with v2 services that have no person need is invalid.
func TestReview_LegacyEligibilityGoesToThePersonNeed(t *testing.T) {
	rs := []Resource{person("p1"), person("p2"), place("r1", ResourceRoom)}
	room := visitReq([]Segment{seg(SegmentActive, 15)}, ResourceRoom, ResourcePractitioner)
	v1 := Service{SKU: "s", DurationMin: 15, ResourceIDs: []string{"p2"}, Active: true}
	two := Request{Services: []Service{room.Services[0], v1}, Lines: []Line{room.Lines[0], {SKU: "s", Qty: 1, DurationMin: 15}}}
	ss, err := VisitAvailability(london(t), jan14Date, rs, two, nil, "", SlotRules{}, DefaultPolicy(), jan14(t, 8, 0))
	if err != nil || len(ss) == 0 || len(starts(ss, "p1")) != 0 || len(starts(ss, "p2")) == 0 {
		t.Fatalf("legacy list on the person need: %d %v", len(ss), err)
	}
	roomOnly := visitReq([]Segment{seg(SegmentActive, 15)}, ResourceRoom)
	mixed := Request{Services: []Service{roomOnly.Services[0], v1}, Lines: []Line{roomOnly.Lines[0], {SKU: "s", Qty: 1, DurationMin: 15}}}
	if _, err := VisitAvailability(london(t), jan14Date, rs, mixed, nil, "", SlotRules{}, DefaultPolicy(), jan14(t, 8, 0)); !errors.Is(err, ErrInvalid) {
		t.Fatalf("mixed without a person need: %v", err)
	}
}

// R3: holds must agree with the row: inside [Start, End+BufferMin), the lead
// ResourceID among them, no two holds of one resource overlapping.
func TestReview_HoldsMustMatchTheRow(t *testing.T) {
	p1, r1 := person("p1"), place("r1", ResourceRoom)
	good := booked(t, "a", jan14(t, 10, 0), []Segment{seg(SegmentActive, 30)}, p1, r1)
	cases := map[string]func(a *Appointment){
		"hold on another day": func(a *Appointment) {
			a.Holds[1].Start, a.Holds[1].End = a.Holds[1].Start.Add(24*time.Hour), a.Holds[1].End.Add(24*time.Hour)
		},
		"lead not held":         func(a *Appointment) { a.ResourceID = "zz" },
		"self-overlap":          func(a *Appointment) { a.Holds = append(a.Holds, a.Holds[0]) },
		"hold before the start": func(a *Appointment) { a.Holds[0].Start = a.Holds[0].Start.Add(-time.Minute) },
	}
	if _, err := CheckConflict(good, nil, DefaultPolicy(), nil, fakeClock{}, counterIDs("e")); err != nil {
		t.Fatal(err)
	}
	for name, mut := range cases {
		a := good
		a.Holds = append([]Hold(nil), good.Holds...)
		mut(&a)
		if _, err := CheckConflict(a, nil, DefaultPolicy(), nil, fakeClock{}, counterIDs("e")); !errors.Is(err, ErrInvalid) {
			t.Errorf("%s: %v", name, err)
		}
		if res := Merge(MergeState{}, []Appointment{a}); len(res.Rejected) != 1 || res.Rejected[0].Reason != ReasonInvalid {
			t.Errorf("%s: merge %+v", name, res.Rejected)
		}
	}
}

// R8: a negative lead time never lets an online booking start in the past;
// the horizon is counted in UTC.
func TestReview_OnlineWindowEdges(t *testing.T) {
	r := SlotRules{Channel: ChannelOnline, Online: OnlineRules{LeadMin: -60}}
	now := jan14(t, 10, 0)
	if r.onlineAllows(now.Add(-30*time.Minute), now) {
		t.Fatal("negative lead let a past start through")
	}
	// now in a non-UTC zone across the spring change: 1 day = 24 h.
	loc := london(t)
	n := time.Date(2026, 3, 28, 12, 0, 0, 0, loc)
	h := SlotRules{Channel: ChannelOnline, Online: OnlineRules{HorizonDays: 1}}
	if !h.onlineAllows(n.Add(24*time.Hour), n) || h.onlineAllows(n.Add(24*time.Hour+time.Minute), n) {
		t.Fatal("horizon is not 24 h across DST")
	}
}

// R10: rota weeks before 1970 still count with floor division.
func TestReview_RotaBefore1970(t *testing.T) {
	a := map[time.Weekday][]Window{time.Monday: {{StartMin: 540, EndMin: 600}}}
	r := Resource{ID: "p", Active: true, Rota: &Rota{Anchor: Date{1969, time.December, 29}, Weeks: []map[time.Weekday][]Window{a, {}}}}
	for d, want := range map[Date]bool{{1969, time.December, 29}: true, {1970, time.January, 5}: false, {1969, time.December, 22}: false, {1969, time.December, 15}: true} {
		if got := len(WindowsFor(r, d)) > 0; got != want {
			t.Errorf("%v: working %v want %v", d, got, want)
		}
	}
}
