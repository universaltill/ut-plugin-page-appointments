package adapter_test

import (
	"context"
	"testing"
	"time"

	"github.com/universaltill/ut-plugin-page-appointments/src/engine"
	"github.com/universaltill/ut-plugin-page-appointments/src/store"
)

// Review round 4 of ut-docs#8351 (B4-L2): the day's rows carry why two
// visits share a time, so the day view can show it; a visit alone has none.
func TestTheDaysRowsCarryTheOverlapReason(t *testing.T) {
	r := newRig(t)
	at := func(h int) time.Time { return time.Date(2026, 1, 14, h, 0, 0, 0, time.UTC) }
	visit := func(id string, h int) engine.Appointment {
		return engine.Appointment{ID: id, OriginTillID: "till-main", Source: "own", ResourceID: "st1", Start: at(h), End: at(h).Add(30 * time.Minute),
			State: engine.Booked, Lines: []engine.Line{{SKU: "cut", Name: "Cut", Qty: 1, DurationMin: 30}}, CreatedAt: r.clk.t}
	}
	put := func(a engine.Appointment, extra ...engine.Event) {
		evs := append([]engine.Event{{ID: a.ID + "-e", AppointmentID: a.ID, At: r.clk.t, Kind: engine.KindStateChange, ToState: engine.Booked}}, extra...)
		if err := r.repo.Insert(context.Background(), store.Booking{Appointment: a, FirstName: "Ana"}, evs); err != nil {
			t.Fatal(err)
		}
	}
	put(visit("a", 11))
	put(visit("b", 11), engine.Event{ID: "b-o", AppointmentID: "b", ActorUserID: "online", At: r.clk.t, Kind: engine.KindConflictOverride,
		FromState: engine.Booked, ToState: engine.Booked, Reason: store.OverlapOnlineTaken, ConflictingIDs: []string{"a"}})
	put(visit("c", 14))
	rows, err := r.st.Bookings(at(0), at(23))
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]string{}
	for _, b := range rows {
		got[b.ID] = b.Overlap
	}
	if got["a"] != store.OverlapOnlineTaken || got["b"] != store.OverlapOnlineTaken || got["c"] != "" {
		t.Fatalf("overlap reasons %q", got)
	}
}
