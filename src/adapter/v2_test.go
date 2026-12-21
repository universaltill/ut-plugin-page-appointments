package adapter_test

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/universaltill/ut-plugin-page-appointments/src/calendar"
	"github.com/universaltill/ut-plugin-page-appointments/src/engine"
	"github.com/universaltill/ut-plugin-page-appointments/src/money"
	"github.com/universaltill/ut-plugin-page-appointments/src/store"
	"github.com/universaltill/ut-plugin-page-appointments/src/store/memdb"
)

// Engine v2 through the real repository (ut-docs#8341, #8342): a visit that
// holds a practitioner and a room with a processing gap is offered, saved
// with every hold and read back; a protected time and an appointment type
// come from the store; a cancel offers the time to the waiting list and an
// accept books it. Every case runs on memdb and on a real SQLite.

func rigs(t *testing.T) map[string]func(*testing.T) *rig {
	return map[string]func(*testing.T) *rig{
		"memdb": func(t *testing.T) *rig { return newRigOn(t, memdb.New()) },
		"sqlite": func(t *testing.T) *rig {
			c := newCLIDB(t)
			ms, err := store.Migrations()
			if err != nil {
				t.Fatal(err)
			}
			for _, m := range ms {
				if err := c.script(m.SQL); err != nil {
					t.Fatalf("migration %d: %v", m.Version, err)
				}
			}
			return newRigOn(t, c)
		},
	}
}

var tintSegs = []engine.Segment{{Kind: engine.SegmentActive, Min: 30}, {Kind: engine.SegmentProcessing, Min: 30}, {Kind: engine.SegmentActive, Min: 15}}

// v2Setup: st1 and st2 become practitioners, rm1 a room, "tint" a service
// needing a practitioner and a room.
func v2Setup(t *testing.T, r *rig) {
	t.Helper()
	ctx := context.Background()
	hours := map[time.Weekday][]engine.Window{}
	for d := time.Sunday; d <= time.Saturday; d++ {
		hours[d] = []engine.Window{{StartMin: 9 * 60, EndMin: 17 * 60}}
	}
	for _, rr := range []store.ResourceRecord{
		{Resource: engine.Resource{ID: "st1", Kind: engine.ResourcePractitioner, Active: true}, DisplayName: "ST1"},
		{Resource: engine.Resource{ID: "st2", Kind: engine.ResourcePractitioner, Active: true}, DisplayName: "ST2"},
		{Resource: engine.Resource{ID: "rm1", Kind: engine.ResourceRoom, Active: true}, DisplayName: "Room 1"},
	} {
		if err := r.repo.SaveResource(ctx, rr); err != nil {
			t.Fatal(err)
		}
	}
	if err := r.repo.SetWorkingHours(ctx, "rm1", hours); err != nil {
		t.Fatal(err)
	}
	if err := r.repo.SaveService(ctx, engine.Service{SKU: "trim", DurationMin: 20, All: true, Active: true}); err != nil {
		t.Fatal(err)
	}
	if err := r.repo.SaveService(ctx, engine.Service{SKU: "tint", DurationMin: 75, All: true, Active: true, Segments: tintSegs,
		Requires: []engine.Requirement{{Kind: engine.ResourcePractitioner}, {Kind: engine.ResourceRoom}}}); err != nil {
		t.Fatal(err)
	}
	r.st.Catalogue = cat{"cut": {Name: "Cut", Price: money.FromMinor(2500), Active: true},
		"tint": {Name: "Tint", Price: money.FromMinor(5000), Active: true},
		"trim": {Name: "Trim", Price: money.FromMinor(1500), Active: true}}
}

func at(h, m int) time.Time { return time.Date(2026, 1, 14, h, m, 0, 0, time.UTC) }

func TestV2_VisitWithRoomSavedAndReadBack(t *testing.T) {
	for name, mk := range rigs(t) {
		t.Run(name, func(t *testing.T) {
			r := mk(t)
			v2Setup(t, r)
			ctx := context.Background()
			find := r.doc(r.ask("find", mgr, map[string]any{"staff": "st1", "service": "tint", "date": "2026-01-14", "first_name": "Sam"}))
			v := at(9, 0).Format(time.RFC3339) + "|rm1"
			if !strings.Contains(find, `"value":"`+v+`"`) || !strings.Contains(find, "09:00 · Room 1 · gap 09:30-10:00") {
				t.Fatalf("v2 option missing: %s", find)
			}
			r.ask("create", mgr, map[string]any{"staff": "st1", "service": "tint", "date": "2026-01-14", "first_name": "Sam", "time": v})
			rows, err := r.repo.Current(ctx, at(8, 0), at(12, 0), "rm1")
			if err != nil || len(rows) != 1 {
				t.Fatalf("room rows %d %v", len(rows), err)
			}
			b := rows[0]
			want := engine.PlanHolds(at(9, 0), tintSegs, []engine.Resource{{ID: "st1", Kind: engine.ResourcePractitioner}, {ID: "rm1", Kind: engine.ResourceRoom}})
			if !reflect.DeepEqual(b.Holds, want) || !reflect.DeepEqual(b.Lines[0].Segments, tintSegs) || !b.End.Equal(at(10, 15)) {
				t.Fatalf("saved %+v", b)
			}
			// The room is now busy 09:00-10:15: st2 is not offered it at 09:00,
			// and a stale post for it is refused by the store's guarded insert.
			find2 := r.doc(r.ask("find", mgr, map[string]any{"staff": "st2", "service": "tint", "date": "2026-01-14", "first_name": "Bo"}))
			if strings.Contains(find2, `"value":"`+v+`"`) {
				t.Fatal("busy room offered again")
			}
			// st1 is free in the gap for a 20-minute trim (0.4 row, no holds).
			r.ask("create", mgr, map[string]any{"staff": "st1", "service": "trim", "date": "2026-01-14", "first_name": "Cy", "time": at(9, 30).Format(time.RFC3339)})
			all, err := r.repo.Current(ctx, at(8, 0), at(12, 0), "st1")
			if err != nil || len(all) != 2 {
				t.Fatalf("st1 rows %d %v", len(all), err)
			}
		})
	}
}

func TestV2_ProtectedTimeAndTypesFromTheStore(t *testing.T) {
	for name, mk := range rigs(t) {
		t.Run(name, func(t *testing.T) {
			r := mk(t)
			r.clk.t = at(8, 0).Add(-24 * time.Hour) // the block is still locked (unlocks a day before)
			ctx := context.Background()
			if err := r.repo.SaveType(ctx, store.TypeRecord{AppointmentType: engine.AppointmentType{Code: "emergency", Name: "Emergency"}, Active: true}); err != nil {
				t.Fatal(err)
			}
			if err := r.repo.SaveType(ctx, store.TypeRecord{AppointmentType: engine.AppointmentType{Code: "old", Name: "Old"}, Active: false}); err != nil {
				t.Fatal(err)
			}
			if _, err := r.repo.AddBlock(ctx, engine.ProtectedBlock{ResourceID: "st1", Type: "emergency", Start: at(15, 0), End: at(16, 0)}); err != nil {
				t.Fatal(err)
			}
			types, err := r.st.AppointmentTypes()
			if err != nil || len(types) != 1 || types[0].Code != "emergency" {
				t.Fatalf("active types %+v %v", types, err)
			}
			f := map[string]any{"staff": "st1", "service": "cut", "date": "2026-01-14", "first_name": "Sam", "time": at(15, 0).Format(time.RFC3339)}
			refused := r.doc(r.ask("create", mgr, f))
			if !strings.Contains(refused, "kept for Emergency") {
				t.Fatalf("%s", refused)
			}
			f["type"] = "emergency"
			r.ask("create", mgr, f)
			rows, err := r.repo.Current(ctx, at(15, 0), at(16, 0), "st1")
			if err != nil || len(rows) != 1 || rows[0].Type != "emergency" {
				t.Fatalf("%+v %v", rows, err)
			}
			b, ok, err := r.st.Booking(rows[0].ID)
			if err != nil || !ok || b.Type != "emergency" {
				t.Fatalf("calendar booking type %+v %v", b, err)
			}
		})
	}
}

func TestV2_WaitlistCancelOfferAccept(t *testing.T) {
	for name, mk := range rigs(t) {
		t.Run(name, func(t *testing.T) {
			r := mk(t)
			ctx := context.Background()
			wl := func(action string, form map[string]any) string {
				t.Helper()
				ans, err := r.d.Handle(calendar.Ask{View: calendar.ViewWaitlist, Action: action, Form: form, Locale: "en", Operator: mgr, Now: r.clk.t})
				if err != nil {
					t.Fatalf("%s: %v", action, err)
				}
				return r.doc(ans)
			}
			out := wl("wladd", map[string]any{"first_name": "Sam", "service": "cut", "date": "2026-01-14", "from": "14:00", "to": "17:00", "staff": ""})
			if !strings.Contains(out, "Added Sam") {
				t.Fatalf("%s", out)
			}
			b := r.bookAt(15, "Old")
			r.clk.t = at(10, 0)
			r.ask("do_cancelc_"+tok(b.ID), mgr, nil)
			offers, err := r.repo.Offers(ctx)
			if err != nil || len(offers) != 1 || offers[0].SlotID != b.ID || offers[0].State != engine.OfferOpen ||
				!offers[0].ExpiresAt.Equal(at(10, 15)) { // offer_ttl_min default 15
				t.Fatalf("%+v %v", offers, err)
			}
			out = wl("wlaccept_"+tok(offers[0].ID), nil)
			if !strings.Contains(out, "Booked Sam with ST1 at 15:00") {
				t.Fatalf("%s", out)
			}
			rows, err := r.repo.Current(ctx, at(15, 0), at(16, 0), "st1")
			if err != nil {
				t.Fatal(err)
			}
			n := 0
			for _, x := range rows {
				if x.FirstName == "Sam" && x.State == engine.Booked {
					n++
				}
			}
			if n != 1 {
				t.Fatalf("%+v", rows)
			}
			// A second accept of the same offer: slot taken, nothing booked.
			out = wl("wlaccept_"+tok(offers[0].ID), nil)
			if !strings.Contains(out, `"key":"appt.cal.err.slot_taken"`) {
				t.Fatalf("%s", out)
			}
			ws, _ := r.repo.Waitlist(ctx, r.clk.t)
			if len(ws) != 1 || ws[0].Active {
				t.Fatalf("entry not closed: %+v", ws)
			}
		})
	}
}

// Review 2026-12-16 finding 1: the store's unique-index refusal reaches the
// calendar as engine.ErrSlotTaken (a benign lost race), on both backends.
func TestV2_SecondOpenOfferIsSlotTaken(t *testing.T) {
	for name, mk := range rigs(t) {
		t.Run(name, func(t *testing.T) {
			r := mk(t)
			ctx := context.Background()
			for _, n := range []string{"Sam", "Bo"} {
				if _, err := r.repo.AddWait(ctx, engine.WaitEntry{FirstName: n, SKUs: []string{"cut"}, DurationMin: 30, From: at(9, 0), To: at(17, 0)}); err != nil {
					t.Fatal(err)
				}
			}
			ws, _ := r.repo.Waitlist(ctx, at(8, 0))
			o1 := engine.Offer{ID: "o1", EntryID: ws[0].ID, SlotID: "s1", At: at(8, 0), ExpiresAt: at(8, 15), State: engine.OfferOpen}
			if err := r.st.SaveOffers(nil, []engine.Offer{o1}); err != nil {
				t.Fatal(err)
			}
			o2 := engine.Offer{ID: "o2", EntryID: ws[1].ID, SlotID: "s1", At: at(8, 1), ExpiresAt: at(8, 16), State: engine.OfferOpen}
			if err := r.st.SaveOffers([]engine.Offer{o1}, []engine.Offer{o1, o2}); !errors.Is(err, engine.ErrSlotTaken) {
				t.Fatalf("second open offer: %v", err)
			}
		})
	}
}
