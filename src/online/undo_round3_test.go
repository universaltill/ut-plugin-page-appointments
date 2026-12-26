package online_test

import (
	"encoding/json"
	"testing"

	"github.com/universaltill/ut-plugin-page-appointments/src/engine"
)

// Review round 3 of ut-docs#8351 (B3-M2, B3-L2, B3-L3, and the answer the
// cloud needs to correct the client's page).

func lastOverride(t *testing.T, r *rig, id string) (engine.Event, bool) {
	t.Helper()
	evs, err := r.repo.Events(ctx, id)
	must(t, err)
	for i := len(evs) - 1; i >= 0; i-- {
		if evs[i].Kind == engine.KindConflictOverride {
			return evs[i], true
		}
	}
	return engine.Event{}, false
}

// B3-M2: the client the cloud confirmed at the new time was stored beside the
// moved visit with an override record; once the moved visit goes back, that
// record is cleared (an override event naming no visit), and the overlap
// reason of each is readable for the calendar.
func TestPutBackClearsTheOtherClientsOverride(t *testing.T) {
	r := newRig(t)
	r.send(t, ev(bid, 10, 0))
	if got := r.move(t, moveEv(cid, bid, at(10, 0), at(11, 0))); got != yes {
		t.Fatal(got)
	}
	r.send(t, ev(bid2, 11, 0, set("status", "confirmed"), set("confirmed_by", "cloud"), set("expires_at", "")))
	o, _, err := r.repo.OnlineBooking(ctx, bid2)
	must(t, err)
	if e, ok := lastOverride(t, r, o.AppointmentID); !ok || len(e.ConflictingIDs) == 0 {
		t.Fatalf("no override for the forced visit: %+v", e)
	}
	if got := r.undo(t, undoEv(uid, bid, at(11, 0), at(10, 0))); got != yes {
		t.Fatal(got)
	}
	e, ok := lastOverride(t, r, o.AppointmentID)
	if !ok || len(e.ConflictingIDs) != 0 || e.ActorUserID == "" {
		t.Fatalf("the override of the other client is not cleared: %+v", e)
	}
	if reason, err := r.repo.OverlapReason(ctx, o.AppointmentID); err != nil || reason != "" {
		t.Fatalf("still an overlap: %q %v", reason, err)
	}
}

// B3-M2: while two visits share a time, both read the override's reason.
func TestBothVisitsReadTheOverlapReason(t *testing.T) {
	r := newRig(t)
	r.send(t, ev(bid, 11, 0))
	r.send(t, ev(bid2, 11, 0, set("status", "confirmed"), set("confirmed_by", "cloud"), set("expires_at", "")))
	a, _, _ := r.repo.OnlineBooking(ctx, bid)
	c, _, _ := r.repo.OnlineBooking(ctx, bid2)
	for _, id := range []string{a.AppointmentID, c.AppointmentID} {
		reason, err := r.repo.OverlapReason(ctx, id)
		if err != nil || reason == "" {
			t.Fatalf("%s: no reason (%v)", id, err)
		}
	}
}

// B3-L2: a visit that has begun is not put back.
func TestACheckedInVisitIsNotPutBack(t *testing.T) {
	r := newRig(t)
	r.send(t, ev(bid, 10, 0))
	if got := r.move(t, moveEv(cid, bid, at(10, 0), at(11, 0))); got != yes {
		t.Fatal(got)
	}
	head := r.day(t)[0]
	r.clk.t = at(10, 55)
	_, err := r.repo.Transition(ctx, head.ID, engine.TransitionInput{To: engine.CheckedIn, ActorUserID: "u1", Now: r.clk.t})
	must(t, err)
	got := r.undo(t, undoEv(uid, bid, at(11, 0), at(10, 0)))
	var rep struct {
		Result, Reason string
		Holds          *struct {
			StartsAt   string `json:"starts_at"`
			ResourceID string `json:"resource_id"`
		}
	}
	must(t, json.Unmarshal([]byte(got), &rep))
	if rep.Result != "declined" || rep.Reason != "visit_started" || rep.Holds == nil || rep.Holds.StartsAt != at(11, 0).Format("2006-01-02T15:04:05Z07:00") {
		t.Fatalf("%s", got)
	}
	for _, b := range r.day(t) {
		if b.Start.Equal(at(10, 0)) {
			t.Fatalf("put back: %+v", b)
		}
	}
}

// B3-L3: no put-back once the old time has begun; the till says where the
// visit is.
func TestNoPutBackOnceTheOldTimeHasBegun(t *testing.T) {
	r := newRig(t)
	r.send(t, ev(bid, 10, 0))
	if got := r.move(t, moveEv(cid, bid, at(10, 0), at(11, 0))); got != yes {
		t.Fatal(got)
	}
	r.clk.t = at(10, 5)
	got := r.undo(t, undoEv(uid, bid, at(11, 0), at(10, 0)))
	if want := no + `expired","holds":{"starts_at":"2026-01-15T11:00:00Z","ends_at":"2026-01-15T11:30:00Z","resource_id":"st1"}}`; got != want {
		t.Fatalf("got %s\nwant %s", got, want)
	}
}
