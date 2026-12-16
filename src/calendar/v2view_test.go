package calendar

import (
	"strings"
	"testing"
	"time"

	"github.com/universaltill/ut-plugin-page-appointments/src/engine"
)

// Engine v2 on the calendar page (ut-docs#8341, #8342): the day view shows a
// processing gap, lists a visit under every resource it holds (a room too),
// shows breaks in the hours line, shows protected blocks, and marks a
// protected time in the time picker.

// rulerStore is the fake Store plus the optional SlotRuler.
type rulerStore struct {
	*fakeStore
	blocks []engine.ProtectedBlock
	types  []engine.AppointmentType
}

func (r *rulerStore) ProtectedBlocks(from, to time.Time) ([]engine.ProtectedBlock, error) {
	var out []engine.ProtectedBlock
	for _, b := range r.blocks {
		if b.Start.Before(to) && from.Before(b.End) {
			out = append(out, b)
		}
	}
	return out, nil
}

func (r *rulerStore) AppointmentTypes() ([]engine.AppointmentType, error) { return r.types, nil }

func addRoom(f *fakeStore) {
	hours := map[time.Weekday][]engine.Window{}
	for d := time.Sunday; d <= time.Saturday; d++ {
		hours[d] = []engine.Window{{StartMin: 9 * 60, EndMin: 17 * 60}}
	}
	f.staff = append(f.staff, Staff{Resource: engine.Resource{ID: "rm1", Kind: engine.ResourceRoom, Active: true, WorkingHours: hours}, Name: "Room 1"})
}

func TestDayView_ProcessingGapAndRoomColumn(t *testing.T) {
	f := newFake(t)
	addRoom(f)
	st1, rm1 := f.staff[0].Resource, f.staff[3].Resource
	st1.Kind = engine.ResourcePractitioner
	segs := []engine.Segment{{Kind: engine.SegmentActive, Min: 30}, {Kind: engine.SegmentProcessing, Min: 30}, {Kind: engine.SegmentActive, Min: 15}}
	start := jan14(t, 9, 0)
	b := f.add(t, "col", "st1", engine.Booked, start, 75, "Ana")
	b.Holds = engine.PlanHolds(start, segs, []engine.Resource{st1, rm1})
	f.rows["col"] = b
	d := run(t, newDeps(f), Ask{View: ViewDay, Locale: "en", Now: jan14(t, 8, 0), Params: map[string]string{"date": "2026-01-14"}}).Document
	rows := rowsOf(d)
	// st1 (Ana) table first, then the room's table: the visit is in both.
	if len(rows) != 2 {
		t.Fatalf("rows %v", rows)
	}
	for _, r := range rows {
		cell, _ := r[0].(string)
		if !strings.HasPrefix(cell, "09:00-10:15") || !strings.Contains(cell, "processing 09:30-10:00") {
			t.Errorf("time cell %q", cell)
		}
	}
	has(t, d, "Room 1")
	if !hasAction(d, "open_col") {
		t.Error("open button missing")
	}
	// A second client in the gap on another resource is not a double booking.
	f.add(t, "cut", "st1", engine.Booked, jan14(t, 9, 30), 30, "Bo")
	d = run(t, newDeps(f), Ask{View: ViewDay, Locale: "en", Now: jan14(t, 8, 0), Params: map[string]string{"date": "2026-01-14"}}).Document
	lacks(t, d, "double")
	lacks(t, d, "(overlap)")
}

func TestDayView_DoubleBookedRoomIsFlagged(t *testing.T) {
	f := newFake(t)
	addRoom(f)
	st1, st2, rm1 := f.staff[0].Resource, f.staff[1].Resource, f.staff[3].Resource
	seg := []engine.Segment{{Kind: engine.SegmentActive, Min: 30}}
	for _, x := range []struct {
		id string
		r  engine.Resource
	}{{"a", st1}, {"b", st2}} {
		b := f.add(t, x.id, x.r.ID, engine.Booked, jan14(t, 10, 0), 30, "Cy")
		b.Holds = engine.PlanHolds(jan14(t, 10, 0), seg, []engine.Resource{x.r, rm1})
		f.rows[x.id] = b
	}
	d := run(t, newDeps(f), Ask{View: ViewDay, Locale: "en", Now: jan14(t, 8, 0), Params: map[string]string{"date": "2026-01-14"}}).Document
	has(t, d, "(overlap)")
}

func TestDayView_BreakShowsInHours(t *testing.T) {
	f := newFake(t)
	f.staff[0].Breaks = map[time.Weekday][]engine.Window{time.Wednesday: {{StartMin: 12 * 60, EndMin: 13 * 60}}}
	d := run(t, newDeps(f), Ask{View: ViewDay, Locale: "en", Now: jan14(t, 8, 0), Params: map[string]string{"date": "2026-01-14"}}).Document
	has(t, d, "Working 09:00-12:00, 13:00-17:00")
}

func TestDayView_ProtectedBlockAndMarkedTime(t *testing.T) {
	f := newFake(t)
	rs := &rulerStore{fakeStore: f,
		blocks: []engine.ProtectedBlock{
			{ID: "k1", ResourceID: "st1", Type: "emergency", Start: jan14(t, 15, 0), End: jan14(t, 16, 0)},
			{ID: "k2", ResourceID: "st1", Type: "vip", Start: jan14(t, 16, 0), End: jan14(t, 16, 30), UnlockBeforeMin: 60},
		},
		types: []engine.AppointmentType{{Code: "vip", Name: "Members"}}}
	n := 0
	d := Deps{Store: rs, Route: "/plugin/appointments", IDs: func() string { n++; return "g" }}
	day := run(t, d, Ask{View: ViewDay, Locale: "en", Now: jan14(t, 8, 0), Params: map[string]string{"date": "2026-01-14"}}).Document
	has(t, day, "15:00-16:00 kept for Emergency, now open to all bookings")
	has(t, day, "16:00-16:30 kept for Members until Wed 2026-01-14 15:00")
	dayBefore := run(t, d, Ask{View: ViewDay, Locale: "en", Now: jan14(t, 9, 0).Add(-24 * time.Hour), Params: map[string]string{"date": "2026-01-14"}}).Document
	has(t, dayBefore, "15:00-16:00 kept for Emergency until Tue 2026-01-13 15:00")

	// The day before, both blocks are locked: their times are marked.
	find := run(t, d, ask("find", jan14(t, 9, 0).Add(-24*time.Hour), cashier, createForm("st1", "cut", "2026-01-14", "Ana", ""))).Document
	has(t, find, "15:00 (kept for Emergency)")
	has(t, find, "16:00 (kept for Members)")
	lacks(t, find, "14:00 (kept")
	// 14:59 on the day: the emergency block has opened, the members block not.
	find = run(t, d, ask("find", jan14(t, 14, 59), cashier, createForm("st1", "cut", "2026-01-14", "Ana", ""))).Document
	lacks(t, find, "15:00 (kept")
	has(t, find, "16:00 (kept for Members)")
	// 15:00: the members block opens (1 hour before).
	find = run(t, d, ask("find", jan14(t, 15, 0), cashier, createForm("st1", "cut", "2026-01-14", "Ana", ""))).Document
	lacks(t, find, "16:00 (kept")
}
