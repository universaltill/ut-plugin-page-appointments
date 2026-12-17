package calendar

import (
	"testing"
	"time"

	"github.com/universaltill/ut-plugin-page-appointments/src/engine"
)

// Engine v2 on the calendar page (ut-docs#8341, #8342): the time picker
// marks a protected time. (The grid draws gaps, rooms, breaks and kept
// time: grid_test.go and calview_test.go.)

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

func TestFind_ProtectedTimeIsMarked(t *testing.T) {
	f := newFake(t)
	rs := &rulerStore{fakeStore: f,
		blocks: []engine.ProtectedBlock{
			{ID: "k1", ResourceID: "st1", Type: "emergency", Start: jan14(t, 15, 0), End: jan14(t, 16, 0)},
			{ID: "k2", ResourceID: "st1", Type: "vip", Start: jan14(t, 16, 0), End: jan14(t, 16, 30), UnlockBeforeMin: 60},
		},
		types: []engine.AppointmentType{{Code: "vip", Name: "Members"}}}
	n := 0
	d := Deps{Store: rs, Route: "/plugin/appointments", IDs: func() string { n++; return "g" }}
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
