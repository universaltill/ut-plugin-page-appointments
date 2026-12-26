package store_test

import (
	"fmt"
	"reflect"
	"slices"
	"testing"
	"time"
	_ "time/tzdata"

	"github.com/universaltill/ut-plugin-page-appointments/src/engine"
	"github.com/universaltill/ut-plugin-page-appointments/src/store"
)

// The month's counts and first visits, on memdb and real SQLite, are what
// counting every visit gives: every state, moved visits, days of 23 hours,
// visits at the same start, over midnight and at the edges of the range.
func TestMonth_IsWhatCountingEveryVisitGives(t *testing.T) {
	loc, err := time.LoadLocation("Europe/London")
	if err != nil {
		t.Fatal(err)
	}
	forEachBackend(t, func(t *testing.T, e *env) {
		exec := func(q string, a ...any) {
			t.Helper()
			if _, err := e.db.Exec(ctx, q, a...); err != nil {
				t.Fatal(err)
			}
		}
		put := func(id, lead string, start time.Time, st engine.State, supersedes string, holds ...string) {
			t.Helper()
			end := start.Add(40 * time.Minute)
			for i, h := range holds {
				exec(store.SQLInsertHold, id, i+1, h, "staff", "active", start.Unix(), end.Unix())
			}
			exec(store.SQLInsertAppointment, id, "main", "own", lead, start.Unix(), end.Unix(), 5, 0, string(st), "N"+id, "GBP", "", 0, supersedes, 1, "")
		}
		// five days around the clock change of Sunday 29 March 2026
		var bounds []time.Time
		for d := 27; d <= 32; d++ {
			bounds = append(bounds, time.Date(2026, 3, d, 0, 0, 0, 0, loc))
		}
		states := []engine.State{engine.Booked, engine.Completed, engine.NoShow, engine.Confirmed, engine.CancelledByClient, engine.InService, engine.CancelledByShop, engine.CheckedIn}
		for k := 0; k < 40; k++ {
			start := time.Date(2026, 3, 27+k%5, (k*7)%24, 30*(k%2), 0, 0, loc)
			id := fmt.Sprintf("v%02d", (k*17)%40)
			put(id, []string{"p1", "p2", "ch"}[k%3], start, states[k%8], "")
			if k%6 == 0 {
				put(id+"m", "p1", start.Add(24*time.Hour), engine.Booked, id)
			}
		}
		put("same2", "p1", bounds[1].Add(5*time.Hour), engine.Booked, "")
		put("same1", "p2", bounds[1].Add(5*time.Hour), engine.Booked, "")
		put("before", "px", bounds[0].Add(-10*time.Minute), engine.Booked, "") // still there at the first midnight
		put("atstart", "p1", bounds[0], engine.Booked, "")
		put("atend", "py", bounds[5], engine.Booked, "")
		put("two", "p1", bounds[2].Add(12*time.Hour), engine.Booked, "", "p1", "p9")
		put("gone", "pz", bounds[2].Add(12*time.Hour), engine.NoShow, "", "pz", "p8")

		all, err := e.repo.Current(ctx, bounds[0], bounds[5], "")
		if err != nil {
			t.Fatal(err)
		}
		shown := func(b store.Booking) bool { return b.State.Holds() || b.State == engine.Completed }
		who := []string{"p1", "ch"}
		counts, leads, held := map[string]int{}, map[string]bool{}, map[string]bool{}
		first, perDay := []string{}, map[int]int{}
		for _, b := range all {
			if !shown(b) {
				continue
			}
			leads[b.ResourceID] = true
			for _, h := range engine.HoldsOf(b.Appointment) {
				held[h.ResourceID] = true
			}
			for d := 0; d < 5; d++ {
				if b.Start.Before(bounds[d]) || !b.Start.Before(bounds[d+1]) {
					continue
				}
				counts[fmt.Sprintf("%d %s", d, b.ResourceID)]++
				if slices.Contains(who, b.ResourceID) && perDay[d] < 3 {
					perDay[d]++
					first = append(first, fmt.Sprint(b.ID, b.ResourceID, b.Start, b.State, b.FirstName))
				}
			}
		}
		cs, err := e.repo.MonthCounts(ctx, bounds)
		if err != nil {
			t.Fatal(err)
		}
		got := map[string]int{}
		for _, c := range cs {
			got[fmt.Sprintf("%d %s", c.Day, c.ResourceID)] = c.N
		}
		if !reflect.DeepEqual(got, counts) {
			t.Errorf("counts\n got %v\nwant %v", got, counts)
		}
		bs, err := e.repo.MonthFirst(ctx, bounds, who, 3)
		if err != nil {
			t.Fatal(err)
		}
		gotFirst := []string{}
		for _, b := range bs {
			gotFirst = append(gotFirst, fmt.Sprint(b.ID, b.ResourceID, b.Start, b.State, b.FirstName))
		}
		if !reflect.DeepEqual(gotFirst, first) {
			t.Errorf("first visits\n got %v\nwant %v", gotFirst, first)
		}
		gl, gh, err := e.repo.ResourcesInUse(ctx, bounds[0], bounds[5])
		if err != nil || !reflect.DeepEqual(gl, leads) || !reflect.DeepEqual(gh, held) {
			t.Errorf("in use: leads %v held %v (%v), want %v %v", gl, gh, err, leads, held)
		}
		if !gl["px"] || gl["py"] || gl["pz"] || gl["p9"] || !gh["p9"] || gh["p8"] {
			t.Errorf("the edges: leads %v held %v", gl, gh)
		}
		if none, err := e.repo.MonthFirst(ctx, bounds, nil, 3); err != nil || len(none) != 0 {
			t.Errorf("nobody picked: %v %v", none, err)
		}
	})
}

// The month names three visits of a day. When the third place falls on two
// visits with the same start, the lower id has it, whichever was booked first:
// the same one every time the month is drawn.
func TestMonthFirst_SameStartOnTheThirdPlace(t *testing.T) {
	forEachBackend(t, func(t *testing.T, e *env) {
		day := time.Date(2026, 1, 14, 0, 0, 0, 0, time.UTC)
		for _, v := range []struct {
			id   string
			hour int
		}{{"z", 11}, {"m", 11}, {"a", 11}, {"y", 10}, {"x", 9}} {
			start := day.Add(time.Duration(v.hour) * time.Hour)
			if _, err := e.db.Exec(ctx, store.SQLInsertAppointment, v.id, "main", "own", "p1", start.Unix(), start.Add(30*time.Minute).Unix(), 0, 0, string(engine.Booked), "N", "GBP", "", 0, "", 1, ""); err != nil {
				t.Fatal(err)
			}
		}
		bs, err := e.repo.MonthFirst(ctx, []time.Time{day, day.Add(24 * time.Hour)}, []string{"p1"}, 3)
		if err != nil {
			t.Fatal(err)
		}
		got := []string{}
		for _, b := range bs {
			got = append(got, b.ID)
		}
		if want := []string{"x", "y", "a"}; !slices.Equal(got, want) {
			t.Errorf("named %v, want %v", got, want)
		}
	})
}
