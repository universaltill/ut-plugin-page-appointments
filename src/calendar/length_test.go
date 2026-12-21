package calendar

import (
	"testing"
	"time"

	"github.com/universaltill/ut-plugin-page-appointments/src/engine"
)

// Part C (owner 2026-12-16): a booking's length follows its service and can
// be changed for one booking in New booking, in its panel, or by dragging
// its block on the grid; a longer one is re-checked by the engine and
// refused plainly with the longest that fits. The fake shop: Ana (st1) and
// Bo (st2) work 09:00-17:00; Cut is 30 min + 5 buffer, Colour 60.

func formField(d *Document, action, name string) Component {
	for _, c := range d.Components {
		if c["type"] == "form" && (action == "" || c["action"] == action) {
			for _, f := range c["fields"].([]Component) {
				if f["name"] == name {
					return f
				}
			}
		}
	}
	return nil
}

func live(f *fakeStore) []Booking {
	var out []Booking
	for id, b := range f.rows {
		if !f.superseded[id] {
			out = append(out, b)
		}
	}
	return out
}

func TestLength_PanelStepperAndLonger(t *testing.T) {
	f := newFake(t)
	f.add(t, "b1", "st1", engine.Booked, jan14(t, 10, 0), 60, "Cy")
	f.add(t, "b2", "st1", engine.Booked, jan14(t, 11, 30), 30, "Dee")
	deps := newDeps(f)
	now := jan14(t, 8, 0)
	a := ask("calopen_d_20260114_all", now, manager, nil)
	a.Row = "bb1"
	d := run(t, deps, a).Document
	if formField(d, "k_len_b1", "minutes") != nil {
		t.Fatal("the stepper is open before Change length")
	}
	d = run(t, deps, ask("k_lenopen_b1", now, manager, nil)).Document
	lf := formField(d, "k_len_b1", "minutes")
	if lf == nil || lf["value"] != "60" || lf["step"] != 5 || lf["min"] != 5 || lf["max"] != 480 {
		t.Fatalf("panel length field = %v", lf)
	}
	// 75 min fits (the next booking is at 11:30)
	d = run(t, deps, ask("k_len_b1", now, manager, map[string]any{"minutes": "75"})).Document
	has(t, d, "Cy now 10:00-11:15 (75 min)")
	g := gridOf(t, d)
	if g["side_panel"] != true {
		t.Fatal("the answer is not the calendar with the panel open")
	}
	if !f.superseded["b1"] {
		t.Fatal("the old row still holds its time")
	}
	var nb Booking
	for _, b := range live(f) {
		if b.FirstName == "Cy" {
			nb = b
		}
	}
	if !nb.End.Equal(jan14(t, 11, 15)) || nb.SupersedesID != "b1" || nb.Lines[0].DurationMin != 75 {
		t.Fatalf("new row %+v", nb.Appointment)
	}
	// 120 min would run into Dee at 11:30: refused, the longest is 90
	before := len(f.rows)
	d = run(t, deps, ask("k_len_"+token(nb.ID), now, manager, map[string]any{"minutes": "120"})).Document
	has(t, d, "Not enough free time: next booking at 11:30.")
	has(t, d, "Longest possible here: 90 min.")
	if len(f.rows) != before {
		t.Fatal("a refused length was written")
	}
}

func TestLength_ClosingBreakAndShorter(t *testing.T) {
	f := newFake(t)
	f.add(t, "b1", "st1", engine.Booked, jan14(t, 16, 0), 30, "Cy")
	deps := newDeps(f)
	now := jan14(t, 8, 0)
	d := run(t, deps, ask("len_b1", now, manager, map[string]any{"minutes": "90"})).Document
	has(t, d, "Not enough free time: closing at 17:00. Longest possible here: 60 min.")
	// shorter always fits
	d = run(t, deps, ask("len_b1", now, manager, map[string]any{"minutes": "15"})).Document
	has(t, d, "Cy now 16:00-16:15 (15 min)")
	// a break
	f2 := newFake(t)
	f2.staff[0].Breaks = map[time.Weekday][]engine.Window{time.Wednesday: {{StartMin: 13 * 60, EndMin: 14 * 60}}}
	f2.add(t, "b1", "st1", engine.Booked, jan14(t, 12, 0), 30, "Cy")
	d = run(t, newDeps(f2), ask("len_b1", now, manager, map[string]any{"minutes": "75"})).Document
	has(t, d, "Not enough free time: break at 13:00. Longest possible here: 60 min.")
	for _, bad := range []string{"0", "481", "abc"} {
		d = run(t, deps, ask("len_"+token(live(f)[0].ID), now, manager, map[string]any{"minutes": bad})).Document
		has(t, d, "Give a length from 5 to 480 minutes.")
	}
}

func TestLength_GridDragAndScope(t *testing.T) {
	f := newFake(t)
	f.add(t, "b1", "st1", engine.Booked, jan14(t, 10, 0), 60, "Cy")
	done := f.add(t, "b9", "st2", engine.Completed, jan14(t, 9, 0), 30, "Old")
	_ = done
	deps := newDeps(f)
	now := jan14(t, 8, 0)
	d := run(t, deps, view(map[string]string{"view": "day", "staff": "all"}, manager, now)).Document
	g := gridOf(t, d)
	if gridAction(g, "resize_action") != "calsize_d_20260114_all" {
		t.Fatalf("resize action %q", gridAction(g, "resize_action"))
	}
	for _, b := range g["blocks"].([]Component) {
		want := lit(b["title"]) == "Cy"
		if (b["resizable"] == true) != want {
			t.Fatalf("block %s resizable=%v", lit(b["title"]), b["resizable"])
		}
	}
	a := ask("calsize_d_20260114_all", now, manager, map[string]any{"minutes": "90"})
	a.Row = "bb1"
	d = run(t, deps, a).Document
	has(t, d, "Cy now 10:00-11:30 (90 min)")
	gridOf(t, d)
	// a linked non-manager cannot change someone else's booking
	ls := &linkStore{fakeStore: f, links: []StaffLink{{ResourceID: "st2", UserID: "u-cash"}}}
	cy := live(f)[0]
	for _, b := range live(f) {
		if b.FirstName == "Cy" {
			cy = b
		}
	}
	a = ask("calsize_d_20260114_all", now, cashier, map[string]any{"minutes": "120"})
	a.Row = "b" + token(cy.ID)
	ld := newDeps(f)
	ld.Store = ls
	d = run(t, ld, a).Document
	has(t, d, "This booking is not on your calendar.")
	if l := visitLen(f.rows[cy.ID]); l != 90 {
		t.Fatalf("length changed by another person's sign-in: %d", l)
	}
}

// A service's own length is read when a booking is made: changing the
// service later never moves existing bookings; new bookings use the new one.
func TestLength_ServiceChangeKeepsExistingBookings(t *testing.T) {
	f := newFake(t)
	deps := newDeps(f)
	now := jan14(t, 8, 0)
	at := jan14(t, 10, 0).Format(time.RFC3339)
	form := map[string]any{"staff": "st1", "service": "cut", "date": "2026-01-14", "first_name": "Eve", "time": at}
	run(t, deps, ask("create", now, manager, form))
	f.services[0].DurationMin = 45 // the shop makes Cut longer
	eve := live(f)[0]
	if visitLen(eve) != 30 {
		t.Fatalf("existing booking length %d, want 30", visitLen(eve))
	}
	at2 := jan14(t, 13, 0).Format(time.RFC3339)
	form2 := map[string]any{"staff": "st1", "service": "cut", "date": "2026-01-14", "first_name": "Fay", "time": at2}
	run(t, deps, ask("create", now, manager, form2))
	for _, b := range live(f) {
		if b.FirstName == "Fay" && visitLen(b) != 45 {
			t.Fatalf("new booking length %d, want 45", visitLen(b))
		}
		if b.FirstName == "Eve" && visitLen(b) != 30 {
			t.Fatal("the service change moved Eve")
		}
	}
}

// New booking: the length shows the service's and can be changed for this
// booking; a 2 h service's free slots only start where 2 h fit (part C 4).
func TestLength_NewBookingOwnLengthAndTwoHourService(t *testing.T) {
	f := newFake(t)
	f.services = append(f.services, ServiceInfo{Service: engine.Service{SKU: "long", DurationMin: 120, All: true, Active: true}, Name: "Long"})
	f.add(t, "b1", "st1", engine.Booked, jan14(t, 13, 0), 30, "Cy")
	deps := newDeps(f)
	now := jan14(t, 8, 0)
	d := run(t, deps, view(map[string]string{"view": "day", "staff": "st1", "svc": "long"}, manager, now)).Document
	g := gridOf(t, d)
	// 11:00 fits (11:00-13:00), 11:15 does not (Cy at 13:00); 15:00 fits to 17:00, 15:15 does not
	for hm, want := range map[string]bool{"11:00": true, "11:15": false, "15:00": true, "15:15": false} {
		if got := slotAt(g, 0, hm) != ""; got != want {
			t.Errorf("2 h slot at %s offered=%v want %v", hm, got, want)
		}
	}
	a := ask(gridAction(g, "slot_action"), now, manager, nil)
	a.Row = slotAt(g, 0, "11:00")
	d = run(t, deps, a).Document
	if v := formField(d, "", "minutes"); v == nil || v["value"] != "120" {
		t.Fatalf("length prefilled %v, want the service's 120", v)
	}
	// this booking only: 45 min of Cut
	at := jan14(t, 9, 0).Format(time.RFC3339)
	run(t, deps, ask("create", now, manager, map[string]any{"staff": "st2", "service": "cut", "date": "2026-01-14", "first_name": "Eve", "time": at, "minutes": "45"}))
	for _, b := range live(f) {
		if b.FirstName == "Eve" && (visitLen(b) != 45 || b.BufferMin != 5) {
			t.Fatalf("own length: %d min + %d buffer, want 45 + 5", visitLen(b), b.BufferMin)
		}
	}
	if f.services[0].DurationMin != 30 {
		t.Fatal("the service changed")
	}
}

// Tester round 2 (2026-12-17): a refused length was hidden under its own
// open length popover and the field jumped back. Now the refusal closes the
// stepper, sits at the top of the panel, says what was tried, and offers the
// longest length that fits in one tap.
func TestLength_RefusalOnTopWithUseLongest(t *testing.T) {
	f := newFake(t)
	f.add(t, "b1", "st1", engine.Booked, jan14(t, 10, 0), 60, "Cy")
	f.add(t, "b2", "st1", engine.Booked, jan14(t, 11, 30), 30, "Dee")
	deps := newDeps(f)
	now := jan14(t, 8, 0)
	before := len(f.rows)
	d := run(t, deps, ask("k_len_b1", now, manager, map[string]any{"minutes": "120"})).Document
	if formField(d, "k_len_b1", "minutes") != nil {
		t.Fatal("the length stepper stays open over its own refusal")
	}
	if len(f.rows) != before {
		t.Fatal("a refused length was written")
	}
	// the panel is what follows the grid; its first part is the refusal
	var panel []Component
	for i, c := range d.Components {
		if c["type"] == "time_grid" {
			panel = d.Components[i+1:]
		}
	}
	if len(panel) < 2 || panel[0]["type"] != "notice" || panel[0]["level"] != "warn" {
		t.Fatalf("the refusal is not at the top of the panel: %v", panel)
	}
	if got := lit(panel[0]["text"]); got != "120 min does not fit. Not enough free time: next booking at 11:30. Longest possible here: 90 min." {
		t.Fatalf("refusal text %q", got)
	}
	use := panel[1]
	if use["type"] != "button" || use["action"] != "k_lenset_b1_90" || lit(use["label"]) != "Use longest possible (90 min)" {
		t.Fatalf("no one-tap longest: %v", use)
	}
	d = run(t, deps, ask("k_lenset_b1_90", now, manager, nil)).Document
	has(t, d, "Cy now 10:00-11:30 (90 min)")
	// a forged lenset is re-checked like a typed length
	nb := ""
	for _, b := range live(f) {
		if b.FirstName == "Cy" {
			nb = token(b.ID)
		}
	}
	d = run(t, deps, ask("k_lenset_"+nb+"_200", now, manager, nil)).Document
	has(t, d, "Longest possible here: 90 min.")
	// a lenset with no number is a plain range refusal
	d = run(t, deps, ask("lenset_"+nb+"_x", now, manager, nil)).Document
	has(t, d, "Give a length from 5 to 480 minutes.")
}
