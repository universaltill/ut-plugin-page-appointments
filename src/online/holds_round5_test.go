package online_test

import (
	"testing"
	"time"

	"github.com/universaltill/ut-plugin-page-appointments/src/engine"
)

// Review round 5 of ut-docs#8351 (H2), decided 2026-12-25: holds.ends_at is
// the end of the visit WITHOUT the cleanup time after it. A 25 minute cut
// with 5 minutes of cleanup at 15:00 is 15:00 to 15:25 for the cloud,
// although the till keeps the chair until 15:30.
func TestHoldsEndsAtLeavesOutTheCleanupTime(t *testing.T) {
	r := newRig(t)
	must(t, r.repo.SaveService(ctx, engine.Service{SKU: "cut", DurationMin: 25, BufferMin: 5, ResourceIDs: []string{"st1"}, Active: true}))
	r.send(t, ev(bid, 10, 0))
	if got := r.move(t, moveEv(cid, bid, at(10, 0), at(11, 0))); got != yes {
		t.Fatal(got)
	}
	b := r.day(t)[0]
	if b.End.Sub(b.Start) != 25*time.Minute || b.BufferMin != 5 {
		t.Fatalf("not a visit with cleanup time: %+v", b)
	}
	_, err := r.repo.Reschedule(ctx, b.ID, at(15, 0), "st1", "u1", nil)
	must(t, err)
	got := r.undo(t, undoEv(uid, bid, at(11, 0), at(10, 0)))
	if want := no + `changed_by_shop","holds":{"starts_at":"2026-01-15T15:00:00Z","ends_at":"2026-01-15T15:25:00Z","resource_id":"st1"}}`; got != want {
		t.Fatalf("got  %s\nwant %s", got, want)
	}
}

// What a declined undo says of a visit that no longer holds time: no holds
// for any of them. Only a completed visit is visit_started without holds.
func TestAnUndoOfAVisitThatHoldsNoTime(t *testing.T) {
	to := func(states ...engine.State) []engine.State { return states }
	for name, c := range map[string]struct {
		path []engine.State
		want string
	}{
		"completed":           {to(engine.CheckedIn, engine.InService, engine.Completed), no + `visit_started"}`},
		"cancelled by shop":   {to(engine.CancelledByShop), no + `changed_by_shop"}`},
		"cancelled by client": {to(engine.CancelledByClient), no + `changed_by_shop"}`},
		"no-show":             {to(engine.NoShow), no + `changed_by_shop"}`},
		"unknown":             {nil, no + `unknown_booking"}`},
	} {
		t.Run(name, func(t *testing.T) {
			r := newRig(t)
			if c.path != nil {
				r.send(t, ev(bid, 10, 0))
				if got := r.move(t, moveEv(cid, bid, at(10, 0), at(11, 0))); got != yes {
					t.Fatal(got)
				}
				id := r.day(t)[0].ID
				r.clk.t = at(11, 30)
				for _, s := range c.path {
					_, err := r.repo.Transition(ctx, id, engine.TransitionInput{To: s, ActorUserID: "u1", Now: r.clk.t, SaleRef: "sale-1"})
					must(t, err)
				}
			}
			if got := r.undo(t, undoEv(uid, bid, at(11, 0), at(10, 0))); got != c.want {
				t.Fatalf("got  %s\nwant %s", got, c.want)
			}
		})
	}
}
