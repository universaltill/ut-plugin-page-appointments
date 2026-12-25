//go:build !wasip1

package app_test

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"
	_ "time/tzdata"

	"github.com/universaltill/ut-plugin-page-appointments/src/app"
	"github.com/universaltill/ut-plugin-page-appointments/src/engine"
	"github.com/universaltill/ut-plugin-page-appointments/src/store"
	"github.com/universaltill/ut-plugin-page-appointments/src/store/memdb"
)

// readDB notes the size of the answers of the database.
type readDB struct {
	store.DB
	total, largest int
}

func (c *readDB) Query(ctx context.Context, q string, a ...any) ([]byte, error) {
	b, err := c.DB.Query(ctx, q, a...)
	c.total += len(b)
	c.largest = max(c.largest, len(b))
	return b, err
}

// monthShop is a shop with everything the month view treats in its own way:
// every state, moved visits, visits over midnight and in the hours around a
// clock change, linked customers, a person who left with visits in March
// only, one who left and is only a second person of a visit, a chair that
// leads visits, and a cashier linked to one person.
func monthShop(t *testing.T) *memdb.DB {
	t.Helper()
	ctx := context.Background()
	db := memdb.New()
	n := 0
	repo := store.New(db, fixedNow{time.Date(2026, 3, 10, 7, 0, 0, 0, time.UTC)}, func() string { n++; return fmt.Sprintf("s-%d", n) }, "main")
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	for _, r := range []struct {
		id, kind, name string
		active         bool
	}{{"st1", "staff", "Ana", true}, {"st2", "practitioner", "Ben", true}, {"st3", "staff", "Left in March", false}, {"st4", "staff", "Second person", false},
		{"st5", "staff", "Left long ago", false}, {"ch1", "chair", "Chair", true}, {"rm1", "room", "Room", true}} {
		must(repo.SaveResource(ctx, store.ResourceRecord{Resource: engine.Resource{ID: r.id, Kind: r.kind, Active: r.active}, DisplayName: r.name}))
	}
	must(repo.SaveService(ctx, engine.Service{SKU: "cut", DurationMin: 30, All: true, Active: true}))
	must(repo.LinkStaff(ctx, store.StaffLink{ResourceID: "st2", UserID: "u2", LinkedBy: "u1", At: time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)}))
	exec := func(q string, a ...any) {
		t.Helper()
		_, err := db.Exec(ctx, q, a...)
		must(err)
	}
	loc, err := time.LoadLocation("Europe/London")
	must(err)
	states := []engine.State{engine.Booked, engine.Confirmed, engine.CheckedIn, engine.InService, engine.Completed, engine.CancelledByClient, engine.CancelledByShop, engine.NoShow}
	put := func(id, lead string, start time.Time, min int, st engine.State, name, supersedes string, holds ...string) {
		t.Helper()
		end := start.Add(time.Duration(min) * time.Minute)
		for i, h := range holds {
			exec(store.SQLInsertHold, id, i+1, h, "staff", "active", start.Unix(), end.Unix())
		}
		exec(store.SQLInsertLine, id, 1, "cut", "Cut", 1, 2500, min, 5, "")
		exec(store.SQLInsertAppointment, id, "main", "own", lead, start.Unix(), end.Unix(), 5, 0, string(st), name, "GBP", "", 0, supersedes, 1, "")
	}
	leads := []string{"st1", "st2", "st1", "st2", "ch1"}
	k := 0
	for d := time.Date(2026, 2, 20, 0, 0, 0, 0, loc); d.Before(time.Date(2026, 4, 9, 0, 0, 0, 0, loc)); d = d.AddDate(0, 0, 1) {
		for i := 0; i < (d.Day()*7)%9; i++ {
			k++
			name := string(rune('A'+k%26)) + "a"
			if k%11 == 0 {
				name = "" // no first name: the pack's word for a walk-in
			}
			start := time.Date(d.Year(), d.Month(), d.Day(), 9+(k*5)%9, 15*(k%4), 0, 0, loc)
			id := fmt.Sprintf("v%03d", (k*389)%1000) // ids in another order than the times
			put(id, leads[k%5], start, 30, states[(k*3)%len(states)], name, "")
			switch k % 7 {
			case 1: // moved: only the new row counts
				put(id+"-m", leads[k%5], start.Add(26*time.Hour), 30, engine.Booked, name, id)
			case 2:
				must(repo.LinkCustomer(ctx, store.CustomerLink{AppointmentID: id, CustomerRef: []string{"c-1", "c-2"}[k%2], Source: "desk", At: start, Until: start}))
			}
		}
	}
	at := func(m time.Month, d, h, mi int) time.Time { return time.Date(2026, m, d, h, mi, 0, 0, loc) }
	put("left", "st3", at(3, 4, 10, 0), 30, engine.Completed, "Lou", "")
	put("second", "st1", at(3, 5, 10, 0), 30, engine.Booked, "Mia", "", "st1", "st4")
	put("night-in", "st1", at(2, 22, 23, 50), 60, engine.Booked, "Early", "") // starts the day before the grid
	put("night-out", "st1", at(4, 5, 23, 50), 60, engine.Booked, "Late", "")
	put("after", "st1", at(4, 6, 0, 0), 30, engine.Booked, "After", "")
	for i, h := range []int{0, 1, 2, 23} { // the clocks go forward on the 29th
		put(fmt.Sprintf("dst%d", i), "st2", at(3, 29, h, 30), 30, engine.Booked, fmt.Sprintf("D%d", h), "")
		put(fmt.Sprintf("oct%d", i), "st2", at(10, 25, h, 30), 30, engine.Booked, fmt.Sprintf("O%d", h), "")
	}
	return db
}

func monthDeps(db store.DB) app.Deps {
	m := 0
	return app.Deps{DB: db, Catalogue: catAll{}, Receipts: rec{}, Pub: &pub{},
		ShopCurrency: func() (string, error) { return "GBP", nil },
		Customers: func(ids []string) (map[string]string, error) { // core knows one of the two
			return map[string]string{"c-1": "Core name"}, nil
		},
		IDs: func() string { m++; return fmt.Sprintf("id-%d", m) },
		Now: time.Date(2026, 3, 10, 7, 0, 0, 0, time.UTC)}
}

// The month view answers the same, to the byte, as before the read was cut to
// what it shows (ut-docs#8351): testdata/month_8351.json was written by the
// code before that change (97b06ff). MONTH_GOLDEN=write writes it again after
// a wanted change of the view.
func TestMonthView_ShowsWhatItShowedBefore(t *testing.T) {
	h := app.Handlers(monthDeps(monthShop(t)))
	var got bytes.Buffer
	for _, c := range []struct {
		date, staff string
		who         map[string]any
	}{
		{"2026-03-10", "all", mgr}, {"2026-03-10", "st1", mgr}, {"2026-03-10", "st3", mgr}, {"2026-03-10", "st4", mgr}, {"2026-03-10", "st5", mgr},
		{"2026-03-10", "ch1", mgr}, {"2026-03-10", "me", mgr}, {"2026-03-10", "all", cash}, {"2026-02-10", "all", mgr}, {"2026-04-10", "all", mgr},
		{"2026-10-10", "all", mgr}, {"2026-10-10", "ch1", mgr}, {"2026-12-10", "all", mgr},
	} {
		out := sendTo(t, h, "ui.view.ask", map[string]any{"view": "appointments.day", "locale": "en", "operator": c.who,
			"params": map[string]string{"view": "month", "date": c.date, "staff": c.staff}})
		fmt.Fprintf(&got, "== %s %s %s\n", c.date, c.staff, c.who["role"])
		if err := json.Indent(&got, []byte(out), "", " "); err != nil {
			t.Fatal(err)
		}
		got.WriteByte('\n')
	}
	const file = "testdata/month_8351.json"
	if os.Getenv("MONTH_GOLDEN") == "write" {
		if err := os.MkdirAll("testdata", 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(file, got.Bytes(), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	want, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	g, w := strings.Split(got.String(), "\n"), strings.Split(string(want), "\n")
	section := ""
	for i := range w {
		if strings.HasPrefix(w[i], "== ") {
			section = w[i]
		}
		if i >= len(g) || g[i] != w[i] {
			t.Fatalf("%s: line %d differs\n got %s\nwant %s", section, i+1, strings.Join(g[min(i, len(g)):min(i+3, len(g))], "\n"), w[i])
		}
	}
	if len(g) != len(w) {
		t.Fatalf("%d lines, want %d", len(g), len(w))
	}
}

// The month view names three visits a day and counts the rest, but read every
// visit of six weeks in full: 0.6 MB of JSON, whose reading took two thirds of
// the 0.7 s of a busy shop's month on a Mac (the host stops a view after
// 2 s). It reads what it shows: every answer fits the SDK's first buffer
// (64 KiB, so nothing is asked twice), and three times the visits do not
// make it read more names, only longer counts.
func TestMonthView_ReadsWhatItShows(t *testing.T) {
	read := func(perDay int) *readDB {
		c, _ := busyShop(t, perDay)
		r := &readDB{DB: c.DB}
		sendTo(t, app.Handlers(monthDeps(r)), "ui.view.ask", map[string]any{"view": "appointments.day", "locale": "en", "operator": mgr,
			"params": map[string]string{"view": "month", "date": "2026-01-14", "staff": "all"}})
		return r
	}
	ten, thirty := read(10), read(30)
	t.Logf("a week of 10 visits a day: %d bytes read; of 30: %d, largest answer %d", ten.total, thirty.total, thirty.largest)
	if thirty.largest > 16<<10 {
		t.Errorf("the largest answer for one busy week in the month is %d bytes, want at most 16 KiB", thirty.largest)
	}
	if thirty.total > ten.total+ten.total/10 {
		t.Errorf("a month with 30 visits a day reads %d bytes, with 10 a day %d: want about the same", thirty.total, ten.total)
	}
}
