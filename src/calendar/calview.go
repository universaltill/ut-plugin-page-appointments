package calendar

import (
	"fmt"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/universaltill/ut-plugin-page-appointments/src/engine"
	"github.com/universaltill/ut-plugin-page-appointments/src/labels"
)

// The calendar (booking calendar 2026-12-17, 0.8.0): Day, Week and Month in
// the till's own calendar components (core toolbar, time_grid, month_grid;
// ADR-0121 s7 addendum). A toolbar on top (+, Day|Week|Month, the title,
// < Today >, the people as chips), the grid under it. The plugin only
// supplies data: core positions the blocks from minute offsets and draws
// them. Free slots come from the engine search (freeStarts), never from
// the drawing; a tapped slot opens New booking prefilled, and the time is
// searched again when the times are found and when the booking is saved.
//
// State lives in the URL (view, date, staff, svc) for a GET, so a reload
// keeps the place, and in action names (cal*_<m>_<yyyymmdd>_<who>) for a
// post. who is "all", "me" or "s"+token(person id). The last choice is
// remembered per sign-in when the store keeps prefs (CalPrefs).

const (
	calDay   = "d"
	calWeek  = "w"
	calMonth = "m"
	// rowKeyTime is the UTC layout of a slot key's time (never ambiguous on
	// a clock-change day, unlike a wall-clock time).
	rowKeyTime = "200601021504"
	// maxMonthLines: bookings named in one month day before "+N more".
	maxMonthLines = 3
	// tones: the core palette size (blocks and chips are coloured per person).
	tones = 8
	// maxSvcChips: services offered as a slot filter (the rest via New booking).
	maxSvcChips = 8
	// maxTableCols is the view format's column limit (the grid's too).
	maxTableCols = 20
)

// calState is what one calendar screen shows.
type calState struct {
	mode string      // calDay | calWeek | calMonth
	date engine.Date // the day, or any day of the week or month
	who  string      // "all", "me", or a person id
	svc  string      // service SKU the free slots are for ("" any)
	open string      // booking id shown in the side panel ("" none)
}

func (s calState) whoToken() string {
	switch s.who {
	case "all", "me":
		return s.who
	}
	return "s" + token(s.who)
}

func (s calState) action(mode string, d engine.Date) string {
	return "cal_" + mode + "_" + compactDate(d) + "_" + s.whoToken()
}

func (s calState) named(prefix string) string {
	return prefix + "_" + s.mode + "_" + compactDate(s.date) + "_" + s.whoToken()
}

func parseWho(w string) string {
	switch {
	case w == "all", w == "me":
		return w
	case strings.HasPrefix(w, "s") && len(w) > 1:
		return untoken(w[1:])
	}
	return "all"
}

func modeParam(m string) string {
	switch m {
	case calWeek:
		return "week"
	case calMonth:
		return "month"
	}
	return "day"
}

// params is the link to a calendar screen: s with the changes applied.
func (s calState) params() map[string]string {
	p := map[string]string{"view": modeParam(s.mode), "date": isoDate(s.date), "staff": s.who}
	if s.svc != "" {
		p["svc"] = s.svc
	}
	return p
}

// CalPrefs is implemented by a Store that remembers each sign-in's last
// calendar choice (view and person). Without it the calendar opens on the
// linked person's day, or everyone's.
type CalPrefs interface {
	CalPref(userID string) (string, error)
	SaveCalPref(userID, value string) error
}

// calFromParams reads a GET (view=day|week|month, staff=all|me|<id>, date,
// svc). With no view/staff it opens on the sign-in's last choice, else on
// its linked person (owner 2026-12-16: "by default the current user"), else
// everyone. An explicit choice is remembered once drawn (rememberCal).
func (e *env) calFromParams(p map[string]string) calState {
	s := calState{mode: calDay, date: e.today(), who: "all"}
	if e.me != nil {
		s.who = e.me.ID
	}
	pref, _ := e.calPref()
	if pm, pw, ok := strings.Cut(pref, "|"); ok {
		if pm == calDay || pm == calWeek || pm == calMonth {
			s.mode = pm
		}
		if pw != "" {
			s.who = pw
		}
	}
	switch p["view"] {
	case "week":
		s.mode = calWeek
	case "month":
		s.mode = calMonth
	case "day":
		s.mode = calDay
	}
	if d, ok := parseISODate(p["date"]); ok {
		s.date = d
	}
	if w := p["staff"]; w != "" {
		s.who = w
	}
	if _, ok := e.serviceBySKU(p["svc"]); ok {
		s.svc = p["svc"]
	}
	return s
}

// rememberCal saves an explicit choice (view or staff in the GET) for the
// sign-in. It is called only after the page has drawn (final review
// 2026-12-21 B1: a choice saved before a draw that failed was opened again
// on every visit, with no toolbar to switch back).
func (e *env) rememberCal(p map[string]string, s calState) {
	if p["view"] == "" && p["staff"] == "" {
		return
	}
	if _, prefs := e.calPref(); prefs != nil {
		_ = prefs.SaveCalPref(e.op.UserID, s.mode+"|"+s.who)
	}
}

func (e *env) calPref() (string, CalPrefs) {
	cp, ok := e.deps.Store.(CalPrefs)
	if !ok || e.op == nil || e.op.UserID == "" {
		return "", nil
	}
	v, err := cp.CalPref(e.op.UserID)
	if err != nil {
		return "", cp
	}
	return v, cp
}

// calFromAction reads <prefix>_<m>_<yyyymmdd>_<who> (prefix already cut).
func calFromAction(rest string) (calState, bool) {
	parts := strings.SplitN(rest, "_", 3)
	if len(parts) != 3 || (parts[0] != calDay && parts[0] != calWeek && parts[0] != calMonth) {
		return calState{}, false
	}
	d, ok := parseCompactDate(parts[1])
	if !ok {
		return calState{}, false
	}
	return calState{mode: parts[0], date: d, who: parseWho(parts[2])}, true
}

// people are the persons the screen shows: who serves, active or with a
// booking in range; one person for a filter or "me". A sign-in linked to a
// person that is not a manager sees only that person (scoped).
func (e *env) people(s *calState, use InUse) ([]Staff, *Component) {
	if e.mineOnly {
		s.who = e.me.ID
		return []Staff{*e.me}, nil
	}
	if s.who == "me" {
		if e.me == nil {
			n := notice("info", Key("appt.cal.my.not_linked"))
			return nil, &n
		}
		s.who = e.me.ID
	}
	var out []Staff
	cols := map[string]bool{}
	for _, st := range e.leadStaffAll() {
		cols[st.ID] = true
		if !st.Active && !use.Held[st.ID] {
			continue
		}
		if s.who != "all" && st.ID != s.who {
			continue
		}
		out = append(out, st)
	}
	for _, st := range e.orphanLeads(use, cols) {
		if s.who == "all" || st.ID == s.who {
			out = append(out, st)
		}
	}
	if len(out) == 0 && s.who != "all" {
		s.who = "all"
		return e.people(s, use)
	}
	if len(out) > maxTableCols {
		out = out[:maxTableCols]
	}
	return out, nil
}

// orphanLeads are the resources that lead a live booking in use but have no
// column of their own (not in cols), in name order: a mixed 0.4.1 shop's
// chair booked on its own is not "who" after the update, yet its stored
// bookings must stay on the calendar (S4 follow-up 2026-12-21). Such a
// column draws bookings only; it offers no free time (freeStartsIn).
func (e *env) orphanLeads(use InUse, cols map[string]bool) []Staff {
	var out []Staff
	for _, st := range e.staff {
		if use.Leads[st.ID] && !cols[st.ID] {
			out = append(out, st)
		}
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].Name != out[j].Name {
			return out[i].Name < out[j].Name
		}
		return out[i].ID < out[j].ID
	})
	return out
}

// leadStaffAll is every person who serves, in name order (inactive too).
func (e *env) leadStaffAll() []Staff {
	var out []Staff
	for _, st := range e.staff {
		if e.isWho(st) {
			out = append(out, st)
		}
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].Name != out[j].Name {
			return out[i].Name < out[j].Name
		}
		return out[i].ID < out[j].ID
	})
	return out
}

// slotStamp is at.Format(rowKeyTime) for a UTC time of a year of four digits.
func slotStamp(at time.Time) string {
	y, mo, d := at.Date()
	h, mi, _ := at.Clock()
	n := ((((int64(y)*100+int64(mo))*100+int64(d))*100+int64(h))*100 + int64(mi))
	return strconv.FormatInt(n, 10)
}

// toneOf is a person's colour (1..8), stable in name order.
func (e *env) toneOf(id string) int {
	if e.tones == nil {
		e.tones = map[string]int{}
		for i, st := range e.leadStaffAll() {
			if _, ok := e.tones[st.ID]; !ok {
				e.tones[st.ID] = i%tones + 1
			}
		}
	}
	if n, ok := e.tones[id]; ok {
		return n
	}
	return tones
}

// initials of a name for a chip's avatar (at most two letters).
func initials(name string) string {
	var out []rune
	for _, w := range strings.Fields(name) {
		for _, r := range w {
			if unicode.IsLetter(r) || unicode.IsDigit(r) {
				out = append(out, unicode.ToUpper(r))
				break
			}
		}
		if len(out) == 2 {
			break
		}
	}
	if len(out) == 1 {
		rs := []rune(strings.TrimSpace(name))
		if len(rs) > 1 && unicode.IsLetter(rs[1]) {
			out = append(out, unicode.ToUpper(rs[1]))
		}
	}
	return string(out)
}

func (e *env) monthName(m time.Month) string { return e.t.s(fmt.Sprintf("appt.cal.month.%d", int(m))) }

// calToolbar: + | Day Week Month | title | < Today > | people chips.
func (e *env) calToolbar(s calState, cols []Staff) Component {
	link := func(label Component, st calState, current bool, icon string) Component {
		it := Component{"label": label, "params": st.params()}
		if current {
			it["current"] = true
		}
		if icon != "" {
			it["icon"] = icon
		}
		return it
	}
	with := func(f func(*calState)) calState { x := s; x.open = ""; f(&x); return x }
	views := []Component{
		link(Key("appt.cal.grid.day"), with(func(x *calState) { x.mode = calDay }), s.mode == calDay, ""),
		link(Key("appt.cal.grid.week"), with(func(x *calState) { x.mode = calWeek }), s.mode == calWeek, ""),
		link(Key("appt.cal.grid.month"), with(func(x *calState) { x.mode = calMonth }), s.mode == calMonth, ""),
	}
	prev, next := addDays(s.date, -1), addDays(s.date, 1)
	switch s.mode {
	case calWeek:
		prev, next = addDays(s.date, -7), addDays(s.date, 7)
	case calMonth:
		prev, next = addMonths(s.date, -1), addMonths(s.date, 1)
	}
	move := []Component{
		link(Key("appt.cal.grid.prev"), with(func(x *calState) { x.date = prev }), false, "prev"),
		link(Key("appt.cal.today"), with(func(x *calState) { x.date = e.today() }), false, ""),
		link(Key("appt.cal.grid.next"), with(func(x *calState) { x.date = next }), false, "next"),
	}
	add := Component{"label": Key("appt.cal.new_booking"), "icon": "add", "action": "calnew_" + compactDate(s.date) + "_" + s.whoToken()}
	groups := []Component{
		{"kind": "buttons", "place": "top_start", "label": Key("appt.cal.new_booking"), "items": []Component{add}},
		{"kind": "segmented", "place": "top_center", "label": Key("appt.cal.grid.view_group"), "items": views},
		{"kind": "buttons", "place": "title_end", "label": Key("appt.cal.grid.move_group"), "items": move},
	}
	var chips []Component
	if !e.mineOnly {
		chips = append(chips, link(Key("appt.cal.grid.everyone"), with(func(x *calState) { x.who = "all" }), s.who == "all", ""))
		for _, st := range e.leadStaffAll() {
			if !st.Active {
				continue
			}
			id := st.ID
			c := link(Lit(st.Name), with(func(x *calState) { x.who = id }), s.who == id, "")
			if b := initials(st.Name); b != "" {
				c["badge"] = Lit(b)
			}
			c["tone"] = e.toneOf(id)
			chips = append(chips, c)
			if len(chips) >= 24 {
				break
			}
		}
	} else {
		c := Component{"label": Lit(e.me.Name), "current": true, "tone": e.toneOf(e.me.ID), "params": with(func(*calState) {}).params()}
		if b := initials(e.me.Name); b != "" {
			c["badge"] = Lit(b)
		}
		chips = append(chips, c)
	}
	groups = append(groups, Component{"kind": "chips", "place": "below", "label": e.word(labels.Practitioner), "items": chips})
	if s.mode != calMonth {
		if svc := e.svcChips(s, with); len(svc) > 1 {
			groups = append(groups, Component{"kind": "chips", "place": "below", "label": e.word(labels.Service), "items": svc})
		}
	}
	tb := Component{"type": "toolbar", "groups": groups}
	switch s.mode {
	case calDay:
		tb["title"] = Lit(e.t.s("appt.cal.grid.date_title", s.date.D, e.monthName(s.date.M), s.date.Y))
		tb["subtitle"] = Lit(e.weekdayLong(s.date))
	default:
		tb["title"] = Lit(e.monthName(s.date.M))
		tb["subtitle"] = Lit(fmt.Sprint(s.date.Y))
	}
	return tb
}

// svcChips: "Any" and each active service with its length, so the free
// slots show only where the chosen service fits (owner 2026-12-16).
func (e *env) svcChips(s calState, with func(func(*calState)) calState) []Component {
	out := []Component{{"label": Key("appt.cal.grid.any_service"), "params": with(func(x *calState) { x.svc = "" }).params()}}
	if s.svc == "" {
		out[0]["current"] = true
	}
	for _, sv := range e.services {
		if !sv.Active || !engine.LedByPerson(sv.Service) || !skuOK(sv.SKU) {
			continue
		}
		if _, one := e.staffByID(s.who); one && !engine.DoneBy(sv.Service, s.who) {
			continue // one person shown: only the services they do
		}
		sku := sv.SKU
		c := Component{"label": Lit(e.t.s("appt.cal.grid.svc_chip", sv.Name, e.serviceMinutes(sv))), "params": with(func(x *calState) { x.svc = sku }).params()}
		if s.svc == sku {
			c["current"] = true
		}
		out = append(out, c)
		if len(out) > maxSvcChips {
			break
		}
	}
	return out
}

// serviceMinutes is how long the service holds the person (whole visit).
func (e *env) serviceMinutes(sv ServiceInfo) int {
	_, l := e.request(sv)
	return l.DurationMin
}

func skuOK(s string) bool {
	if s == "" || len(s) > 40 {
		return false
	}
	for _, r := range s {
		if !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '_' || r == '-') {
			return false
		}
	}
	return true
}

func (e *env) weekdayLong(d engine.Date) string {
	return e.t.s(fmt.Sprintf("appt.cal.wdl.%d", int(time.Date(d.Y, d.M, d.D, 12, 0, 0, 0, time.UTC).Weekday())))
}

func addMonths(d engine.Date, n int) engine.Date {
	t := time.Date(d.Y, d.M+time.Month(n), 1, 12, 0, 0, 0, time.UTC)
	return engine.Date{Y: t.Year(), M: t.Month(), D: 1}
}

// calDocument draws the calendar screen for s; lead components (a result or
// error notice) go between the toolbar and the grid.
func (e *env) calDocument(s calState, lead ...Component) (*Document, error) {
	if s.mode == calMonth {
		return e.monthDocument(s, lead)
	}
	from, to := e.calRange(s)
	bs, err := e.deps.Store.Bookings(from, to)
	if err != nil {
		return nil, err
	}
	sortBookings(bs)
	all := bs // every booking in range: free time counts them all
	var visible []Booking
	for _, b := range bs {
		if e.mineOK(b) {
			visible = append(visible, b)
		}
	}
	bs = visible
	if _, ok := findBooking(bs, s.open); !ok && len(e.panelNotes)+len(e.panelTop) > 0 {
		lead, e.panelTop, e.panelNotes = append(append(lead, e.panelTop...), e.panelNotes...), nil, nil
	}
	use := inUse(bs)
	cols, msg := e.people(&s, use)
	if msg != nil {
		s.who = "all"
		cols, _ = e.people(&s, use)
		lead = append([]Component{*msg}, lead...)
	}
	doc := e.calHead(s, cols, lead)
	if len(cols) == 0 {
		return doc, nil
	}
	g, err := e.timeGrid(s, cols, bs, all)
	if err != nil {
		return nil, err
	}
	doc.Components = append(doc.Components, g)
	if s.open != "" {
		if b, ok := findBooking(bs, s.open); ok {
			g["side_panel"] = true
			closeS := s
			closeS.open = ""
			// a round close at the panel's top; Escape posts it too (core)
			g["close_action"] = Component{"action": closeS.action(s.mode, s.date), "label": Key("appt.cal.grid.close")}
			doc.Components = append(doc.Components, e.panel(s, b)...)
		}
	}
	return doc, nil
}

// calHead is the top of a calendar screen: the toolbar, the lead components
// and, in a shop with nobody to show, the empty state instead of a grid.
func (e *env) calHead(s calState, cols []Staff, lead []Component) *Document {
	doc := &Document{Version: 1, Title: Key("appt.cal.title")}
	doc.Components = append(doc.Components, e.calToolbar(s, cols))
	doc.Components = append(doc.Components, lead...)
	if len(cols) == 0 {
		doc.Components = append(doc.Components, emptyState(Key("appt.cal.no_staff"), e.t.lit("appt.cal.no_staff_body", e.noun(labels.Practitioner))))
	}
	return doc
}

// monthDocument draws the month. It reads counts and the visits it names,
// never the month's visits in full: reading over a thousand of them took
// most of a busy shop's month and could pass the host's deadline on a slow
// till (ut-docs#8351). No booking is open in a month (a tapped one opens its
// day), so an answer's notes go above the grid.
func (e *env) monthDocument(s calState, lead []Component) (*Document, error) {
	lead, e.panelTop, e.panelNotes = append(append(lead, e.panelTop...), e.panelNotes...), nil, nil
	days := e.calDays(s)
	bounds := make([]time.Time, 0, len(days)+1)
	for _, d := range days {
		from, _ := e.bounds(d)
		bounds = append(bounds, from)
	}
	_, end := e.bounds(days[len(days)-1])
	bounds = append(bounds, end)
	var cols []Staff
	m, err := e.deps.Store.Month(bounds, maxMonthLines, func(use InUse) []string {
		var msg *Component
		if cols, msg = e.people(&s, use); msg != nil {
			s.who = "all"
			cols, _ = e.people(&s, use)
			lead = append([]Component{*msg}, lead...)
		}
		ids := make([]string, len(cols))
		for i, c := range cols {
			ids[i] = c.ID
		}
		return ids
	})
	if err != nil {
		return nil, err
	}
	doc := e.calHead(s, cols, lead)
	if len(cols) > 0 {
		doc.Components = append(doc.Components, e.monthGrid(s, days, bounds, m))
	}
	return doc, nil
}

func findBooking(bs []Booking, id string) (Booking, bool) {
	for _, b := range bs {
		if b.ID == id {
			return b, true
		}
	}
	return Booking{}, false
}

// calRange is the UTC span of the bookings a screen needs.
func (e *env) calRange(s calState) (time.Time, time.Time) {
	days := e.calDays(s)
	from, _ := e.bounds(days[0])
	_, to := e.bounds(days[len(days)-1])
	return from, to
}

// calDays are the civil days of a screen: one, Monday to Sunday, or the
// whole weeks covering the month.
func (e *env) calDays(s calState) []engine.Date {
	switch s.mode {
	case calWeek:
		return weekDays(s.date)
	case calMonth:
		first := engine.Date{Y: s.date.Y, M: s.date.M, D: 1}
		start := weekDays(first)[0]
		last := addDays(addMonths(first, 1), -1)
		end := weekDays(last)[6]
		var out []engine.Date
		for d := start; !before(end, d); d = addDays(d, 1) {
			out = append(out, d)
		}
		return out
	}
	return []engine.Date{s.date}
}

// weekDays is the Monday-to-Sunday week holding d (weeks start on Monday,
// as the engine's rota does).
func weekDays(d engine.Date) []engine.Date {
	wd := int(time.Date(d.Y, d.M, d.D, 12, 0, 0, 0, time.UTC).Weekday())
	mon := addDays(d, -((wd + 6) % 7))
	out := make([]engine.Date, 7)
	for i := range out {
		out[i] = addDays(mon, i)
	}
	return out
}

// shown reports whether a booking is drawn on the calendar: a cancelled or
// no-show booking frees its time and is not drawn (the Day list that
// listed them is gone, owner 2026-12-16).
func shown(b Booking) bool { return b.State.Holds() || b.State == engine.Completed }

func weekend(d engine.Date) bool {
	wd := time.Date(d.Y, d.M, d.D, 12, 0, 0, 0, time.UTC).Weekday()
	return wd == time.Saturday || wd == time.Sunday
}

// timeGrid builds the core time_grid of a Day (a column per person) or a
// Week (a column per day, everyone shown or one person) from gridModel. bs
// are the bookings drawn, all every booking the range read (the free slots
// count them all). Nothing is read again per day or per booking: the host
// calls of a screen stay fixed however busy it is (final review 2026-12-21
// B1: the week re-read each day and passed the host's deadline).
func (e *env) timeGrid(s calState, people []Staff, bs, all []Booking) (Component, error) {
	var cols []gridCol
	if s.mode == calDay {
		for _, p := range people {
			cols = append(cols, gridCol{date: s.date, people: []Staff{p}, label: p.Name, perPerson: true})
		}
	} else {
		for _, d := range weekDays(s.date) {
			cols = append(cols, gridCol{date: d, people: people, label: e.t.s("appt.cal.wd." + fmt.Sprint(int(time.Date(d.Y, d.M, d.D, 12, 0, 0, 0, time.UTC).Weekday()))),
				badge: fmt.Sprint(d.D), shaded: weekend(d), params: calState{mode: calDay, date: d, who: s.who, svc: s.svc}.params()})
		}
	}
	from, to := e.calRange(s)
	// Time kept for a type is only drawn: staff may book it.
	blocks, err := e.protectedBlocks(from, to)
	if err != nil {
		return nil, err
	}
	m := buildGridModel(e.loc, cols, bs, blocks, e.policy.SlotStepMin, e.now)
	free := map[int]map[string]map[int64]bool{}       // column -> person -> start
	searches := map[engine.Date]*engine.StartSearch{} // each date built once from the range
	visits := layVisits(all)
	for ci, c := range m.Cols {
		if before(c.date, e.today()) {
			continue
		}
		search, ok := searches[c.date]
		if !ok {
			search = e.startSearch(c.date, visits)
			searches[c.date] = search
		}
		fs, err := e.freeStartsIn(search, c.people, s.svc)
		if err != nil {
			return nil, err
		}
		free[ci] = fs
	}
	return e.gridComponent(s, m, free), nil
}

// gridComponent turns the model into the core component.
func (e *env) gridComponent(s calState, m gridModel, free map[int]map[string]map[int64]bool) Component {
	var colsJ, marks, shades, blocks, slots []Component
	resizable := false
	for ci, c := range m.Cols {
		cj := Component{"label": Lit(c.label)}
		if c.badge != "" {
			cj["badge"] = Lit(c.badge)
		}
		if isoDate(c.date) == isoDate(e.today()) && !c.perPerson {
			cj["current"] = true
		}
		if c.shaded {
			cj["shaded"] = true
		}
		if sv, ok := e.serviceBySKU(s.svc); ok && c.perPerson && len(c.people) == 1 && !engine.DoneBy(sv.Service, c.people[0].ID) {
			// who does what: this person does not do the chosen service
			cj["shaded"] = true
			c.notes = append(c.notes, e.t.s("appt.cal.whodoes.not", sv.Name))
			cj["reason"] = Lit(e.t.s("appt.cal.whodoes.not", sv.Name)) // said on a tap there
		}
		if c.params != nil {
			cj["params"] = c.params
		}
		var notes []Component
		for _, n := range c.notes {
			notes = append(notes, Lit(e.noteText(n)))
		}
		if len(notes) > 0 {
			cj["notes"] = notes
		}
		colsJ = append(colsJ, cj)
		for _, sh := range c.shades {
			x := Component{"col": ci, "from": sh.from, "to": sh.to}
			if t := e.shadeText(sh); t != "" {
				x["label"] = Lit(t)
				x["reason"] = Lit(t)
			} else {
				// a tap on closed time says so (tester round 2)
				x["reason"] = Lit(e.t.s("appt.cal.grid.closed_note"))
			}
			shades = append(shades, x)
		}
		for _, b := range c.blocks {
			x := make(Component, 12) // sized, so that it does not grow
			x["col"], x["from"], x["to"], x["title"] = ci, b.from, b.to, Lit(e.clientName(b.b))
			x["time"], x["tone"] = Lit(e.ltr(e.hm(b.b.Start)+"–"+e.hm(b.b.End))), e.toneOf(b.b.ResourceID)
			sub := e.serviceNames(b.b)
			if !c.perPerson && len(c.people) > 1 {
				sub = e.staffName(b.b.ResourceID) + " · " + sub
			}
			if b.b.State != engine.Booked && b.b.State != engine.Confirmed {
				sub += " · " + e.stateWord(b.b.State)
			}
			if b.b.Overlap != "" {
				// why two visits share this time, on the visit itself (B4-L2)
				sub += " · " + e.t.s("appt.cal.two_visits", e.overlapText(b.b.Overlap))
			}
			x["subtitle"] = Lit(sub)
			if b.b.State == engine.Completed {
				x["muted"] = true
			}
			if b.b.ID == s.open {
				x["selected"] = true
			}
			if tk := token(b.b.ID); tk != "" {
				x["key"] = "b" + tk
				// the end can be dragged when the whole visit is drawn
				if e.canResize(b.b) && e.mineOK(b.b) && b.from == m.pos(ci, b.b.Start) &&
					b.to == m.pos(ci, b.b.End.Add(time.Duration(b.b.BufferMin)*time.Minute)) {
					x["resizable"] = true
					resizable = true
				}
			}
			var light []Component
			for _, l := range b.light {
				light = append(light, Component{"from": l[0], "to": l[1]})
			}
			if len(light) > 0 {
				x["light_spans"] = light
			}
			blocks = append(blocks, x)
		}
		// free slots: the engine's starts, on the grid's step, not past
		soon := ceilMinute(e.now)
		taken := map[int]bool{}
		weekday := e.weekday(c.date) + " " + fmt.Sprint(c.date.D) + " "
		for _, p := range c.people {
			person := ".s" + token(p.ID)
			starts := make([]int64, 0, len(free[ci][p.ID]))
			for u := range free[ci][p.ID] {
				starts = append(starts, u)
			}
			slices.Sort(starts)
			for _, u := range starts {
				at := time.Unix(u, 0).UTC()
				pos := m.pos(ci, at)
				if at.Before(soon) || pos < 0 || pos%m.Step != 0 || pos+m.Step > m.Minutes || taken[pos] {
					continue
				}
				taken[pos] = true
				key := "t" + slotStamp(at)
				label := e.t.s("appt.cal.grid.slot", weekday+e.hm(at))
				if c.perPerson || len(c.people) == 1 {
					key += person
					label = e.t.s("appt.cal.grid.slot_with", e.hm(at), p.Name)
				}
				if s.svc != "" {
					key += ".k" + s.svc
				}
				if len(key) > 64 || len(slots) >= 2000 {
					continue
				}
				slots = append(slots, Component{"col": ci, "at": pos, "key": key, "label": Lit(label)})
			}
		}
	}
	for _, mk := range m.Marks {
		marks = append(marks, Component{"at": mk.at, "label": Lit(mk.label)})
	}
	g := Component{"type": "time_grid", "label": Key("appt.cal.title"), "minutes": m.Minutes, "step_min": m.Step,
		"columns": colsJ, "all_day": Key("appt.cal.grid.all_day")}
	if len(marks) > 0 {
		g["marks"] = marks
	}
	if len(shades) > 0 {
		g["shades"] = shades
	}
	if len(blocks) > 0 {
		g["blocks"] = blocks
		g["block_action"] = Component{"action": s.named("calopen"), "label": Key("appt.cal.grid.open")}
		if resizable {
			g["resize_action"] = Component{"action": s.named("calsize"), "label": Key("appt.cal.len.drag")}
		}
	}
	if len(slots) > 0 {
		g["slots"] = slots
		g["slot_action"] = Component{"action": s.named("calpick"), "label": Key("appt.cal.grid.book")}
		// pick anywhere: a drag over free time posts its own length
		g["select_action"] = Component{"action": s.named("calsel"), "label": Key("appt.cal.grid.select")}
	}
	if m.NowCol >= -1 && m.NowAt >= 0 {
		now := Component{"at": m.NowAt, "label": Lit(e.hm(e.now))}
		if m.NowCol >= 0 {
			now["col"] = m.NowCol
		}
		g["now"] = now
	}
	// open near now on today, else at the first booking, else the top
	switch {
	case m.NowAt >= 0:
		g["scroll_to"] = max(0, m.NowAt-60)
	case m.FirstAt >= 0:
		g["scroll_to"] = max(0, m.FirstAt-30)
	}
	return g
}

func (e *env) noteText(n string) string {
	switch n {
	case noteOff:
		return e.t.s("appt.cal.grid.off")
	case noteAway:
		return e.t.s("appt.cal.grid.away")
	case noteClosed:
		return e.t.s("appt.cal.grid.closed_note")
	}
	return n
}

func (e *env) shadeText(s gridShade) string {
	switch s.kind {
	case shadeBreak:
		return e.t.s("appt.cal.grid.break")
	case shadeAway:
		return e.t.s("appt.cal.grid.away")
	case shadeKept:
		return e.t.s("appt.cal.grid.kept", e.typeLabel(s.kept))
	}
	return ""
}

// monthGrid: whole weeks, each day naming its first bookings and counting the
// rest. bounds are the days' starts, as in Store.Month.
func (e *env) monthGrid(s calState, dates []engine.Date, bounds []time.Time, m Month) Component {
	var wd []Component
	for i := 1; i <= 7; i++ {
		wd = append(wd, Key(fmt.Sprintf("appt.cal.wd.%d", i%7)))
	}
	var days []Component
	first := m.First
	for i, d := range dates {
		var lines []Component
		for len(first) > 0 && first[0].Start.Before(bounds[i+1]) {
			b := first[0]
			first = first[1:]
			lines = append(lines, Component{"text": Lit(e.hm(b.Start) + " " + e.clientName(b)), "tone": e.toneOf(b.ResourceID)})
		}
		n := m.Count[i]
		day := Component{"label": Lit(fmt.Sprint(d.D)), "params": calState{mode: calDay, date: d, who: s.who, svc: s.svc}.params()}
		if isoDate(d) == isoDate(e.today()) {
			day["current"] = true
		}
		if d.M != s.date.M {
			day["outside"] = true
		}
		if weekend(d) {
			day["shaded"] = true
		}
		if len(lines) > 0 {
			day["lines"] = lines
		}
		if n > maxMonthLines {
			day["more"] = Lit(e.t.s("appt.cal.grid.more", n-maxMonthLines))
		}
		days = append(days, day)
	}
	return Component{"type": "month_grid", "label": Lit(e.monthName(s.date.M) + " " + fmt.Sprint(s.date.Y)), "weekdays": wd, "days": days}
}

// panel is the side panel of a tapped booking: its details and the actions
// its state allows (the same as the booking page), then Close. Every action
// is marked as started on the calendar (calSticky), so its answer comes back
// to the calendar.
func (e *env) panel(s calState, b Booking) []Component {
	d := e.detail(b)
	out := d.Components
	if n := len(out); n > 0 && out[n-1]["type"] == "button" && strings.HasPrefix(fmt.Sprint(out[n-1]["action"]), "day_") {
		out = out[:n-1] // the booking page's Back (the panel has its round close)
	}
	return stickActions(out)
}

// freeStarts is, per person, the starts at which the engine finds the
// service (svc) or at least one active service (svc "") they can do
// (staff channel, same search as New booking). Unix seconds, so a repeated
// wall-clock hour stays apart.
func (e *env) freeStarts(d engine.Date, cols []Staff, svc string) (map[string]map[int64]bool, error) {
	day, err := e.loadDay(d, "")
	if err != nil {
		return nil, err
	}
	return e.freeStartsIn(e.startSearch(d, layVisits(day.bs)), cols, svc)
}

func layVisits(bs []Booking) engine.Visits {
	as := make([]engine.Appointment, len(bs))
	for i := range bs {
		as[i] = bs[i].Appointment
	}
	return engine.LayVisits(as)
}

func (e *env) startSearch(d engine.Date, vs engine.Visits) *engine.StartSearch {
	from, to := e.bounds(d)
	return engine.NewStartSearch(e.loc, d, vs, from, to, e.policy, e.now)
}

// freeStartsIn is freeStarts on a day already read: the bookings and rules
// are read once for every person and service (debug till 2026-12-21).
func (e *env) freeStartsIn(search *engine.StartSearch, cols []Staff, svc string) (map[string]map[int64]bool, error) {
	out := map[string]map[int64]bool{}
	for _, c := range cols {
		out[c.ID] = map[int64]bool{}
		if !c.Active || c.ProviderMastered || !e.isWho(c) {
			continue // a chair column (orphanLeads) only draws its bookings
		}
		for i, sv := range e.services {
			if !sv.Active || !engine.LedByPerson(sv.Service) || (svc != "" && sv.SKU != svc) {
				continue
			}
			req, ok := e.reqs[i]
			if !ok {
				r, _ := e.request(sv)
				req = engine.NewStartRequest(r)
				if e.reqs == nil {
					e.reqs = map[int]*engine.StartRequest{}
				}
				e.reqs[i] = req
			}
			rs, ok := e.searchResources(c.ID, sv.Service)
			if !ok {
				continue
			}
			if err := search.Add(out[c.ID], c.ID, rs, req); err != nil && !isUserError(err) {
				return nil, err
			}
		}
	}
	return out, nil
}

// slotKey is a tapped slot: t<UTC yyyymmddhhmm>[.s<person>][.k<sku>].
type slotKey struct {
	at     time.Time
	person string
	sku    string
}

func parseSlotKey(k string) (slotKey, bool) {
	parts := strings.Split(k, ".")
	if !strings.HasPrefix(parts[0], "t") {
		return slotKey{}, false
	}
	at, err := time.Parse(rowKeyTime, parts[0][1:])
	if err != nil {
		return slotKey{}, false
	}
	out := slotKey{at: at.UTC()}
	for _, p := range parts[1:] {
		switch {
		case strings.HasPrefix(p, "s") && len(p) > 1:
			out.person = untoken(p[1:])
		case strings.HasPrefix(p, "k") && len(p) > 1:
			out.sku = p[1:]
		default:
			return slotKey{}, false
		}
	}
	return out, true
}

// calPick answers a tapped free slot: New booking with the person, date,
// time (and the service, when the slots were for one) filled in. The slot is
// searched again: taken, forged or off-grid keys are refused plainly.
func (e *env) calPick(a Ask, s calState) (*Document, error) { return e.calPickLen(a, s, 0) }

// calSelect answers a drag over free time (select_action): the start slot
// and the dragged length in minutes, a whole number of grid steps. New
// booking opens with that length; save checks it again (resize rules).
func (e *env) calSelect(a Ask, s calState) (*Document, error) {
	step := e.policy.SlotStepMin
	if step <= 0 {
		step = engine.DefaultPolicy().SlotStepMin
	}
	n, err := formLength(a.Form)
	if err != nil || n <= 0 || n%step != 0 {
		return e.calDocument(s, notice("warn", Key("appt.cal.grid.not_on_grid")))
	}
	return e.calPickLen(a, s, n)
}

func (e *env) calPickLen(a Ask, s calState, length int) (*Document, error) {
	bad := func(lead Component) (*Document, error) { return e.calDocument(s, lead) }
	k, ok := parseSlotKey(a.Row)
	step := e.policy.SlotStepMin
	if step <= 0 {
		step = engine.DefaultPolicy().SlotStepMin
	}
	if !ok || k.at.Before(ceilMinute(e.now)) || k.at.In(e.loc).Minute()%step != 0 {
		return bad(notice("warn", Key("appt.cal.grid.not_on_grid")))
	}
	s.date = e.date(k.at)
	if k.sku != "" {
		if _, ok := e.serviceBySKU(k.sku); !ok {
			return bad(notice("warn", Key("appt.cal.grid.not_on_grid")))
		}
		s.svc = k.sku
	}
	from, to := e.bounds(s.date)
	bs, err := e.deps.Store.Bookings(from, to)
	if err != nil {
		return nil, err
	}
	cols, msg := e.people(&s, inUse(bs))
	if msg != nil {
		return e.calDocument(s, *msg)
	}
	if k.person != "" {
		var only []Staff
		for _, c := range cols {
			if c.ID == k.person {
				only = append(only, c)
			}
		}
		if len(only) == 0 {
			if e.mineOnly {
				return bad(e.errNotice(errNotYours))
			}
			return bad(notice("warn", Key("appt.cal.grid.not_on_grid")))
		}
		cols = only
	}
	free, err := e.freeStarts(s.date, cols, s.svc)
	if err != nil {
		return nil, err
	}
	for _, c := range cols {
		if free[c.ID][k.at.Unix()] {
			e.fromCal = true
			f := bookingForm{submit: "findat_" + k.at.Format(rowKeyTime), date: s.date, staffID: c.ID, at: k.at, sku: s.svc, length: length}
			return e.newBookingWith(f)
		}
	}
	return bad(notice("warn", e.t.lit("appt.cal.grid.taken", e.hm(k.at))))
}

// calOpen answers a tapped block: the calendar with the booking's panel.
func (e *env) calOpen(a Ask, s calState) (*Document, error) {
	if !strings.HasPrefix(a.Row, "b") {
		return e.calDocument(s, e.errNotice(engine.ErrInvalid))
	}
	b, ok, err := e.load1(a.Row[1:])
	if err != nil {
		return nil, err
	}
	if !ok {
		return e.calDocument(s, e.errNotice(errGone))
	}
	if !e.mineOK(b) {
		return e.calDocument(s, e.errNotice(errNotYours))
	}
	if s.mode == calMonth {
		s.mode = calDay
	}
	if e.date(b.Start) != s.date && s.mode == calDay {
		s.date = e.date(b.Start)
	}
	s.open = b.ID
	return e.calDocument(s)
}

// calNew answers +: New booking for the shown day and person.
func (e *env) calNew(rest string) (*Document, error) {
	d, who, _ := strings.Cut(rest, "_")
	date, ok := parseCompactDate(d)
	if !ok || before(date, e.today()) {
		date = e.today()
	}
	e.fromCal = true
	f := bookingForm{submit: "find", date: date}
	if w := parseWho(who); w != "all" && w != "me" {
		f.staffID = w
	} else if w == "me" && e.me != nil {
		f.staffID = e.me.ID
	}
	return e.newBookingWith(f)
}

// stickPrefix marks an action as started on the calendar: its answer comes
// back to the calendar, and so do the next steps (calSticky).
const stickPrefix = "k_"

// stickActions prefixes every action of cs (buttons, forms, an empty state's
// action, a table's row action) with stickPrefix, when it still fits.
func stickActions(cs []Component) []Component {
	stick := func(v any) any {
		s, ok := v.(string)
		if !ok || strings.HasPrefix(s, stickPrefix) || strings.HasPrefix(s, "cal") || strings.HasPrefix(s, "findat_") || s == "createcal" || len(s)+len(stickPrefix) > 64 {
			return v
		}
		return stickPrefix + s
	}
	for _, c := range cs {
		switch c["type"] {
		case "button", "form":
			c["action"] = stick(c["action"])
		case "empty_state":
			if a, ok := c["action"].(Component); ok {
				a["action"] = stick(a["action"])
			}
		case "table":
			if ra, ok := c["row_action"].(Component); ok {
				ra["action"] = stick(ra["action"])
			}
		case "actions":
			for _, it := range c["items"].([]Component) {
				it["action"] = stick(it["action"])
			}
			if m, ok := c["menu"].(Component); ok {
				for _, it := range m["items"].([]Component) {
					it["action"] = stick(it["action"])
				}
			}
		}
	}
	return cs
}

// isCalendar reports whether d is a calendar screen (its actions carry the
// calendar state already).
func isCalendar(d *Document) bool {
	for _, c := range d.Components {
		if c["type"] == "time_grid" || c["type"] == "month_grid" {
			return true
		}
	}
	return false
}
