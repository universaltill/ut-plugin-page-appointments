package calendar

import (
	"strings"
	"testing"

	"github.com/universaltill/ut-plugin-page-appointments/src/engine"
)

// Independent tester round 3 (2026-12-16 evening, tester3-browser-1217.md):
// the plugin-side findings.

// Finding 2: in Persian (RTL) a time range read "11:30–11:00": the start is
// drawn on the reading side's far end. Every range is an LTR isolate in an
// RTL language (U+2066 ... U+2069), so it reads start first.
func TestRound4_RTLTimeRangesAreIsolated(t *testing.T) {
	f := newFake(t)
	f.add(t, "a", "st1", engine.Booked, jan14(t, 11, 0), 30, "Ana")
	d := newDeps(f)
	a := view(map[string]string{"view": "day"}, manager, now8())
	a.Locale = "fa"
	g := gridOf(t, run(t, d, a).Document)
	var tm string
	for _, b := range g["blocks"].([]Component) {
		tm = lit(b["time"])
	}
	if tm != "⁦11:00–11:30⁩" {
		t.Fatalf("fa block time = %q, want an LTR isolate around 11:00–11:30", tm)
	}
	// the panel's when row too
	a = view(map[string]string{"view": "day"}, manager, now8())
	a.Locale = "fa"
	a.Action = "open_a"
	txt := text(run(t, d, a).Document)
	if !strings.Contains(txt, "⁦11:00-11:30⁩") {
		t.Fatalf("fa panel: no isolated range:\n%s", txt)
	}
	// English is unchanged
	en := gridOf(t, run(t, d, view(map[string]string{"view": "day"}, manager, now8())).Document)
	for _, b := range en["blocks"].([]Component) {
		if got := lit(b["time"]); got != "11:00–11:30" {
			t.Fatalf("en block time = %q", got)
		}
	}
}

// Finding 3: Set customer from the calendar panel came back as the bare
// booking page; it now returns to the grid with the panel open.
func TestRound4_SetCustomerFromThePanelStaysOnTheGrid(t *testing.T) {
	cs, d := custDeps(t, true)
	cs.add(t, "lee1", "st1", engine.InService, jan14(t, 14, 0), 30, "Lee")
	// opening the picker from the panel's customer line
	doc := run(t, d, ask(stickPrefix+"custopen_lee1", now8(), cashier, nil)).Document
	if !isCalendar(doc) {
		t.Fatalf("Set customer opened outside the calendar:\n%s", text(doc))
	}
	if !hasAction(doc, stickPrefix+SetCustomerAction+"lee1") {
		t.Fatalf("no picker form in the panel: %v", actionsOf(doc))
	}
	a := ask(stickPrefix+SetCustomerAction+"lee1", now8(), cashier, map[string]any{"customer": "c-ravi"})
	doc = run(t, d, a).Document
	if !isCalendar(doc) {
		t.Fatalf("Set customer left the calendar:\n%s", text(doc))
	}
	has(t, doc, "Ravi is the customer of this booking.")
	if cs.rows["lee1"].CustomerRef != "c-ravi" {
		t.Fatal("not linked")
	}
	// the picker is folded away again after saving
	if hasAction(doc, stickPrefix+SetCustomerAction+"lee1") {
		t.Fatal("the picker stays open after Set customer")
	}
}

// Findings 3 and 6: the panel's customer box is one line ("Customer: Lee ·
// Set customer", "Customer: Ravi · Change"), never a second green button,
// and never "Save customer" on a booking that is already linked.
func TestRound4_PanelCustomerIsOneLine(t *testing.T) {
	cs, d := custDeps(t, true)
	cs.add(t, "lee1", "st1", engine.InService, jan14(t, 14, 0), 30, "Lee")
	b := cs.add(t, "rav1", "st2", engine.InService, jan14(t, 14, 0), 30, "")
	b.CustomerRef = "c-ravi"
	cs.rows["rav1"] = b
	for id, want := range map[string]string{"lee1": "Customer: Lee · Set customer", "rav1": "Customer: Ravi · Change"} {
		doc := run(t, d, ask("open_"+id, now8(), cashier, nil)).Document
		var line Component
		forms := 0
		for _, c := range doc.Components {
			if c["type"] == "button" && c["action"] == "custopen_"+id {
				line = c
			}
			if c["type"] == "form" {
				forms++
			}
		}
		if line == nil || lit(line["label"]) != want || line["style"] != "secondary" {
			t.Fatalf("%s: customer line = %v, want a secondary %q", id, line, want)
		}
		if forms != 0 {
			t.Fatalf("%s: the closed panel draws %d form(s); the picker opens on tap", id, forms)
		}
		if strings.Contains(text(doc), "Save customer") {
			t.Fatalf("%s: Save customer is gone", id)
		}
	}
}

// Finding 4: New booking > Book with nothing picked: the red message sits
// right under the Book button, not at the top of a long page.
func TestRound4_BookErrorSitsUnderTheBookButton(t *testing.T) {
	_, d := custDeps(t, true)
	doc := run(t, d, ask("create", now8(), cashier, createForm("st1", "cut", "2026-01-14", "", iso(jan14(t, 10, 0))))).Document
	errAt, formAt := -1, -1
	for i, c := range doc.Components {
		if c["type"] == "notice" && c["level"] == "error" {
			errAt = i
		}
		if c["type"] == "form" {
			formAt = i
		}
	}
	if errAt < 0 || formAt < 0 || errAt != formAt+1 {
		t.Fatalf("error notice at %d, last form at %d: want the error right after the form", errAt, formAt)
	}
}

// Finding 7: every visit of the day done is not "Nothing booked today".
func TestRound4_TodayAllDone(t *testing.T) {
	f := newFake(t)
	f.add(t, "a", "st1", engine.Completed, jan14(t, 8, 0), 30, "Ana")
	f.add(t, "b", "st2", engine.Completed, jan14(t, 8, 30), 30, "Bo")
	d := newDeps(f)
	doc := run(t, d, Ask{View: ViewToday, Locale: "en", Now: jan14(t, 9, 50), Operator: cashier}).Document
	has(t, doc, "All done for today")
	has(t, doc, "2 visits done.")
	lacks(t, doc, "Nothing booked today")
	f.rows = map[string]Booking{}
	f.add(t, "c", "st1", engine.Completed, jan14(t, 8, 0), 30, "Cy")
	has(t, run(t, d, Ask{View: ViewToday, Locale: "en", Now: jan14(t, 9, 50), Operator: cashier}).Document, "1 visit done.")
}

// Finding 8: the Take to till heading names the visit as its row does (the
// linked customer's first name, not the first name typed at booking).
func TestRound4_TakeToTillHeadingUsesTheRowName(t *testing.T) {
	cs, d := custDeps(t, true)
	cs.handoff = true
	b := cs.add(t, "v1", "st1", engine.InService, jan14(t, 14, 0), 30, "Lee")
	b.CustomerRef = "c-ravi"
	cs.rows["v1"] = b
	doc := run(t, d, tillAsk(t, "")).Document
	has(t, doc, "Take to till: 14:00, Ravi")
	lacks(t, doc, "Take to till: 14:00, Lee")
}

// Finding 12: plain wording with plural forms and a readable date.
func TestRound4_Wording(t *testing.T) {
	f := newFake(t)
	f.queue = []Queued{{FirstName: "Sam", ServiceSKU: "cut", Walkin: engine.Walkin{ID: "w1", Seq: 1, DurationMin: 30}}}
	d := newDeps(f)
	ov := Ask{View: ViewToday, Locale: "en", Now: jan14(t, 9, 50), Operator: cashier}
	has(t, run(t, d, ov).Document, "1 walk-in waiting.")
	f.queue = append(f.queue, Queued{FirstName: "Bo", ServiceSKU: "cut", Walkin: engine.Walkin{ID: "w2", Seq: 2, DurationMin: 30}})
	has(t, run(t, d, ov).Document, "2 walk-ins waiting.")
	find := run(t, d, ask("find", now8(), cashier, createForm("st1", "cut", "2026-01-14", "Ana", ""))).Document
	txt := text(find)
	if !strings.Contains(txt, "free times on Wed 14 Jan.") || strings.Contains(txt, "2026-01-14:") {
		t.Fatalf("find times wording:\n%s", txt)
	}
}
