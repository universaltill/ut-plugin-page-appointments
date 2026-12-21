package admin_test

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/universaltill/ut-plugin-page-appointments/src/admin"
	"github.com/universaltill/ut-plugin-page-appointments/src/engine"
	"github.com/universaltill/ut-plugin-page-appointments/src/store"
)

// hoursForm finds the form whose action starts with prefix.
func hoursForm(t *testing.T, d admin.Document, prefix string) admin.Form {
	t.Helper()
	for _, c := range d.Components {
		if f, ok := c.(admin.Form); ok && strings.HasPrefix(f.Action, prefix) {
			return f
		}
	}
	b, _ := json.Marshal(d)
	t.Fatalf("no form %s in %s", prefix, b)
	return admin.Form{}
}

func actErr(t *testing.T, h *admin.Handler, a string, form map[string]any) admin.Document {
	t.Helper()
	r, err := h.HandleAction(ctx, admin.ActionRequest{View: admin.ViewHours, Action: a, Form: form, Locale: "en"})
	if err != nil || r.Document == nil {
		t.Fatalf("%v %+v", err, r)
	}
	checkDocument(t, *r.Document)
	return *r.Document
}

// Owner 2026-12-16: "It doesn't let me change [working hours]. I want to set
// one guy working from 7:00 to 24:00." A window is edited in place; 24:00 is
// the end of the day; an overlap is refused in plain words naming the day.
func TestHours_EditWindowInPlace_0700To2400(t *testing.T) {
	h, repo := newHandler(t)
	_ = repo.SaveResource(ctx, store.ResourceRecord{Resource: engine.Resource{ID: "r1", Kind: "staff", Active: true}, DisplayName: "Sam"})
	mon := map[time.Weekday][]engine.Window{}
	for d := time.Monday; d <= time.Saturday; d++ {
		mon[d] = []engine.Window{{StartMin: 540, EndMin: 1080}}
	}
	if err := repo.SetWorkingHours(ctx, "r1", mon); err != nil {
		t.Fatal(err)
	}

	// Adding 07:00-24:00 next to 09:00-18:00 says what is wrong, in words.
	d := actErr(t, h, admin.ActAddHours, map[string]any{"resource": "r1", "weekday": "1", "start": "07:00", "end": "24:00"})
	n, _ := firstNotice(d)
	if n.Level != "error" || n.Text.Literal != "Monday: 07:00-24:00 overlaps 09:00-18:00. Edit that window instead." {
		t.Fatalf("overlap notice %+v", n)
	}

	// Each window is a form with its own From/To.
	d = view(t, h, admin.ViewHours, "r1")
	f := hoursForm(t, d, admin.ActEditHours+"_1_0_")
	if len(f.Fields) != 2 || f.Fields[0].Value != "09:00" || f.Fields[1].Value != "18:00" {
		t.Fatalf("row form %+v", f)
	}
	wantNotice(t, actErr(t, h, f.Action, map[string]any{"start": "07:00", "end": "24:00"}), "info", "appointments.admin.saved")
	rec, _ := repo.Resource(ctx, "r1")
	if got := rec.WorkingHours[time.Monday]; len(got) != 1 || got[0] != (engine.Window{StartMin: 420, EndMin: 1440}) {
		t.Fatalf("Monday %+v", got)
	}
	if got := rec.WorkingHours[time.Tuesday]; got[0].StartMin != 540 {
		t.Fatalf("Tuesday changed %+v", got)
	}
	// 24:00 is shown as 24:00 again.
	d = view(t, h, admin.ViewHours, "r1")
	if f := hoursForm(t, d, admin.ActEditHours+"_1_0_"); f.Fields[1].Value != "24:00" {
		t.Fatalf("end shown %q", f.Fields[1].Value)
	}
	// A bad edit names the day and the reason, and changes nothing.
	d = actErr(t, h, f.Action, map[string]any{"start": "10:00", "end": "10:00"})
	if n, _ := firstNotice(d); n.Level != "error" || !strings.HasPrefix(n.Text.Literal, "Monday: ") {
		t.Fatalf("reverse notice %+v", n)
	}
	// An overnight shift is not built yet (#8510): say how to enter it.
	d = actErr(t, h, admin.ActAddHours, map[string]any{"resource": "r1", "weekday": "1", "start": "20:00", "end": "08:00"})
	if n, _ := firstNotice(d); n.Text.Literal != "A window cannot run past midnight yet. Add 20:00-24:00 on Monday and 00:00-08:00 on Tuesday." {
		t.Fatalf("overnight notice %+v", n)
	}
	d = actErr(t, h, f.Action, map[string]any{"start": "07:00", "end": "24:30"})
	if n, _ := firstNotice(d); n.Level != "error" || !strings.HasPrefix(n.Text.Literal, "Monday: ") {
		t.Fatalf("past midnight notice %+v", n)
	}

	// Copy Monday to all weekdays (Monday to Friday); Saturday keeps its own.
	cp := hoursForm(t, view(t, h, admin.ViewHours, "r1"), admin.ActCopyHours+"_1_")
	wantNotice(t, actErr(t, h, cp.Action, map[string]any{}), "info", "appointments.admin.saved")
	rec, _ = repo.Resource(ctx, "r1")
	for d := time.Monday; d <= time.Friday; d++ {
		if got := rec.WorkingHours[d]; len(got) != 1 || got[0] != (engine.Window{StartMin: 420, EndMin: 1440}) {
			t.Fatalf("%v %+v", d, got)
		}
	}
	if got := rec.WorkingHours[time.Saturday]; got[0].StartMin != 540 {
		t.Fatalf("Saturday %+v", got)
	}
	// Clear day per row.
	clr := hoursForm(t, view(t, h, admin.ViewHours, "r1"), admin.ActClearDay+"_6_")
	actErr(t, h, clr.Action, map[string]any{})
	rec, _ = repo.Resource(ctx, "r1")
	if len(rec.WorkingHours[time.Saturday]) != 0 {
		t.Fatalf("Saturday not cleared %+v", rec.WorkingHours[time.Saturday])
	}
	// An action for a person who is gone is refused.
	wantNotice(t, actErr(t, h, admin.ActEditHours+"_1_0_deadbeef", map[string]any{"start": "07:00", "end": "08:00"}), "error", "appointments.admin.error.not_found")
}
