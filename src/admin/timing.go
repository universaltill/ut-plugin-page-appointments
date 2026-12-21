package admin

import (
	"context"
	"errors"
	"strconv"
	"time"

	"github.com/universaltill/ut-plugin-page-appointments/src/engine"
	"github.com/universaltill/ut-plugin-page-appointments/src/store"
)

// Breaks and rotating weeks on the Hours page (ut-docs#8341; hand test
// 2026-12-16: they could only be seeded by SQL). The engine cuts breaks out
// of whichever hours apply; a rota, while set, replaces the weekly hours.

// ErrRotaExists: starting rotating weeks over a set rota would replace the
// edited weeks; stop the rota first (review M3).
var ErrRotaExists = errors.New("rota_exists")

// maxRotaWeeks matches store.SetRota.
const maxRotaWeeks = 8

// window reads the start and end fields as a window.
func window(f formValues) (engine.Window, error) {
	start, err := parseClock(f.str("start"))
	if err != nil {
		return engine.Window{}, err
	}
	end, err := parseClock(f.str("end"))
	if err != nil {
		return engine.Window{}, err
	}
	if start >= end {
		return engine.Window{}, store.ErrInvalidInput
	}
	return engine.Window{StartMin: start, EndMin: end}, nil
}

func copyWeek(m map[time.Weekday][]engine.Window) map[time.Weekday][]engine.Window {
	out := map[time.Weekday][]engine.Window{}
	for d, ws := range m {
		if len(ws) > 0 {
			out[d] = append([]engine.Window(nil), ws...)
		}
	}
	return out
}

func (h *Handler) addBreak(ctx context.Context, f formValues) error {
	rec, err := h.Repo.Resource(ctx, f.str("resource"))
	if err != nil {
		return err
	}
	d, err := parseWeekday(f)
	if err != nil {
		return err
	}
	w, err := window(f)
	if err != nil {
		return err
	}
	br := copyWeek(rec.Breaks)
	br[d] = append(br[d], w)
	return h.Repo.SetBreaks(ctx, rec.ID, br) // an overlap is refused there
}

func (h *Handler) clearBreaks(ctx context.Context, f formValues) error {
	rec, err := h.Repo.Resource(ctx, f.str("resource"))
	if err != nil {
		return err
	}
	d, err := parseWeekday(f)
	if err != nil {
		return err
	}
	br := copyWeek(rec.Breaks)
	delete(br, d)
	return h.Repo.SetBreaks(ctx, rec.ID, br)
}

// startRota sets a rota of N weeks counted from the Monday of the anchor's
// week; each week starts as a copy of the weekly hours, so nothing changes
// until a week is edited.
func (h *Handler) startRota(ctx context.Context, f formValues) error {
	rec, err := h.Repo.Resource(ctx, f.str("resource"))
	if err != nil {
		return err
	}
	n, err := f.intv("weeks")
	if err != nil || n < 1 || n > maxRotaWeeks {
		return store.ErrInvalidInput
	}
	t, err := time.Parse("2006-01-02", f.str("anchor"))
	if err != nil {
		return store.ErrInvalidInput
	}
	if rec.Rota != nil && len(rec.Rota.Weeks) > 0 {
		return ErrRotaExists
	}
	ro := &engine.Rota{Anchor: engine.Date{Y: t.Year(), M: t.Month(), D: t.Day()}}
	for i := 0; i < n; i++ {
		ro.Weeks = append(ro.Weeks, copyWeek(rec.WorkingHours))
	}
	return h.Repo.SetRota(ctx, rec.ID, ro)
}

// rotaDay reads the resource, its rota, the week index and the weekday of a
// rota edit. A resource without a rota, or a week past its last, is refused.
func (h *Handler) rotaDay(ctx context.Context, f formValues) (string, *engine.Rota, int, time.Weekday, error) {
	rec, err := h.Repo.Resource(ctx, f.str("resource"))
	if err != nil {
		return "", nil, 0, 0, err
	}
	if rec.Rota == nil || len(rec.Rota.Weeks) == 0 {
		return "", nil, 0, 0, store.ErrInvalidInput
	}
	wk, err := f.intv("week")
	if err != nil || wk < 1 || wk > len(rec.Rota.Weeks) {
		return "", nil, 0, 0, store.ErrInvalidInput
	}
	d, err := parseWeekday(f)
	if err != nil {
		return "", nil, 0, 0, err
	}
	ro := &engine.Rota{Anchor: rec.Rota.Anchor}
	for _, w := range rec.Rota.Weeks {
		ro.Weeks = append(ro.Weeks, copyWeek(w))
	}
	return rec.ID, ro, wk - 1, d, nil
}

func (h *Handler) addRotaHours(ctx context.Context, f formValues) error {
	id, ro, i, d, err := h.rotaDay(ctx, f)
	if err != nil {
		return err
	}
	w, err := window(f)
	if err != nil {
		return err
	}
	ro.Weeks[i][d] = append(ro.Weeks[i][d], w)
	return h.Repo.SetRota(ctx, id, ro) // an overlap is refused there
}

func (h *Handler) clearRotaDay(ctx context.Context, f formValues) error {
	id, ro, i, d, err := h.rotaDay(ctx, f)
	if err != nil {
		return err
	}
	delete(ro.Weeks[i], d)
	return h.Repo.SetRota(ctx, id, ro)
}

func (h *Handler) stopRota(ctx context.Context, f formValues) error {
	rec, err := h.Repo.Resource(ctx, f.str("resource"))
	if err != nil {
		return err
	}
	return h.Repo.SetRota(ctx, rec.ID, nil)
}

// windowRows lists a week's windows Monday first as (day, from, to) rows.
func windowRows(locale string, week map[time.Weekday][]engine.Window, prefix ...any) [][]any {
	var rows [][]any
	for d := time.Monday; d < time.Monday+7; d++ {
		wd := d % 7
		for _, w := range week[wd] {
			row := append(append([]any(nil), prefix...), cell(locale, weekdayKey(wd)), clock(w.StartMin), clock(w.EndMin))
			rows = append(rows, row)
		}
	}
	return rows
}

// timingSection is the breaks and rota part of the Hours page for cur.
func timingSection(locale string, rs []store.ResourceRecord, cur store.ResourceRecord, wdOpts []Option) []Component {
	res := func() Field {
		return Field{Name: "resource", Label: K("appointments.admin.hours.field.resource"), Kind: "select", Options: resourceOptions(rs, false), Value: cur.ID}
	}
	wd := func() Field {
		return Field{Name: "weekday", Label: K("appointments.admin.hours.field.weekday"), Kind: "select", Options: wdOpts, Value: "1"}
	}
	from := Field{Name: "start", Label: K("appointments.admin.hours.field.start"), Kind: "text", Required: true, Value: "12:00"}
	to := Field{Name: "end", Label: K("appointments.admin.hours.field.end"), Kind: "text", Required: true, Value: "12:30"}
	dayCols := []Column{{K("appointments.admin.hours.field.weekday"), "text"}, {K("appointments.admin.hours.col.from"), "text"}, {K("appointments.admin.hours.col.to"), "text"}}

	cs := []Component{heading("appointments.admin.breaks.title"), paragraph("appointments.admin.breaks.intro")}
	if rows := windowRows(locale, cur.Breaks); len(rows) > 0 {
		cs = append(cs, table(dayCols, rows))
	} else {
		cs = append(cs, EmptyState{Type: "empty_state", Title: K("appointments.admin.breaks.empty")})
	}
	cs = append(cs,
		form(ActAddBreak, "appointments.admin.breaks.add_submit", res(), wd(), from, to),
		form(ActClearBreaks, "appointments.admin.breaks.clear_submit", res(), wd()))

	cs = append(cs, heading("appointments.admin.rota.title"), paragraph("appointments.admin.rota.intro"))
	weekOpts := []Option{}
	if cur.Rota != nil && len(cur.Rota.Weeks) > 0 {
		a := cur.Rota.Anchor
		cs = append(cs, Paragraph{Type: "text", Text: L(cell(locale, "appointments.admin.rota.anchor") + " " +
			time.Date(a.Y, a.M, a.D, 12, 0, 0, 0, time.UTC).Format("2006-01-02"))})
		var rows [][]any
		for i, w := range cur.Rota.Weeks {
			weekOpts = append(weekOpts, Option{Value: strconv.Itoa(i + 1), Label: L(strconv.Itoa(i + 1))})
			rows = append(rows, windowRows(locale, w, i+1)...)
		}
		cols := append([]Column{{K("appointments.admin.rota.col.week"), "number"}}, dayCols...)
		cs = append(cs, table(cols, rows))
		week := func() Field {
			return Field{Name: "week", Label: K("appointments.admin.rota.col.week"), Kind: "select", Options: weekOpts, Value: "1"}
		}
		cs = append(cs,
			form(ActAddRotaHours, "appointments.admin.rota.add_submit", res(), week(), wd(),
				Field{Name: "start", Label: K("appointments.admin.hours.field.start"), Kind: "text", Required: true, Value: "09:00"},
				Field{Name: "end", Label: K("appointments.admin.hours.field.end"), Kind: "text", Required: true, Value: "17:00"}),
			form(ActClearRotaDay, "appointments.admin.rota.clear_submit", res(), week(), wd()),
			form(ActStopRota, "appointments.admin.rota.stop_submit", res()))
	} else {
		cs = append(cs, EmptyState{Type: "empty_state", Title: K("appointments.admin.rota.empty")})
	}
	cs = append(cs, form(ActStartRota, "appointments.admin.rota.start_submit", res(),
		Field{Name: "weeks", Label: K("appointments.admin.rota.field.weeks"), Kind: "number", Required: true, Value: "2"},
		Field{Name: "anchor", Label: K("appointments.admin.rota.field.anchor"), Kind: "text", Required: true, Value: ""}))
	return cs
}
