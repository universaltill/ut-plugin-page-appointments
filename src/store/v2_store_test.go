package store_test

import (
	"context"
	"errors"
	"fmt"
	"math/rand"
	"reflect"
	"sort"
	"sync"
	"testing"
	"time"

	"github.com/universaltill/ut-plugin-page-appointments/src/contract"
	"github.com/universaltill/ut-plugin-page-appointments/src/engine"
	"github.com/universaltill/ut-plugin-page-appointments/src/money"
	"github.com/universaltill/ut-plugin-page-appointments/src/store"
)

// Engine v2 storage (migration 0005) on memdb and real SQLite.

func pr(id string) engine.Resource {
	return engine.Resource{ID: id, Kind: engine.ResourcePractitioner, Active: true}
}
func rm(id string) engine.Resource {
	return engine.Resource{ID: id, Kind: engine.ResourceRoom, Active: true}
}

var colour = []engine.Segment{{Kind: engine.SegmentActive, Min: 30}, {Kind: engine.SegmentProcessing, Min: 30}, {Kind: engine.SegmentActive, Min: 15}}

// visit is a planned v2 appointment: start, segments, resources (lead first).
func visit(start time.Time, segs []engine.Segment, rs ...engine.Resource) engine.Appointment {
	end, buf := engine.VisitShape(start, segs)
	total := 0
	for _, s := range segs {
		if s.Kind != engine.SegmentBuffer {
			total += s.Min
		}
	}
	return engine.Appointment{ResourceID: rs[0].ID, Start: start, End: end, BufferMin: buf,
		Holds: engine.PlanHolds(start, segs, rs),
		Lines: []engine.Line{{SKU: "v", Name: "Visit", Qty: 1, Amount: money.FromMinor(4000), DurationMin: total, BufferMin: buf, Segments: segs}}}
}

func TestV2_HoldsSegmentsTypeRoundTrip(t *testing.T) {
	forEachBackend(t, func(t *testing.T, e *env) {
		a := visit(at(14, 9, 0), colour, pr("ana"), rm("rm1"))
		b, err := e.repo.Create(ctx, store.NewBooking{Appointment: a, FirstName: "Sam", ActorUserID: "u1", Type: "repeat"})
		if err != nil {
			t.Fatal(err)
		}
		got, err := e.repo.Get(ctx, b.ID)
		if err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(got.Holds, a.Holds) || !reflect.DeepEqual(got.Lines, a.Lines) || got.Type != "repeat" {
			t.Fatalf("get\n got %+v\nwant holds %+v lines %+v", got, a.Holds, a.Lines)
		}
		// The room's column lists the visit (resource filter through holds).
		cur, err := e.repo.Current(ctx, at(14, 0, 0), at(15, 0, 0), "rm1")
		if err != nil || len(cur) != 1 || !reflect.DeepEqual(cur[0].Holds, a.Holds) {
			t.Fatalf("%v %+v", err, cur)
		}
		// A type code with spaces or capitals is refused.
		bad := visit(at(14, 13, 0), colour, pr("ana"), rm("rm1"))
		if _, err := e.repo.Create(ctx, store.NewBooking{Appointment: bad, FirstName: "Bo", Type: "Emergency slot"}); !errors.Is(err, store.ErrInvalidInput) {
			t.Fatalf("type code: %v", err)
		}
	})
}

// The guarded insert, case by case (named values, 2026-01-14 UTC):
// colour = Ana active 09:00-09:30, free 09:30-10:00, active 10:00-10:15; room
// held 09:00-10:15.
func TestV2_GuardedInsert_AllCombinations(t *testing.T) {
	cases := []struct {
		name string
		cand func() engine.Appointment
		ok   bool
	}{
		// v2 vs v2: a second client with Ana in her processing gap (other room)
		{"v2 in the processing gap, other room", func() engine.Appointment {
			return visit(at(14, 9, 30), []engine.Segment{{Kind: engine.SegmentActive, Min: 30}}, pr("ana"), rm("rm2"))
		}, true},
		// v2 vs v2: same room during processing: room_busy
		{"v2 same room in the gap", func() engine.Appointment {
			return visit(at(14, 9, 30), []engine.Segment{{Kind: engine.SegmentActive, Min: 30}}, pr("bo"), rm("rm1"))
		}, false},
		// v2 vs v2: Ana's second active part
		{"v2 over Ana's finish", func() engine.Appointment {
			return visit(at(14, 10, 0), []engine.Segment{{Kind: engine.SegmentActive, Min: 15}}, pr("ana"), rm("rm2"))
		}, false},
		// 0.4 candidate vs v2 row: Ana free in the gap
		{"0.4 row on Ana in the gap", func() engine.Appointment { return draft("ana", at(14, 9, 30), 30, 0) }, true},
		{"0.4 row on Ana at 09:15", func() engine.Appointment { return draft("ana", at(14, 9, 15), 30, 0) }, false},
		{"0.4 row on the room", func() engine.Appointment { return draft("rm1", at(14, 9, 45), 15, 0) }, false},
		{"0.4 row after the visit", func() engine.Appointment { return draft("rm1", at(14, 10, 15), 15, 0) }, true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			forEachBackend(t, func(t *testing.T, e *env) {
				if _, err := e.repo.Create(ctx, store.NewBooking{Appointment: visit(at(14, 9, 0), colour, pr("ana"), rm("rm1")), FirstName: "Sam"}); err != nil {
					t.Fatal(err)
				}
				// Insert skips the engine check: the database guard alone decides.
				cand := c.cand()
				cand.ID, cand.OriginTillID, cand.Source, cand.State, cand.CreatedAt = "cand", "till1", "own", engine.Booked, e.clk.t
				err := e.repo.Insert(ctx, store.Booking{Appointment: cand, FirstName: "Cy"}, nil)
				if c.ok != (err == nil) {
					t.Fatalf("ok=%v err=%v", c.ok, err)
				}
				if !c.ok && !errors.Is(err, engine.ErrConflict) {
					t.Fatalf("err %v", err)
				}
			})
		})
	}
	// v2 candidate vs a 0.4 row on the room's... on the practitioner
	forEachBackend(t, func(t *testing.T, e *env) {
		if _, err := e.repo.Create(ctx, store.NewBooking{Appointment: draft("ana", at(14, 9, 40), 10, 0), FirstName: "Old"}); err != nil {
			t.Fatal(err)
		}
		// Ana's 09:40-09:50 0.4 row sits in the colour's processing gap: allowed.
		ok := visit(at(14, 9, 0), colour, pr("ana"), rm("rm1"))
		ok.ID, ok.OriginTillID, ok.Source, ok.State, ok.CreatedAt = "v1", "till1", "own", engine.Booked, e.clk.t
		if err := e.repo.Insert(ctx, store.Booking{Appointment: ok, FirstName: "Sam"}, nil); err != nil {
			t.Fatalf("gap: %v", err)
		}
		// One starting 09:20 puts Ana's finish (10:20-10:35) clear, but her
		// first part (09:20-09:50) over the 0.4 row: refused.
		bad := visit(at(14, 9, 20), colour, pr("ana"), rm("rm2"))
		bad.ID, bad.OriginTillID, bad.Source, bad.State, bad.CreatedAt = "v2", "till1", "own", engine.Booked, e.clk.t
		if err := e.repo.Insert(ctx, store.Booking{Appointment: bad, FirstName: "Bo"}, nil); !errors.Is(err, engine.ErrConflict) {
			t.Fatalf("overlap with 0.4 row: %v", err)
		}
	})
}

// Two tills' worth of concurrent creates for one room: exactly one wins.
func TestV2_ConcurrentSameRoom_OneWins(t *testing.T) {
	forEachBackend(t, func(t *testing.T, e *env) {
		var wg sync.WaitGroup
		errs := make([]error, 6)
		for i := range errs {
			wg.Add(1)
			go func(i int) {
				defer wg.Done()
				a := visit(at(14, 11, 0), []engine.Segment{{Kind: engine.SegmentActive, Min: 30}}, pr(fmt.Sprintf("p%d", i)), rm("rm1"))
				a.ID = fmt.Sprintf("c%d", i)
				_, errs[i] = e.repo.Create(ctx, store.NewBooking{Appointment: a, FirstName: "Sam"})
			}(i)
		}
		wg.Wait()
		won := 0
		for _, err := range errs {
			if err == nil {
				won++
			} else if !errors.Is(err, engine.ErrConflict) {
				t.Fatal(err)
			}
		}
		if won != 1 {
			t.Fatalf("%d bookings won one room", won)
		}
	})
}

// Property: what is saved and reloaded equals what was planned, for random
// multi-resource visits with processing gaps, mixed with 0.4 rows; and the
// stored rows never double-book a resource.
func TestV2_Property_StorageRoundTrip(t *testing.T) {
	forEachBackend(t, func(t *testing.T, e *env) {
		rng := rand.New(rand.NewSource(8341))
		people := []engine.Resource{pr("p1"), pr("p2"), pr("p3")}
		rooms := []engine.Resource{rm("r1"), rm("r2")}
		n := 120
		if testing.Short() {
			n = 30
		}
		planned := map[string]engine.Appointment{}
		for i := 0; i < n; i++ {
			start := at(14, 8, 0).Add(time.Duration(rng.Intn(40)*15) * time.Minute)
			var a engine.Appointment
			if rng.Intn(4) == 0 { // a 0.4 row
				a = draft(people[rng.Intn(3)].ID, start, 15*(1+rng.Intn(4)), 5*rng.Intn(3))
			} else {
				segs := []engine.Segment{{Kind: engine.SegmentActive, Min: 15 * (1 + rng.Intn(3))}}
				if rng.Intn(2) == 0 {
					segs = append(segs, engine.Segment{Kind: engine.SegmentProcessing, Min: 15 * (1 + rng.Intn(2))},
						engine.Segment{Kind: engine.SegmentActive, Min: 15})
				}
				if rng.Intn(3) == 0 {
					segs = append(segs, engine.Segment{Kind: engine.SegmentBuffer, Min: 10})
				}
				rs := []engine.Resource{people[rng.Intn(3)]}
				if rng.Intn(3) > 0 {
					rs = append(rs, rooms[rng.Intn(2)])
				}
				a = visit(start, segs, rs...)
			}
			a.ID = fmt.Sprintf("x%03d", i)
			b, err := e.repo.Create(ctx, store.NewBooking{Appointment: a, FirstName: "P"})
			if errors.Is(err, engine.ErrConflict) {
				continue
			}
			if err != nil {
				t.Fatal(err)
			}
			planned[b.ID] = b.Appointment
		}
		if len(planned) < 5 {
			t.Fatalf("only %d visits stored", len(planned))
		}
		got, err := e.repo.Current(ctx, at(13, 0, 0), at(16, 0, 0), "")
		if err != nil {
			t.Fatal(err)
		}
		if len(got) != len(planned) {
			t.Fatalf("stored %d, planned %d", len(got), len(planned))
		}
		for _, g := range got {
			p := planned[g.ID]
			if !reflect.DeepEqual(g.Holds, p.Holds) || !reflect.DeepEqual(g.Lines, p.Lines) || !g.Start.Equal(p.Start) ||
				!g.End.Equal(p.End) || g.BufferMin != p.BufferMin || g.ResourceID != p.ResourceID {
				t.Fatalf("%s reloaded differs\n got %+v\nwant %+v", g.ID, g.Appointment, p)
			}
		}
		// no two stored visits share a resource at any instant
		ids := make([]string, 0, len(got))
		for _, g := range got {
			ids = append(ids, g.ID)
		}
		sort.Strings(ids)
		for i, x := range got {
			for _, y := range got[i+1:] {
				if engine.Overlap(x.Appointment, y.Appointment) {
					t.Fatalf("%s and %s double-book", x.ID, y.ID)
				}
			}
		}
	})
}

func TestV2_ServiceTimingAndResourceTiming(t *testing.T) {
	forEachBackend(t, func(t *testing.T, e *env) {
		svc := engine.Service{SKU: "col", DurationMin: 75, Active: true, All: true, Segments: colour,
			Requires: []engine.Requirement{{Kind: "practitioner"}, {Kind: "room", ResourceIDs: []string{"rm1"}}}}
		if err := e.repo.SaveService(ctx, svc); err != nil {
			t.Fatal(err)
		}
		if err := e.repo.SaveService(ctx, engine.Service{SKU: "cut", DurationMin: 30, Active: true, All: true}); err != nil {
			t.Fatal(err)
		}
		got, err := e.repo.Services(ctx)
		if err != nil || len(got) != 2 || !reflect.DeepEqual(got[0], svc) || got[1].Segments != nil || got[1].Requires != nil {
			t.Fatalf("%v %+v", err, got)
		}
		for _, bad := range []engine.Service{
			{SKU: "b1", DurationMin: 30, Active: true, Segments: []engine.Segment{{Kind: engine.SegmentProcessing, Min: 30}}}, // must start active
			{SKU: "b2", DurationMin: 30, Active: true, Requires: []engine.Requirement{{Kind: "room"}, {Kind: "room"}}},        // kind twice
			{SKU: "b3", DurationMin: 30, Active: true, Requires: []engine.Requirement{{Kind: "desk"}}},
		} {
			if err := e.repo.SaveService(ctx, bad); !errors.Is(err, store.ErrInvalidInput) {
				t.Errorf("%s: %v", bad.SKU, err)
			}
		}

		if err := e.repo.SaveResource(ctx, store.ResourceRecord{Resource: engine.Resource{ID: "ana", Kind: "practitioner", Active: true}, DisplayName: "Ana"}); err != nil {
			t.Fatal(err)
		}
		br := map[time.Weekday][]engine.Window{time.Wednesday: {{StartMin: 720, EndMin: 780}}}
		if err := e.repo.SetBreaks(ctx, "ana", br); err != nil {
			t.Fatal(err)
		}
		rota := &engine.Rota{Anchor: engine.Date{Y: 2026, M: time.January, D: 5}, Weeks: []map[time.Weekday][]engine.Window{
			{time.Wednesday: {{StartMin: 540, EndMin: 1020}}}, {time.Thursday: {{StartMin: 600, EndMin: 900}}}}}
		if err := e.repo.SetRota(ctx, "ana", rota); err != nil {
			t.Fatal(err)
		}
		// renaming keeps breaks and rota
		if err := e.repo.SaveResource(ctx, store.ResourceRecord{Resource: engine.Resource{ID: "ana", Kind: "practitioner", Active: true}, DisplayName: "Ana B"}); err != nil {
			t.Fatal(err)
		}
		r, err := e.repo.Resource(ctx, "ana")
		if err != nil || !reflect.DeepEqual(r.Breaks, br) || !reflect.DeepEqual(r.Rota, rota) || r.DisplayName != "Ana B" {
			t.Fatalf("%v %+v", err, r)
		}
		// week B (2026-01-15 is in the week of 2026-01-12, the second week) works Thursday 10-15
		if ws := engine.WindowsFor(r.Resource, engine.Date{Y: 2026, M: time.January, D: 15}); !reflect.DeepEqual(ws, []engine.Window{{StartMin: 600, EndMin: 900}}) {
			t.Fatalf("week B %v", ws)
		}
		if err := e.repo.SetRota(ctx, "ana", nil); err != nil {
			t.Fatal(err)
		}
		if err := e.repo.SetBreaks(ctx, "ana", map[time.Weekday][]engine.Window{time.Monday: {{StartMin: 60, EndMin: 30}}}); !errors.Is(err, store.ErrInvalidInput) {
			t.Fatalf("bad break: %v", err)
		}
		if err := e.repo.SetBreaks(ctx, "nobody", br); !errors.Is(err, store.ErrNotFound) {
			t.Fatalf("unknown resource: %v", err)
		}
		if r, _ := e.repo.Resource(ctx, "ana"); r.Rota != nil {
			t.Fatal("rota not cleared")
		}
	})
}

func TestV2_TypesBlocksOnlineRules(t *testing.T) {
	forEachBackend(t, func(t *testing.T, e *env) {
		for _, ty := range []store.TypeRecord{
			{AppointmentType: engine.AppointmentType{Code: "emergency", DurationMin: 20, Online: false}, Active: true},
			{AppointmentType: engine.AppointmentType{Code: "vip", Name: "Members", Online: true}, Active: true},
		} {
			if err := e.repo.SaveType(ctx, ty); err != nil {
				t.Fatal(err)
			}
		}
		if err := e.repo.SaveType(ctx, store.TypeRecord{AppointmentType: engine.AppointmentType{Code: "Bad Code"}}); !errors.Is(err, store.ErrInvalidInput) {
			t.Fatal(err)
		}
		ts, err := e.repo.Types(ctx)
		if err != nil || len(ts) != 2 || ts[0].Code != "emergency" || ts[0].DurationMin != 20 || ts[1].Name != "Members" || !ts[1].Online {
			t.Fatalf("%v %+v", err, ts)
		}
		id, err := e.repo.AddBlock(ctx, engine.ProtectedBlock{ResourceID: "ana", Type: "emergency", Start: at(15, 15, 0), End: at(15, 16, 0)})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := e.repo.AddBlock(ctx, engine.ProtectedBlock{ResourceID: "ana", Type: "emergency", Start: at(15, 16, 0), End: at(15, 15, 0)}); !errors.Is(err, store.ErrInvalidInput) {
			t.Fatal(err)
		}
		bs, err := e.repo.Blocks(ctx, at(15, 0, 0), at(16, 0, 0))
		if err != nil || len(bs) != 1 || bs[0].ID != id || !bs[0].Start.Equal(at(15, 15, 0)) {
			t.Fatalf("%v %+v", err, bs)
		}
		if bs, _ := e.repo.Blocks(ctx, at(15, 16, 0), at(16, 0, 0)); len(bs) != 0 {
			t.Fatal("half-open window")
		}
		if err := e.repo.DeleteBlock(ctx, id); err != nil {
			t.Fatal(err)
		}
		if err := e.repo.DeleteBlock(ctx, id); !errors.Is(err, store.ErrNotFound) {
			t.Fatal(err)
		}

		set, _ := e.repo.Settings(ctx)
		if set.Online != (engine.OnlineRules{LeadMin: 60, HorizonDays: 60, NewPersonsOnline: true}) || set.BoardRefreshS != 0 || set.OfferTTLMin != 15 {
			t.Fatalf("defaults %+v", set)
		}
		set.Online = engine.OnlineRules{LeadMin: 120, HorizonDays: 30, AutoConfirm: true}
		set.BoardRefreshS, set.OfferTTLMin = 10, 30
		if err := e.repo.SaveSettings(ctx, set); err != nil {
			t.Fatal(err)
		}
		got, _ := e.repo.Settings(ctx)
		if got.Online != set.Online || got.BoardRefreshS != 10 || got.OfferTTLMin != 30 {
			t.Fatalf("%+v", got)
		}
		for _, f := range []func(*store.Settings){
			func(s *store.Settings) { s.BoardRefreshS = 2 },
			func(s *store.Settings) { s.BoardRefreshS = 61 },
			func(s *store.Settings) { s.Online.LeadMin = -1 },
			func(s *store.Settings) { s.OfferTTLMin = 0 },
		} {
			s := got
			f(&s)
			if err := e.repo.SaveSettings(ctx, s); !errors.Is(err, store.ErrInvalidInput) {
				t.Errorf("%+v: %v", s, err)
			}
		}
	})
}

func TestV2_WaitlistOffersAndPurge(t *testing.T) {
	forEachBackend(t, func(t *testing.T, e *env) {
		w1, err := e.repo.AddWait(ctx, engine.WaitEntry{FirstName: " Ana ", SKUs: []string{"cut"}, DurationMin: 30, From: at(15, 9, 0), To: at(15, 17, 0)})
		if err != nil || w1.Seq != 1 || w1.FirstName != "Ana" {
			t.Fatalf("%v %+v", err, w1)
		}
		w2, _ := e.repo.AddWait(ctx, engine.WaitEntry{FirstName: "Bo", DurationMin: 30, ResourceIDs: []string{"ana"}, From: at(15, 9, 0), To: at(15, 12, 0)})
		if w2.Seq != 2 {
			t.Fatal(w2.Seq)
		}
		for _, bad := range []engine.WaitEntry{
			{FirstName: "07700 900123", DurationMin: 30, From: at(15, 9, 0), To: at(15, 10, 0)}, // a phone number
			{FirstName: "a@b", DurationMin: 30, From: at(15, 9, 0), To: at(15, 10, 0)},
			{FirstName: "", DurationMin: 30, From: at(15, 9, 0), To: at(15, 10, 0)},
			{FirstName: "Cy", DurationMin: 30, From: at(15, 10, 0), To: at(15, 9, 0)},
		} {
			if _, err := e.repo.AddWait(ctx, bad); err == nil {
				t.Errorf("accepted %+v", bad)
			}
		}
		list, err := e.repo.Waitlist(ctx, e.clk.t)
		if err != nil || len(list) != 2 || !reflect.DeepEqual(list[0], w1) || !reflect.DeepEqual(list[1].ResourceIDs, []string{"ana"}) {
			t.Fatalf("%v\n%+v\n%+v", err, list, w1)
		}

		// Offers: the engine decides, the store keeps one open/accepted per slot.
		slot := engine.FreedSlot{ID: "a9", Start: at(15, 10, 0), End: at(15, 10, 30), ResourceIDs: []string{"ana"}}
		now := at(15, 9, 0)
		offers, o := engine.AdvanceWaitlist(slot, list, nil, now, 10, counter("o"))
		if o == nil || o.EntryID != w1.ID {
			t.Fatalf("%+v", o)
		}
		if err := e.repo.SaveOffers(ctx, nil, offers); err != nil {
			t.Fatal(err)
		}
		// a second till writing the same first offer under another id loses
		if err := e.repo.SaveOffers(ctx, nil, []engine.Offer{{ID: "zz", EntryID: w2.ID, SlotID: "a9", At: now, ExpiresAt: now.Add(time.Minute), State: engine.OfferOpen}}); !errors.Is(err, store.ErrOfferTaken) {
			t.Fatalf("second open offer: %v", err)
		}
		stored, _ := e.repo.Offers(ctx)
		// expiry moves on to Bo
		later := now.Add(10 * time.Minute)
		next, o2 := engine.AdvanceWaitlist(slot, list, stored, later, 10, counter("p"))
		if o2 == nil || o2.EntryID != w2.ID {
			t.Fatalf("%+v", o2)
		}
		if err := e.repo.SaveOffers(ctx, stored, next); err != nil {
			t.Fatal(err)
		}
		stored, _ = e.repo.Offers(ctx)
		if len(stored) != 2 || stored[0].State != engine.OfferExpired || stored[1].State != engine.OfferOpen {
			t.Fatalf("%+v", stored)
		}
		acc, err := engine.AcceptOffer(o2.ID, stored, later.Add(time.Minute))
		if err != nil {
			t.Fatal(err)
		}
		if err := e.repo.SaveOffers(ctx, stored, acc); err != nil {
			t.Fatal(err)
		}
		// a replay of the same accept from a stale read: the guard refuses it
		if err := e.repo.SaveOffers(ctx, stored, acc); !errors.Is(err, store.ErrStale) {
			t.Fatalf("stale accept: %v", err)
		}
		if err := e.repo.CloseWait(ctx, w2.ID); err != nil {
			t.Fatal(err)
		}
		list, _ = e.repo.Waitlist(ctx, e.clk.t)
		if list[1].Active {
			t.Fatal("entry still active")
		}
		// purge on the tick: Bo's window (to 12:00) ended, Ana's not yet
		e.clk.t = at(15, 12, 0)
		res, err := e.repo.Purge(ctx)
		if err != nil || res.Wait != 1 {
			t.Fatalf("%v %+v", err, res)
		}
		list, _ = e.repo.Waitlist(ctx, at(15, 0, 0))
		if len(list) != 1 || list[0].ID != w1.ID {
			t.Fatalf("%+v", list)
		}
		stored, _ = e.repo.Offers(ctx)
		if len(stored) != 1 || stored[0].EntryID != w1.ID {
			t.Fatalf("offers of a purged entry stay: %+v", stored)
		}
		if err := e.repo.RemoveWait(ctx, w1.ID); err != nil {
			t.Fatal(err)
		}
		if stored, _ = e.repo.Offers(ctx); len(stored) != 0 {
			t.Fatalf("%+v", stored)
		}
	})
}

func TestV2_FreedSlots(t *testing.T) {
	forEachBackend(t, func(t *testing.T, e *env) {
		b, err := e.repo.Create(ctx, store.NewBooking{Appointment: visit(at(14, 15, 0), colour, pr("ana"), rm("rm1")), FirstName: "Sam"})
		if err != nil {
			t.Fatal(err)
		}
		e.clk.t = at(14, 10, 0)
		if _, err := e.repo.Transition(ctx, b.ID, engine.TransitionInput{To: engine.CancelledByClient, ActorUserID: "u1"}); err != nil {
			t.Fatal(err)
		}
		fs, err := e.repo.Freed(ctx, at(14, 10, 0), at(15, 0, 0))
		if err != nil || len(fs) != 1 || fs[0].ID != b.ID || len(fs[0].Holds) != 5 {
			t.Fatalf("%v %+v", err, fs)
		}
	})
}

func TestV2_ExtensionFields(t *testing.T) {
	forEachBackend(t, func(t *testing.T, e *env) {
		d := contract.FieldDecl{Key: "com.example.referral", Entity: "appointment", Type: "choice", LabelKey: "k", Sensitivity: "none", Choices: []string{"web", "friend"}, DeclaredBy: "com.example"}
		if err := e.repo.DeclareField(ctx, d); err != nil {
			t.Fatal(err)
		}
		if err := e.repo.DeclareField(ctx, contract.FieldDecl{Key: "com.example.allergy", Entity: "person", Type: "text", LabelKey: "k", Sensitivity: "health"}); !errors.Is(err, contract.ErrSensitiveRefused) {
			t.Fatalf("health field: %v", err)
		}
		fs, err := e.repo.Fields(ctx)
		if err != nil || len(fs) != 1 || !reflect.DeepEqual(fs[0], d) {
			t.Fatalf("%v %+v", err, fs)
		}
	})
	// The table refuses health even past the Go check (a hand-written insert).
	forEachBackend(t, func(t *testing.T, e *env) {
		if _, err := e.db.Exec(context.Background(), store.SQLUpsertField, "com.x.y", "person", "text", "k", "health", "[]", ""); err == nil {
			t.Fatal("schema accepted a health field")
		}
	})
}

// Review 2026-12-16 finding 5: a hold outside [start, end + buffer) would be
// invisible to the guarded insert's window prefilter; it is refused.
func TestV2_HoldOutsideTheVisitRefused(t *testing.T) {
	forEachBackend(t, func(t *testing.T, e *env) {
		for name, shift := range map[string]time.Duration{"before": -time.Minute, "after": 16 * time.Minute} {
			a := visit(at(14, 9, 0), colour, pr("ana"), rm("rm1"))
			h := a.Holds[len(a.Holds)-1]
			h.Start, h.End = h.Start.Add(shift), h.End.Add(shift)
			if name == "before" {
				h = a.Holds[0]
				h.Start = h.Start.Add(shift)
			}
			a.Holds = append(append([]engine.Hold(nil), a.Holds...), engine.Hold{ResourceID: "rm2", Kind: engine.ResourceRoom,
				Segment: h.Segment, Start: h.Start, End: h.End})
			_, err := e.repo.Create(ctx, store.NewBooking{Appointment: a, FirstName: "Sam"})
			if !errors.Is(err, store.ErrInvalidInput) && !errors.Is(err, engine.ErrInvalid) {
				t.Fatalf("%s: %v", name, err)
			}
			// and the repository's own check refuses it on a direct insert
			a.ID = "direct-" + name
			if err := e.repo.Insert(ctx, store.Booking{Appointment: a, FirstName: "Sam", Currency: "GBP"}, nil); !errors.Is(err, store.ErrInvalidInput) {
				t.Fatalf("insert %s: %v", name, err)
			}
		}
	})
}

// Review finding 6: a crash after some of the holds were written leaves a
// prefix; a retry with the same id finishes the write instead of failing for
// good. A different partial hold is still refused.
func TestV2_RetryAfterPartialHolds(t *testing.T) {
	forEachBackend(t, func(t *testing.T, e *env) {
		a := visit(at(14, 9, 0), colour, pr("ana"), rm("rm1"))
		a.ID = "retry-1"
		h := a.Holds[0]
		if _, err := e.db.Exec(ctx, store.SQLInsertHold, a.ID, 0, h.ResourceID, h.Kind, string(h.Segment), h.Start.Unix(), h.End.Unix()); err != nil {
			t.Fatal(err)
		}
		b, err := e.repo.Create(ctx, store.NewBooking{Appointment: a, FirstName: "Sam"})
		if err != nil {
			t.Fatalf("retry: %v", err)
		}
		got, _ := e.repo.Get(ctx, b.ID)
		if !reflect.DeepEqual(got.Holds, a.Holds) {
			t.Fatalf("%+v", got.Holds)
		}
		c := visit(at(14, 13, 0), colour, pr("ana"), rm("rm1"))
		c.ID = "retry-2"
		if _, err := e.db.Exec(ctx, store.SQLInsertHold, c.ID, 0, "rm9", "room", "active", c.Start.Unix(), c.End.Unix()); err != nil {
			t.Fatal(err)
		}
		if _, err := e.repo.Create(ctx, store.NewBooking{Appointment: c, FirstName: "Bo"}); !errors.Is(err, store.ErrIDExists) {
			t.Fatalf("foreign partial hold: %v", err)
		}
	})
}

// Review finding 7: the protected-time read never returns a silently cut
// list (a missing block would make its time bookable).
func TestV2_BlocksReadFailsClosedAtItsLimit(t *testing.T) {
	forEachBackend(t, func(t *testing.T, e *env) {
		for i := 0; i < store.MaxBlocksRead; i++ {
			s := at(14, 9, 0).Add(time.Duration(i) * time.Minute)
			if _, err := e.repo.AddBlock(ctx, engine.ProtectedBlock{ResourceID: "ana", Type: "new", Start: s, End: s.Add(time.Minute)}); err != nil {
				t.Fatal(err)
			}
			if i == store.MaxBlocksRead-2 {
				if bs, err := e.repo.Blocks(ctx, at(14, 0, 0), at(15, 0, 0).Add(24*time.Hour)); err != nil || len(bs) != store.MaxBlocksRead-1 {
					t.Fatalf("under the limit: %d %v", len(bs), err)
				}
			}
		}
		if _, err := e.repo.Blocks(ctx, at(14, 0, 0), at(15, 0, 0).Add(24*time.Hour)); !errors.Is(err, store.ErrTooMany) {
			t.Fatalf("at the limit: %v", err)
		}
	})
}

// Review finding 10: two writers (two repositories, so no shared mutex)
// never hand out the same waiting-list number.
func TestV2_WaitSeqUniqueAcrossWriters(t *testing.T) {
	forEachBackend(t, func(t *testing.T, e *env) {
		n := 0
		var mu sync.Mutex
		ids := func() string { mu.Lock(); defer mu.Unlock(); n++; return fmt.Sprintf("w%d", n) }
		repos := []*store.Repository{store.New(e.db, e.clk, ids, "till-main"), store.New(e.db, e.clk, ids, "till-main")}
		var wg sync.WaitGroup
		errs := make([]error, 8)
		for i := range errs {
			wg.Add(1)
			go func(i int) {
				defer wg.Done()
				_, errs[i] = repos[i%2].AddWait(ctx, engine.WaitEntry{FirstName: "Sam", SKUs: []string{"cut"}, DurationMin: 30, From: at(14, 9, 0), To: at(14, 17, 0)})
			}(i)
		}
		wg.Wait()
		for _, err := range errs {
			if err != nil {
				t.Fatal(err)
			}
		}
		ws, err := e.repo.Waitlist(ctx, at(14, 8, 0))
		if err != nil || len(ws) != 8 {
			t.Fatalf("%d %v", len(ws), err)
		}
		seen := map[int64]bool{}
		for _, w := range ws {
			if seen[w.Seq] {
				t.Fatalf("seq %d twice: %+v", w.Seq, ws)
			}
			seen[w.Seq] = true
		}
	})
}

// Hand test 2026-12-16: a service that needs only a room (no person) can
// never be booked (a person leads every slot); it is refused when saved, with
// its own code, so the Services page can say why.
func TestV2_ServiceNeedsAPerson(t *testing.T) {
	forEachBackend(t, func(t *testing.T, e *env) {
		for _, reqs := range [][]engine.Requirement{
			{{Kind: "room"}},
			{{Kind: "chair"}, {Kind: "equipment"}},
		} {
			svc := engine.Service{SKU: "col", DurationMin: 30, Active: true, All: true, Requires: reqs}
			if err := e.repo.SaveService(ctx, svc); !errors.Is(err, store.ErrServiceNoPerson) {
				t.Errorf("%v: err %v, want ErrServiceNoPerson", reqs, err)
			}
		}
		if got, _ := e.repo.Services(ctx); len(got) != 0 {
			t.Fatalf("a refused service was stored: %+v", got)
		}
		ok := engine.Service{SKU: "col", DurationMin: 30, Active: true, All: true,
			Requires: []engine.Requirement{{Kind: "staff"}, {Kind: "room"}}}
		if err := e.repo.SaveService(ctx, ok); err != nil {
			t.Fatalf("0.4 staff + room refused: %v", err)
		}
	})
}
