//go:build !wasip1

package app_test

import (
	"bytes"
	"compress/gzip"
	"context"
	"fmt"
	"io"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/universaltill/ut-plugin-page-appointments/src/app"
	"github.com/universaltill/ut-plugin-page-appointments/src/engine"
	"github.com/universaltill/ut-plugin-page-appointments/src/store"
	"github.com/universaltill/ut-plugin-page-appointments/src/store/memdb"
)

// gridShop is monthShop with what decides the free times and the look of a
// day: working hours, a break, rotating weeks, a day off, time kept for a
// type, services of many lengths (with cleanup, in parts, with a room, for
// one person only, not active) and double bookings with their reason.
func gridShop(t *testing.T, step int) *memdb.DB {
	t.Helper()
	ctx := context.Background()
	db := monthShop(t)
	n := 0
	now := time.Date(2026, 3, 10, 7, 0, 0, 0, time.UTC)
	repo := store.New(db, fixedNow{now}, func() string { n++; return fmt.Sprintf("g-%d", n) }, "main")
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	loc, err := time.LoadLocation("Europe/London")
	must(err)
	week := func(ws ...engine.Window) map[time.Weekday][]engine.Window {
		m := map[time.Weekday][]engine.Window{}
		for d := time.Monday; d <= time.Saturday; d++ {
			m[d] = ws
		}
		return m
	}
	must(repo.SetWorkingHours(ctx, "st1", week(engine.Window{StartMin: 9 * 60, EndMin: 17*60 + 20})))
	must(repo.SetBreaks(ctx, "st1", week(engine.Window{StartMin: 12*60 + 10, EndMin: 12*60 + 50})))
	must(repo.SetWorkingHours(ctx, "st2", week(engine.Window{StartMin: 8 * 60, EndMin: 12 * 60}, engine.Window{StartMin: 13 * 60, EndMin: 20 * 60})))
	must(repo.SetRota(ctx, "st2", &engine.Rota{Anchor: engine.Date{Y: 2026, M: 3, D: 2}, Weeks: []map[time.Weekday][]engine.Window{
		{time.Monday: {{StartMin: 0, EndMin: 1440}}, time.Tuesday: {{StartMin: 7 * 60, EndMin: 15 * 60}}, time.Sunday: {{StartMin: 0, EndMin: 6 * 60}}},
		week(engine.Window{StartMin: 10 * 60, EndMin: 18 * 60})}}))
	must(repo.SetWorkingHours(ctx, "ch1", week(engine.Window{StartMin: 9 * 60, EndMin: 17 * 60})))
	must(repo.SetWorkingHours(ctx, "rm1", week(engine.Window{StartMin: 10 * 60, EndMin: 16 * 60})))
	at := func(m time.Month, d, h, mi int) time.Time { return time.Date(2026, m, d, h, mi, 0, 0, loc) }
	_, err = repo.AddTimeOff(ctx, "st1", at(3, 12, 0, 0), at(3, 13, 0, 0), "holiday")
	must(err)
	_, err = repo.AddTimeOff(ctx, "st2", at(3, 13, 14, 0), at(3, 13, 15, 10), "away")
	must(err)
	must(repo.SaveType(ctx, store.TypeRecord{AppointmentType: engine.AppointmentType{Code: "new", Name: "New client"}, Active: true}))
	for _, b := range []engine.ProtectedBlock{{ResourceID: "st1", Type: "new", Start: at(3, 11, 15, 0), End: at(3, 11, 16, 0), UnlockBeforeMin: 60},
		{ResourceID: "st2", Type: "new", Start: at(3, 10, 9, 0), End: at(3, 10, 10, 0), UnlockBeforeMin: 43200}} {
		_, err = repo.AddBlock(ctx, b)
		must(err)
	}
	person, room := engine.Requirement{Kind: engine.ResourcePractitioner}, engine.Requirement{Kind: engine.ResourceRoom}
	parts := []engine.Segment{{Kind: engine.SegmentActive, Min: 30}, {Kind: engine.SegmentProcessing, Min: 45}, {Kind: engine.SegmentActive, Min: 15}, {Kind: engine.SegmentBuffer, Min: 10}}
	for _, s := range []engine.Service{
		{SKU: "beard", DurationMin: 15, BufferMin: 10, All: true, Active: true},
		{SKU: "trim", DurationMin: 30, All: true, Active: true},
		{SKU: "long", DurationMin: 90, BufferMin: 15, ResourceIDs: []string{"st1"}, Active: true},
		{SKU: "day", DurationMin: 400, All: true, Active: true},
		{SKU: "colour", DurationMin: 90, BufferMin: 10, All: true, Active: true, Segments: parts},
		{SKU: "facial", DurationMin: 60, All: true, Active: true, Requires: []engine.Requirement{person, room}},
		{SKU: "old", DurationMin: 5, All: true, Active: false},
	} {
		must(repo.SaveService(ctx, s))
	}
	set, err := repo.Settings(ctx)
	must(err)
	set.SlotStepMin = step
	must(repo.SaveSettings(ctx, set))
	for i, day := range []time.Time{at(3, 10, 0, 0), at(3, 11, 0, 0), at(3, 14, 0, 0)} { // two visits at one time
		a, b := fmt.Sprintf("two-a%d", i), fmt.Sprintf("two-b%d", i)
		for _, id := range []string{a, b} {
			_, err = db.Exec(ctx, store.SQLInsertLine, id, 1, "colour", "Colour & <care>", 1, 2500, 90, 10, `[{"kind":"active","min":30},{"kind":"processing","min":45},{"kind":"active","min":15},{"kind":"buffer","min":10}]`)
			must(err)
			_, err = db.Exec(ctx, store.SQLInsertAppointment, id, "main", "own", "st1", day.Add(10*time.Hour).Unix(), day.Add(11*time.Hour+30*time.Minute).Unix(), 10, 0, "booked", "Tw"+string(rune('a'+i)), "GBP", "", 0, "", 1, "")
			must(err)
		}
		_, err = db.Exec(ctx, store.SQLInsertEvent, "ev-"+b, b, 1, "u1", "conflict_override", "booked", "booked", "Twins together", `["`+a+`"]`)
		must(err)
	}
	return db
}

// The day and the week answer the same, to the byte, as the code before they
// were made faster (7c25b86) answered (ut-docs#8351). GRID_GOLDEN=write
// writes testdata/grid_8351.gz again after a wanted change of the view.
func TestDayAndWeek_ShowWhatTheyShowedBefore(t *testing.T) {
	var got bytes.Buffer
	free := 0
	for _, step := range []int{15, 10} {
		db := gridShop(t, step)
		for _, now := range []time.Time{time.Date(2026, 3, 10, 7, 0, 0, 0, time.UTC), time.Date(2026, 3, 11, 11, 7, 30, 0, time.UTC)} {
			d := monthDeps(db)
			d.Now = now
			h := app.Handlers(d)
			for _, c := range []struct {
				date, staff, svc, locale string
				who                      map[string]any
			}{
				{"2026-03-10", "all", "", "en", mgr}, {"2026-03-11", "all", "", "en", mgr}, {"2026-03-12", "all", "", "en", mgr}, {"2026-03-13", "all", "", "ar", mgr},
				{"2026-03-14", "st1", "", "en", mgr}, {"2026-03-11", "st2", "", "en", mgr}, {"2026-03-11", "ch1", "", "en", mgr}, {"2026-03-04", "st3", "", "en", mgr},
				{"2026-03-11", "all", "beard", "en", mgr}, {"2026-03-11", "all", "long", "en", mgr}, {"2026-03-18", "all", "colour", "en", mgr}, {"2026-03-18", "all", "facial", "en", mgr},
				{"2026-03-18", "all", "day", "en", mgr}, {"2026-03-18", "all", "nosuch", "en", mgr}, {"2026-03-18", "me", "", "en", cash}, {"2026-03-16", "all", "", "en", cash},
				{"2026-03-04", "all", "", "en", mgr}, {"2026-03-29", "all", "", "en", mgr}, {"2026-10-25", "all", "", "en", mgr}, {"2026-10-25", "st2", "", "en", mgr},
				{"2026-04-05", "all", "", "en", mgr}, {"2026-04-06", "all", "", "en", mgr}, {"2026-12-10", "all", "", "en", mgr},
			} {
				for _, mode := range []string{"day", "week"} {
					p := map[string]string{"view": mode, "date": c.date, "staff": c.staff}
					if c.svc != "" {
						p["svc"] = c.svc
					}
					out := sendTo(t, h, "ui.view.ask", map[string]any{"view": "appointments.day", "locale": c.locale, "operator": c.who, "params": p})
					free += strings.Count(out, `"key":"t2026`)
					fmt.Fprintf(&got, "%s step %d, now %s, %s, staff %s, service %q, %s, %s: %s\n", mode, step, now.Format("01-02 15:04"), c.date, c.staff, c.svc, c.locale, c.who["role"], out)
				}
			}
		}
	}
	if free < 10000 {
		t.Fatalf("only %d free times in all answers: the shop is too empty to prove anything", free)
	}
	const file = "testdata/grid_8351.gz"
	if os.Getenv("GRID_GOLDEN") == "write" {
		var z bytes.Buffer
		w, _ := gzip.NewWriterLevel(&z, gzip.BestCompression)
		_, _ = w.Write(got.Bytes())
		_ = w.Close()
		if err := os.WriteFile(file, z.Bytes(), 0o644); err != nil {
			t.Fatal(err)
		}
		t.Logf("%d answers, %d free times, %d bytes", strings.Count(got.String(), "\n"), free, got.Len())
	}
	f, err := os.Open(file)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = f.Close() }()
	r, err := gzip.NewReader(f)
	if err != nil {
		t.Fatal(err)
	}
	want, err := io.ReadAll(r)
	if err != nil {
		t.Fatal(err)
	}
	g, w := strings.Split(got.String(), "\n"), strings.Split(string(want), "\n")
	if len(g) != len(w) {
		t.Fatalf("%d answers, want %d", len(g), len(w))
	}
	for i := range w {
		if g[i] == w[i] {
			continue
		}
		at := 0
		for at < len(g[i]) && at < len(w[i]) && g[i][at] == w[i][at] {
			at++
		}
		from := max(0, at-150)
		t.Errorf("%.90s\n differs at byte %d\n got %s\nwant %s", w[i], at, g[i][from:min(len(g[i]), at+150)], w[i][from:min(len(w[i]), at+150)])
	}
}
