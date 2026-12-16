package engine

import (
	"sort"
	"time"
)

type span struct{ start, end time.Time }

func minutes(n int) time.Duration { return time.Duration(n) * time.Minute }

// overlaps reports whether the half-open intervals [as,ae) and [bs,be) share
// any instant.
func overlaps(as, ae, bs, be time.Time) bool { return as.Before(be) && bs.Before(ae) }

// Rota is a rotating working pattern (week A/B, every N weeks): Weeks[i]
// applies to the i-th week counted from the Monday of Anchor's week, modulo
// len(Weeks), forwards and backwards. Weeks start on Monday (ASSUMED: UK
// convention; a shop setting can come later).
type Rota struct {
	Anchor Date                        `json:"anchor"`
	Weeks  []map[time.Weekday][]Window `json:"weeks"`
}

// dayNumber counts civil days (zone-free, so DST never shifts it).
func dayNumber(d Date) int64 {
	return floorDiv(time.Date(d.Y, d.M, d.D, 12, 0, 0, 0, time.UTC).Unix(), 86400)
}

// floorDiv rounds toward minus infinity (dates before 1970, review R10).
func floorDiv(a, b int64) int64 {
	q := a / b
	if a%b != 0 && (a < 0) != (b < 0) {
		q--
	}
	return q
}

func weekdayOf(d Date) time.Weekday {
	return time.Date(d.Y, d.M, d.D, 12, 0, 0, 0, time.UTC).Weekday()
}

// mondayNumber is the day number of the Monday on or before d.
func mondayNumber(d Date) int64 {
	return dayNumber(d) - int64((weekdayOf(d)+6)%7)
}

func validWindow(w Window) bool { return w.StartMin >= 0 && w.StartMin < w.EndMin && w.EndMin <= 1440 }

// WindowsFor is a resource's working windows on a civil date, in minutes
// since local midnight, sorted: the rota week (or the weekly hours) with the
// breaks of that weekday cut out. Invalid windows and breaks are ignored.
func WindowsFor(res Resource, day Date) []Window {
	wd := weekdayOf(day)
	src := res.WorkingHours[wd]
	if res.Rota != nil && len(res.Rota.Weeks) > 0 {
		n := int64(len(res.Rota.Weeks))
		i := (floorDiv(mondayNumber(day)-mondayNumber(res.Rota.Anchor), 7)%n + n) % n
		src = res.Rota.Weeks[i][wd]
	}
	var ws []Window
	for _, w := range src {
		if validWindow(w) {
			ws = append(ws, w)
		}
	}
	for _, b := range res.Breaks[wd] {
		if !validWindow(b) {
			continue
		}
		var cut []Window
		for _, w := range ws {
			if b.EndMin <= w.StartMin || b.StartMin >= w.EndMin {
				cut = append(cut, w)
				continue
			}
			if w.StartMin < b.StartMin {
				cut = append(cut, Window{w.StartMin, b.StartMin})
			}
			if b.EndMin < w.EndMin {
				cut = append(cut, Window{b.EndMin, w.EndMin})
			}
		}
		ws = cut
	}
	sort.Slice(ws, func(i, j int) bool { return ws[i].StartMin < ws[j].StartMin })
	return ws
}

// windowsOn returns the resource's working windows for a civil date as UTC
// spans, sorted by start. Each endpoint goes through time.Date in the shop
// zone, so a window across a DST change has its real elapsed length.
func windowsOn(loc *time.Location, day Date, res Resource) []span {
	ws := WindowsFor(res, day)
	out := make([]span, 0, len(ws))
	for _, w := range ws {
		out = append(out, span{
			start: time.Date(day.Y, day.M, day.D, w.StartMin/60, w.StartMin%60, 0, 0, loc).UTC(),
			end:   time.Date(day.Y, day.M, day.D, w.EndMin/60, w.EndMin%60, 0, 0, loc).UTC(),
		})
	}
	return out
}

// onTimeOff reports whether [s,e) overlaps any time off of the resource.
func onTimeOff(res Resource, s, e time.Time) bool {
	for _, to := range res.TimeOff {
		if overlaps(s, e, to.From, to.To) {
			return true
		}
	}
	return false
}

// civilDate is the date of an instant in the shop zone.
func civilDate(loc *time.Location, t time.Time) Date {
	y, m, d := t.In(loc).Date()
	return Date{y, m, d}
}
