package calendar

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/universaltill/ut-plugin-page-appointments/src/engine"
)

// The Day list is gone (owner 2026-12-16: "the day list is not useful at
// all, just remove that"). What only it gave stays reachable: the walk-in
// queue on the Walk-ins and waiting list page, check-in / move / cancel in
// the grid's panel.
func TestDayList_GoneEverythingReachable(t *testing.T) {
	f := newFake(t)
	f.add(t, "b1", "st1", engine.Booked, jan14(t, 10, 0), 30, "Cy")
	d := newDeps(f)
	now := jan14(t, 8, 0)
	// the old address, the old date buttons: all the calendar now
	for _, a := range []Ask{
		view(map[string]string{"view": "list", "date": "2026-01-14"}, manager, now),
		ask("today", now, manager, nil),
		ask("day_20260115", now, manager, nil),
	} {
		doc := run(t, d, a).Document
		if !isCalendar(doc) {
			t.Fatalf("%s %v: not the calendar", a.Action, a.Params)
		}
		js, _ := json.Marshal(doc)
		if strings.Contains(string(js), "appt.cal.grid.list") || strings.Contains(string(js), `"view":"list"`) {
			t.Fatalf("a Day list entry is left: %s", js)
		}
	}
	// the walk-ins and waiting list are the page's Waiting list section
	// (src/app sections_test.go)
	// the walk-in queue lives there: add, then seat or drop
	wl := run(t, d, Ask{View: ViewWaitlist, Locale: "en", Operator: cashier, Now: now}).Document
	has(t, wl, "Walk-in queue")
	ans := run(t, d, Ask{View: ViewWaitlist, Action: "queue_add", Locale: "en", Operator: cashier, Now: now,
		Form: map[string]any{"first_name": "Sam", "service": "cut", "staff": "any"}}).Document
	has(t, ans, "Sam added to the queue.")
	if actionWithPrefix(t, ans, "seat_") == "" || actionWithPrefix(t, ans, "drop_") == "" {
		t.Fatal("no seat or drop on the walk-ins page")
	}
	// the panel keeps check-in, move and cancel
	a := ask("calopen_d_20260114_all", now, manager, nil)
	a.Row = "bb1"
	p := mustJSON(run(t, d, a).Document)
	for _, act := range []string{"k_do_checkin_b1", "k_move_b1", "k_ask_cancels_b1"} {
		if !strings.Contains(p, act) {
			t.Fatalf("panel lacks %s", act)
		}
	}
}

func mustJSON(d *Document) string { b, _ := json.Marshal(d); return string(b) }
