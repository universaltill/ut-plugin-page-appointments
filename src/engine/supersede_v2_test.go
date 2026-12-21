package engine

import (
	"reflect"
	"testing"
)

// A moved engine-v2 visit carries its holds to the new time and the new lead
// resource; a 0.4 row (no holds) moves exactly as before.
func TestSupersede_ShiftsHoldsAndSwapsLead(t *testing.T) {
	segs := []Segment{seg(SegmentActive, 30), seg(SegmentProcessing, 30), seg(SegmentActive, 15)}
	ana, bo, rm := person("ana"), person("bo"), place("rm1", ResourceRoom)
	old := booked(t, "a1", jan14(t, 9, 0), segs, ana, rm)

	n, err := Supersede(old, jan14(t, 11, 0), "bo", "a2", nil)
	if err != nil {
		t.Fatal(err)
	}
	// Bo takes Ana's holds (active 11:00-11:30, active 12:00-12:15); the room
	// is held 11:00-12:15 throughout.
	want := PlanHolds(jan14(t, 11, 0), segs, []Resource{bo, rm})
	if !reflect.DeepEqual(n.Holds, want) {
		t.Fatalf("holds\n got %+v\nwant %+v", n.Holds, want)
	}
	if n.End != jan14(t, 12, 15) || n.ResourceID != "bo" {
		t.Fatalf("end %v lead %s", n.End, n.ResourceID)
	}
	if &old.Holds[0] == &n.Holds[0] || old.Holds[0].Start != jan14(t, 9, 0) {
		t.Fatal("the old row's holds were changed")
	}
	if _, err := CheckConflict(n, []Appointment{old}, DefaultPolicy(), nil, fakeClock{}, counterIDs("e")); err != nil {
		t.Fatalf("the moved row must be a valid candidate next to the row it replaces: %v", err)
	}

	// 0.4 row: no holds before or after.
	legacy := Appointment{ID: "l1", ResourceID: "ana", State: Booked, Start: jan14(t, 9, 0), End: jan14(t, 9, 30)}
	m, err := Supersede(legacy, jan14(t, 10, 0), "bo", "l2", nil)
	if err != nil || m.Holds != nil || m.End != jan14(t, 10, 30) {
		t.Fatalf("%+v %v", m, err)
	}
}
