package engine

import (
	"errors"
	"testing"
)

// Hand test round 2 (2026-12-16).

// A service whose requirements name a place but no person can never be
// booked from a person's calendar (the lead of a slot is the person chosen):
// LedByPerson says so. A 0.4 service (no requirements) is led by whoever the
// operator picks.
func TestLedByPerson(t *testing.T) {
	cases := []struct {
		name string
		reqs []Requirement
		want bool
	}{
		{"0.4 service, no requirements", nil, true},
		{"practitioner and room", []Requirement{{Kind: ResourcePractitioner}, {Kind: ResourceRoom}}, true},
		{"0.4 staff name and chair", []Requirement{{Kind: ResourceStaff}, {Kind: ResourceChair}}, true},
		{"room only (the seed trap)", []Requirement{{Kind: ResourceRoom}}, false},
		{"chair and equipment, no person", []Requirement{{Kind: ResourceChair}, {Kind: ResourceEquipment}}, false},
	}
	for _, c := range cases {
		if got := LedByPerson(Service{Requires: c.reqs}); got != c.want {
			t.Errorf("%s: LedByPerson = %v, want %v", c.name, got, c.want)
		}
	}
}

// IsPerson is the exported kind rule the screens use: only practitioner and
// the 0.4 staff kind are people; a chair is a place.
func TestIsPerson(t *testing.T) {
	for k, want := range map[string]bool{ResourcePractitioner: true, ResourceStaff: true,
		ResourceChair: false, ResourceRoom: false, ResourceEquipment: false, "other": false, "": false} {
		if IsPerson(k) != want {
			t.Errorf("IsPerson(%q) = %v, want %v", k, !want, want)
		}
	}
}

// VisitAt places a visit at one exact start (a walk-in seated now): the
// person p1 from 10:07 and the first free room. Room r1 is busy until 10:30,
// so r2 is held, for the active and the processing segment.
func TestVisitAt_HoldsAFreeRoom(t *testing.T) {
	p1, r1, r2 := person("p1"), place("r1", ResourceRoom), place("r2", ResourceRoom)
	segs := []Segment{seg(SegmentActive, 30), seg(SegmentProcessing, 30), seg(SegmentActive, 15)}
	rq := visitReq(segs, ResourcePractitioner, ResourceRoom)
	busy := booked(t, "x", jan14(t, 9, 30), []Segment{seg(SegmentActive, 60)}, place("q", ResourcePractitioner), r1)
	start := jan14(t, 10, 7)
	v, ok, err := VisitAt(london(t), jan14Date, []Resource{p1, r1, r2}, rq, []Appointment{busy}, start)
	if err != nil || !ok {
		t.Fatalf("VisitAt = %v %v, want a placement", ok, err)
	}
	if v.Holds[0].ResourceID != "p1" {
		t.Fatalf("lead %s, want p1", v.Holds[0].ResourceID)
	}
	rooms := map[string]bool{}
	for _, h := range v.Holds {
		if h.ResourceID != "p1" {
			rooms[h.ResourceID] = true
		}
	}
	if len(rooms) != 1 || !rooms["r2"] {
		t.Fatalf("rooms held %v, want only r2 (r1 busy until 10:30)", rooms)
	}
	// 10:07 + 75 min = 11:22, no buffer
	if !v.Start.Equal(start) || !v.End.Equal(jan14(t, 11, 22)) || v.BufferMin != 0 {
		t.Fatalf("shape %v-%v buf %d, want 10:07-11:22 buf 0", v.Start, v.End, v.BufferMin)
	}
}

// No free room at that start: not placed (the operator is told, nothing is
// written). The person alone being free is not enough.
func TestVisitAt_NoRoomFree(t *testing.T) {
	p1, r1 := person("p1"), place("r1", ResourceRoom)
	rq := visitReq([]Segment{seg(SegmentActive, 30)}, ResourcePractitioner, ResourceRoom)
	busy := booked(t, "x", jan14(t, 9, 30), []Segment{seg(SegmentActive, 60)}, place("q", ResourcePractitioner), r1)
	if _, ok, err := VisitAt(london(t), jan14Date, []Resource{p1, r1}, rq, []Appointment{busy}, jan14(t, 10, 0)); ok || err != nil {
		t.Fatalf("VisitAt = %v %v, want not placed (room busy until 10:30)", ok, err)
	}
	// from 10:30 the room is free again
	if _, ok, err := VisitAt(london(t), jan14Date, []Resource{p1, r1}, rq, []Appointment{busy}, jan14(t, 10, 30)); !ok || err != nil {
		t.Fatalf("VisitAt 10:30 = %v %v, want placed", ok, err)
	}
	// outside the person's hours (17:00 close): not placed
	if _, ok, _ := VisitAt(london(t), jan14Date, []Resource{p1, r1}, rq, nil, jan14(t, 16, 45)); ok {
		t.Fatal("placed past closing")
	}
}

// Errors follow VisitAvailability: a request without lines is invalid, a
// requirement nobody meets is no placement.
func TestVisitAt_Errors(t *testing.T) {
	p1 := person("p1")
	if _, _, err := VisitAt(london(t), jan14Date, []Resource{p1}, Request{}, nil, jan14(t, 10, 0)); err == nil {
		t.Fatal("empty request accepted")
	}
	rq := visitReq([]Segment{seg(SegmentActive, 30)}, ResourcePractitioner, ResourceRoom)
	if _, ok, err := VisitAt(london(t), jan14Date, []Resource{p1}, rq, nil, jan14(t, 10, 0)); ok || err != nil {
		t.Fatalf("no room at all: %v %v, want not placed, no error", ok, err)
	}
	bad := visitReq([]Segment{seg(SegmentActive, 30)}, ResourceRoom, ResourceRoom)
	if _, _, err := VisitAt(london(t), jan14Date, []Resource{p1}, bad, nil, jan14(t, 10, 0)); !errors.Is(err, ErrInvalid) {
		t.Fatalf("kind twice: err %v, want ErrInvalid", err)
	}
	segBad := visitReq([]Segment{seg(SegmentProcessing, 30)}, ResourcePractitioner)
	if _, _, err := VisitAt(london(t), jan14Date, []Resource{p1}, segBad, nil, jan14(t, 10, 0)); err == nil {
		t.Fatal("bad segments accepted")
	}
}
