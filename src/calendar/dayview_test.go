package calendar

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/universaltill/ut-plugin-page-appointments/src/engine"
)

func TestDayView_NoNoteOrContactFields(t *testing.T) {
	f := newFake(t)
	f.add(t, "b1", "st1", engine.CheckedIn, jan14(t, 9, 0), 30, "Ana")
	f.queue = []Queued{{FirstName: "Sam", ServiceSKU: "cut", Walkin: engine.Walkin{ID: "w1", Seq: 1, Arrived: jan14(t, 8, 0), DurationMin: 30}}}
	now := jan14(t, 9, 5)
	allowed := map[string]bool{"staff": true, "service": true, "date": true, "first_name": true, "time": true,
		"override": true, "override_time": true, "override_reason": true, "reason": true, "ack": true, "minutes": true}
	f.policy.AllowDoubleBooking = true
	d := newDeps(f)
	docs := []*Document{
		run(t, d, ask("", now, manager, nil)).Document,
		run(t, d, walkins(now, manager)).Document,
		run(t, d, ask("new", now, manager, nil)).Document,
		run(t, d, ask("find", now, manager, map[string]any{"staff": "st1", "service": "cut", "date": "2026-01-14", "first_name": "Zed"})).Document,
		run(t, d, ask("open_b1", now, manager, nil)).Document,
		run(t, d, ask("ask_cancels_b1", now, manager, nil)).Document,
		run(t, d, ask("move_b1", now, manager, nil)).Document,
	}
	f.rows["b1"] = func() Booking { b := f.rows["b1"]; b.State = engine.InService; return b }()
	docs = append(docs, run(t, d, ask("ask_cancels_b1", now, manager, nil)).Document)
	queueForm := false
	for _, doc := range docs {
		b, _ := json.Marshal(doc)
		for _, bad := range []string{"note", "phone", "email", "mobile", "allerg", "comment", "memo"} {
			if strings.Contains(strings.ToLower(string(b)), `"name":"`+bad) {
				t.Errorf("field %s present", bad)
			}
		}
		for _, n := range fieldNames(doc) {
			if n == "first_name" {
				queueForm = true
			}
			if !allowed[n] {
				t.Errorf("unexpected form field %q", n)
			}
		}
	}
	if !queueForm {
		t.Fatal("no first name field seen")
	}
}
