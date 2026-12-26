package calendar

import (
	"strings"
	"testing"

	"github.com/universaltill/ut-plugin-page-appointments/locales"
	"github.com/universaltill/ut-plugin-page-appointments/src/engine"
	"github.com/universaltill/ut-plugin-page-appointments/src/store"
)

// Review round 4 of ut-docs#8351 (B4-L2): the reason two visits share a time
// is a translated text, not the English sentence stored in the record, and
// the day view shows it on the visit, not only its detail.
func TestTheOverlapReasonIsTranslatedAndInTheDayView(t *testing.T) {
	want := locales.Lookup("en", "appt.cal.overlap.online_taken")
	if want == "appt.cal.overlap.online_taken" || want == store.OverlapOnlineTaken {
		t.Fatalf("no translated text of its own: %q", want)
	}
	f := newFake(t)
	a := f.add(t, "a", "st1", engine.Booked, jan14(t, 11, 0), 30, "Ana")
	a.Overlap = store.OverlapOnlineTaken
	f.rows["a"] = a
	f.add(t, "b", "st1", engine.Booked, jan14(t, 14, 0), 30, "Bo")
	d := newDeps(f)
	day := text(run(t, d, view(map[string]string{"view": "day"}, manager, now8())).Document)
	if !strings.Contains(day, want) {
		t.Fatalf("the day view does not say why:\n%s", day)
	}
	if strings.Count(day, want) != 1 {
		t.Fatalf("said on more than the one visit:\n%s", day)
	}
	act := view(map[string]string{"view": "day"}, manager, now8())
	act.Action = "open_a"
	panel := text(run(t, d, act).Document)
	if strings.Contains(panel, store.OverlapOnlineTaken) || !strings.Contains(panel, want) {
		t.Fatalf("the detail shows the stored sentence:\n%s", panel)
	}
}
