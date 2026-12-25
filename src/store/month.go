package store

import (
	"context"
	"encoding/json"
	"time"

	"github.com/universaltill/ut-plugin-page-appointments/src/engine"
)

// The month view's reads (ut-docs#8351). A busy shop's month is over a
// thousand visits; reading them all took most of the view's time, so the
// database counts them and hands out only the few the view names. "Shown"
// is what the calendar draws: a visit that holds its time or is completed,
// never a superseded row.

// MonthCount is how many shown visits resource leads that start on the day
// with index Day.
type MonthCount struct {
	Day        int
	ResourceID string
	N          int
}

// dayArgs are the days of a month as the statements take them: bounds is
// each day's start and, last, the end of the last day.
func dayArgs(bounds []time.Time) (days string, from, to int64, err error) {
	if len(bounds) < 2 {
		return "", 0, 0, ErrInvalidInput
	}
	u := make([]int64, len(bounds))
	for i, b := range bounds {
		u[i] = b.Unix()
	}
	raw, err := json.Marshal(u)
	return string(raw), u[0], u[len(u)-1], err
}

// MonthCounts counts the shown visits per day and lead resource, by the day
// each starts on; a day without any is absent.
func (r *Repository) MonthCounts(ctx context.Context, bounds []time.Time) ([]MonthCount, error) {
	days, from, to, err := dayArgs(bounds)
	if err != nil {
		return nil, err
	}
	rows, err := query(ctx, r.db, SQLMonthCounts, days, from, to)
	if err != nil {
		return nil, err
	}
	out := make([]MonthCount, len(rows))
	for i, w := range rows {
		out[i] = MonthCount{Day: int(w.i64("day")), ResourceID: w.str("resource_id"), N: int(w.i64("n"))}
	}
	return out, nil
}

// MonthFirst lists the first perDay shown visits of each day led by one of
// resources, by start then id. Only the id, the resource, the start, the
// state and the first name are filled.
func (r *Repository) MonthFirst(ctx context.Context, bounds []time.Time, resources []string, perDay int) ([]Booking, error) {
	days, from, to, err := dayArgs(bounds)
	if err != nil || len(resources) == 0 {
		return nil, err
	}
	who, err := json.Marshal(resources)
	if err != nil {
		return nil, err
	}
	rows, err := query(ctx, r.db, SQLMonthFirst, days, from, to, string(who), perDay)
	if err != nil {
		return nil, err
	}
	out := make([]Booking, len(rows))
	for i, w := range rows {
		out[i] = Booking{FirstName: w.str("client_first_name"), Appointment: engine.Appointment{ID: w.str("id"), ResourceID: w.str("resource_id"),
			State: engine.State(w.str("state")), Start: time.Unix(w.i64("start_utc"), 0).UTC()}}
	}
	return out, nil
}

// ResourcesInUse are the resources that lead a shown visit meeting [from, to)
// and the ones any such visit holds (a visit without holds of its own holds
// its lead).
func (r *Repository) ResourcesInUse(ctx context.Context, from, to time.Time) (leads, held map[string]bool, err error) {
	rows, err := query(ctx, r.db, SQLResourcesInUse, from.Unix(), to.Unix())
	if err != nil {
		return nil, nil, err
	}
	leads, held = map[string]bool{}, map[string]bool{}
	for _, w := range rows {
		held[w.str("resource_id")] = true
		if w.flag("leads") {
			leads[w.str("resource_id")] = true
		}
	}
	return leads, held, nil
}
