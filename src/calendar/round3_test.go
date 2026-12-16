package calendar

import (
	"strings"
	"testing"
	"time"

	"github.com/universaltill/ut-plugin-page-appointments/src/engine"
)

// Hand test round 3 (2026-12-16).

// Owner rule (round 3): a walk-in seated at the desk into a kept (protected)
// time needs the same recorded reason as a booking. Ana's 10:30-11:30 is kept
// for new visits until 10 minutes before (still locked at 10:10); seating
// Sam at 10:10 for 30 minutes would run into it.
func TestQueue_SeatIntoKeptTimeNeedsAReason(t *testing.T) {
	r := &rulerStore{fakeStore: newFake(t)}
	f := r.fakeStore
	r.blocks = []engine.ProtectedBlock{{ID: "blk1", ResourceID: "st1", Type: "new", Start: jan14(t, 10, 30), End: jan14(t, 11, 30), UnlockBeforeMin: 10}}
	d := v2Deps(r)
	now := jan14(t, 10, 10)
	run(t, d, ask("queue_add", now, cashier, map[string]any{"first_name": "Sam", "service": "cut", "staff": "st1"}))
	seat := actionWithPrefix(t, run(t, d, ask("", now, cashier, nil)).Document, "seat_")
	tk := strings.TrimPrefix(seat, "seat_")

	ans := run(t, d, ask(seat, now, cashier, nil)).Document
	has(t, ans, "kept for New")
	has(t, ans, "Customer details and health details must not be entered here.")
	if !hasAction(ans, "seatwhy_"+tk) {
		t.Fatalf("no reason form: %s", text(ans))
	}
	if len(f.rows) != 0 || len(f.queue) != 1 {
		t.Fatalf("seated without a reason: rows %d queue %d", len(f.rows), len(f.queue))
	}
	// an empty reason is refused, nothing written
	ans = run(t, d, ask("seatwhy_"+tk, now, cashier, map[string]any{"protected_reason": "  "})).Document
	has(t, ans, "kept for New")
	if len(f.rows) != 0 {
		t.Fatal("seated with an empty reason")
	}
	// with a reason: seated, and the reason is recorded with the actor and the block
	ans = run(t, d, ask("seatwhy_"+tk, now, cashier, map[string]any{"protected_reason": "regular, no other time"})).Document
	has(t, ans, "Sam is seated with Ana.")
	if len(f.rows) != 1 || len(f.queue) != 0 {
		t.Fatalf("rows %d queue %d", len(f.rows), len(f.queue))
	}
	var ov *engine.Event
	for i, ev := range f.events {
		if ev.Kind == engine.KindConflictOverride {
			ov = &f.events[i]
		}
	}
	if ov == nil || ov.Reason != "regular, no other time" || ov.ActorUserID == "" || len(ov.ConflictingIDs) != 1 || ov.ConflictingIDs[0] != "blk1" {
		t.Fatalf("override event %+v", ov)
	}
}

// Outside a kept time, or with the block already open, seating is one tap as
// before (no reason asked).
func TestQueue_SeatOutsideKeptTimeNeedsNoReason(t *testing.T) {
	r := &rulerStore{fakeStore: newFake(t)}
	r.blocks = []engine.ProtectedBlock{{ID: "blk1", ResourceID: "st1", Type: "new", Start: jan14(t, 10, 30), End: jan14(t, 11, 30), UnlockBeforeMin: 60}}
	d := v2Deps(r)
	now := jan14(t, 10, 10) // the block opened at 09:30
	run(t, d, ask("queue_add", now, cashier, map[string]any{"first_name": "Sam", "service": "cut", "staff": "st1"}))
	seat := actionWithPrefix(t, run(t, d, ask("", now, cashier, nil)).Document, "seat_")
	has(t, run(t, d, ask(seat, now, cashier, nil)).Document, "Sam is seated with Ana.")
}

// A stale or forged reason post for a walk-in no longer queued is "gone".
func TestQueue_SeatWhyGone(t *testing.T) {
	r := &rulerStore{fakeStore: newFake(t)}
	d := v2Deps(r)
	has(t, run(t, d, ask("seatwhy_nope", jan14(t, 10, 0), cashier, map[string]any{"protected_reason": "x"})).Document, "no longer")
}

// The queue estimate places the whole visit (round 3): Bo has Room 1 until
// 11:00 and Room 2 is gone, so a tint walk-in is estimated at 11:00 with Ana
// and Room 1, not "10:10 Ana" (Ana alone is free). The seat says not yet.
func TestQueue_EstimateWaitsForTheRoom(t *testing.T) {
	r := v2Fake(t)
	f := r.fakeStore
	f.staff[2].Active = false
	f.staff = f.staff[:4] // Ana, Bo, provider, Room 1
	busy := f.add(t, "b", "st2", engine.Booked, jan14(t, 10, 0), 60, "Bo")
	busy.Holds = engine.PlanHolds(jan14(t, 10, 0), []engine.Segment{{Kind: engine.SegmentActive, Min: 60}},
		[]engine.Resource{f.staff[1].Resource, f.staff[3].Resource})
	f.rows["b"] = busy
	d := v2Deps(r)
	now := jan14(t, 10, 10)
	ans := run(t, d, ask("queue_add", now, cashier, map[string]any{"first_name": "Sam", "service": "tint", "staff": "any"}))
	if got := queueEstimates(ans.Document); len(got) != 1 || got[0] != "11:00 Ana · Room 1" {
		t.Fatalf("estimates %v, want 11:00 Ana · Room 1", got)
	}
	seat := actionWithPrefix(t, ans.Document, "seat_")
	has(t, run(t, d, ask(seat, now, cashier, nil)).Document, "The earliest is 11:00 with Ana · Room 1.")
	if len(f.rows) != 1 {
		t.Fatal("seated while the room is busy")
	}
	// the next walk-in (a plain trim) is not held up by the tint ahead: Bo
	// is busy, Ana is free now
	ans = run(t, d, ask("queue_add", now, cashier, map[string]any{"first_name": "Jo", "service": "trim", "staff": "any"}))
	got := queueEstimates(ans.Document)
	if len(got) != 2 || got[1] != "10:10 Ana" {
		t.Fatalf("estimates %v, want Jo at 10:10 with Ana (the tint is placed at 11:00)", got)
	}
	// and a second tint waits for the first one's room
	ans = run(t, d, ask("queue_add", now, cashier, map[string]any{"first_name": "Lee", "service": "tint", "staff": "any"}))
	got = queueEstimates(ans.Document)
	if len(got) != 3 || !strings.HasPrefix(got[2], "12:15 ") {
		t.Fatalf("estimates %v, want Lee from 12:15 (Room 1 is held by Sam 11:00-12:15)", got)
	}
}

// A wait that falls on another day says which day (round 3): after closing
// the board says "from Thu 09:00" and the queue "Thu 09:00 Ana".
func TestEstimate_OtherDayShowsTheDay(t *testing.T) {
	c := newCallFake(t)
	enqueue(c, "w1", 1, "Sam", jan14(t, 18, 0))
	now := jan14(t, 18, 0)
	doc := run(t, callDeps(c), Ask{View: ViewBoard, Locale: "en", Operator: cashier, Now: now}).Document
	has(t, doc, "from Thu 09:00")
	day := run(t, callDeps(c), Ask{View: ViewDay, Locale: "en", Operator: cashier, Now: now, Params: map[string]string{"date": "2026-01-14"}}).Document
	if got := queueEstimates(day); len(got) != 1 || got[0] != "Thu 09:00 Ana" {
		t.Fatalf("estimates %v", got)
	}
	// same day: no day name
	doc = run(t, callDeps(c), Ask{View: ViewBoard, Locale: "en", Operator: cashier, Now: jan14(t, 2, 0)}).Document
	has(t, doc, "from 09:00")
	lacks(t, doc, "Wed")
}

// Review M1 (round 3): seating follows the estimate's room. Sam (tint) is
// estimated with Ana and Room 1, Jo (tint) behind with Bo and Room 2. Seating
// Jo first must take Room 2, the room Jo's estimate counted on, not the
// lowest free room, or Sam's estimate (Room 1 now) is broken.
func TestQueue_SeatUsesTheEstimatedRoom(t *testing.T) {
	r := v2Fake(t)
	f := r.fakeStore
	f.staff[2].Active = false
	d := v2Deps(r)
	now := jan14(t, 10, 0)
	run(t, d, ask("queue_add", now, cashier, map[string]any{"first_name": "Sam", "service": "tint", "staff": "any"}))
	ans := run(t, d, ask("queue_add", now.Add(time.Minute), cashier, map[string]any{"first_name": "Jo", "service": "tint", "staff": "any"}))
	if got := queueEstimates(ans.Document); len(got) != 2 || got[0] != "10:01 Ana · Room 1" || got[1] != "10:01 Bo · Room 2" {
		t.Fatalf("estimates %v", got)
	}
	var seatJo string
	for _, c := range ans.Document.Components {
		if c["type"] == "button" && c["label"].(Component)["literal"] == "Seat Jo" {
			seatJo = c["action"].(string)
		}
	}
	if seatJo == "" {
		t.Fatal("no Seat Jo button")
	}
	has(t, run(t, d, ask(seatJo, now.Add(time.Minute), cashier, nil)).Document, "Jo is seated with Bo · Room 2.")
	ans = run(t, d, ask("", now.Add(time.Minute), cashier, nil))
	if got := queueEstimates(ans.Document); len(got) != 1 || got[0] != "10:01 Ana · Room 1" {
		t.Fatalf("Sam's estimate after Jo was seated: %v", got)
	}
}
