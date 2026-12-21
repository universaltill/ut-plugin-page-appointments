package calendar

import (
	"testing"

	"github.com/universaltill/ut-plugin-page-appointments/src/engine"
)

// formOptions returns the option values of field name in the form with action.
func formOptions(d *Document, action, name string) []string {
	var out []string
	var walk func(c Component)
	walk = func(c Component) {
		if c["type"] == "form" && c["action"] == action {
			fs, _ := c["fields"].([]Component)
			for _, f := range fs {
				if f["name"] == name {
					os, _ := f["options"].([]Component)
					for _, o := range os {
						out = append(out, o["value"].(string))
					}
				}
			}
		}
		for _, k := range []string{"children", "fields"} {
			if cs, ok := c[k].([]Component); ok {
				for _, x := range cs {
					walk(x)
				}
			}
		}
	}
	for _, c := range d.Components {
		walk(c)
	}
	return out
}

func queueEstimates(d *Document) []string {
	var out []string
	for _, r := range rowsOf(d) {
		if len(r) == 4 {
			if _, ok := r[0].(float64); ok {
				out = append(out, r[3].(string))
			}
		}
	}
	return out
}

// Hand test 2026-12-16: a seeded barber shop showed "09:00 Backwash chair"
// and "Colour room" as who serves a walk-in. A room never serves anyone.
func TestQueue_RoomNeverServesAWalkIn(t *testing.T) {
	f := newFake(t)
	addRoom(f)
	f.staff[2].Active = false
	f.add(t, "a", "st1", engine.Booked, jan14(t, 10, 0), 60, "Ana")
	f.add(t, "b", "st2", engine.Booked, jan14(t, 10, 0), 60, "Bo")
	d := newDeps(f)
	now := jan14(t, 10, 10)
	ans := run(t, d, ask("queue_add", now, cashier, map[string]any{"first_name": "Sam", "service": "cut", "staff": "any"}))
	if got := queueEstimates(ans.Document); len(got) != 1 || got[0] != "11:00 Ana" {
		t.Fatalf("estimate %v, want [11:00 Ana] (never Room 1)", got)
	}
	opts := formOptions(ans.Document, "queue_add", "staff")
	for _, o := range opts {
		if o == "rm1" {
			t.Fatalf("room offered as who serves a walk-in: %v", opts)
		}
	}
	if len(opts) != 3 || opts[0] != anyStaff {
		t.Fatalf("options %v, want any + Ana + Bo", opts)
	}
	// a forged post naming the room queues nothing
	run(t, d, ask("queue_add", now, cashier, map[string]any{"first_name": "Jo", "service": "cut", "staff": "rm1"}))
	if len(f.queue) != 1 {
		t.Fatalf("room accepted as who serves: %+v", f.queue)
	}
}

// A walk-in for "anyone" waits for someone who does that service.
func TestQueue_WalkInWaitsForEligibleStaff(t *testing.T) {
	f := newFake(t)
	f.staff[2].Active = false
	f.services[0].All = false
	f.services[0].ResourceIDs = []string{"st2"}
	f.add(t, "b", "st2", engine.Booked, jan14(t, 10, 0), 60, "Bo")
	d := newDeps(f)
	now := jan14(t, 10, 10)
	ans := run(t, d, ask("queue_add", now, cashier, map[string]any{"first_name": "Sam", "service": "cut", "staff": "any"}))
	if got := queueEstimates(ans.Document); len(got) != 1 || got[0] != "11:00 Bo" {
		t.Fatalf("estimate %v, want [11:00 Bo]: Ana does not do this service", got)
	}
}
