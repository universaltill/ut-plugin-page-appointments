package calendar

import (
	"strings"
	"testing"
	"time"

	"github.com/universaltill/ut-plugin-page-appointments/src/engine"
)

// Who does what on the calendar (owner 2026-12-16: "not everyone can do all
// the services"): in the fake shop Colour is done by Bo (st2) only.

func colourBoOnly(t *testing.T) *fakeStore {
	f := newFake(t)
	f.services[1].All, f.services[1].ResourceIDs = false, []string{"st2"}
	return f
}

// serviceChips are the labels of the toolbar's service chips (the second
// chips group).
func serviceChips(t testing.TB, d *Document) []string {
	t.Helper()
	n := 0
	for _, g := range compOf(t, d, "toolbar")["groups"].([]Component) {
		if g["kind"] != "chips" {
			continue
		}
		if n++; n == 2 {
			var out []string
			for _, it := range g["items"].([]Component) {
				out = append(out, lit(it["label"]))
			}
			return out
		}
	}
	return nil
}

func TestWhoDoes_ServiceChipShadesWhoCannot(t *testing.T) {
	f := colourBoOnly(t)
	deps := newDeps(f)
	now := jan14(t, 8, 0)
	d := run(t, deps, view(map[string]string{"view": "day", "staff": "all", "svc": "colour"}, manager, now)).Document
	g := gridOf(t, d)
	cols := g["columns"].([]Component)
	if lit(cols[0]["label"]) != "Ana" || cols[0]["shaded"] != true || len(cols[0]["notes"].([]Component)) != 1 ||
		lit(cols[0]["notes"].([]Component)[0]) != "Does not do Colour" {
		t.Fatalf("Ana's column %v", cols[0])
	}
	if cols[1]["shaded"] == true {
		t.Fatal("Bo's column is shaded")
	}
	if slotAt(g, 0, "10:00") != "" || slotAt(g, 1, "10:00") == "" {
		t.Fatal("Colour slots offered for Ana, or not for Bo")
	}
}

func TestWhoDoes_PersonChipShowsOnlyTheirServices(t *testing.T) {
	f := colourBoOnly(t)
	d := run(t, newDeps(f), view(map[string]string{"view": "day", "staff": "st1"}, manager, jan14(t, 8, 0))).Document
	svc := strings.Join(serviceChips(t, d), "|")
	if strings.Contains(svc, "Colour") || !strings.Contains(svc, "Cut") {
		t.Fatalf("Ana's service chips %s", svc)
	}
	d = run(t, newDeps(f), view(map[string]string{"view": "day", "staff": "st2"}, manager, jan14(t, 8, 0))).Document
	if svc := strings.Join(serviceChips(t, d), "|"); !strings.Contains(svc, "Colour") {
		t.Fatalf("Bo's service chips %s", svc)
	}
}

func TestWhoDoes_NewBookingOffersOnlyValidPairs(t *testing.T) {
	f := colourBoOnly(t)
	deps := newDeps(f)
	now := jan14(t, 8, 0)
	// New booking for Ana: Colour is not offered
	d := run(t, deps, ask("calnew_20260114_sst1", now, manager, nil)).Document
	if o := strings.Join(fieldOptions(d, "service"), ","); strings.Contains(o, "colour") || !strings.Contains(o, "cut") {
		t.Fatalf("services for Ana: %s", o)
	}
	// a slot for Colour: only Bo is offered as the person
	a := ask("calpick_d_20260114_all", now, manager, nil)
	a.Row = "t202601141000.kcolour"
	d = run(t, deps, a).Document
	if o := strings.Join(fieldOptions(d, "staff"), ","); o != "st2" {
		t.Fatalf("people for Colour: %s", o)
	}
	// a forged pair is refused plainly and nothing is written
	at := jan14(t, 10, 0).Format(time.RFC3339)
	d = run(t, deps, ask("create", now, manager, map[string]any{"staff": "st1", "service": "colour", "date": "2026-01-14", "first_name": "Eve", "time": at})).Document
	has(t, d, "That person does not do this service.")
	if len(f.rows) != 0 {
		t.Fatal("a booking was written for a person who does not do the service")
	}
}

// A booking made before the change keeps its person and time; its panel
// says plainly that the person no longer does that service.
func TestWhoDoes_ExistingBookingKeptAndFlagged(t *testing.T) {
	f := colourBoOnly(t)
	b := f.add(t, "b1", "st1", engine.Booked, jan14(t, 10, 0), 60, "Cy")
	b.Lines[0].SKU, b.Lines[0].Name = "colour", "Colour"
	f.rows["b1"] = b
	a := ask("calopen_d_20260114_all", jan14(t, 8, 0), manager, nil)
	a.Row = "bb1"
	d := run(t, newDeps(f), a).Document
	has(t, d, "Ana no longer does Colour. The booking stays")
	if got := blockTitles(gridOf(t, d), 0); len(got) != 1 || got[0] != "Cy" {
		t.Fatalf("Ana's blocks %v", got)
	}
}

// Tester round 2 (2026-12-17): a tap on a break, closed time or a column
// that cannot be booked did nothing. The grid now gives core a reason for
// each: the shade's own word, and the column's "Does not do X".
func TestGrid_TapReasons(t *testing.T) {
	f := colourBoOnly(t)
	f.staff[0].Breaks = map[time.Weekday][]engine.Window{time.Wednesday: {{StartMin: 13 * 60, EndMin: 14 * 60}}}
	f.staff[1].WorkingHours = map[time.Weekday][]engine.Window{time.Wednesday: {{StartMin: 10 * 60, EndMin: 17 * 60}}} // Bo starts later: closed 09-10
	d := run(t, newDeps(f), view(map[string]string{"view": "day", "staff": "all", "svc": "colour"}, manager, jan14(t, 8, 0))).Document
	g := gridOf(t, d)
	cols := g["columns"].([]Component)
	if lit(cols[0]["reason"]) != "Does not do Colour" || cols[1]["reason"] != nil {
		t.Fatalf("column reasons %v / %v", cols[0]["reason"], cols[1]["reason"])
	}
	why := map[string]bool{}
	for _, s := range g["shades"].([]Component) {
		r := lit(s["reason"])
		if r == "" {
			t.Fatalf("a shade without a reason: %v", s)
		}
		why[r] = true
	}
	if !why["Break"] || !why["Closed"] {
		t.Fatalf("shade reasons %v", why)
	}
}
