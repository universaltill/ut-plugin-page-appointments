package online_test

import (
	"strings"
	"testing"

	"github.com/universaltill/ut-plugin-page-appointments/src/engine"
)

// Review round 4 of ut-docs#8351 (B4-L1).

const bid3 = "bbbb0a1b3c4d5e6f708192a3b4c5d6e7"

// A visit staff cancelled on the till holds no time: the declined undo says
// no time, so the cloud keeps its own.
func TestAnUndoOfACancelledVisitNamesNoTime(t *testing.T) {
	r := newRig(t)
	r.send(t, ev(bid, 10, 0))
	if got := r.move(t, moveEv(cid, bid, at(10, 0), at(11, 0))); got != yes {
		t.Fatal(got)
	}
	head := r.day(t)[0]
	_, err := r.repo.Transition(ctx, head.ID, engine.TransitionInput{To: engine.CancelledByShop, ActorUserID: "u1", Now: r.clk.t})
	must(t, err)
	got := r.undo(t, undoEv(uid, bid, at(11, 0), at(10, 0)))
	if !strings.HasPrefix(got, no+"changed_by_shop") || strings.Contains(got, "holds") {
		t.Fatalf("%s", got)
	}
}

// A visit stored beside two others keeps its override while one it names is
// still beside it, after the other went back.
func TestAnOverrideStaysWhileAVisitItNamesIsStillThere(t *testing.T) {
	r := newRig(t)
	r.send(t, ev(bid, 10, 0))
	if got := r.move(t, moveEv(cid, bid, at(10, 0), at(11, 0))); got != yes {
		t.Fatal(got)
	}
	confirmed := []func(map[string]any){set("status", "confirmed"), set("confirmed_by", "cloud"), set("expires_at", "")}
	r.send(t, ev(bid3, 11, 0, confirmed...))
	r.send(t, ev(bid2, 11, 0, confirmed...))
	o, _, err := r.repo.OnlineBooking(ctx, bid2)
	must(t, err)
	if e, ok := lastOverride(t, r, o.AppointmentID); !ok || len(e.ConflictingIDs) < 2 {
		t.Fatalf("the last visit does not name both: %+v", e)
	}
	if got := r.undo(t, undoEv(uid, bid, at(11, 0), at(10, 0))); got != yes {
		t.Fatal(got)
	}
	if e, _ := lastOverride(t, r, o.AppointmentID); len(e.ConflictingIDs) == 0 {
		t.Fatalf("cleared while still beside a visit it names: %+v", e)
	}
	if reason, err := r.repo.OverlapReason(ctx, o.AppointmentID); err != nil || reason == "" {
		t.Fatalf("no reason while two visits share the time: %q %v", reason, err)
	}
}
