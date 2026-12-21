package calendar

import (
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/universaltill/ut-plugin-page-appointments/src/engine"
)

// The calendar (0.8.0): Day, Week and Month drawn by core's toolbar,
// time_grid and month_grid; time selection by tapping a free slot; a
// booking's panel by tapping its block; the staff's own calendar.

// linkStore is the fake store with staff links (StaffLinker).
type linkStore struct {
	*fakeStore
	links []StaffLink
}

func (l *linkStore) StaffLinks() ([]StaffLink, error) {
	return append([]StaffLink(nil), l.links...), nil
}
func (l *linkStore) LinkStaff(s StaffLink) error {
	for _, o := range l.links {
		if o.ResourceID == s.ResourceID || o.UserID == s.UserID {
			return ErrLinked
		}
	}
	l.links = append(l.links, s)
	return nil
}
func (l *linkStore) UnlinkStaff(res string) error {
	var keep []StaffLink
	for _, o := range l.links {
		if o.ResourceID != res {
			keep = append(keep, o)
		}
	}
	l.links = keep
	return nil
}

func view(p map[string]string, op *Operator, now time.Time) Ask {
	if p["date"] == "" {
		p["date"] = "2026-01-14"
	}
	return Ask{View: ViewDay, Params: p, Locale: "en", Operator: op, Now: now}
}

func compOf(t testing.TB, d *Document, typ string) Component {
	t.Helper()
	for _, c := range d.Components {
		if c["type"] == typ {
			return c
		}
	}
	t.Fatalf("no %s in %s", typ, text(d))
	return nil
}

// gridOf is the calendar's time grid.
func gridOf(t testing.TB, d *Document) Component { t.Helper(); return compOf(t, d, "time_grid") }

func lit(c any) string {
	m, _ := c.(Component)
	if s, ok := m["literal"].(string); ok {
		return s
	}
	s, _ := m["key"].(string)
	return s
}

func colLabels(g Component) []string {
	var out []string
	for _, col := range g["columns"].([]Component) {
		out = append(out, lit(col["label"]))
	}
	return out
}

// slotKey is the key of column col's free slot at local hh:mm (the axis
// starts at 09:00 in the fake shop), or "".
func slotAt(g Component, col int, hm string) string {
	var h, m int
	fmt.Sscanf(hm, "%d:%d", &h, &m)
	at := (h-9)*60 + m
	sl, _ := g["slots"].([]Component)
	for _, s := range sl {
		if s["col"] == col && s["at"] == at {
			return s["key"].(string)
		}
	}
	return ""
}

func blockTitles(g Component, col int) []string {
	var out []string
	bl, _ := g["blocks"].([]Component)
	for _, b := range bl {
		if b["col"] == col {
			out = append(out, lit(b["title"]))
		}
	}
	return out
}

func gridAction(g Component, name string) string {
	a, _ := g[name].(Component)
	s, _ := a["action"].(string)
	return s
}

func TestCalendarDay_PeopleColumnsBlocksAndFreeSlots(t *testing.T) {
	f := newFake(t)
	f.add(t, "b1", "st1", engine.Booked, jan14(t, 10, 0), 60, "Cy")
	f.add(t, "b2", "st2", engine.Booked, jan14(t, 10, 0), 30, "Dee")
	d := run(t, newDeps(f), view(map[string]string{"view": "day", "staff": "all"}, manager, jan14(t, 8, 0))).Document
	g := gridOf(t, d)
	if cols := colLabels(g); len(cols) != 3 || cols[0] != "Ana" || cols[1] != "Bo" || cols[2] != "Provider Chair" {
		t.Fatalf("columns %v", cols)
	}
	if g["minutes"] != 8*60 || g["step_min"] != 15 {
		t.Fatalf("axis %v step %v", g["minutes"], g["step_min"])
	}
	if b := blockTitles(g, 0); len(b) != 1 || b[0] != "Cy" {
		t.Fatalf("Ana's blocks %v", b)
	}
	// Ana is busy 10:00-11:00, Bo 10:00-10:30 (+5 min buffer)
	if k := slotAt(g, 0, "10:30"); k != "" {
		t.Fatalf("Ana bookable at 10:30: %s", k)
	}
	if k := slotAt(g, 1, "10:45"); k != "t202601141045.sst2" {
		t.Fatalf("Bo 10:45 key %q", k)
	}
	if k := slotAt(g, 0, "11:00"); k != "t202601141100.sst1" {
		t.Fatalf("Ana 11:00 key %q", k)
	}
	// a provider-mastered chair takes no bookings here
	if k := slotAt(g, 2, "11:00"); k != "" {
		t.Fatalf("chair bookable: %s", k)
	}
	// a slot no service fits before closing is not offered (16:45 + 30 min)
	if k := slotAt(g, 0, "16:45"); k != "" {
		t.Fatalf("16:45 bookable: %s", k)
	}
	if a := gridAction(g, "slot_action"); a != "calpick_d_20260114_all" {
		t.Fatalf("slot action %s", a)
	}
	if a := gridAction(g, "block_action"); a != "calopen_d_20260114_all" {
		t.Fatalf("block action %s", a)
	}
	tb := compOf(t, d, "toolbar")
	if lit(tb["title"]) != "14 January 2026" {
		t.Fatalf("title %v", tb["title"])
	}
	// no table, no rows of buttons
	for _, c := range d.Components {
		if c["type"] == "table" || c["type"] == "button" {
			t.Fatalf("old calendar parts: %v", c["type"])
		}
	}
}

func TestCalendarDay_PastSlotsAndNow(t *testing.T) {
	f := newFake(t)
	d := run(t, newDeps(f), view(map[string]string{"view": "day", "staff": "st1"}, manager, jan14(t, 11, 5))).Document
	g := gridOf(t, d)
	if k := slotAt(g, 0, "11:00"); k != "" {
		t.Fatalf("past slot bookable")
	}
	if k := slotAt(g, 0, "11:15"); k == "" {
		t.Fatalf("next slot not bookable")
	}
	now := g["now"].(Component)
	if now["at"] != 125 || lit(now["label"]) != "11:05" {
		t.Fatalf("now %v", now)
	}
	if g["scroll_to"] != 65 {
		t.Fatalf("scroll_to %v", g["scroll_to"])
	}
}

func TestCalendarWeek_SevenDayColumns(t *testing.T) {
	f := newFake(t)
	f.add(t, "b1", "st1", engine.Booked, jan14(t, 11, 0), 30, "Cy")
	f.add(t, "b2", "st2", engine.Booked, lt(t, 2026, time.January, 16, 9, 30), 30, "Dee")
	d := run(t, newDeps(f), view(map[string]string{"view": "week", "staff": "all"}, manager, jan14(t, 8, 0))).Document
	g := gridOf(t, d)
	cols := g["columns"].([]Component)
	if len(cols) != 7 || lit(cols[0]["label"]) != "Mon" || lit(cols[0]["badge"]) != "12" || lit(cols[6]["badge"]) != "18" {
		t.Fatalf("columns %v", colLabels(g))
	}
	if cols[2]["current"] != true || cols[5]["shaded"] != true || cols[6]["shaded"] != true || cols[0]["shaded"] != nil {
		t.Fatalf("today/weekend marks %v", cols)
	}
	if p := cols[4]["params"].(map[string]string); p["view"] != "day" || p["date"] != "2026-01-16" {
		t.Fatalf("day link %v", p)
	}
	if b := blockTitles(g, 2); len(b) != 1 || b[0] != "Cy" {
		t.Fatalf("wed %v", b)
	}
	if b := blockTitles(g, 4); len(b) != 1 || b[0] != "Dee" {
		t.Fatalf("fri %v", b)
	}
	// everyone's week names the person on each block
	has(t, d, "Bo · Cut")
	// past days take no booking; a free time of any person is one slot
	if k := slotAt(g, 1, "10:00"); k != "" {
		t.Fatalf("past day slot %s", k)
	}
	if k := slotAt(g, 3, "10:00"); k != "t202601151000" {
		t.Fatalf("thu slot %q", k)
	}
	tb := compOf(t, d, "toolbar")
	if lit(tb["title"]) != "appt.cal.month.1" && lit(tb["title"]) != "January" {
		t.Fatalf("title %v", tb["title"])
	}
}

func TestCalendarMonth_DaysWithBookings(t *testing.T) {
	f := newFake(t)
	for i, n := range []string{"A", "B", "C", "D"} {
		f.add(t, "m"+n, "st1", engine.Booked, jan14(t, 9+i, 0), 30, n)
	}
	d := run(t, newDeps(f), view(map[string]string{"view": "month", "staff": "all"}, manager, jan14(t, 8, 0))).Document
	m := compOf(t, d, "month_grid")
	days := m["days"].([]Component)
	if len(days) != 35 || lit(days[0]["label"]) != "29" || days[0]["outside"] != true {
		t.Fatalf("%d days, first %v", len(days), days[0])
	}
	wed := days[16] // Mon 29 Dec + 16 = Wed 14 Jan
	if lit(wed["label"]) != "14" || wed["current"] != true || len(wed["lines"].([]Component)) != 3 {
		t.Fatalf("14th %v", wed)
	}
	has(t, d, "+1 more")
	if p := wed["params"].(map[string]string); p["view"] != "day" || p["date"] != "2026-01-14" {
		t.Fatalf("day link %v", p)
	}
}

// Owner 2026-12-16: the people on top as chips, the signed-in person chosen
// by default, the calendar under it; Everyone for a manager.
func TestCalendar_ChipsDefaultToTheSignedInPerson(t *testing.T) {
	l, deps := linked(t)
	l.links = append(l.links, StaffLink{ResourceID: "st2", UserID: "u-mgr"})
	now := jan14(t, 8, 0)
	d := run(t, deps, view(map[string]string{}, manager, now)).Document
	if cols := colLabels(gridOf(t, d)); len(cols) != 1 || cols[0] != "Bo" {
		t.Fatalf("default columns %v", cols)
	}
	chips := chipLabels(t, d)
	if strings.Join(chips, ",") != "appt.cal.grid.everyone,Ana,Bo,Provider Chair" {
		t.Fatalf("chips %v", chips)
	}
	// an unlinked manager starts on everyone
	other := &Operator{UserID: "u-other", Role: "manager"}
	d = run(t, deps, view(map[string]string{}, other, now)).Document
	if cols := colLabels(gridOf(t, d)); len(cols) != 3 {
		t.Fatalf("unlinked manager columns %v", cols)
	}
	// a linked non-manager has only their own chip
	d = run(t, deps, view(map[string]string{}, cashier, now)).Document
	if chips := chipLabels(t, d); len(chips) != 1 || chips[0] != "Ana" {
		t.Fatalf("cashier chips %v", chips)
	}
}

func chipLabels(t testing.TB, d *Document) []string {
	t.Helper()
	for _, g := range compOf(t, d, "toolbar")["groups"].([]Component) {
		if g["kind"] == "chips" && lit(g["label"]) != "" && len(g["items"].([]Component)) > 0 {
			var out []string
			for _, it := range g["items"].([]Component) {
				out = append(out, lit(it["label"]))
			}
			return out
		}
	}
	return nil
}

// prefStore remembers each sign-in's last calendar choice.
type prefStore struct {
	*fakeStore
	prefs map[string]string
}

func (p *prefStore) CalPref(u string) (string, error) { return p.prefs[u], nil }
func (p *prefStore) SaveCalPref(u, v string) error    { p.prefs[u] = v; return nil }

func TestCalendar_RemembersTheLastChoicePerSignIn(t *testing.T) {
	f := newFake(t)
	ps := &prefStore{fakeStore: f, prefs: map[string]string{}}
	deps := newDeps(f)
	deps.Store = ps
	now := jan14(t, 8, 0)
	run(t, deps, view(map[string]string{"view": "week", "staff": "st2"}, manager, now))
	d := run(t, deps, view(map[string]string{}, manager, now)).Document
	g := gridOf(t, d)
	if n := len(g["columns"].([]Component)); n != 7 {
		t.Fatalf("not the week again: %d columns", n)
	}
	has(t, d, "Bo")
	if ps.prefs["u-cash"] != "" {
		t.Fatal("another sign-in's choice changed")
	}
}

// tester (e) 2026-12-17: the chosen person survives a booking saved from
// the calendar (and its Back).
func TestCalendar_FilterSurvivesASave(t *testing.T) {
	f := newFake(t)
	ps := &prefStore{fakeStore: f, prefs: map[string]string{}}
	deps := newDeps(f)
	deps.Store = ps
	now := jan14(t, 8, 0)
	run(t, deps, view(map[string]string{"view": "day", "staff": "st2"}, manager, now))
	at := jan14(t, 11, 0).Format(time.RFC3339)
	d := run(t, deps, ask("createcal", now, manager, map[string]any{"staff": "st2", "service": "cut", "date": "2026-01-14", "first_name": "Eve", "time": at})).Document
	if cols := colLabels(gridOf(t, d)); len(cols) != 1 || cols[0] != "Bo" {
		t.Fatalf("after save %v", cols)
	}
	d = run(t, deps, ask("calnew_20260114_sst2", now, manager, nil)).Document
	if !hasAction(d, "cal_d_20260114_sst2") {
		t.Fatalf("Back loses the person: %s", text(d))
	}
}

// Tapping a free slot opens New booking with the person, the date and the
// time filled in; the time is searched again when the times are found and
// when the booking is saved, which lands back on the calendar.
func TestCalendarSlot_TapFindBook(t *testing.T) {
	f := newFake(t)
	f.add(t, "b1", "st1", engine.Booked, jan14(t, 10, 0), 60, "Cy")
	deps := newDeps(f)
	now := jan14(t, 8, 0)
	a := ask("calpick_d_20260114_all", now, manager, nil)
	a.Row = "t202601141030"
	d := run(t, deps, a).Document
	has(t, d, "Chosen time: Wed 2026-01-14 10:30")
	// Ana is busy at 10:30, so the first free person (Bo) is chosen
	if v := fieldValue(d, "staff"); v != "st2" {
		t.Fatalf("staff %v", v)
	}
	if v := fieldValue(d, "date"); v != "2026-01-14" {
		t.Fatalf("date %v", v)
	}
	act := actionWithPrefix(t, d, "findat_")
	if act != "findat_202601141030" {
		t.Fatalf("find action %s", act)
	}
	d = run(t, deps, ask(act, now, manager, map[string]any{"staff": "st2", "service": "cut", "date": "2026-01-14", "first_name": "Eve"})).Document
	want := jan14(t, 10, 30).Format(time.RFC3339)
	if v := fieldValue(d, "time"); v != want {
		t.Fatalf("time not preselected: %v", v)
	}
	d = run(t, deps, ask("createcal", now, manager, map[string]any{"staff": "st2", "service": "cut", "date": "2026-01-14", "first_name": "Eve", "time": want})).Document
	has(t, d, "Eve")
	gridOf(t, d) // back on the calendar
	n := 0
	for _, b := range f.rows {
		if b.FirstName == "Eve" && b.ResourceID == "st2" && b.Start.Equal(jan14(t, 10, 30)) {
			n++
		}
	}
	if n != 1 {
		t.Fatalf("booked %d", n)
	}
}

// A slot of one person's column, for a chosen service, fills both in.
func TestCalendarSlot_PersonAndServiceFromTheSlot(t *testing.T) {
	f := newFake(t)
	deps := newDeps(f)
	now := jan14(t, 8, 0)
	d := run(t, deps, view(map[string]string{"view": "day", "staff": "st2", "svc": "colour"}, manager, now)).Document
	g := gridOf(t, d)
	k := slotAt(g, 0, "16:00")
	if k != "t202601141600.sst2.kcolour" {
		t.Fatalf("16:00 key %q", k)
	}
	if slotAt(g, 0, "16:15") != "" {
		t.Fatal("colour (60 min) offered at 16:15")
	}
	a := ask(gridAction(g, "slot_action"), now, manager, nil)
	a.Row = k
	d = run(t, deps, a).Document
	if fieldValue(d, "staff") != "st2" || fieldValue(d, "service") != "colour" {
		t.Fatalf("staff %v service %v", fieldValue(d, "staff"), fieldValue(d, "service"))
	}
}

// The time is taken between the tap and the save: the save refuses it in
// plain words and nothing is written.
func TestCalendarSlot_TakenBetweenTapAndSave(t *testing.T) {
	f := newFake(t)
	deps := newDeps(f)
	now := jan14(t, 8, 0)
	at := jan14(t, 11, 0).Format(time.RFC3339)
	form := map[string]any{"staff": "st1", "service": "cut", "date": "2026-01-14", "first_name": "Eve", "time": at}
	d := run(t, deps, ask("findat_202601141100", now, manager, form)).Document
	if fieldValue(d, "time") != at {
		t.Fatal("not offered")
	}
	f.add(t, "other", "st1", engine.Booked, jan14(t, 11, 0), 30, "Zed") // another till took it
	before := len(f.rows)
	d = run(t, deps, ask("createcal", now, manager, form)).Document
	has(t, d, "That time overlaps")
	if len(f.rows) != before {
		t.Fatal("a clashing booking was written")
	}
	// tester (a) 2026-12-17: the refused time stays in view, the screen says
	// it changed, and no other time is chosen silently
	has(t, d, "11:00 is no longer free")
	if v := fieldValue(d, "time"); v != nil && v != "" {
		t.Fatalf("another time preselected: %v", v)
	}
}

// A chosen time the service does not fit says so and keeps the free times.
func TestCalendarSlot_ServiceDoesNotFitTheChosenTime(t *testing.T) {
	f := newFake(t)
	f.add(t, "b1", "st1", engine.Booked, jan14(t, 11, 0), 30, "Cy")
	d := run(t, newDeps(f), ask("findat_202601141030", jan14(t, 8, 0), manager,
		map[string]any{"staff": "st1", "service": "colour", "date": "2026-01-14", "first_name": "Eve"})).Document
	has(t, d, "10:30 is not free for Colour with Ana")
	if v := fieldValue(d, "time"); v != nil && v != "" {
		t.Fatal("a time was preselected")
	}
}

func TestCalendarSlot_RefusesTakenOffGridAndPastTimes(t *testing.T) {
	f := newFake(t)
	f.add(t, "b1", "st1", engine.Booked, jan14(t, 10, 0), 60, "Cy")
	f.add(t, "b2", "st2", engine.Booked, jan14(t, 10, 0), 60, "Dee")
	deps := newDeps(f)
	for key, want := range map[string]string{
		"t202601141000":       "No one is free at 10:00",
		"t202601141000.sst1":  "No one is free at 10:00",
		"t202601141007":       "not on the calendar",
		"t202601140800":       "not on the calendar",
		"tnonsense":           "not on the calendar",
		"t202601141100.knone": "not on the calendar",
		"t202601141100.x":     "not on the calendar",
	} {
		a := ask("calpick_d_20260114_all", jan14(t, 9, 0), manager, nil)
		a.Row = key
		d := run(t, deps, a).Document
		if !strings.Contains(text(d), want) {
			t.Fatalf("%s: lacks %q", key, want)
		}
		gridOf(t, d)
	}
}

// Tapping a block opens its panel beside the calendar; its actions come
// back to the calendar.
func TestCalendarBlock_OpensThePanel(t *testing.T) {
	f := newFake(t)
	f.add(t, "b1", "st1", engine.Booked, jan14(t, 10, 0), 60, "Cy")
	deps := newDeps(f)
	now := jan14(t, 8, 0)
	a := ask("calopen_d_20260114_all", now, manager, nil)
	a.Row = "bb1"
	d := run(t, deps, a).Document
	g := gridOf(t, d)
	if g["side_panel"] != true {
		t.Fatal("no side panel")
	}
	sel := false
	for _, b := range g["blocks"].([]Component) {
		sel = sel || b["selected"] == true
	}
	if !sel {
		t.Fatal("the open block is not marked")
	}
	has(t, d, "Cy")
	if c, _ := gridOf(t, d)["close_action"].(Component); c == nil || c["action"] != "cal_d_20260114_all" {
		t.Fatal("no Close")
	}
	ck := actionWithPrefix(t, d, "k_")
	d = run(t, deps, ask(ck, now, manager, nil)).Document
	gridOf(t, d) // the answer of a panel action is the calendar again
	// a gone or forged key says so on the calendar
	a.Row = "bnope"
	has(t, run(t, deps, a).Document, "no longer")
}

func TestCalendarPlus_OpensNewBookingForTheShownPerson(t *testing.T) {
	f := newFake(t)
	d := run(t, newDeps(f), ask("calnew_20260115_sst2", jan14(t, 8, 0), manager, nil)).Document
	if fieldValue(d, "staff") != "st2" || fieldValue(d, "date") != "2026-01-15" {
		t.Fatalf("staff %v date %v", fieldValue(d, "staff"), fieldValue(d, "date"))
	}
	// tester (f): the page title is the heading; no second "New booking"
	for _, c := range d.Components {
		if c["type"] == "heading" && lit(c["text"]) == "appt.cal.new_booking" {
			t.Fatal("New booking heading under the New booking title")
		}
	}
}

// --- the staff's own calendar -------------------------------------------

func linked(t testing.TB) (*linkStore, Deps) {
	f := newFake(t)
	f.add(t, "a1", "st1", engine.Booked, jan14(t, 10, 0), 30, "Cy")
	f.add(t, "b1", "st2", engine.Booked, jan14(t, 11, 0), 30, "Dee")
	f.add(t, "b2", "st2", engine.Booked, lt(t, 2026, time.January, 15, 9, 0), 30, "Finn")
	l := &linkStore{fakeStore: f, links: []StaffLink{{ResourceID: "st1", UserID: "u-cash"}}}
	d := newDeps(f)
	d.Store = l
	return l, d
}

func TestMyCalendar_StaffSeesOnlyTheirOwnBookings(t *testing.T) {
	_, deps := linked(t)
	now := jan14(t, 8, 0)
	for _, a := range []Ask{
		view(map[string]string{}, cashier, now),
		view(map[string]string{"view": "day", "staff": "all"}, cashier, now),
		view(map[string]string{"view": "week"}, cashier, now),
		view(map[string]string{"view": "month"}, cashier, now),
		view(map[string]string{"view": "day", "staff": "st2"}, cashier, now),
		ask("cal_w_20260114_all", now, cashier, nil),
		ask("cal_d_20260114_sst2", now, cashier, nil),
		ask("today", now, cashier, nil),
		{View: ViewToday, Locale: "en", Operator: cashier, Now: now},
	} {
		d := run(t, deps, a).Document
		lacks(t, d, "Dee")
		lacks(t, d, "Finn")
		if a.View != ViewToday && a.Params["view"] != "month" {
			if cols := colLabels(gridOf(t, d)); len(cols) != 1 && len(cols) != 7 {
				t.Fatalf("%s: columns %v", a.Action, cols)
			} else if len(cols) == 1 && cols[0] != "Ana" {
				t.Fatalf("%s: another person's column %v", a.Action, cols)
			}
		}
		has(t, d, "Cy")
	}
	// opening or moving someone else's booking by a forged post is refused
	for _, act := range []string{"open_b1", "move_b1", "ask_cancelc_b1", "do_checkin_b1"} {
		d := run(t, deps, ask(act, now, cashier, nil)).Document
		has(t, d, "not on your calendar")
		lacks(t, d, "Dee")
	}
	a := ask("calopen_d_20260114_all", now, cashier, nil)
	a.Row = "bb1"
	d := run(t, deps, a).Document
	has(t, d, "not on your calendar")
	lacks(t, d, "Dee")
	// their own booking opens with the actions their role allows
	d = run(t, deps, ask("open_a1", now, cashier, nil)).Document
	has(t, d, "10:00-10:30")
	// booking from their calendar can only be with them
	d = run(t, deps, ask("new", now, cashier, nil)).Document
	if opts := fieldOptions(d, "staff"); len(opts) != 1 || opts[0] != "st1" {
		t.Fatalf("staff options %v", opts)
	}
	// tester (c) 2026-12-17: a forged person is "not on your calendar", not
	// "does not do this service"
	d = run(t, deps, ask("find", now, cashier, map[string]any{"staff": "st2", "service": "cut", "date": "2026-01-14", "first_name": "Eve"})).Document
	has(t, d, "not on your calendar")
	lacks(t, d, "does not do this service")
	a = ask("calpick_d_20260114_all", now, cashier, nil)
	a.Row = "t202601141300.sst2"
	has(t, run(t, deps, a).Document, "not on your calendar")
}

func TestMyCalendar_ManagerKeepsAllStaffAndCanPickTheirOwn(t *testing.T) {
	l, deps := linked(t)
	l.links = append(l.links, StaffLink{ResourceID: "st2", UserID: "u-mgr"})
	now := jan14(t, 8, 0)
	d := run(t, deps, view(map[string]string{"view": "day", "staff": "all"}, manager, now)).Document
	has(t, d, "Dee")
	has(t, d, "Cy")
	d = run(t, deps, ask("cal_d_20260114_me", now, manager, nil)).Document
	if cols := colLabels(gridOf(t, d)); len(cols) != 1 || cols[0] != "Bo" {
		t.Fatalf("my columns %v", cols)
	}
}

func TestMyCalendar_UnlinkedSignInGetsAPlainMessage(t *testing.T) {
	_, deps := linked(t)
	other := &Operator{UserID: "u-new", Role: "cashier"}
	d := run(t, deps, ask("cal_d_20260114_me", jan14(t, 8, 0), other, nil)).Document
	has(t, d, "Your sign-in is not linked to anyone in the calendar yet")
	// an unlinked desk sign-in keeps the shop's calendar as before
	d = run(t, deps, view(map[string]string{"view": "day"}, other, jan14(t, 8, 0))).Document
	has(t, d, "Dee")
}

// --- manager: link a person to a till sign-in --------------------------

func TestStaffSignIns_LinkUnlinkOneToOne(t *testing.T) {
	l, deps := linked(t)
	deps.Users = func() ([]TillUser, error) {
		return []TillUser{{ID: "u-cash", Name: "Ana's login", Active: true}, {ID: "u-bo", Name: "Bo P", Active: true}, {ID: "u-old", Name: "Gone", Active: false}}, nil
	}
	now := jan14(t, 8, 0)
	d := run(t, deps, ask("links", now, manager, nil)).Document
	has(t, d, "Ana's login")
	if opts := fieldOptions(d, "user"); len(opts) != 1 || opts[0] != "u-bo" {
		t.Fatalf("free sign-ins %v (linked and inactive ones are not offered)", opts)
	}
	if opts := fieldOptions(d, "person"); len(opts) != 1 || opts[0] != "st2" {
		t.Fatalf("free people %v", opts)
	}
	d = run(t, deps, ask("link", now, manager, map[string]any{"person": "st2", "user": "u-bo"})).Document
	has(t, d, "Bo is linked to Bo P")
	if len(l.links) != 2 || l.links[1].LinkedBy != "u-mgr" {
		t.Fatalf("%+v", l.links)
	}
	// one sign-in, one person
	d = run(t, deps, ask("link", now, manager, map[string]any{"person": "st2", "user": "u-cash"})).Document
	has(t, d, "already linked")
	d = run(t, deps, ask("unlink_st1", now, manager, nil)).Document
	has(t, d, "Ana is no longer linked")
	if len(l.links) != 1 || l.links[0].ResourceID != "st2" {
		t.Fatalf("%+v", l.links)
	}
	// the unlinked sign-in now gets the plain message, not Ana's calendar
	d = run(t, deps, ask("cal_d_20260114_me", now, cashier, nil)).Document
	has(t, d, "not linked")
	// only a manager links
	for _, act := range []string{"links", "link", "unlink_st2"} {
		d = run(t, deps, ask(act, now, cashier, map[string]any{"person": "st1", "user": "u-cash"})).Document
		has(t, d, "manager")
	}
	if len(l.links) != 1 {
		t.Fatalf("a cashier changed links: %+v", l.links)
	}
}

func TestStaffSignIns_WithoutTheStaffList(t *testing.T) {
	_, deps := linked(t)
	d := run(t, deps, ask("links", jan14(t, 8, 0), manager, nil)).Document
	has(t, d, "did not share its list of sign-ins")
}

// tester (g) 2026-12-17: the self-order kiosk's sign-in is never offered.
func TestStaffSignIns_KioskIsNotOffered(t *testing.T) {
	_, deps := linked(t)
	deps.Users = func() ([]TillUser, error) {
		return []TillUser{{ID: "kiosk", Name: "Self-order kiosk", Active: true}, {ID: "u-bo", Name: "Bo P", Active: true}}, nil
	}
	d := run(t, deps, ask("links", jan14(t, 8, 0), manager, nil)).Document
	lacks(t, d, "Self-order kiosk")
	if opts := fieldOptions(d, "user"); len(opts) != 1 || opts[0] != "u-bo" {
		t.Fatalf("sign-ins %v", opts)
	}
	d = run(t, deps, ask("link", jan14(t, 8, 0), manager, map[string]any{"person": "st2", "user": "kiosk"})).Document
	lacks(t, d, "is linked to")
}

func fieldValue(d *Document, name string) any {
	for _, c := range d.Components {
		if c["type"] == "form" {
			for _, f := range c["fields"].([]Component) {
				if f["name"] == name {
					return f["value"]
				}
			}
		}
	}
	return nil
}

func fieldOptions(d *Document, name string) []string {
	var out []string
	for _, c := range d.Components {
		if c["type"] == "form" {
			for _, f := range c["fields"].([]Component) {
				if f["name"] == name {
					for _, o := range f["options"].([]Component) {
						out = append(out, o["value"].(string))
					}
				}
			}
		}
	}
	return out
}

// slowWeek fails every read longer than a day (the host deadline on a week).
type slowWeek struct{ *prefStore }

func (s slowWeek) Bookings(from, to time.Time) ([]Booking, error) {
	if to.Sub(from) > 26*time.Hour {
		return nil, errors.New("host deadline")
	}
	return s.prefStore.Bookings(from, to)
}

// Final review 2026-12-21 B1: the chosen view was saved before the page was
// drawn, so a week that failed to draw was opened again on every later visit
// and the toolbar that switches back never came. A choice is remembered only
// once its page has drawn.
func TestCalendar_AFailedDrawIsNotRemembered(t *testing.T) {
	f := newFake(t)
	f.add(t, "b1", "st1", engine.Booked, jan14(t, 10, 0), 30, "Zoe")
	ps := &prefStore{fakeStore: f, prefs: map[string]string{}}
	deps := newDeps(f)
	deps.Store = slowWeek{ps}
	now := jan14(t, 8, 0)
	if _, err := deps.Handle(view(map[string]string{"view": "week"}, manager, now)); err == nil {
		t.Fatal("the week drew although its read failed")
	}
	if v := ps.prefs[manager.UserID]; v != "" {
		t.Fatalf("a week that did not draw was remembered: %q", v)
	}
	d := run(t, deps, view(map[string]string{}, manager, now)).Document
	if n := len(gridOf(t, d)["columns"].([]Component)); n == 7 {
		t.Fatal("the next open is the failing week again")
	}
	compOf(t, d, "toolbar")
	has(t, d, "Zoe")
}
