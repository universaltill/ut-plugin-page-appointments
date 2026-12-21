package calendar

import (
	"strings"
	"testing"

	"github.com/universaltill/ut-plugin-page-appointments/src/engine"
)

// Hand test round 2 (2026-12-16).

// addChair adds an active chair (a place, kind chair) to a fake shop.
func addChair(f *fakeStore) {
	f.staff = append(f.staff, Staff{Resource: engine.Resource{ID: "ch1", Kind: engine.ResourceChair, Active: true,
		WorkingHours: f.staff[0].WorkingHours}, Name: "Backwash chair"})
}

func sameSet(got []string, want ...string) bool {
	if len(got) != len(want) {
		return false
	}
	m := map[string]bool{}
	for _, g := range got {
		m[g] = true
	}
	for _, w := range want {
		if !m[w] {
			return false
		}
	}
	return true
}

// The chair rule: in a shop that has people, a chair is a place. It is never
// offered as who serves in New booking, the queue or the waiting list, and a
// forged post naming it is refused. Only people (practitioner, 0.4 staff)
// are listed.
func TestChairIsAPlace_NeverInStaffPickers(t *testing.T) {
	w := newWaitFake(t)
	f := w.rulerStore.fakeStore
	addRoom(f)
	addChair(f)
	d := v2Deps(w.rulerStore)
	d.Store = w
	now := jan14(t, 8, 0)
	nb := run(t, d, ask("new", now, cashier, nil)).Document
	if got := formOptions(nb, "find", "staff"); !sameSet(got, "st1", "st2") {
		t.Fatalf("New booking staff %v, want only st1 st2 (no chair, room or provider row)", got)
	}
	if got := formOptions(nb, "queue_add", "staff"); len(got) > 0 && !sameSet(got, anyStaff, "st1", "st2") {
		t.Fatalf("queue staff %v", got)
	}
	day := run(t, d, walkins(now, cashier)).Document
	if got := formOptions(day, "queue_add", "staff"); !sameSet(got, anyStaff, "st1", "st2", "st3") && !sameSet(got, anyStaff, "st1", "st2") {
		t.Fatalf("queue staff %v, want any + people only", got)
	}
	for _, o := range formOptions(day, "queue_add", "staff") {
		if o == "ch1" || o == "rm1" {
			t.Fatalf("place %s offered as who serves a walk-in", o)
		}
	}
	wl := run(t, d, Ask{View: ViewWaitlist, Locale: "en", Operator: cashier, Now: now}).Document
	if got := formOptions(wl, "wladd", "staff"); !sameSet(got, anyStaff, "st1", "st2") {
		t.Fatalf("waiting list staff %v, want any + st1 st2", got)
	}
	// forged posts naming the chair
	doc := run(t, d, ask("find", now, cashier, createForm("ch1", "cut", "2026-01-14", "Sam", ""))).Document
	has(t, doc, "does not do this service")
	run(t, d, ask("queue_add", now, cashier, map[string]any{"first_name": "Jo", "service": "cut", "staff": "ch1"}))
	if len(f.queue) != 0 {
		t.Fatalf("chair accepted as who serves a walk-in: %+v", f.queue)
	}
	run(t, d, wlAsk("wladd", now, map[string]any{"first_name": "Sam", "service": "cut", "date": "2026-01-14", "from": "12:00", "to": "17:00", "staff": "ch1"}))
	if len(w.entries) != 0 {
		t.Fatalf("chair accepted on the waiting list: %+v", w.entries)
	}
	// a walk-in for anyone is never estimated on the chair
	f.staff[0].Active, f.staff[1].Active, f.staff[2].Active = false, false, false
	ans := run(t, d, ask("queue_add", now, cashier, map[string]any{"first_name": "Sam", "service": "cut", "staff": "any"}))
	for _, est := range queueEstimates(ans.Document) {
		if est != "No one is free in the next days" {
			t.Fatalf("estimate %q, want nobody (the chair never serves)", est)
		}
	}
}

// 0.4 compatibility: a shop with no person at all (it modelled its chairs as
// who is booked, before v2) keeps booking its chairs.
func TestChairOnlyShop_ChairsStillBookable(t *testing.T) {
	f := newFake(t)
	f.staff = []Staff{{Resource: engine.Resource{ID: "ch1", Kind: engine.ResourceChair, Active: true,
		WorkingHours: f.staff[0].WorkingHours}, Name: "Chair 1"}}
	d := newDeps(f)
	nb := run(t, d, ask("new", jan14(t, 8, 0), cashier, nil)).Document
	if got := formOptions(nb, "find", "staff"); !sameSet(got, "ch1") {
		t.Fatalf("chair-only shop staff %v, want ch1", got)
	}
}

// A service stored in the older room-only shape: the booking form says why
// it cannot be booked instead of "No free time".
func TestBookingForm_ServiceWithoutPersonSaysWhy(t *testing.T) {
	r := v2Fake(t)
	r.fakeStore.services = append(r.fakeStore.services, ServiceInfo{Service: engine.Service{SKU: "roomonly", DurationMin: 30, All: true, Active: true,
		Requires: []engine.Requirement{{Kind: engine.ResourceRoom}}}, Name: "Room only"})
	d := v2Deps(r)
	doc := run(t, d, ask("find", jan14(t, 8, 0), cashier, createForm("st1", "roomonly", "2026-01-14", "Sam", ""))).Document
	has(t, doc, "cannot be booked")
	lacks(t, doc, "No free time")
}

// packWait is the waiting-list fake with display settings (a label pack).
type packWait struct {
	*waitFake
	prefs Prefs
}

func (p *packWait) Display() (Prefs, error) { return p.prefs, nil }

// The older calendar screens use the shop's label pack (ut-docs#8354): with
// the clinic pack the day view, a booking's page, New booking, the waiting
// list and the till overlay say Patient / Treatment / Practitioner and the
// pack's states; none says Staff or Client.
func TestOlderScreens_FollowTheLabelPack(t *testing.T) {
	w := newWaitFake(t)
	p := &packWait{waitFake: w, prefs: Prefs{LabelPack: "clinic"}}
	d := v2Deps(w.rulerStore)
	d.Store = p
	f := w.rulerStore.fakeStore
	f.add(t, "a1", "st1", engine.CheckedIn, jan14(t, 10, 0), 30, "Sam")
	now := jan14(t, 9, 0)
	f.queue = []Queued{{FirstName: "Kai", ServiceSKU: "cut", Walkin: engine.Walkin{ID: "w1", Seq: 1, Arrived: now, DurationMin: 30}}}
	day := run(t, d, walkins(now, cashier)).Document
	for _, want := range []string{"Patient", "Treatment"} {
		has(t, day, want)
	}
	has(t, run(t, d, ask("open_a1", now, cashier, nil)).Document, "Waiting room")
	nb := run(t, d, ask("new", now, cashier, nil)).Document
	has(t, nb, "Practitioner")
	has(t, nb, "Treatment")
	det := run(t, d, ask("open_a1", now, cashier, nil)).Document
	has(t, det, `{"literal":"Ana"}`) // a person row (core's user icon), no label to translate
	has(t, det, "Cut · 30 min")
	has(t, det, "Patient cancels")
	wl := run(t, d, Ask{View: ViewWaitlist, Locale: "en", Operator: cashier, Now: now}).Document
	has(t, wl, "Practitioner")
	till := run(t, d, Ask{View: ViewTill, Locale: "en", Operator: cashier, Now: now}).Document
	for _, doc := range []*Document{day, nb, det, wl, till} {
		for _, bad := range []string{"Staff", "Client", "client"} {
			lacks(t, doc, bad)
		}
	}
	// the generic pack (the default) says Customer
	p.prefs.LabelPack = ""
	det = run(t, d, ask("open_a1", now, cashier, nil)).Document
	has(t, det, "Customer cancels")
}

// Card 8344 / hand test: before opening the board wait reads "from 09:00",
// not "about 420 min"; within the hour it stays in minutes.
func TestBoard_WaitBeforeOpeningShowsFromTime(t *testing.T) {
	c := newCallFake(t)
	enqueue(c, "w1", 1, "Sam", jan14(t, 2, 0))
	doc := run(t, callDeps(c), Ask{View: ViewBoard, Locale: "en", Operator: cashier, Now: jan14(t, 2, 0)}).Document
	has(t, doc, "from 09:00")
	lacks(t, doc, "min")
	doc = run(t, callDeps(c), Ask{View: ViewBoard, Locale: "en", Operator: cashier, Now: jan14(t, 8, 30)}).Document
	has(t, doc, "about 30 min")
}

// Seating a walk-in for a service that needs a room holds the room (hand
// test 2026-12-16: the seated row held only the person, so the room could be
// booked over). Room 1 is taken by Bo's visit; Sam gets Ana and Room 2, for
// the active, processing and finish segments of the tint.
func TestQueue_SeatHoldsTheRoom(t *testing.T) {
	r := v2Fake(t)
	f := r.fakeStore
	f.staff[2].Active = false
	busy := f.add(t, "b", "st2", engine.InService, jan14(t, 10, 0), 60, "Bo")
	busy.Holds = engine.PlanHolds(jan14(t, 10, 0), []engine.Segment{{Kind: engine.SegmentActive, Min: 60}},
		[]engine.Resource{f.staff[1].Resource, f.staff[3].Resource}) // Bo + Room 1
	f.rows["b"] = busy
	d := v2Deps(r)
	now := jan14(t, 10, 10)
	run(t, d, ask("queue_add", now, cashier, map[string]any{"first_name": "Sam", "service": "tint", "staff": "any"}))
	seat := actionWithPrefix(t, run(t, d, walkins(now, cashier)).Document, "seat_")
	ans := run(t, d, ask(seat, now, cashier, nil))
	has(t, ans.Document, "Sam is seated with Ana · Room 2.")
	var w Booking
	for id, b := range f.rows {
		if id != "b" {
			w = b
		}
	}
	held := map[string]int{}
	for _, h := range w.Holds {
		held[h.ResourceID]++
	}
	if held["rm2"] != 3 || held["rm1"] != 0 || held["st1"] != 2 {
		t.Fatalf("holds %v, want st1 x2 (not in the gap) and rm2 x3", held)
	}
	if !w.WalkIn || w.State != engine.CheckedIn || !w.Start.Equal(now) || !w.End.Equal(jan14(t, 11, 25)) || len(w.Lines[0].Segments) != 3 {
		t.Fatalf("%+v", w)
	}
}

// Both rooms taken: the walk-in is not seated (the person alone being free is
// not enough) and the operator is told why; nothing is written. Since round 3
// the estimate itself waits for the room, so the seat says when it can be.
func TestQueue_SeatRefusedWhenNoRoomFree(t *testing.T) {
	r := v2Fake(t)
	f := r.fakeStore
	f.staff[2].Active = false
	f.staff = f.staff[:4] // Ana, Bo, provider, Room 1 only
	busy := f.add(t, "b", "st2", engine.InService, jan14(t, 10, 0), 60, "Bo")
	busy.Holds = engine.PlanHolds(jan14(t, 10, 0), []engine.Segment{{Kind: engine.SegmentActive, Min: 60}},
		[]engine.Resource{f.staff[1].Resource, f.staff[3].Resource})
	f.rows["b"] = busy
	d := v2Deps(r)
	now := jan14(t, 10, 10)
	run(t, d, ask("queue_add", now, cashier, map[string]any{"first_name": "Sam", "service": "tint", "staff": "any"}))
	seat := actionWithPrefix(t, run(t, d, walkins(now, cashier)).Document, "seat_")
	ans := run(t, d, ask(seat, now, cashier, nil))
	has(t, ans.Document, "The earliest is 11:00 with Ana · Room 1.")
	if len(f.queue) != 1 || len(f.rows) != 1 {
		t.Fatalf("seated without a room: queue %d rows %d", len(f.queue), len(f.rows))
	}
}

// Review M1: a 0.4 shop booked on Chair 1, then added a person. Chair 1 is
// now a place, but its existing bookings still move (to another time on the
// same chair); no new booking can be made on it.
func TestMove_ChairLedBookingStillMovesOnItsChair(t *testing.T) {
	f := newFake(t)
	addChair(f) // ch1, while Ana and Bo are people
	f.add(t, "old-1", "ch1", engine.Confirmed, jan14(t, 10, 0), 30, "Sam")
	d := newDeps(f)
	start := run(t, d, ask("move_old_1", now8(), cashier, nil)).Document
	if got := formOptions(start, "findmove_old_1", "staff"); !sameSet(got, "st1", "st2", "ch1") {
		t.Fatalf("move staff %v, want the people plus the booking's own chair", got)
	}
	ans := run(t, d, ask("domove_old_1", now8(), cashier, map[string]any{"staff": "ch1", "date": "2026-01-14", "time": iso(jan14(t, 11, 0))}))
	has(t, ans.Document, "Moved Sam to Backwash chair at 11:00.")
	nb := run(t, d, ask("new", now8(), cashier, nil)).Document
	if got := formOptions(nb, "find", "staff"); !sameSet(got, "st1", "st2") {
		t.Fatalf("new booking staff %v: the chair is not who for a new booking", got)
	}
}

// Final review 2026-12-21 S4: pins the intended 0.5 behaviour for a mixed
// 0.4.1 shop (people plus a chair booked on its own, e.g. a nail station,
// with a service done only on that chair). Owner's design: once the shop has
// a person, a chair is a place, never who. After the update the chair-only
// service cannot be booked with anyone, the chair has no column of its own
// for new bookings, and a booking already on the chair is kept and drawn
// (TestMixed041Shop_ChairBookingsStayVisible).
func TestMixed041Shop_ChairOnlyServiceAfterUpdate(t *testing.T) {
	f := newFake(t)
	f.staff = append(f.staff[:2], Staff{Resource: engine.Resource{ID: "ch1", Kind: engine.ResourceChair, Active: true,
		WorkingHours: f.staff[0].WorkingHours}, Name: "Nail station"})
	f.services = append(f.services, ServiceInfo{Service: engine.Service{SKU: "nails", DurationMin: 30, ResourceIDs: []string{"ch1"}, Active: true},
		Name: "Nails", Price: f.services[0].Price})
	f.add(t, "old1", "ch1", engine.Booked, jan14(t, 14, 0), 30, "Ola")
	d := newDeps(f)
	now := jan14(t, 8, 0)
	// New booking offers people only; the chair-only service is refused for
	// each of them and for the chair named in a forged post
	nb := run(t, d, ask("new", now, manager, nil)).Document
	if got := formOptions(nb, "find", "staff"); !sameSet(got, "st1", "st2") {
		t.Fatalf("New booking staff %v, want st1 st2", got)
	}
	for _, who := range []string{"st1", "st2", "ch1"} {
		doc := run(t, d, ask("find", now, manager, createForm(who, "nails", "2026-01-14", "Sam", ""))).Document
		has(t, doc, "does not do this service")
	}
	// on a day without a chair booking the chair has no column
	day := run(t, d, view(map[string]string{"view": "day", "date": "2026-01-15", "staff": "all"}, manager, now)).Document
	if cols := colLabels(gridOf(t, day)); !sameSet(cols, "Ana", "Bo") {
		t.Fatalf("day columns %v, want the people only", cols)
	}
	if b, ok := f.rows["old1"]; !ok || b.State != engine.Booked || b.ResourceID != "ch1" {
		t.Fatalf("the old chair booking changed: %+v", b)
	}
}

// Final review follow-up 2026-12-21 (S4 finding): after the update a mixed
// 0.4.1 shop's chair has no column, so its stored bookings were not drawn
// at all. A resource with a live booking in the shown range and no column of
// its own gets one, after the people, in Day and Week: every live booking in
// range is drawn and can be opened. Without such a booking there is no chair
// column, and the chair column never offers free slots (a chair is not who).
func TestMixed041Shop_ChairBookingsStayVisible(t *testing.T) {
	f := newFake(t)
	f.staff = append(f.staff[:2], Staff{Resource: engine.Resource{ID: "ch1", Kind: engine.ResourceChair, Active: true,
		WorkingHours: f.staff[0].WorkingHours}, Name: "Nail station"})
	f.add(t, "old1", "ch1", engine.Booked, jan14(t, 14, 0), 30, "Ola")
	d := newDeps(f)
	now := jan14(t, 8, 0)
	day := run(t, d, view(map[string]string{"view": "day", "date": "2026-01-14", "staff": "all"}, manager, now)).Document
	g := gridOf(t, day)
	if cols := colLabels(g); len(cols) != 3 || cols[2] != "Nail station" {
		t.Fatalf("day columns %v, want Ana, Bo, then Nail station", cols)
	}
	has(t, day, "Ola")
	if strings.Contains(text(day), "with Nail station") {
		t.Fatal("the chair column offers free slots")
	}
	week := run(t, d, view(map[string]string{"view": "week", "date": "2026-01-14", "staff": "all"}, manager, now)).Document
	has(t, week, "Ola")
	// the booking opens from its block
	oa := ask("calopen_d_20260114_all", now, manager, nil)
	oa.Row = "bold1"
	open := run(t, d, oa).Document
	if gridOf(t, open)["side_panel"] != true {
		t.Fatal("the chair booking does not open")
	}
	// a week with no chair booking has no chair anywhere
	empty := run(t, d, view(map[string]string{"view": "week", "date": "2026-01-21", "staff": "all"}, manager, now)).Document
	lacks(t, empty, "Nail station")
}
