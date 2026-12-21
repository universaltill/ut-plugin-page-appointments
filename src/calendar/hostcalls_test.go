package calendar

import (
	"fmt"
	"testing"

	"github.com/universaltill/ut-plugin-page-appointments/src/engine"
	"github.com/universaltill/ut-plugin-page-appointments/src/money"
)

// Debug till 2026-12-21 (hand test after the review fixes): the day view of
// a barber shop with 3 people, 4 services and 5 bookings hit the host's ~2 s
// deadline on every open. The free slots are searched per person and per
// service, and each search read the day's bookings again (each booking then
// reads its lines: one host call each), so the host calls grew with
// people x services x bookings (135 for that day; 122 before the 5th booking,
// which still fitted). The day's bookings are read a fixed number of times,
// however many people and services there are.
func TestDayView_ReadsTheBookingsOnce(t *testing.T) {
	reads := func(services int) int {
		f := newFake(t)
		f.services = nil
		for i := 0; i < services; i++ {
			f.services = append(f.services, ServiceInfo{Service: engine.Service{SKU: fmt.Sprintf("s%d", i), DurationMin: 15 + 15*(i%3), All: true, Active: true},
				Name: fmt.Sprintf("Service %d", i), Price: money.FromMinor(1000)})
		}
		f.add(t, "b1", "st1", engine.Booked, jan14(t, 10, 0), 30, "Zoe")
		f.add(t, "b2", "st2", engine.Booked, jan14(t, 11, 0), 15, "Nia")
		doc := run(t, newDeps(f), view(map[string]string{"view": "day", "date": "2026-01-14", "staff": "all"}, manager, jan14(t, 8, 0))).Document
		if g := gridOf(t, doc); g["slots"] == nil {
			t.Fatalf("no free slots drawn with %d services", services)
		}
		return len(f.boundsAsked)
	}
	one, six := reads(1), reads(6)
	if six != one || six > 3 {
		t.Fatalf("the day view read the bookings %d times with 1 service and %d with 6 (2 people): want the same small number", one, six)
	}
}
