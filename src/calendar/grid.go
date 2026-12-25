package calendar

import (
	"slices"
	"sort"
	"time"

	"github.com/universaltill/ut-plugin-page-appointments/src/engine"
)

// The calendar grid model (0.8.0): a pure builder of what the core time_grid
// draws. Positions are minutes on one axis whose top is a whole hour of the
// shop's clock; each column measures from its own day's top in elapsed
// time, so a clock-change day is simply shorter or longer (its hour labels
// say so). It reads the same working hours (engine.WindowsFor), holds
// (engine.HoldsOf) and protected blocks the engine books with, and decides
// nothing about availability: which empty times can be booked comes from the
// engine search (freeStarts), never from here.

// gridCol is one column: a person on a day (Day view) or a day of one or
// more people (Week view).
type gridCol struct {
	date      engine.Date
	people    []Staff
	label     string
	badge     string
	shaded    bool
	perPerson bool
	params    map[string]string
	// filled by buildGridModel
	start  time.Time // UTC top of the axis on this column's day
	blocks []gridBlock
	shades []gridShade
	notes  []string
}

// gridBlock is one booking in one column, from/to on the axis; light are
// the lighter parts inside it (a processing gap, a buffer).
type gridBlock struct {
	b        Booking
	from, to int
	light    [][2]int
}

const (
	shadeClosed = "closed"
	shadeBreak  = "break"
	shadeAway   = "away"
	shadeKept   = "kept"
	noteOff     = "off"
	noteAway    = "away"
	noteClosed  = "closed"
	maxLight    = 4
)

type gridShade struct {
	from, to int
	kind     string
	kept     string // protected-time type of a kept shade
}

type gridMark struct {
	at    int
	label string
}

type gridModel struct {
	Cols    []gridCol
	Minutes int
	Step    int
	Marks   []gridMark
	// NowAt is the now line's position (-1: not on screen); NowCol its
	// column (-1: every column, the Day view).
	NowAt, NowCol int
	// FirstAt is the first block's position (-1: none).
	FirstAt int
}

// pos is t's position in column ci.
func (m gridModel) pos(ci int, t time.Time) int {
	d := t.Sub(m.Cols[ci].start)
	if d < 0 {
		return -1 - int(-d/time.Minute)
	}
	return int(d / time.Minute)
}

// wall is the instant of local minute m (0..1440) on d.
func wall(loc *time.Location, d engine.Date, m int) time.Time {
	if m >= 24*60 {
		return time.Date(d.Y, d.M, d.D+1, 0, 0, 0, 0, loc).UTC()
	}
	return time.Date(d.Y, d.M, d.D, m/60, m%60, 0, 0, loc).UTC()
}

// holdsOn are those of a booking's holds (engine.HoldsOf) that are on one
// resource, buffers included.
func holdsOn(hs []engine.Hold, resID string) []engine.Hold {
	other := func(h engine.Hold) bool { return h.ResourceID != resID }
	if !slices.ContainsFunc(hs, other) {
		return hs
	}
	return slices.DeleteFunc(slices.Clone(hs), other)
}

// showsIn reports which resource a booking is drawn for in a column: in a
// person's column, that person's holds; in a day of several people, the
// lead's (one block per booking).
func showsIn(c *gridCol, b *Booking, hs []engine.Hold) (string, bool) {
	if c.perPerson {
		id := c.people[0].ID
		return id, len(holdsOn(hs, id)) > 0
	}
	for _, p := range c.people {
		if p.ID == b.ResourceID {
			return p.ID, true
		}
	}
	return "", false
}

// buildGridModel lays out the columns. The axis runs from the earliest
// working hour (breaks included) or booking of any column, down to the
// hour, to the latest, up to the hour; 09:00-17:00 when there is neither.
func buildGridModel(loc *time.Location, cols []gridCol, bs []Booking, blocks []engine.ProtectedBlock, step int, now time.Time) gridModel {
	if step <= 0 {
		step = engine.DefaultPolicy().SlotStepMin
	}
	// when each visit holds anything at all: most visits of a week are on
	// another day than the column, and are passed over by this alone
	spans := make([][2]time.Time, len(bs))
	holds := make([][]engine.Hold, len(bs))
	for i := range bs {
		holds[i] = engine.HoldsOf(bs[i].Appointment)
		for j, h := range holds[i] {
			if j == 0 || h.Start.Before(spans[i][0]) {
				spans[i][0] = h.Start
			}
			if j == 0 || h.End.After(spans[i][1]) {
				spans[i][1] = h.End
			}
		}
	}
	var clock wallClock
	lo, hi := -1, -1
	widen := func(a, b int) {
		if lo < 0 || a < lo {
			lo = a
		}
		if b > hi {
			hi = b
		}
	}
	for _, c := range cols {
		from, to := wall(loc, c.date, 0), wall(loc, c.date, 24*60)
		// the time of day on this day: its start before it, its end after it
		localMin := func(t time.Time) int {
			switch {
			case t.Before(from):
				return 0
			case !t.Before(to):
				return 24 * 60
			}
			return clock.minute(t, loc)
		}
		for _, p := range c.people {
			r := p.Resource
			r.Breaks = nil
			for _, w := range engine.WindowsFor(r, c.date) {
				widen(w.StartMin, w.EndMin)
			}
		}
		for i := range bs {
			b := &bs[i]
			if !spans[i][0].Before(to) || !from.Before(spans[i][1]) {
				continue
			}
			res, ok := showsIn(&c, b, holds[i])
			if !shown(*b) || !ok {
				continue
			}
			for _, h := range holdsOn(holds[i], res) {
				if h.Start.Before(to) && from.Before(h.End) {
					widen(localMin(h.Start), localMin(h.End))
				}
			}
		}
	}
	if lo < 0 || hi <= lo {
		lo, hi = 9*60, 17*60
	}
	lo = lo / 60 * 60
	hi = min((hi+59)/60*60, 24*60)
	m := gridModel{Step: step, NowAt: -1, NowCol: -2, FirstAt: -1}
	ends := make([]time.Time, len(cols))
	for i := range cols {
		cols[i].start = wall(loc, cols[i].date, lo)
		ends[i] = wall(loc, cols[i].date, hi)
		if n := int(ends[i].Sub(cols[i].start) / time.Minute); n > m.Minutes {
			m.Minutes = n
		}
	}
	m.Cols = cols
	if len(cols) == 0 {
		return m
	}
	// hour marks from the first column's clock (a repeated hour names its zone)
	seen := map[string]int{}
	for t := cols[0].start; !t.After(ends[0]); t = t.Add(time.Hour) {
		seen[t.In(loc).Format("15:04")]++
	}
	for t := cols[0].start; !t.After(ends[0]); t = t.Add(time.Hour) {
		l := t.In(loc).Format("15:04")
		if seen[l] > 1 {
			z, _ := t.In(loc).Zone()
			l += " " + z
		}
		m.Marks = append(m.Marks, gridMark{at: m.pos(0, t), label: l})
	}
	sameDay := true
	for _, c := range cols {
		sameDay = sameDay && c.date == cols[0].date
	}
	clip := func(x int) int { return max(0, min(x, m.Minutes)) }
	for ci := range m.Cols {
		c := &m.Cols[ci]
		lp := func(mm int) int { return clip(m.pos(ci, wall(loc, c.date, mm))) }
		// blocks
		bottom := c.start.Add(time.Duration(m.Minutes) * time.Minute)
		for i := range bs {
			b := &bs[i]
			if !spans[i][0].Before(bottom) || !c.start.Before(spans[i][1]) {
				continue // off this column's axis
			}
			res, ok := showsIn(c, b, holds[i])
			if !shown(*b) || !ok {
				continue
			}
			hs := holdsOn(holds[i], res)
			s, e := hs[0].Start, hs[0].End
			for _, h := range hs[1:] {
				if h.Start.Before(s) {
					s = h.Start
				}
				if h.End.After(e) {
					e = h.End
				}
			}
			gb := gridBlock{b: *b, from: clip(m.pos(ci, s)), to: clip(m.pos(ci, e))}
			if gb.to <= gb.from {
				continue
			}
			// light: the buffer, and any time inside the visit the person
			// is not held (a processing gap: they are free then)
			var light, held [][2]int
			for _, h := range hs {
				sp := [2]int{clip(m.pos(ci, h.Start)), clip(m.pos(ci, h.End))}
				if h.Segment == engine.SegmentBuffer {
					light = append(light, sp)
				} else {
					held = append(held, sp)
				}
			}
			light = append(light, gaps([][2]int{{gb.from, gb.to}}, append(held, light...))...)
			for _, l := range light {
				l[0], l[1] = max(l[0], gb.from), min(l[1], gb.to)
				if l[1] > l[0] && len(gb.light) < maxLight {
					gb.light = append(gb.light, l)
				}
			}
			c.blocks = append(c.blocks, gb)
			if m.FirstAt < 0 || gb.from < m.FirstAt {
				m.FirstAt = gb.from
			}
		}
		sort.SliceStable(c.blocks, func(i, j int) bool { return c.blocks[i].from < c.blocks[j].from })
		// shades: closed outside working hours; one person: breaks, time
		// off, and time kept for a type while it is still kept
		var raw [][2]int
		if c.perPerson || len(c.people) == 1 {
			p := c.people[0]
			r := p.Resource
			r.Breaks = nil
			for _, w := range engine.WindowsFor(r, c.date) {
				raw = append(raw, [2]int{w.StartMin, w.EndMin})
			}
			work := engine.WindowsFor(p.Resource, c.date)
			for _, w := range raw {
				for _, g := range gaps([][2]int{w}, windowsOf(work)) {
					c.shades = append(c.shades, gridShade{from: lp(g[0]), to: lp(g[1]), kind: shadeBreak})
				}
			}
			dayFrom, dayTo := c.start, ends[ci]
			for _, off := range p.TimeOff {
				if off.From.Before(dayTo) && dayFrom.Before(off.To) {
					f, t := clip(m.pos(ci, off.From)), clip(m.pos(ci, off.To))
					if t > f {
						c.shades = append(c.shades, gridShade{from: f, to: t, kind: shadeAway})
					}
					if !off.From.After(dayFrom) && !off.To.Before(dayTo) {
						c.notes = append(c.notes, noteAway)
					}
				}
			}
			for _, pb := range blocks {
				if pb.ResourceID != p.ID || !pb.Start.Before(dayTo) || !dayFrom.Before(pb.End) || !now.Before(unlockAt(pb)) {
					continue // another person, another day, or open to all already
				}
				f, t := clip(m.pos(ci, pb.Start)), clip(m.pos(ci, pb.End))
				if t > f {
					c.shades = append(c.shades, gridShade{from: f, to: t, kind: shadeKept, kept: pb.Type})
				}
			}
			if len(raw) == 0 && len(c.notes) == 0 {
				c.notes = append(c.notes, noteOff)
			}
		} else {
			for _, p := range c.people {
				r := p.Resource
				r.Breaks = nil
				for _, w := range engine.WindowsFor(r, c.date) {
					raw = append(raw, [2]int{w.StartMin, w.EndMin})
				}
			}
			if len(raw) == 0 {
				c.notes = append(c.notes, noteClosed)
			}
		}
		for _, g := range gaps([][2]int{{lo, hi}}, raw) {
			if f, t := lp(g[0]), lp(g[1]); t > f {
				c.shades = append(c.shades, gridShade{from: f, to: t, kind: shadeClosed})
			}
		}
		// now
		if !now.Before(c.start) && now.Before(ends[ci]) {
			m.NowAt = m.pos(ci, now)
			m.NowCol = ci
			if sameDay {
				m.NowCol = -1
			}
		}
	}
	return m
}

func windowsOf(ws []engine.Window) [][2]int {
	out := make([][2]int, len(ws))
	for i, w := range ws {
		out[i] = [2]int{w.StartMin, w.EndMin}
	}
	return out
}

// gaps is the parts of the ranges in outer that no range of in covers.
func gaps(outer, in [][2]int) [][2]int {
	sort.Slice(in, func(i, j int) bool { return in[i][0] < in[j][0] })
	var out [][2]int
	for _, o := range outer {
		cur := o[0]
		for _, w := range in {
			if w[1] <= cur || w[0] >= o[1] {
				continue
			}
			if w[0] > cur {
				out = append(out, [2]int{cur, w[0]})
			}
			cur = max(cur, w[1])
		}
		if cur < o[1] {
			out = append(out, [2]int{cur, o[1]})
		}
	}
	return out
}
