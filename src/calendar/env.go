package calendar

import (
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/universaltill/ut-plugin-page-appointments/src/board"
	"github.com/universaltill/ut-plugin-page-appointments/src/engine"
	"github.com/universaltill/ut-plugin-page-appointments/src/labels"
	"github.com/universaltill/ut-plugin-page-appointments/src/store"
)

// env is everything one ask needs, loaded once.
type env struct {
	deps     Deps
	shop     Shop
	loc      *time.Location
	staff    []Staff
	services []ServiceInfo
	policy   engine.Policy
	t        tr
	now      time.Time
	op       *Operator
	viewName string
	// pack and mode are the shop's display settings (DisplayPrefs).
	pack labels.Pack
	mode board.Mode
	// refreshS is the board's redraw timer (Prefs.BoardRefreshS).
	refreshS int
	// me is the person linked to the signed-in operator (StaffLinker), nil
	// when none; scoped: a non-manager linked to a person, who sees and acts
	// on that person's bookings only (booking calendar 2026-12-17).
	me       *Staff
	mineOnly bool
	// fromCal: this ask continues a booking started on the calendar grid,
	// so a saved booking lands back on the calendar.
	fromCal bool
	// lenOpen is the booking whose Change length section is open (the
	// stepper is folded away otherwise); panelNotes are the answer's notices
	// drawn inside the booking's panel, under its actions.
	lenOpen    string
	panelNotes []Component
	// panelTop are notices drawn first in the panel (a refused length)
	panelTop []Component
	// custOn caches CustomerLinker.CustomersOn for this ask (nil: not asked).
	custOn *bool
	// tones caches toneOf for this ask.
	tones map[string]int
	clock wallClock
	// reqs are the services as visits to search for, prepared once.
	reqs map[int]*engine.StartRequest
	// custOpen is the booking whose customer picker is open in the panel
	// (folded to one line "Customer: Lee · Change" otherwise, tester round 3).
	custOpen string
}

func (d Deps) load(a Ask) (*env, error) {
	shop, err := d.Store.Shop()
	if err != nil {
		return nil, err
	}
	loc, err := store.Zone(shop.TimeZone)
	if err != nil {
		return nil, fmt.Errorf("calendar: shop time zone %q: %w", shop.TimeZone, err)
	}
	staff, err := d.Store.Staff()
	if err != nil {
		return nil, err
	}
	svcs, err := d.Store.Services()
	if err != nil {
		return nil, err
	}
	pol, err := d.Store.Policy()
	if err != nil {
		return nil, err
	}
	loc2 := a.Locale
	if loc2 == "" {
		loc2 = "en"
	}
	if i := strings.IndexAny(loc2, "-_"); i > 0 {
		loc2 = loc2[:i]
	}
	prefs := Prefs{}
	if dp, ok := d.Store.(DisplayPrefs); ok {
		if prefs, err = dp.Display(); err != nil {
			return nil, err
		}
	}
	e := &env{deps: d, shop: shop, loc: loc, staff: staff, services: svcs, policy: pol,
		t: tr{locale: loc2}, now: a.Now.UTC(), op: a.Operator, viewName: a.View,
		pack: labels.Get(prefs.LabelPack), mode: board.ParseMode(prefs.BoardNames), refreshS: prefs.BoardRefreshS}
	if err := e.loadMe(); err != nil {
		return nil, err
	}
	return e, nil
}

func (e *env) date(t time.Time) engine.Date {
	y, m, d := t.In(e.loc).Date()
	return engine.Date{Y: y, M: m, D: d}
}

// wallClock tells the time of day of instants, looking the zone's offset up
// once for all that share it: a look-up works through the zone's clock-change
// rules, for each of a week's visits (ut-docs#8351).
type wallClock struct{ from, to, offset int64 }

// minute is the minute of the day of t in loc, always the same loc.
func (w *wallClock) minute(t time.Time, loc *time.Location) int {
	u := t.Unix()
	if u < w.from || u >= w.to {
		l := t.In(loc)
		_, off := l.Zone()
		w.from, w.to, w.offset = u, u+1, int64(off)
		if a, b := l.ZoneBounds(); !a.IsZero() && !b.IsZero() {
			w.from, w.to = a.Unix(), b.Unix()
		}
	}
	s := (u + w.offset) % 86400
	if s < 0 {
		s += 86400
	}
	return int(s / 60)
}

func (e *env) today() engine.Date { return e.date(e.now) }

// bounds is the UTC span of a civil day in the shop zone. On a DST change
// day it is 23 or 25 hours long.
func (e *env) bounds(d engine.Date) (time.Time, time.Time) {
	return time.Date(d.Y, d.M, d.D, 0, 0, 0, 0, e.loc).UTC(),
		time.Date(d.Y, d.M, d.D+1, 0, 0, 0, 0, e.loc).UTC()
}

func addDays(d engine.Date, n int) engine.Date {
	t := time.Date(d.Y, d.M, d.D+n, 12, 0, 0, 0, time.UTC)
	return engine.Date{Y: t.Year(), M: t.Month(), D: t.Day()}
}

func isoDate(d engine.Date) string { return fmt.Sprintf("%04d-%02d-%02d", d.Y, int(d.M), d.D) }
func compactDate(d engine.Date) string {
	return fmt.Sprintf("%04d%02d%02d", d.Y, int(d.M), d.D)
}

func parseISODate(s string) (engine.Date, bool) {
	t, err := time.Parse("2006-01-02", strings.TrimSpace(s))
	if err != nil {
		return engine.Date{}, false
	}
	return engine.Date{Y: t.Year(), M: t.Month(), D: t.Day()}, true
}

func parseCompactDate(s string) (engine.Date, bool) {
	t, err := time.Parse("20060102", s)
	if err != nil {
		return engine.Date{}, false
	}
	return engine.Date{Y: t.Year(), M: t.Month(), D: t.Day()}, true
}

func before(a, b engine.Date) bool {
	return isoDate(a) < isoDate(b)
}

// hm formats a UTC instant as shop-local wall-clock time.
func (e *env) hm(t time.Time) string {
	n := e.clock.minute(t, e.loc)
	h, m := n/60, n%60
	return string([]byte{'0' + byte(h/10), '0' + byte(h%10), ':', '0' + byte(m/10), '0' + byte(m%10)})
}

// weekday returns the localized weekday name of a civil date.
func (e *env) weekday(d engine.Date) string {
	return e.t.s(fmt.Sprintf("appt.cal.wd.%d", int(time.Date(d.Y, d.M, d.D, 12, 0, 0, 0, time.UTC).Weekday())))
}

func (e *env) dateLabel(d engine.Date) string { return e.weekday(d) + " " + isoDate(d) }

// shortDate is a civil date the way people read it: "Wed 14 Jan" (localized
// weekday and month names, no ISO date).
func (e *env) shortDate(d engine.Date) string {
	return e.t.s("appt.cal.d_date", e.weekday(d), d.D, e.t.s(fmt.Sprintf("appt.cal.mons.%d", int(d.M))))
}

func (e *env) span(b Booking) string { return e.ltr(e.hm(b.Start) + "-" + e.hm(b.End)) }

// rtlLangs are the right-to-left languages the till ships or may ship.
var rtlLangs = map[string]bool{"ar": true, "fa": true, "he": true, "ur": true, "ps": true, "ckb": true, "yi": true, "dv": true, "sd": true, "ug": true}

// ltr isolates a time or a time range (digits and a dash) as left-to-right
// text in a right-to-left language (U+2066 LRI ... U+2069 PDI), so
// "11:00-11:30" never reads "11:30-11:00" (tester round 3, Persian). Other
// languages get the text unchanged.
func (e *env) ltr(s string) string { return ltrIn(e.t.locale, s) }

func ltrIn(locale, s string) string {
	if !rtlLangs[locale] {
		return s
	}
	return "\u2066" + s + "\u2069"
}

func (e *env) staffByID(id string) (Staff, bool) {
	for _, s := range e.staff {
		if s.ID == id {
			return s, true
		}
	}
	return Staff{}, false
}

func (e *env) serviceBySKU(sku string) (ServiceInfo, bool) {
	for _, s := range e.services {
		if s.SKU == sku {
			return s, true
		}
	}
	return ServiceInfo{}, false
}

func (e *env) staffName(id string) string {
	if s, ok := e.staffByID(id); ok && s.Name != "" {
		return s.Name
	}
	return id
}

func (e *env) clientName(b Booking) string {
	switch {
	case b.CustomerName != "":
		return b.CustomerName // core's first name of the linked customer
	case b.FirstName != "":
		return b.FirstName
	case b.CustomerRef != "":
		return e.t.s("appt.cal.cust.linked_noname")
	}
	return e.wordS(labels.Walkin)
}

func (e *env) serviceNames(b Booking) string {
	names := make([]string, 0, len(b.Lines))
	for _, l := range b.Lines {
		names = append(names, l.Name)
	}
	return strings.Join(names, ", ")
}

// token turns an appointment id into the tail of an action name. It returns
// "" for an id that cannot be carried (never the case for a UUID): only lower
// case letters and digits, with single dashes between them.
func token(id string) string {
	if len(id) == 0 || len(id) > 40 {
		return ""
	}
	var out [40]byte
	dash := true // a dash may not start, end or follow another
	for i := 0; i < len(id); i++ {
		c := id[i]
		switch {
		case c >= 'a' && c <= 'z' || c >= '0' && c <= '9':
			dash = false
		case c == '-' && !dash:
			c, dash = '_', true
		default:
			return ""
		}
		out[i] = c
	}
	if dash {
		return ""
	}
	return string(out[:len(id)])
}

func untoken(t string) string { return strings.ReplaceAll(t, "_", "-") }

// sortBookings orders by start, then id, so output never depends on the store.
func sortBookings(bs []Booking) {
	sort.SliceStable(bs, func(i, j int) bool {
		if !bs[i].Start.Equal(bs[j].Start) {
			return bs[i].Start.Before(bs[j].Start)
		}
		return bs[i].ID < bs[j].ID
	})
}

// overlapping returns the ids of holding bookings that share a resource at
// some instant with another holding booking (a stored double booking). It
// reads the holds (engine v2), so a second client in a processing gap is not
// flagged and two visits in one room are.
func overlapping(bs []Booking) map[string]bool {
	out := map[string]bool{}
	for i, a := range bs {
		if !a.State.Holds() {
			continue
		}
		for _, b := range bs[i+1:] {
			if b.State.Holds() && engine.Overlap(a.Appointment, b.Appointment) {
				out[a.ID], out[b.ID] = true, true
			}
		}
	}
	return out
}

func engineAppts(bs []Booking) []engine.Appointment {
	out := make([]engine.Appointment, len(bs))
	for i, b := range bs {
		out[i] = b.Appointment
	}
	return out
}
