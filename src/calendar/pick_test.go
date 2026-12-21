package calendar

import (
	"testing"
	"time"

	"github.com/universaltill/ut-plugin-page-appointments/src/engine"
)

// Pick anywhere (owner 2026-12-16, Apple Calendar style): a drag over the
// grid posts the grid's select_action with the first slot's key and the
// dragged length; New booking opens with the person, day, start and that
// length, and save searches again.
func TestPick_GridOffersSelect(t *testing.T) {
	f := newFake(t)
	g := gridOf(t, run(t, newDeps(f), view(map[string]string{"view": "day", "date": "2026-01-14"}, manager, jan14(t, 8, 0))).Document)
	sa, _ := g["select_action"].(Component)
	if sa == nil || sa["action"] != "calsel_d_20260114_all" {
		t.Fatalf("select_action %v", g["select_action"])
	}
}

func pickAsk(t *testing.T, row string, minutes any, now time.Time) Ask {
	a := ask("calsel_d_20260114_all", now, manager, map[string]any{"minutes": minutes})
	a.Row = row
	return a
}

func TestPick_DragOpensNewBookingWithTheLength(t *testing.T) {
	f := newFake(t)
	d := newDeps(f)
	now := jan14(t, 8, 0)
	g := gridOf(t, run(t, d, view(map[string]string{"view": "day", "date": "2026-01-14"}, manager, now)).Document)
	doc := run(t, d, pickAsk(t, slotAt(g, 1, "11:00"), "75", now)).Document
	if fieldValue(doc, "minutes") != "75" || fieldValue(doc, "staff") != "st2" {
		t.Fatalf("minutes %v staff %v", fieldValue(doc, "minutes"), fieldValue(doc, "staff"))
	}
	has(t, doc, "11:00")
	// a length off the step, zero or silly is refused plainly
	for _, bad := range []any{"0", "7", "-15", "600", "x"} {
		lead := run(t, d, pickAsk(t, slotAt(g, 1, "11:00"), bad, now)).Document
		if !isCalendar(lead) {
			t.Fatalf("%v: not refused", bad)
		}
		has(t, lead, "That time is not on the calendar")
	}
}

// A drag that starts on a booking or in closed time has no slot key: the
// grid has none there, so a forged one is refused with the reason.
func TestPick_BusyAndClosedAreNotSelectable(t *testing.T) {
	f := newFake(t)
	f.add(t, "b1", "st1", engine.Booked, jan14(t, 10, 0), 60, "Cy")
	d := newDeps(f)
	now := jan14(t, 8, 0)
	doc := run(t, d, pickAsk(t, "t202601141000.sst1", "30", now)).Document
	has(t, doc, "No one is free at 10:00 any more.")
	doc = run(t, d, pickAsk(t, "t202601141800.sst1", "30", now)).Document
	has(t, doc, "No one is free at 18:00 any more.")
	// a length running into the next booking is refused at save, with the
	// longest that fits
	g := gridOf(t, run(t, d, view(map[string]string{"view": "day", "date": "2026-01-14"}, manager, now)).Document)
	form := run(t, d, pickAsk(t, slotAt(g, 0, "09:00"), "90", now)).Document
	if fieldValue(form, "minutes") != "90" {
		t.Fatalf("minutes %v", fieldValue(form, "minutes"))
	}
	at := jan14(t, 9, 0).Format(time.RFC3339)
	res := run(t, d, ask("createcal", now, manager, map[string]any{"staff": "st1", "service": "cut", "date": "2026-01-14", "first_name": "Eve", "time": at, "minutes": "90"})).Document
	has(t, res, "09:00 is no longer free")
	if len(f.rows) != 1 {
		t.Fatal("a clashing booking was written")
	}
}

// The spring-forward day: a 60-minute pick from 01:00 local is 60 real
// minutes (the grid length is axis minutes; New booking gets 60).
func TestPick_DSTDay(t *testing.T) {
	f := newFake(t)
	for d := time.Sunday; d <= time.Saturday; d++ {
		for i := range f.staff {
			f.staff[i].WorkingHours[d] = []engine.Window{{StartMin: 0, EndMin: 6 * 60}}
		}
	}
	d := newDeps(f)
	now := lt(t, 2026, time.March, 28, 20, 0)
	a := ask("calsel_d_20260329_all", now, manager, map[string]any{"minutes": "60"})
	a.Row = "t202603290000.sst1"
	doc := run(t, d, a).Document
	if fieldValue(doc, "minutes") != "60" {
		t.Fatalf("DST pick: %v", fieldValue(doc, "minutes"))
	}
}

func TestPick_CheckDocumentNeedsSlotAction(t *testing.T) {
	f := newFake(t)
	d := run(t, newDeps(f), view(map[string]string{"view": "day", "date": "2026-01-14"}, manager, jan14(t, 8, 0))).Document
	g := gridOf(t, d)
	delete(g, "slot_action")
	delete(g, "slots")
	errs := CheckDocument(*d)
	if len(errs) == 0 {
		t.Fatal("select_action without slot_action accepted")
	}
}
