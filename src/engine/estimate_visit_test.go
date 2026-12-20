package engine

import (
	"testing"
	"time"
)

// Round 3 of the hand test (2026-12-16): the queue estimate for an engine-v2
// walk-in places the whole visit, so it never says "now with Alex" while the
// room the service needs is busy.

func TestEstimateVisit_WaitsForTheRoomNotJustThePerson(t *testing.T) {
	loc := london(t)
	alex, jo, room := person("alex"), person("jo"), place("room", ResourceRoom)
	exam := []Segment{seg(SegmentActive, 30)}
	// Jo has the room 09:00-10:15; Alex is free all morning.
	existing := []Appointment{booked(t, "jo-colour", jan14(t, 9, 0), []Segment{seg(SegmentActive, 75)}, jo, room)}
	rq := visitReq(exam, ResourcePractitioner, ResourceRoom)
	got, ok, err := EstimateVisit(loc, []Resource{alex, room}, rq, existing, DefaultPolicy(), jan14(t, 9, 0))
	if err != nil || !ok {
		t.Fatalf("ok=%v err=%v", ok, err)
	}
	if want := jan14(t, 10, 15); !got.Start.Equal(want) {
		t.Fatalf("start = %s, want 10:15 (the room is busy until then; Alex alone was free at 09:00)", got.Start.Format("15:04"))
	}
	if got.Holds[0].ResourceID != "alex" || !HoldsResource(Appointment{Holds: got.Holds}, "room") {
		t.Fatalf("holds = %+v, want alex then room", got.Holds)
	}
}

// The earliest start can sit off the slot grid where a later segment must
// clear a busy time: the person is held 0-30 and 60-75 (processing between),
// busy 10:00-10:20, so the first start is 09:20 (10:20 minus 60), not 09:30.
func TestEstimateVisit_AlignsALaterSegmentOffTheGrid(t *testing.T) {
	loc := london(t)
	alex, room := person("alex"), place("room", ResourceRoom)
	other := appt("busy", "alex", Booked, jan14(t, 10, 0), 20, 0)
	colour := []Segment{seg(SegmentActive, 30), seg(SegmentProcessing, 30), seg(SegmentActive, 15)}
	rq := visitReq(colour, ResourcePractitioner, ResourceRoom)
	got, ok, err := EstimateVisit(loc, []Resource{alex, room}, rq, []Appointment{other}, DefaultPolicy(), jan14(t, 9, 0))
	if err != nil || !ok {
		t.Fatalf("ok=%v err=%v", ok, err)
	}
	if want := jan14(t, 9, 20); !got.Start.Equal(want) {
		t.Fatalf("start = %s, want 09:20", got.Start.Format("15:04"))
	}
}

// Free now: the estimate is now (rounded up to the minute), as the person
// estimate says.
func TestEstimateVisit_NowWhenEverythingIsFree(t *testing.T) {
	loc := london(t)
	rq := visitReq([]Segment{seg(SegmentActive, 30)}, ResourcePractitioner, ResourceRoom)
	now := jan14(t, 11, 7).Add(20 * time.Second)
	got, ok, err := EstimateVisit(loc, []Resource{person("alex"), place("room", ResourceRoom)}, rq, nil, DefaultPolicy(), now)
	if err != nil || !ok || !got.Start.Equal(jan14(t, 11, 8)) {
		t.Fatalf("got %v ok=%v err=%v, want 11:08", got.Start, ok, err)
	}
}

// No room at all: nothing to estimate (not an error), so the queue says
// "no free time" instead of a person-only guess.
func TestEstimateVisit_NoRoomNoEstimate(t *testing.T) {
	loc := london(t)
	rq := visitReq([]Segment{seg(SegmentActive, 30)}, ResourcePractitioner, ResourceRoom)
	if _, ok, err := EstimateVisit(loc, []Resource{person("alex")}, rq, nil, DefaultPolicy(), jan14(t, 9, 0)); ok || err != nil {
		t.Fatalf("ok=%v err=%v, want no estimate", ok, err)
	}
}

// Closed today: the next opening (tomorrow 09:00), inside the 8-day search.
func TestEstimateVisit_AfterClosingIsTomorrow(t *testing.T) {
	loc := london(t)
	rq := visitReq([]Segment{seg(SegmentActive, 30)}, ResourcePractitioner, ResourceRoom)
	got, ok, err := EstimateVisit(loc, []Resource{person("alex"), place("room", ResourceRoom)}, rq, nil, DefaultPolicy(), jan14(t, 18, 0))
	if err != nil || !ok || !got.Start.Equal(lt(t, 2026, time.January, 15, 9, 0)) {
		t.Fatalf("got %v ok=%v err=%v, want 15 Jan 09:00", got.Start, ok, err)
	}
}

// A visit in service past its planned end still holds its room until now
// plus OverrunMin, as EstimateNearestFree treats a person.
func TestEstimateVisit_OverrunKeepsTheRoom(t *testing.T) {
	loc := london(t)
	jo, room := person("jo"), place("room", ResourceRoom)
	run := booked(t, "run", jan14(t, 9, 0), []Segment{seg(SegmentActive, 30)}, jo, room)
	run.State = InService
	rq := visitReq([]Segment{seg(SegmentActive, 30)}, ResourcePractitioner, ResourceRoom)
	got, ok, err := EstimateVisit(loc, []Resource{person("alex"), room}, rq, []Appointment{run}, DefaultPolicy(), jan14(t, 9, 40))
	if err != nil || !ok || !got.Start.Equal(jan14(t, 9, 45)) {
		t.Fatalf("got %v ok=%v err=%v, want 09:45 (09:40 + 5 min overrun)", got.Start, ok, err)
	}
}

func TestEstimateVisit_InvalidRequest(t *testing.T) {
	loc := london(t)
	if _, _, err := EstimateVisit(loc, nil, Request{}, nil, DefaultPolicy(), jan14(t, 9, 0)); err != ErrNoServices {
		t.Fatalf("err = %v", err)
	}
}
