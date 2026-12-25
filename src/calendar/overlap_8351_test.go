package calendar

import (
	"strings"
	"testing"

	"github.com/universaltill/ut-plugin-page-appointments/src/engine"
)

// Review round 3 of ut-docs#8351 (B3-M2): two visits at one time are
// explained on each: the panel shows the override's reason.
func TestTwoVisitsAtOneTimeSayWhy(t *testing.T) {
	f := newFake(t)
	a := f.add(t, "a", "st1", engine.Booked, jan14(t, 11, 0), 30, "Ana")
	a.Overlap = "Confirmed online while the till had moved another visit here"
	f.rows["a"] = a
	f.add(t, "b", "st1", engine.Booked, jan14(t, 14, 0), 30, "Bo")
	d := newDeps(f)
	for id, want := range map[string]bool{"a": true, "b": false} {
		act := view(map[string]string{"view": "day"}, manager, now8())
		act.Action = "open_" + id
		txt := text(run(t, d, act).Document)
		if got := strings.Contains(txt, "Two visits at this time: Confirmed online while the till had moved another visit here"); got != want {
			t.Fatalf("%s: notice shown %v, want %v:\n%s", id, got, want, txt)
		}
	}
}
