package online_test

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/universaltill/ut-plugin-page-appointments/src/engine"
	"github.com/universaltill/ut-plugin-page-appointments/src/online"
)

// The client's own cancel and move (ut-docs#8351): booking.cancelled and
// booking.move.

const (
	cid  = "c0c00a1b3c4d5e6f708192a3b4c5d6e7"
	cid2 = "c1c10a1b3c4d5e6f708192a3b4c5d6e7"
)

func at(h, m int) time.Time { return time.Date(2026, 1, 15, h, m, 0, 0, time.UTC) }

func cancelEv(change, booking string) []byte {
	b, _ := json.Marshal(map[string]any{"v": 1, "change_id": change, "booking_id": booking, "starts_at": at(10, 0).Format(time.RFC3339)})
	return b
}

func moveEv(change, booking string, from, to time.Time, edit ...func(map[string]any)) []byte {
	p := map[string]any{"v": 1, "change_id": change, "booking_id": booking, "from_starts_at": from.Format(time.RFC3339),
		"starts_at": to.Format(time.RFC3339), "ends_at": to.Add(30 * time.Minute).Format(time.RFC3339), "resource_id": "st1",
		"expires_at": now.Add(2 * time.Hour).Format(time.RFC3339)}
	for _, f := range edit {
		f(p)
	}
	b, _ := json.Marshal(p)
	return b
}

func (r *rig) cancel(t *testing.T, raw []byte) string {
	t.Helper()
	out, err := r.h.Cancelled(ctx, raw)
	must(t, err)
	return string(out)
}

func (r *rig) move(t *testing.T, raw []byte) string {
	t.Helper()
	out, err := r.h.Move(ctx, raw)
	must(t, err)
	return string(out)
}

const (
	yes = `{"result":"accepted"}`
	no  = `{"result":"declined","reason":"`
)

func TestClientCancelFreesTheTime(t *testing.T) {
	r := newRig(t)
	r.send(t, ev(bid, 10, 0))
	if got := r.cancel(t, cancelEv(cid, bid)); got != yes {
		t.Fatal(got)
	}
	b, err := r.repo.Get(ctx, bid)
	must(t, err)
	if b.State != engine.CancelledByClient {
		t.Fatalf("state %s", b.State)
	}
	// Delivered again: the same answer, no second event.
	evs, _ := r.repo.Events(ctx, bid)
	if got := r.cancel(t, cancelEv(cid, bid)); got != yes {
		t.Fatal(got)
	}
	if again, _ := r.repo.Events(ctx, bid); len(again) != len(evs) {
		t.Fatalf("%d events, were %d", len(again), len(evs))
	}
	if got := r.send(t, ev(bid2, 10, 0)); got != yes {
		t.Fatalf("the freed time: %s", got)
	}
}

func TestClientCancelFollowsAVisitStaffMoved(t *testing.T) {
	r := newRig(t)
	r.send(t, ev(bid, 10, 0))
	n, err := r.repo.Reschedule(ctx, bid, at(14, 0), "st1", "u1", nil)
	must(t, err)
	if got := r.cancel(t, cancelEv(cid, bid)); got != yes {
		t.Fatal(got)
	}
	if b, _ := r.repo.Get(ctx, n.ID); b.State != engine.CancelledByClient {
		t.Fatalf("state %s", b.State)
	}
}

func TestClientCancelOfAStartedVisitIsDeclined(t *testing.T) {
	r := newRig(t)
	r.send(t, ev(bid, 10, 0))
	_, err := r.repo.Transition(ctx, bid, engine.TransitionInput{To: engine.CheckedIn, ActorUserID: "u1"})
	must(t, err)
	if got := r.cancel(t, cancelEv(cid, bid)); got != no+`visit_started"}` {
		t.Fatal(got)
	}
	if b, _ := r.repo.Get(ctx, bid); b.State != engine.CheckedIn {
		t.Fatalf("state %s", b.State)
	}
}

// The cancel can arrive before the booking does (the till failed it once):
// the booking is then not made any more, even one the cloud had confirmed.
func TestClientCancelBeforeTheBooking(t *testing.T) {
	r := newRig(t)
	if got := r.cancel(t, cancelEv(cid, bid)); got != yes {
		t.Fatal(got)
	}
	if got := r.send(t, ev(bid, 10, 0, set("status", "confirmed"), set("confirmed_by", "cloud"))); got != no+`expired"}` {
		t.Fatal(got)
	}
	if len(r.day(t)) != 0 {
		t.Fatal("a cancelled booking was written")
	}
}

func TestClientMove(t *testing.T) {
	r := newRig(t)
	r.send(t, ev(bid, 10, 0))
	if got := r.move(t, moveEv(cid, bid, at(10, 0), at(10, 15))); got != yes { // over its own old time
		t.Fatal(got)
	}
	d := r.day(t)
	if len(d) != 1 || !d[0].Start.Equal(at(10, 15)) || d[0].SupersedesID != bid || d[0].FirstName != "Alex" || d[0].State != engine.Booked {
		t.Fatalf("%+v", d)
	}
	if got := r.move(t, moveEv(cid, bid, at(10, 0), at(10, 15))); got != yes || len(r.day(t)) != 1 {
		t.Fatalf("again: %s, %d visits", got, len(r.day(t)))
	}
	// Moved again from where it stands now, then cancelled.
	if got := r.move(t, moveEv(cid2, bid, at(10, 15), at(12, 0))); got != yes {
		t.Fatal(got)
	}
	if got := r.cancel(t, cancelEv("c2c20a1b3c4d5e6f708192a3b4c5d6e7", bid)); got != yes || len(r.day(t)) != 1 || r.day(t)[0].State != engine.CancelledByClient {
		t.Fatalf("%s %+v", got, r.day(t))
	}
}

func TestClientMoveRefusedLeavesTheVisit(t *testing.T) {
	for name, c := range map[string]struct {
		before func(t *testing.T, r *rig)
		ev     []byte
		reason string
	}{
		"taken":        {func(t *testing.T, r *rig) { r.send(t, ev(bid2, 11, 0)) }, moveEv(cid, bid, at(10, 0), at(11, 0)), "slot_taken"},
		"closed":       {nil, moveEv(cid, bid, at(10, 0), at(18, 0)), "slot_taken"},
		"other time":   {nil, moveEv(cid, bid, at(9, 0), at(11, 0)), "changed_by_shop"},
		"expired":      {func(_ *testing.T, r *rig) { r.clk.t = now.Add(2 * time.Hour) }, moveEv(cid, bid, at(10, 0), at(11, 0)), "expired"},
		"unknown":      {nil, moveEv(cid, bid2, at(10, 0), at(11, 0)), "unknown_booking"},
		"other person": {nil, moveEv(cid, bid, at(10, 0), at(11, 0), set("resource_id", "st2")), "slot_taken"},
		"started": {func(t *testing.T, r *rig) {
			_, err := r.repo.Transition(ctx, bid, engine.TransitionInput{To: engine.CheckedIn, ActorUserID: "u1"})
			must(t, err)
		}, moveEv(cid, bid, at(10, 0), at(11, 0)), "visit_started"},
		"cancelled": {func(t *testing.T, r *rig) {
			_, err := r.repo.Transition(ctx, bid, engine.TransitionInput{To: engine.CancelledByShop, ActorUserID: "u1"})
			must(t, err)
		}, moveEv(cid, bid, at(10, 0), at(11, 0)), "changed_by_shop"},
		"moved by staff": {func(t *testing.T, r *rig) {
			_, err := r.repo.Reschedule(ctx, bid, at(15, 0), "st1", "u1", nil)
			must(t, err)
		}, moveEv(cid, bid, at(10, 0), at(11, 0)), "changed_by_shop"},
	} {
		t.Run(name, func(t *testing.T) {
			r := newRig(t)
			r.send(t, ev(bid, 10, 0))
			if c.before != nil {
				c.before(t, r)
			}
			was, _ := json.Marshal(r.day(t))
			if got := r.move(t, c.ev); got != no+c.reason+`"}` {
				t.Fatal(got)
			}
			if is, _ := json.Marshal(r.day(t)); string(is) != string(was) {
				t.Fatalf("the diary changed:\n%s\n%s", was, is)
			}
		})
	}
}

func TestBadChangeEventsAreErrors(t *testing.T) {
	r := newRig(t)
	for _, raw := range []string{`x`, `{}`, `{"v":2,"change_id":"` + cid + `","booking_id":"` + bid + `"}`, `{"v":1,"change_id":"x","booking_id":"` + bid + `"}`} {
		if _, err := r.h.Cancelled(ctx, []byte(raw)); err == nil {
			t.Errorf("cancel %s accepted", raw)
		}
		if _, err := r.h.Move(ctx, []byte(raw)); err == nil {
			t.Errorf("move %s accepted", raw)
		}
	}
	if _, err := r.h.Move(ctx, moveEv(cid, bid, at(10, 0), at(11, 0), set("ends_at", "soon"))); err == nil {
		t.Error("a move without an end was accepted")
	}
	_ = online.ReasonVisitStarted
}

// booking.move_undone (review round 2): the cloud could not keep a move the
// till made (its yes arrived late and the new time was confirmed to
// another client), so the till puts the visit back to the old time, by force
// like a booking the cloud confirmed, and the diary says so.
const uid = "d0d00a1b3c4d5e6f708192a3b4c5d6e7"

func undoEv(undo, booking string, moved, back time.Time) []byte {
	b, _ := json.Marshal(map[string]any{"v": 1, "undo_id": undo, "change_id": cid, "booking_id": booking,
		"moved_starts_at": moved.Format(time.RFC3339), "starts_at": back.Format(time.RFC3339),
		"ends_at": back.Add(30 * time.Minute).Format(time.RFC3339), "resource_id": "st1"})
	return b
}

func (r *rig) undo(t *testing.T, raw []byte) string {
	t.Helper()
	out, err := r.h.MoveUndone(ctx, raw)
	must(t, err)
	return string(out)
}

func TestMoveUndonePutsTheVisitBack(t *testing.T) {
	r := newRig(t)
	r.send(t, ev(bid, 10, 0))
	if got := r.move(t, moveEv(cid, bid, at(10, 0), at(11, 0))); got != yes {
		t.Fatal(got)
	}
	// meanwhile a walk-in took the old time on the till
	r.send(t, ev(bid2, 10, 0))
	if got := r.undo(t, undoEv(uid, bid, at(11, 0), at(10, 0))); got != yes {
		t.Fatal(got)
	}
	var back []string
	for _, b := range r.day(t) {
		if b.State == engine.Booked && b.Start.Equal(at(10, 0)) {
			back = append(back, b.ID)
		}
		if b.Start.Equal(at(11, 0)) {
			t.Fatalf("still at the new time: %+v", b)
		}
	}
	if len(back) != 2 {
		t.Fatalf("not put back beside the other visit: %+v", r.day(t))
	}
	// Delivered again: the same answer, nothing more.
	n := len(r.day(t))
	if got := r.undo(t, undoEv(uid, bid, at(11, 0), at(10, 0))); got != yes || len(r.day(t)) != n {
		t.Fatalf("again: %s %d", got, len(r.day(t)))
	}
}

func TestMoveUndoneLeavesWhatStaffChanged(t *testing.T) {
	r := newRig(t)
	r.send(t, ev(bid, 10, 0))
	if got := r.move(t, moveEv(cid, bid, at(10, 0), at(11, 0))); got != yes {
		t.Fatal(got)
	}
	head := r.day(t)[0].ID
	_, err := r.repo.Reschedule(ctx, head, at(15, 0), "st1", "u1", nil)
	must(t, err)
	// The answer says where the visit is now (review round 3, B3-M1).
	if got := r.undo(t, undoEv(uid, bid, at(11, 0), at(10, 0))); got != no+`changed_by_shop","holds":{"starts_at":"2026-01-15T15:00:00Z","ends_at":"2026-01-15T15:30:00Z","resource_id":"st1"}}` {
		t.Fatal(got)
	}
	// Already where the cloud has it: nothing to do.
	r2 := newRig(t)
	r2.send(t, ev(bid, 10, 0))
	if got := r2.undo(t, undoEv(uid, bid, at(11, 0), at(10, 0))); got != yes || len(r2.day(t)) != 1 || !r2.day(t)[0].Start.Equal(at(10, 0)) {
		t.Fatalf("%s %+v", got, r2.day(t))
	}
}
