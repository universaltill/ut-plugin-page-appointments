package admin

import (
	"context"
	"crypto/sha256"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/universaltill/ut-plugin-page-appointments/src/engine"
	"github.com/universaltill/ut-plugin-page-appointments/src/store"
)

// Working hours edited in place (owner 2026-12-16: "It doesn't let me change
// it. I want to set one guy working from 7:00 to 24:00"). Each weekly window
// is its own small form (From, To, Save); each day can be copied to Monday to
// Friday or cleared. The person is named in the action by a short tag (a
// resource id can be longer than an action name may be).

// resourceTag is a short, stable tag of a resource id for action names.
func resourceTag(id string) string {
	s := sha256.Sum256([]byte(id))
	return fmt.Sprintf("%x", s[:5])
}

// hoursError is a refused window, told in plain words naming the day.
type hoursError struct {
	day      time.Weekday
	w, other engine.Window
	kind     string // "overlap", "order", "range"
}

func (e *hoursError) Error() string { return "hours: " + e.kind }

func (e *hoursError) text(locale string) string {
	day := cell(locale, weekdayKey(e.day))
	span := func(w engine.Window) string { return clock(w.StartMin) + "-" + clock(w.EndMin) }
	switch e.kind {
	case "overlap":
		return fmt.Sprintf(cell(locale, "appointments.admin.hours.err_overlap"), day, span(e.w), span(e.other))
	case "order":
		return fmt.Sprintf(cell(locale, "appointments.admin.hours.err_order"), day, span(e.w))
	case "overnight":
		// Overnight shifts are card #8510; until then say how to enter one.
		next := cell(locale, weekdayKey((e.day+1)%7))
		return fmt.Sprintf(cell(locale, "appointments.admin.hours.err_overnight"), clock(e.w.StartMin), day, clock(e.w.EndMin), next)
	}
	return fmt.Sprintf(cell(locale, "appointments.admin.hours.err_range"), day)
}

// checkDayWindow refuses w on day d when it is reversed or overlaps another
// window of that day (skip = the index being edited, -1 for none).
func checkDayWindow(d time.Weekday, w engine.Window, day []engine.Window, skip int) error {
	if w.EndMin < w.StartMin && w.EndMin > 0 {
		return &hoursError{day: d, w: w, kind: "overnight"}
	}
	if w.StartMin >= w.EndMin {
		return &hoursError{day: d, w: w, kind: "order"}
	}
	for i, o := range day {
		if i != skip && w.StartMin < o.EndMin && o.StartMin < w.EndMin {
			return &hoursError{day: d, w: w, other: o, kind: "overlap"}
		}
	}
	return nil
}

// hoursRowAction applies hrs_/hrscp_/hrsclr_ actions. handled is false for
// any other action name.
func (h *Handler) hoursRowAction(ctx context.Context, action string, f formValues) (resource string, handled bool, err error) {
	var verb, rest string
	switch {
	case strings.HasPrefix(action, ActCopyHours+"_"):
		verb, rest = ActCopyHours, strings.TrimPrefix(action, ActCopyHours+"_")
	case strings.HasPrefix(action, ActClearDay+"_"):
		verb, rest = ActClearDay, strings.TrimPrefix(action, ActClearDay+"_")
	case strings.HasPrefix(action, ActEditHours+"_"):
		verb, rest = ActEditHours, strings.TrimPrefix(action, ActEditHours+"_")
	default:
		return "", false, nil
	}
	parts := strings.Split(rest, "_")
	want := 2
	if verb == ActEditHours {
		want = 3
	}
	if len(parts) != want {
		return "", true, store.ErrInvalidInput
	}
	n, aerr := strconv.Atoi(parts[0])
	if aerr != nil || n < 0 || n > 6 {
		return "", true, store.ErrInvalidInput
	}
	d := time.Weekday(n)
	rs, err := h.Repo.Resources(ctx)
	if err != nil {
		return "", true, err
	}
	var rec *store.ResourceRecord
	for i := range rs {
		if resourceTag(rs[i].ID) == parts[len(parts)-1] {
			rec = &rs[i]
		}
	}
	if rec == nil {
		return "", true, store.ErrNotFound
	}
	hours := map[time.Weekday][]engine.Window{}
	for k, v := range rec.WorkingHours {
		hours[k] = append([]engine.Window(nil), v...)
	}
	switch verb {
	case ActClearDay:
		delete(hours, d)
	case ActCopyHours:
		for o := time.Monday; o <= time.Friday; o++ {
			if o != d {
				hours[o] = append([]engine.Window(nil), hours[d]...)
				if len(hours[o]) == 0 {
					delete(hours, o)
				}
			}
		}
	case ActEditHours:
		i, ierr := strconv.Atoi(parts[1])
		if ierr != nil || i < 0 || i >= len(hours[d]) {
			return rec.ID, true, store.ErrNotFound
		}
		start, serr := parseClock(f.str("start"))
		end, eerr := parseClock(f.str("end"))
		if serr != nil || eerr != nil {
			return rec.ID, true, &hoursError{day: d, kind: "range"}
		}
		if end == 0 { // 00:00 as an end is midnight
			end = 24 * 60
		}
		w := engine.Window{StartMin: start, EndMin: end}
		if err := checkDayWindow(d, w, hours[d], i); err != nil {
			return rec.ID, true, err
		}
		hours[d][i] = w
	}
	return rec.ID, true, h.Repo.SetWorkingHours(ctx, rec.ID, hours)
}

// hoursRows draws a day's windows as editable rows, then the day's buttons.
func hoursRows(rec store.ResourceRecord, d time.Weekday, ws []engine.Window) []Component {
	tag := resourceTag(rec.ID)
	wd := strconv.Itoa(int(d))
	var cs []Component
	for i, w := range ws {
		cs = append(cs, Form{Type: "form", Action: ActEditHours + "_" + wd + "_" + strconv.Itoa(i) + "_" + tag,
			Submit: K("appointments.admin.hours.save_window"), Fields: []Field{
				{Name: "start", Label: K("appointments.admin.hours.col.from"), Kind: "text", Required: true, Value: clock(w.StartMin)},
				{Name: "end", Label: K("appointments.admin.hours.col.to_midnight"), Kind: "text", Required: true, Value: clock(w.EndMin)},
			}})
	}
	cs = append(cs,
		Form{Type: "form", Action: ActCopyHours + "_" + wd + "_" + tag, Submit: K("appointments.admin.hours.copy_weekdays"), Fields: []Field{}},
		Form{Type: "form", Action: ActClearDay + "_" + wd + "_" + tag, Submit: K("appointments.admin.hours.clear_submit"), Fields: []Field{}})
	return cs
}
