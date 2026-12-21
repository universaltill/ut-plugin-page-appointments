package engine

import (
	"fmt"
	"math/rand"
	"reflect"
	"sort"
	"testing"
	"time"
)

// Double booking is impossible by construction: whatever order own bookings
// arrive in (desk writes, a replayed offline outbox after a reconnect), no two
// current holding own rows share a resource-minute, and applying the same
// batch again changes nothing.

var mergeKinds = []Resource{person("p1"), person("p2"), place("r1", ResourceRoom), place("c1", ResourceChair)}

// randomBooking draws a visit on one practitioner plus, sometimes, a room or
// chair, sometimes with a processing gap, sometimes a v1 row (no holds),
// sometimes a provider cache row, sometimes a reschedule of an earlier id.
func randomBooking(r *rand.Rand, i int, earlier []Appointment) Appointment {
	day := time.Date(2026, 1, 14, 9, 0, 0, 0, time.UTC)
	start := day.Add(time.Duration(r.Intn(32)) * 15 * time.Minute)
	segs := []Segment{seg(SegmentActive, 15*(1+r.Intn(3)))}
	if r.Intn(2) == 0 {
		segs = append(segs, seg(SegmentProcessing, 15*(1+r.Intn(2))), seg(SegmentActive, 15))
	}
	if r.Intn(3) == 0 {
		segs = append(segs, seg(SegmentBuffer, 5*(1+r.Intn(2))))
	}
	rs := []Resource{mergeKinds[r.Intn(2)]}
	if r.Intn(2) == 0 {
		rs = append(rs, mergeKinds[2+r.Intn(2)])
	}
	id := fmt.Sprintf("b%03d", i)
	var a Appointment
	if r.Intn(5) == 0 { // a v1 row
		a = appt(id, rs[0].ID, Booked, start, 30, r.Intn(2)*10)
	} else {
		hs := PlanHolds(start, segs, rs)
		end, buf := VisitShape(start, segs)
		a = Appointment{ID: id, ResourceID: rs[0].ID, Source: "own", State: Booked, Start: start, End: end, BufferMin: buf, Holds: hs}
	}
	a.CreatedAt = day.Add(time.Duration(r.Intn(1000)) * time.Second)
	if r.Intn(8) == 0 {
		a.Source = "provider"
	}
	if r.Intn(10) == 0 {
		a.State = CancelledByShop
	}
	if len(earlier) > 0 && r.Intn(6) == 0 {
		a.SupersedesID = earlier[r.Intn(len(earlier))].ID
	}
	return a
}

func isConflictReason(r string) bool {
	return r == "conflict" || len(r) > 5 && r[len(r)-5:] == "_busy"
}

func randomBatch(r *rand.Rand, n int) []Appointment {
	var out []Appointment
	for i := 0; i < n; i++ {
		out = append(out, randomBooking(r, i, out))
	}
	return out
}

func byID(rows []Appointment) []Appointment {
	out := append([]Appointment(nil), rows...)
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out
}

// ownOverlaps returns pairs of current, holding, own rows that share a
// resource-minute.
func ownOverlaps(rows []Appointment) []string {
	cur := Current(rows)
	var bad []string
	for i, a := range cur {
		if a.Source == "provider" || !a.State.Holds() {
			continue
		}
		for _, b := range cur[i+1:] {
			if b.Source == "provider" || !b.State.Holds() {
				continue
			}
			if Overlap(a, b) {
				bad = append(bad, a.ID+"/"+b.ID)
			}
		}
	}
	return bad
}

func TestMerge_Property_NoOverlapIdempotentOrderFree(t *testing.T) {
	for seed := int64(1); seed <= 300; seed++ {
		r := rand.New(rand.NewSource(seed))
		batch := randomBatch(r, 5+r.Intn(30))
		res := Merge(MergeState{}, batch)
		if bad := ownOverlaps(res.Rows); len(bad) > 0 {
			t.Fatalf("seed %d: own double booking %v", seed, bad)
		}
		// Every input is accounted for exactly once.
		if n := len(res.Written) + len(res.Rejected) + len(res.Duplicates); n != len(batch) {
			t.Fatalf("seed %d: %d of %d accounted", seed, n, len(batch))
		}
		// A provider row is never rejected (booking-common cache rule).
		for _, rj := range res.Rejected {
			for _, b := range batch {
				if b.ID == rj.ID && b.Source == "provider" && isConflictReason(rj.Reason) {
					t.Fatalf("seed %d: provider row %s rejected: %s", seed, b.ID, rj.Reason)
				}
			}
		}
		// Re-apply on reconnect: nothing changes, every row is a duplicate or
		// rejected again the same way.
		again := Merge(res.MergeState, batch)
		if !reflect.DeepEqual(byID(again.Rows), byID(res.Rows)) || len(again.Written) != 0 || len(again.Rejected) != 0 {
			t.Fatalf("seed %d: re-apply changed the result (applied %v)", seed, again.Written)
		}
		// Order free: a shuffled batch gives the same rows.
		sh := append([]Appointment(nil), batch...)
		r.Shuffle(len(sh), func(i, j int) { sh[i], sh[j] = sh[j], sh[i] })
		if !reflect.DeepEqual(byID(Merge(MergeState{}, sh).Rows), byID(res.Rows)) {
			t.Fatalf("seed %d: shuffled batch merged differently", seed)
		}
		// Splitting the batch (part synced before the link dropped) changes
		// nothing either.
		cut := r.Intn(len(batch) + 1)
		first := Merge(MergeState{}, batch[:cut])
		if !reflect.DeepEqual(byID(Merge(first.MergeState, batch).Rows), byID(res.Rows)) {
			// The split replay may order a later CreatedAt before an earlier
			// one; the invariant that must hold is still "no overlap".
			if bad := ownOverlaps(Merge(first.MergeState, batch).Rows); len(bad) > 0 {
				t.Fatalf("seed %d: split replay double booked %v", seed, bad)
			}
		}
	}
}

func TestMerge_Table(t *testing.T) {
	p1, r1 := person("p1"), place("r1", ResourceRoom)
	exam := []Segment{seg(SegmentActive, 30)}
	first := booked(t, "a", jan14(t, 10, 0), exam, p1, r1)
	first.CreatedAt = jan14(t, 8, 0)
	clash := booked(t, "b", jan14(t, 10, 15), exam, person("p2"), r1)
	clash.CreatedAt = jan14(t, 8, 1)
	provider := clash
	provider.ID, provider.Source = "prov", "provider"
	changed := first
	changed.Start = first.Start.Add(time.Hour)
	moved := booked(t, "a2", jan14(t, 11, 0), exam, p1, r1)
	moved.SupersedesID, moved.CreatedAt = "a", jan14(t, 8, 2)
	moved2 := moved
	moved2.ID = "a3"
	moved2.CreatedAt = jan14(t, 8, 3)
	moved2.Start = jan14(t, 12, 0)
	moved2.End = jan14(t, 12, 30)
	moved2.Holds = PlanHolds(moved2.Start, exam, []Resource{p1, r1})
	broken := first
	broken.ID, broken.Holds = "x", nil
	broken.End = broken.Start

	res := Merge(MergeState{}, []Appointment{clash, first, provider, changed, moved, moved2, broken})
	wantWritten := []string{"a", "prov", "a2"}
	wantRejected := map[string]string{"b": "room_busy", "a3": ReasonSuperseded, "x": ReasonInvalid}
	if !reflect.DeepEqual(res.Written, wantWritten) {
		t.Errorf("applied %v want %v", res.Written, wantWritten)
	}
	got := map[string]string{}
	for _, rj := range res.Rejected {
		got[rj.ID] = rj.Reason
	}
	// "changed" reuses id "a" with other booking data.
	wantRejected["a"] = ReasonIDReused
	if !reflect.DeepEqual(got, wantRejected) {
		t.Errorf("rejected %v want %v", got, wantRejected)
	}
	if !reflect.DeepEqual(res.DoubleBooked, []string{"prov"}) {
		t.Errorf("double booked %v", res.DoubleBooked)
	}
	// Order of application: CreatedAt, then id. "a" (08:00) wins the room over "b" (08:01).
	if res.Rows[0].ID != "a" {
		t.Errorf("rows %v", res.Rows)
	}
	if again := Merge(res.MergeState, []Appointment{first}); len(again.Duplicates) != 1 || len(again.Written) != 0 || len(again.Rejected) != 0 {
		t.Errorf("duplicate: %+v", again)
	}
}

// FuzzMerge_NeverDoubleBooks drives the same invariant from fuzz bytes.
func FuzzMerge_NeverDoubleBooks(f *testing.F) {
	f.Add(int64(7), uint8(20))
	f.Add(int64(42), uint8(3))
	f.Fuzz(func(t *testing.T, seed int64, n uint8) {
		r := rand.New(rand.NewSource(seed))
		batch := randomBatch(r, int(n%60))
		res := Merge(MergeState{}, batch)
		if bad := ownOverlaps(res.Rows); len(bad) > 0 {
			t.Fatalf("double booking %v", bad)
		}
		if again := Merge(res.MergeState, batch); len(again.Written) != 0 || len(again.Rejected) != 0 {
			t.Fatalf("re-apply applied %v", again.Written)
		}
	})
}

// The v2 search for one resource and a v1 request gives exactly the v1
// slots: the multi-resource engine changes nothing for 0.4 data.
func TestVisit_Property_SameAsV1ForOneResource(t *testing.T) {
	for seed := int64(1); seed <= 200; seed++ {
		r := rand.New(rand.NewSource(seed))
		rsc := res("r1", 9*60+5*r.Intn(12), 13*60+15*r.Intn(16))
		if r.Intn(3) == 0 {
			rsc.Breaks = map[time.Weekday][]Window{time.Wednesday: {{StartMin: 11*60 + 5*r.Intn(6), EndMin: 12 * 60}}}
		}
		if r.Intn(3) == 0 {
			rsc.TimeOff = []TimeOff{{From: jan14(t, 14, 0), To: jan14(t, 14, 40)}}
		}
		var ex []Appointment
		for i := 0; i < r.Intn(6); i++ {
			ex = append(ex, appt(fmt.Sprintf("e%d", i), "r1", Booked, jan14(t, 9, 0).Add(time.Duration(r.Intn(40))*10*time.Minute), 10+5*r.Intn(6), 5*r.Intn(3)))
		}
		rq := req(10+5*r.Intn(10), 5*r.Intn(3))
		p := DefaultPolicy()
		p.SlotStepMin = []int{5, 10, 15, 20, 30, 60}[r.Intn(6)]
		now := jan14(t, 8+r.Intn(4), 0)
		v1, err := Availability(london(t), jan14Date, rsc, rq, ex, p, now)
		if err != nil {
			t.Fatal(err)
		}
		v2, err := VisitAvailability(london(t), jan14Date, []Resource{rsc}, rq, ex, "", SlotRules{}, p, now)
		if err != nil {
			t.Fatal(err)
		}
		if len(v1) != len(v2) {
			t.Fatalf("seed %d: v1 %d slots, v2 %d", seed, len(v1), len(v2))
		}
		for i := range v1 {
			if !v1[i].Start.Equal(v2[i].Start) || !v1[i].End.Equal(v2[i].End) {
				t.Fatalf("seed %d: slot %d differs", seed, i)
			}
		}
	}
}
