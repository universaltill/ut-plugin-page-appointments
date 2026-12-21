package admin_test

import (
	"fmt"
	"strings"
	"testing"

	"github.com/universaltill/ut-plugin-page-appointments/src/admin"
	"github.com/universaltill/ut-plugin-page-appointments/src/engine"
	"github.com/universaltill/ut-plugin-page-appointments/src/store"
	"github.com/universaltill/ut-plugin-page-appointments/src/store/memdb"
)

// Hand test round 2 (2026-12-16).

// noticeTexts lists every notice of a document as "level key|literal".
func noticeTexts(d admin.Document) []string {
	var out []string
	for _, c := range d.Components {
		if n, ok := c.(admin.Notice); ok {
			out = append(out, n.Level+" "+n.Text.Key+n.Text.Literal)
		}
	}
	return out
}

// The refusal of a service without a person has its own message.
func TestErrorKey_ServiceNoPerson(t *testing.T) {
	if got := admin.ErrorKey(store.ErrServiceNoPerson); got != "appointments.admin.error.service_no_person" {
		t.Fatalf("ErrorKey = %s", got)
	}
}

// A service stored in an older shape (needs a room, names no person; the
// seed wrote it with SQL) can never be booked: the Services page warns,
// naming the service, instead of the booking form silently saying "No free
// time". A sound service gets no warning.
func TestServicesPage_WarnsAboutUnbookableService(t *testing.T) {
	db := memdb.New()
	ids := counter()
	repo := store.New(db, clk{}, ids, "till1")
	h := &admin.Handler{Repo: repo, NewID: ids}
	if _, err := db.Exec(ctx, store.SQLUpsertService, "colour", 75, 0, 1, 1, "", `[{"kind":"room"}]`); err != nil {
		t.Fatal(err)
	}
	if err := repo.SaveService(ctx, engine.Service{SKU: "cut", DurationMin: 30, Active: true, All: true}); err != nil {
		t.Fatal(err)
	}
	d := view(t, h, admin.ViewServices, "")
	ns := noticeTexts(d)
	if len(ns) != 1 || !strings.HasPrefix(ns[0], "warn ") || !strings.Contains(ns[0], "colour") {
		t.Fatalf("notices %v, want one warning naming colour", ns)
	}
	if strings.Contains(ns[0], "cut") {
		t.Fatalf("sound service warned about: %v", ns)
	}
}

// A service that needs a kind no active resource has (a room, with no room
// set up) can never be booked either: warned too.
func TestServicesPage_WarnsWhenNoResourceOfANeededKind(t *testing.T) {
	h, repo := newHandler(t)
	_ = repo.SaveResource(ctx, store.ResourceRecord{Resource: engine.Resource{ID: "p1", Kind: "practitioner", Active: true}, DisplayName: "Ana"})
	if err := repo.SaveService(ctx, engine.Service{SKU: "colour", DurationMin: 30, Active: true, All: true,
		Segments: []engine.Segment{{Kind: engine.SegmentActive, Min: 30}},
		Requires: []engine.Requirement{{Kind: "practitioner"}, {Kind: "room"}}}); err != nil {
		t.Fatal(err)
	}
	ns := noticeTexts(view(t, h, admin.ViewServices, ""))
	if len(ns) != 1 || !strings.Contains(ns[0], "colour") || !strings.HasPrefix(ns[0], "warn ") {
		t.Fatalf("notices %v, want a warning for colour (no room set up)", ns)
	}
	_ = repo.SaveResource(ctx, store.ResourceRecord{Resource: engine.Resource{ID: "r1", Kind: "room", Active: true}, DisplayName: "Room"})
	if ns := noticeTexts(view(t, h, admin.ViewServices, "")); len(ns) != 0 {
		t.Fatalf("warned with a room set up: %v", ns)
	}
}

// fieldNamesOf lists the field names of the form with action a.
func fieldNamesOf(d admin.Document, a string) []string {
	var out []string
	for _, c := range d.Components {
		if f, ok := c.(admin.Form); ok && f.Action == a {
			for _, x := range f.Fields {
				out = append(out, x.Name)
			}
		}
	}
	return out
}

// Breaks and rotating weeks get a form on the Hours page (they were seeded
// by SQL in the hand test): add a break to a weekday, clear a day's breaks;
// start a rota (week 1 begins on a date, N weeks, each a copy of the weekly
// hours so nothing changes until edited), add or clear a day of one week,
// stop the rota. Wrong input is refused with the invalid-input notice.
func TestHoursPage_BreaksAndRota(t *testing.T) {
	h, repo := newHandler(t)
	_ = repo.SaveResource(ctx, store.ResourceRecord{Resource: engine.Resource{ID: "r1", Kind: "practitioner", Active: true}, DisplayName: "Sam"})
	act(t, h, admin.ViewHours, admin.ActAddHours, map[string]any{"resource": "r1", "weekday": "1", "start": "09:00", "end": "17:00"})
	d := view(t, h, admin.ViewHours, "r1")
	for _, a := range []string{admin.ActAddBreak, admin.ActClearBreaks, admin.ActStartRota} {
		if len(fieldNamesOf(d, a)) == 0 {
			t.Fatalf("no form %s on the Hours page", a)
		}
	}
	if len(fieldNamesOf(d, admin.ActAddRotaHours)) != 0 {
		t.Fatal("rota week form shown without a rota")
	}

	// breaks
	wantNotice(t, act(t, h, admin.ViewHours, admin.ActAddBreak, map[string]any{"resource": "r1", "weekday": "1", "start": "12:00", "end": "12:30"}), "info", "appointments.admin.saved")
	rec, _ := repo.Resource(ctx, "r1")
	if got := rec.Breaks[1]; len(got) != 1 || got[0] != (engine.Window{StartMin: 720, EndMin: 750}) {
		t.Fatalf("breaks %v", rec.Breaks)
	}
	// the day's windows now read 09:00-12:00, 12:30-17:00 (2026-01-12 is a Monday)
	if ws := engine.WindowsFor(rec.Resource, engine.Date{Y: 2026, M: 1, D: 12}); len(ws) != 2 || ws[0].EndMin != 720 || ws[1].StartMin != 750 {
		t.Fatalf("windows %v", ws)
	}
	// an overlapping break is refused
	wantNotice(t, act(t, h, admin.ViewHours, admin.ActAddBreak, map[string]any{"resource": "r1", "weekday": "1", "start": "12:15", "end": "13:00"}), "error", "appointments.admin.error.invalid_input")
	act(t, h, admin.ViewHours, admin.ActClearBreaks, map[string]any{"resource": "r1", "weekday": "1"})
	if rec, _ = repo.Resource(ctx, "r1"); len(rec.Breaks) != 0 {
		t.Fatalf("breaks not cleared: %v", rec.Breaks)
	}

	// rota: two weeks from Monday 2026-01-12, each a copy of the weekly hours
	wantNotice(t, act(t, h, admin.ViewHours, admin.ActStartRota, map[string]any{"resource": "r1", "weeks": "2", "anchor": "2026-01-12"}), "info", "appointments.admin.saved")
	rec, _ = repo.Resource(ctx, "r1")
	if rec.Rota == nil || len(rec.Rota.Weeks) != 2 || rec.Rota.Anchor != (engine.Date{Y: 2026, M: 1, D: 12}) ||
		len(rec.Rota.Weeks[1][1]) != 1 || rec.Rota.Weeks[1][1][0] != (engine.Window{StartMin: 540, EndMin: 1020}) {
		t.Fatalf("rota %+v", rec.Rota)
	}
	d = view(t, h, admin.ViewHours, "r1")
	for _, a := range []string{admin.ActAddRotaHours, admin.ActClearRotaDay, admin.ActStopRota} {
		if len(fieldNamesOf(d, a)) == 0 {
			t.Fatalf("no form %s with a rota set", a)
		}
	}
	// week 2: off on Monday, works Tuesday 10:00-15:00
	act(t, h, admin.ViewHours, admin.ActClearRotaDay, map[string]any{"resource": "r1", "week": "2", "weekday": "1"})
	act(t, h, admin.ViewHours, admin.ActAddRotaHours, map[string]any{"resource": "r1", "week": "2", "weekday": "2", "start": "10:00", "end": "15:00"})
	rec, _ = repo.Resource(ctx, "r1")
	if ws := engine.WindowsFor(rec.Resource, engine.Date{Y: 2026, M: 1, D: 19}); len(ws) != 0 {
		t.Fatalf("week 2 Monday %v, want off", ws)
	}
	if ws := engine.WindowsFor(rec.Resource, engine.Date{Y: 2026, M: 1, D: 20}); len(ws) != 1 || ws[0] != (engine.Window{StartMin: 600, EndMin: 900}) {
		t.Fatalf("week 2 Tuesday %v", ws)
	}
	if ws := engine.WindowsFor(rec.Resource, engine.Date{Y: 2026, M: 1, D: 26}); len(ws) != 1 { // week 1 again
		t.Fatalf("week 1 Monday %v", ws)
	}
	// the page shows the rota
	d = view(t, h, admin.ViewHours, "r1")
	if !strings.Contains(fmt.Sprint(d), "10:00") {
		t.Fatalf("rota not shown: %v", d)
	}
	// refused input
	for _, f := range []map[string]any{
		{"resource": "r1", "weeks": "9", "anchor": "2026-01-12"},
		{"resource": "r1", "weeks": "0", "anchor": "2026-01-12"},
		{"resource": "r1", "weeks": "2", "anchor": "12/01/2026"},
	} {
		wantNotice(t, act(t, h, admin.ViewHours, admin.ActStartRota, f), "error", "appointments.admin.error.invalid_input")
	}
	wantNotice(t, act(t, h, admin.ViewHours, admin.ActAddRotaHours, map[string]any{"resource": "r1", "week": "3", "weekday": "2", "start": "10:00", "end": "15:00"}), "error", "appointments.admin.error.invalid_input")
	wantNotice(t, act(t, h, admin.ViewHours, admin.ActStartRota, map[string]any{"resource": "ghost", "weeks": "2", "anchor": "2026-01-12"}), "error", "appointments.admin.error.not_found")
	// stop: the weekly hours apply again
	act(t, h, admin.ViewHours, admin.ActStopRota, map[string]any{"resource": "r1"})
	if rec, _ = repo.Resource(ctx, "r1"); rec.Rota != nil {
		t.Fatalf("rota not stopped: %+v", rec.Rota)
	}
	// a rota day edit without a rota is refused
	wantNotice(t, act(t, h, admin.ViewHours, admin.ActAddRotaHours, map[string]any{"resource": "r1", "week": "1", "weekday": "2", "start": "10:00", "end": "15:00"}), "error", "appointments.admin.error.invalid_input")
}

// Review M3: starting rotating weeks over an existing rota would silently
// replace the edited weeks; it is refused until the rota is stopped.
func TestHoursPage_StartRotaDoesNotOverwrite(t *testing.T) {
	h, repo := newHandler(t)
	_ = repo.SaveResource(ctx, store.ResourceRecord{Resource: engine.Resource{ID: "r1", Kind: "practitioner", Active: true}, DisplayName: "Sam"})
	act(t, h, admin.ViewHours, admin.ActStartRota, map[string]any{"resource": "r1", "weeks": "2", "anchor": "2026-01-12"})
	act(t, h, admin.ViewHours, admin.ActAddRotaHours, map[string]any{"resource": "r1", "week": "2", "weekday": "2", "start": "10:00", "end": "15:00"})
	wantNotice(t, act(t, h, admin.ViewHours, admin.ActStartRota, map[string]any{"resource": "r1", "weeks": "3", "anchor": "2026-01-12"}), "error", "appointments.admin.error.rota_exists")
	rec, _ := repo.Resource(ctx, "r1")
	if rec.Rota == nil || len(rec.Rota.Weeks) != 2 || len(rec.Rota.Weeks[1][2]) != 1 {
		t.Fatalf("rota overwritten: %+v", rec.Rota)
	}
}

// Review L5: a service that needs a person while no active person is set up
// is warned about too.
func TestServicesPage_WarnsWhenNoActivePerson(t *testing.T) {
	h, repo := newHandler(t)
	_ = repo.SaveResource(ctx, store.ResourceRecord{Resource: engine.Resource{ID: "p1", Kind: "practitioner", Active: false}, DisplayName: "Ana"})
	_ = repo.SaveResource(ctx, store.ResourceRecord{Resource: engine.Resource{ID: "r1", Kind: "room", Active: true}, DisplayName: "Room"})
	if err := repo.SaveService(ctx, engine.Service{SKU: "colour", DurationMin: 30, Active: true, All: true,
		Segments: []engine.Segment{{Kind: engine.SegmentActive, Min: 30}},
		Requires: []engine.Requirement{{Kind: "practitioner"}, {Kind: "room"}}}); err != nil {
		t.Fatal(err)
	}
	if ns := noticeTexts(view(t, h, admin.ViewServices, "")); len(ns) != 1 || !strings.Contains(ns[0], "colour") {
		t.Fatalf("notices %v, want one warning (no active person)", ns)
	}
}
