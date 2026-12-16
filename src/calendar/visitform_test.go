package calendar

import (
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/universaltill/ut-plugin-page-appointments/src/engine"
	"github.com/universaltill/ut-plugin-page-appointments/src/money"
)

// The booking form on engine v2 (ut-docs#8341, #8342): times come from
// engine.VisitAvailability, a time option names the room and the processing
// gap, the booking saves every hold, a protected time needs the block's type
// or a reason, and an appointment type is offered when the shop has any.

var colourSegs = []engine.Segment{{Kind: engine.SegmentActive, Min: 30}, {Kind: engine.SegmentProcessing, Min: 30}, {Kind: engine.SegmentActive, Min: 15}}

// v2Fake: Ana (st1) and Bo (st2) are practitioners, two rooms, a "tint"
// service that needs a practitioner and a room with a processing gap, and a
// 20-minute "trim" (0.4 shape).
func v2Fake(t *testing.T) *rulerStore {
	f := newFake(t)
	f.staff[0].Kind, f.staff[1].Kind = engine.ResourcePractitioner, engine.ResourcePractitioner
	addRoom(f) // rm1 "Room 1"
	hours := f.staff[0].WorkingHours
	f.staff = append(f.staff, Staff{Resource: engine.Resource{ID: "rm2", Kind: engine.ResourceRoom, Active: true, WorkingHours: hours}, Name: "Room 2"})
	f.services = append(f.services,
		ServiceInfo{Service: engine.Service{SKU: "tint", DurationMin: 75, All: true, Active: true, Segments: colourSegs,
			Requires: []engine.Requirement{{Kind: engine.ResourcePractitioner}, {Kind: engine.ResourceRoom}}}, Name: "Tint", Price: money.FromMinor(5000)},
		ServiceInfo{Service: engine.Service{SKU: "trim", DurationMin: 20, All: true, Active: true}, Name: "Trim", Price: money.FromMinor(1500)})
	return &rulerStore{fakeStore: f}
}

func v2Deps(r *rulerStore) Deps {
	n := 0
	return Deps{Store: r, Route: "/plugin/appointments", IDs: func() string { n++; return "g" + itoa(n) }}
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	s := ""
	for n > 0 {
		s = string(rune('0'+n%10)) + s
		n /= 10
	}
	return s
}

// options returns value -> label of the "time" select.
func options(t *testing.T, d *Document) map[string]string {
	t.Helper()
	out := map[string]string{}
	for _, c := range d.Components {
		if c["type"] != "form" {
			continue
		}
		for _, f := range c["fields"].([]Component) {
			if f["name"] != "time" {
				continue
			}
			for _, o := range f["options"].([]Component) {
				out[o["value"].(string)] = o["label"].(Component)["literal"].(string)
			}
		}
	}
	return out
}

func TestVisitForm_OffersRoomAndGap_ThenSavesHolds(t *testing.T) {
	r := v2Fake(t)
	d := v2Deps(r)
	now := jan14(t, 8, 0)
	find := run(t, d, ask("find", now, cashier, createForm("st1", "tint", "2026-01-14", "Sam", ""))).Document
	opts := options(t, find)
	v := iso(jan14(t, 9, 0)) + "|rm1"
	if got := opts[v]; got != "09:00 · Room 1 · gap 09:30-10:00" {
		t.Fatalf("option %q = %q; all %v", v, got, opts)
	}
	// The last start: 15:45 + 75 min = 17:00.
	if _, ok := opts[iso(jan14(t, 15, 45))+"|rm1"]; !ok {
		t.Fatalf("15:45 missing: %v", opts)
	}
	if _, ok := opts[iso(jan14(t, 16, 0))+"|rm1"]; ok {
		t.Fatal("16:00 runs past closing")
	}

	done := run(t, d, ask("create", now, cashier, createForm("st1", "tint", "2026-01-14", "Sam", v))).Document
	has(t, done, "Booked")
	var b Booking
	for _, x := range r.rows {
		b = x
	}
	want := engine.PlanHolds(jan14(t, 9, 0), colourSegs, []engine.Resource{r.staff[0].Resource, r.staff[3].Resource})
	if b.ResourceID != "st1" || !reflect.DeepEqual(b.Holds, want) || b.End != jan14(t, 10, 15) || b.BufferMin != 0 ||
		!reflect.DeepEqual(b.Lines[0].Segments, colourSegs) || b.Lines[0].DurationMin != 75 {
		t.Fatalf("saved %+v\nholds want %+v", b, want)
	}

	// Ana is free in her processing gap: a 20-minute trim at 09:30 is offered
	// (0.4 shape: plain start value), and Room 1 is no longer offered at 09:00.
	trim := options(t, run(t, d, ask("find", now, cashier, createForm("st1", "trim", "2026-01-14", "Bo", ""))).Document)
	if trim[iso(jan14(t, 9, 30))] != "09:30" {
		t.Fatalf("gap not offered: %v", trim)
	}
	if _, ok := trim[iso(jan14(t, 9, 45))]; ok {
		t.Fatal("09:45 + 20 min runs into Ana's finish at 10:00")
	}
	again := options(t, run(t, d, ask("find", now, cashier, createForm("st2", "tint", "2026-01-14", "Cy", ""))).Document)
	if _, ok := again[iso(jan14(t, 9, 0))+"|rm1"]; ok {
		t.Fatal("Room 1 offered twice")
	}
	if again[iso(jan14(t, 9, 0))+"|rm2"] == "" {
		t.Fatalf("Room 2 not offered to Bo: %v", again)
	}
	// A stale or forged post naming the busy room is refused, naming the clash.
	forged := run(t, d, ask("create", now, cashier, createForm("st2", "tint", "2026-01-14", "Cy", iso(jan14(t, 9, 0))+"|rm1"))).Document
	has(t, forged, "That time overlaps: 09:00-10:15 Sam.")
	// ...and says why: the person is free, the room is not (hand test 2026-12-16).
	has(t, forged, "The room is taken at that time.")
	lacks(t, forged, "The person serving is busy at that time.")
	// A post naming a room that does not exist is "no longer free", never booked.
	odd := run(t, d, ask("create", now, cashier, createForm("st2", "tint", "2026-01-14", "Cy", iso(jan14(t, 11, 0))+"|nope"))).Document
	has(t, odd, "That time is no longer free")
	if len(r.rows) != 1 {
		t.Fatalf("%d rows", len(r.rows))
	}
}

// A 0.4 service still books a 0.4 row (no holds, no segments).
func TestVisitForm_LegacyServiceStaysLegacy(t *testing.T) {
	r := v2Fake(t)
	d := v2Deps(r)
	run(t, d, ask("create", jan14(t, 8, 0), cashier, createForm("st1", "cut", "2026-01-14", "Sam", iso(jan14(t, 10, 0)))))
	for _, b := range r.rows {
		if b.Holds != nil || b.Lines[0].Segments != nil || b.End != jan14(t, 10, 30) || b.BufferMin != 5 {
			t.Fatalf("%+v", b)
		}
	}
}

// Rooms are never offered as the person to book with.
func TestVisitForm_RoomsNotInStaffPicker(t *testing.T) {
	r := v2Fake(t)
	doc := run(t, v2Deps(r), ask("new", jan14(t, 8, 0), cashier, nil)).Document
	for _, c := range doc.Components {
		if c["type"] != "form" {
			continue
		}
		for _, f := range c["fields"].([]Component) {
			if f["name"] != "staff" {
				continue
			}
			for _, o := range f["options"].([]Component) {
				if v := o["value"]; v == "rm1" || v == "rm2" {
					t.Fatalf("room %v in the staff picker", v)
				}
			}
		}
	}
}

func TestVisitForm_ProtectedTimeNeedsTypeOrReason(t *testing.T) {
	r := v2Fake(t)
	r.types = []engine.AppointmentType{{Code: "emergency", Name: "", DurationMin: 0}}
	r.blocks = []engine.ProtectedBlock{{ID: "k1", ResourceID: "st1", Type: "emergency", Start: jan14(t, 15, 0), End: jan14(t, 16, 0)}}
	d := v2Deps(r)
	dayBefore := jan14(t, 10, 0).Add(-24 * time.Hour)
	find := run(t, d, ask("find", dayBefore, cashier, createForm("st1", "trim", "2026-01-14", "Sam", ""))).Document
	if !strings.Contains(strings.Join(fieldNames(find), ","), "type") {
		t.Fatalf("no type field: %v", fieldNames(find))
	}
	if got := options(t, find)[iso(jan14(t, 15, 0))]; got != "15:00 (kept for Emergency)" {
		t.Fatalf("%q", got)
	}
	f := createForm("st1", "trim", "2026-01-14", "Sam", iso(jan14(t, 15, 0)))
	refused := run(t, d, ask("create", dayBefore, cashier, f)).Document
	has(t, refused, "kept for Emergency")
	has(t, refused, "Give a reason")
	if len(r.rows) != 0 {
		t.Fatal("booked a protected time without a reason")
	}
	// with a reason: booked, and the override is on the record naming the block
	f["protected_reason"] = "Short notice, owner agreed"
	run(t, d, ask("create", dayBefore, cashier, f))
	if len(r.rows) != 1 {
		t.Fatalf("%d rows", len(r.rows))
	}
	var ov *engine.Event
	for i, e := range r.events {
		if e.Kind == engine.KindConflictOverride {
			ov = &r.events[i]
		}
	}
	if ov == nil || ov.Reason != "Short notice, owner agreed" || !reflect.DeepEqual(ov.ConflictingIDs, []string{"k1"}) || ov.ActorUserID != "u-cash" {
		t.Fatalf("override event %+v", ov)
	}
	// booked as the block's own type: no reason needed, the type is saved
	g := createForm("st1", "trim", "2026-01-14", "Bo", iso(jan14(t, 15, 30)))
	g["type"] = "emergency"
	run(t, d, ask("create", dayBefore, cashier, g))
	n := 0
	for _, b := range r.rows {
		if b.Type == "emergency" && b.FirstName == "Bo" {
			n++
		}
	}
	if n != 1 || len(r.rows) != 2 {
		t.Fatalf("typed booking: %d of %d", n, len(r.rows))
	}
}

// A type with its own duration sets the visit's length.
func TestVisitForm_TypeDuration(t *testing.T) {
	r := v2Fake(t)
	r.types = []engine.AppointmentType{{Code: "new", DurationMin: 45}}
	d := v2Deps(r)
	f := createForm("st1", "trim", "2026-01-14", "Sam", iso(jan14(t, 10, 0)))
	f["type"] = "new"
	run(t, d, ask("create", jan14(t, 8, 0), cashier, f))
	for _, b := range r.rows {
		if b.End != jan14(t, 10, 45) || b.Type != "new" {
			t.Fatalf("%+v", b)
		}
	}
}

// Moving an engine-v2 visit keeps its booked steps and picks a free room at
// the new time; the old row is superseded.
func TestVisitForm_MoveKeepsStepsAndTakesFreeRoom(t *testing.T) {
	r := v2Fake(t)
	d := v2Deps(r)
	now := jan14(t, 8, 0)
	run(t, d, ask("create", now, cashier, createForm("st1", "tint", "2026-01-14", "Sam", iso(jan14(t, 9, 0))+"|rm1")))
	run(t, d, ask("create", now, cashier, createForm("st2", "tint", "2026-01-14", "Bo", iso(jan14(t, 11, 0))+"|rm1")))
	var sam Booking
	for _, b := range r.rows {
		if b.FirstName == "Sam" {
			sam = b
		}
	}
	find := options(t, run(t, d, ask("findmove_"+token(sam.ID), now, cashier, map[string]any{"staff": "st1", "date": "2026-01-14"})).Document)
	if _, ok := find[iso(jan14(t, 11, 0))+"|rm1"]; ok {
		t.Fatal("Room 1 offered while Bo holds it")
	}
	v := iso(jan14(t, 11, 0)) + "|rm2"
	if find[v] == "" {
		t.Fatalf("%v", find)
	}
	run(t, d, ask("domove_"+token(sam.ID), now, cashier, map[string]any{"staff": "st1", "date": "2026-01-14", "time": v}))
	var moved *Booking
	for id, b := range r.rows {
		if b.FirstName == "Sam" && !r.superseded[id] {
			bb := b
			moved = &bb
		}
	}
	want := engine.PlanHolds(jan14(t, 11, 0), colourSegs, []engine.Resource{r.staff[0].Resource, r.staff[4].Resource})
	if moved == nil || moved.ID == sam.ID || !reflect.DeepEqual(moved.Holds, want) || !reflect.DeepEqual(moved.Lines[0].Segments, colourSegs) ||
		!moved.End.Equal(jan14(t, 12, 15)) || moved.SupersedesID != sam.ID {
		t.Fatalf("moved %+v", moved)
	}
}
