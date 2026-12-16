package calendar

import (
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/universaltill/ut-plugin-page-appointments/src/engine"
	"github.com/universaltill/ut-plugin-page-appointments/src/labels"
)

// Errors of the calendar layer (wire codes map to appt.cal.err.<code>).
var (
	errActorRequired = errors.New("actor_required")
	errSlotTaken     = errors.New("slot_taken")
	errDatePast      = errors.New("date_past")
	errTimeInvalid   = errors.New("time_invalid")
	errProviderMove  = errors.New("provider_move")
	errNoStaff       = errors.New("no_staff")
	errTypeUnknown   = errors.New("type_unknown")
	// errServiceNoPerson: a service stored in an older shape needs a place
	// but no person, so no time can ever be found (engine.LedByPerson).
	errServiceNoPerson = errors.New("service_no_person")
)

const (
	dateChoices = 14  // days offered in the date select
	maxOptions  = 100 // select option limit of the view format
)

// bookingForm is one screen of the create or move flow.
type bookingForm struct {
	submit   string // action name that posts it
	two      bool   // second step: shows the time select
	moveID   string // set for a move: name and service are fixed
	staffID  string
	sku      string
	date     engine.Date
	name     string
	override bool // draw the manager override fields
	slots    []engine.VisitSlot
	showAll  bool
	typ      string // appointment type code ("" none)
	// moveLead is the lead of the booking being moved: offered even when it
	// is no longer "who" (a 0.4 chair in a shop that has since added a
	// person), so its bookings still move (review M1).
	moveLead string
}

func (e *env) bookableStaff() []Staff {
	var out []Staff
	for _, s := range e.staff {
		if s.Active && !s.ProviderMastered {
			out = append(out, s)
		}
	}
	return out
}

// isWho is the "who serves" rule of every Staff picker (New booking, move,
// queue, waiting list; hand test 2026-12-16): a person (practitioner, or the
// 0.4 kind staff) serves. A chair is a place, like a room or equipment, and
// an engine-v2 search adds it to the visit; it is never "who". The one
// exception keeps a 0.4 shop working: a shop with no person at all
// modelled its chairs as what is booked, so there a chair is still "who"
// (for 0.4 services: a v2 service must name a person, engine.LedByPerson).
// A booking already led by a chair still moves on that chair (moveLead).
func (e *env) isWho(s Staff) bool {
	if engine.IsPerson(s.Kind) {
		return true
	}
	return s.Kind == engine.ResourceChair && !e.hasPerson()
}

// hasPerson reports whether the shop has any own person, active or not (a
// shop whose people are all off today must not start serving on chairs).
func (e *env) hasPerson() bool {
	for _, s := range e.staff {
		if !s.ProviderMastered && engine.IsPerson(s.Kind) {
			return true
		}
	}
	return false
}

// leadStaff are the resources a booking can be made with (isWho).
func (e *env) leadStaff() []Staff {
	var out []Staff
	for _, s := range e.bookableStaff() {
		if e.isWho(s) {
			out = append(out, s)
		}
	}
	return out
}

// isV2 reports whether a service books an engine-v2 visit (own segments or
// several resource kinds). Any other service books a 0.4 row, as before.
func isV2(s engine.Service) bool { return len(s.Segments) > 0 || len(s.Requires) > 0 }

func (e *env) canOverride() bool { return e.policy.AllowDoubleBooking && e.op.IsManager() }

func (e *env) dateOptions(sel engine.Date) []Component {
	var out []Component
	start := e.today()
	seen := false
	for i := 0; i < dateChoices; i++ {
		d := addDays(start, i)
		if isoDate(d) == isoDate(sel) {
			seen = true
		}
		out = append(out, option(isoDate(d), Lit(e.dateLabel(d))))
	}
	if !seen {
		out = append(out, option(isoDate(sel), Lit(e.dateLabel(sel))))
	}
	return out
}

// slotValue is a time option's value: the start, and for a visit that holds
// more than its lead resource the other resources ("<RFC3339>|rm1,eq2"). The
// post is never trusted: place() looks the value up in a fresh search.
func slotValue(v engine.VisitSlot) string {
	val := v.Start.UTC().Format(time.RFC3339)
	var others []string
	seen := map[string]bool{v.Holds[0].ResourceID: true}
	for _, h := range v.Holds {
		if !seen[h.ResourceID] {
			seen[h.ResourceID] = true
			others = append(others, h.ResourceID)
		}
	}
	if len(others) > 0 {
		val += "|" + strings.Join(others, ",")
	}
	return val
}

// slotOptions shows wall-clock times; on a clock-change day two slots can read
// the same, and then the zone abbreviation tells them apart. A visit that
// takes a room shows the room, a processing gap shows when the person served
// waits (the practitioner is free), a protected time is marked.
func (e *env) slotOptions(slots []engine.VisitSlot) ([]Component, bool) {
	count := map[string]int{} // distinct instants per wall-clock label
	seenAt := map[time.Time]bool{}
	for _, s := range slots {
		if !seenAt[s.Start] {
			seenAt[s.Start] = true
			count[e.hm(s.Start)]++
		}
	}
	cut := false
	if len(slots) > maxOptions {
		slots, cut = slots[:maxOptions], true
	}
	out := make([]Component, len(slots))
	for i, s := range slots {
		label := e.hm(s.Start)
		if count[label] > 1 {
			zone, _ := s.Start.In(e.loc).Zone()
			label += " " + zone
		}
		seen := map[string]bool{s.Holds[0].ResourceID: true}
		for _, h := range s.Holds {
			if !seen[h.ResourceID] {
				seen[h.ResourceID] = true
				label += " · " + e.staffName(h.ResourceID)
			}
		}
		for _, g := range engine.ProcessingSpans(engine.Appointment{Holds: s.Holds}) {
			label += " · " + e.t.s("appt.cal.slot_gap", e.hm(g[0])+"-"+e.hm(g[1]))
		}
		if s.Protected {
			label += " (" + e.t.s("appt.cal.slot_protected", e.typeLabel(s.ProtectedType)) + ")"
		}
		out[i] = option(slotValue(s), Lit(label))
	}
	return out, cut
}

func (e *env) form(f bookingForm) []Component {
	var out []Component
	staffOpts := make([]Component, 0, len(e.staff))
	listed := false
	for _, s := range e.leadStaff() {
		staffOpts = append(staffOpts, option(s.ID, Lit(s.Name)))
		listed = listed || s.ID == f.moveLead
	}
	if f.moveLead != "" && !listed {
		if s, ok := e.staffByID(f.moveLead); ok && s.Active && !s.ProviderMastered {
			staffOpts = append(staffOpts, option(s.ID, Lit(s.Name)))
		}
	}
	var fields []Component
	fields = append(fields, field("staff", e.word(labels.Practitioner), "select", true, nonEmpty(f.staffID, staffOpts), staffOpts))
	if f.moveID == "" {
		svcOpts := e.activeServiceOptions()
		fields = append(fields, field("service", e.word(labels.Service), "select", true, nonEmpty(f.sku, svcOpts), svcOpts))
	}
	fields = append(fields, field("date", Key("appt.cal.date"), "select", true, isoDate(f.date), e.dateOptions(f.date)))
	if f.moveID == "" {
		fields = append(fields, field("first_name", Key("appt.cal.first_name_only"), "text", true, f.name, nil))
		if opts := e.typeOptions(); len(opts) > 0 {
			fields = append(fields, field("type", Key("appt.cal.type"), "select", false, nonEmpty(f.typ, opts), opts))
		}
	}
	submit := Key("appt.cal.find_times")
	if f.two {
		opts, cut := e.slotOptions(f.slots)
		if len(opts) > 0 {
			fields = append(fields, field("time", Key("appt.cal.time"), "select", !f.override, nil, opts))
		}
		if cut {
			out = append(out, notice("info", e.t.lit("appt.cal.times_cut", maxOptions)))
		}
		for _, s := range f.slots {
			if s.Protected {
				fields = append(fields, field("protected_reason", Key("appt.cal.protected_reason"), "text", false, nil, nil))
				break
			}
		}
		if f.override {
			out = append(out, para(Key("appt.cal.override_hint")))
			fields = append(fields,
				field("override", Key("appt.cal.override_toggle"), "toggle", false, false, nil),
				field("override_time", Key("appt.cal.override_time"), "text", false, nil, nil),
				field("override_reason", Key("appt.cal.override_reason"), "text", false, nil, nil))
		}
		submit = Key("appt.cal.book")
		if f.moveID != "" {
			submit = Key("appt.cal.move_here")
		}
	}
	out = append(out, form(f.submit, submit, fields...),
		button("day_"+compactDate(f.date), Key("appt.cal.back"), "secondary"))
	return out
}

func nonEmpty(v string, opts []Component) any {
	for _, o := range opts {
		if o["value"] == v {
			return v
		}
	}
	return nil
}

// newBooking draws the first screen of the create flow.
func (e *env) newBooking(date engine.Date, lead ...Component) (*Document, error) {
	return e.newBookingWith(bookingForm{submit: "find", date: date}, lead...)
}

// newBookingWith is the same screen with what the operator already typed put
// back, so a refusal never costs them their entries.
func (e *env) newBookingWith(f bookingForm, lead ...Component) (*Document, error) {
	date := f.date
	if len(e.leadStaff()) == 0 || len(e.activeServiceOptions()) == 0 {
		return e.dayDocument(date, e.errNotice(errNoStaff))
	}
	doc := &Document{Version: 1, Title: Key("appt.cal.new_booking")}
	doc.Components = append(doc.Components, lead...)
	doc.Components = append(doc.Components, heading(Key("appt.cal.new_booking")))
	doc.Components = append(doc.Components, e.form(f)...)
	return doc, nil
}

// request builds the engine request and the one line of a service. A 0.4
// service gives a 0.4 line (no segments); an engine-v2 service snapshots its
// timing on the line (engine.ServiceSegments: own segments, else the
// duration and buffer).
func (e *env) request(svc ServiceInfo) (engine.Request, engine.Line) {
	l := engine.Line{SKU: svc.SKU, Name: svc.Name, Qty: 1, Amount: svc.Price,
		DurationMin: svc.DurationMin, BufferMin: svc.BufferMin}
	if isV2(svc.Service) {
		if segs, err := engine.ServiceSegments(svc.Service); err == nil {
			end, buf := engine.VisitShape(time.Time{}, segs)
			l.Segments, l.DurationMin, l.BufferMin = segs, int(end.Sub(time.Time{})/time.Minute), buf
		}
	}
	return engine.Request{Services: []engine.Service{svc.Service}, Lines: []engine.Line{l}}, l
}

// searchResources is what a visit with staffID may use: that person alone
// for a 0.4 service (exactly as 0.4), or that person plus every bookable
// room, chair or piece of equipment for an engine-v2 service (never another
// person: the operator chose who).
func (e *env) searchResources(staffID string, svc engine.Service) ([]engine.Resource, bool) {
	s, ok := e.staffByID(staffID)
	if !ok {
		return nil, false
	}
	out := []engine.Resource{s.Resource}
	if !isV2(svc) {
		return out, true
	}
	for _, o := range e.bookableStaff() {
		if o.ID != s.ID && o.Kind != engine.ResourcePractitioner && o.Kind != engine.ResourceStaff {
			out = append(out, o.Resource)
		}
	}
	return out, true
}

// slotRules is the staff channel's view of the protected blocks of a date
// for the asked type.
func (e *env) slotRules(date engine.Date, typ string) (engine.SlotRules, error) {
	from, to := e.bounds(date)
	blocks, err := e.protectedBlocks(from, to.Add(24*time.Hour))
	return engine.SlotRules{Channel: engine.ChannelStaff, Type: typ, Blocks: blocks}, err
}

// freeSlots lists the bookable visits with one staff member on a date
// (engine.VisitAvailability), ignoring the row a move replaces.
func (e *env) freeSlots(staffID string, req engine.Request, date engine.Date, ignore, typ string) ([]engine.VisitSlot, error) {
	rs, ok := e.searchResources(staffID, req.Services[0])
	if !ok {
		return nil, engine.ErrInvalid
	}
	from, to := e.bounds(date)
	bs, err := e.deps.Store.Bookings(from, to)
	if err != nil {
		return nil, err
	}
	var existing []engine.Appointment
	for _, b := range bs {
		if b.ID != ignore {
			existing = append(existing, b.Appointment)
		}
	}
	rules, err := e.slotRules(date, typ)
	if err != nil {
		return nil, err
	}
	all, err := engine.VisitAvailability(e.loc, date, rs, req, existing, ignore, rules, e.policy, e.now)
	if err != nil {
		return nil, err
	}
	// Only the chosen person leads (VisitAvailability may lead with any
	// candidate of the first requirement).
	out := all[:0]
	for _, v := range all {
		if v.Holds[0].ResourceID == staffID {
			out = append(out, v)
		}
	}
	return out, nil
}

// typeOptions lists the shop's appointment types ("" first), none when the
// store keeps no types.
func (e *env) typeOptions() []Component {
	r, ok := e.deps.Store.(SlotRuler)
	if !ok {
		return nil
	}
	ts, err := r.AppointmentTypes()
	if err != nil || len(ts) == 0 {
		return nil
	}
	out := []Component{option("", Key("appt.cal.type_none"))}
	for _, t := range ts {
		out = append(out, option(t.Code, Lit(e.typeLabel(t.Code))))
	}
	return out
}

func (e *env) findType(code string) (*engine.AppointmentType, error) {
	if code == "" {
		return nil, nil
	}
	if r, ok := e.deps.Store.(SlotRuler); ok {
		ts, err := r.AppointmentTypes()
		if err != nil {
			return nil, err
		}
		for i := range ts {
			if ts[i].Code == code {
				return &ts[i], nil
			}
		}
	}
	return nil, errTypeUnknown
}

type picked struct {
	staff   Staff
	svc     ServiceInfo
	date    engine.Date
	name    string
	typ     string
	moveOld *Booking
}

// pick reads and validates the fields both steps share. moveID is the booking
// being moved, or "".
func (e *env) pick(a Ask, moveID string) (picked, error) {
	var p picked
	var err error
	if moveID != "" {
		old, ok, err := e.deps.Store.Booking(moveID)
		if err != nil {
			return p, err
		}
		if !ok {
			return p, errGone
		}
		if old.Source != "own" {
			return p, errProviderMove
		}
		if len(old.Lines) != 1 {
			return p, engine.ErrInvalid
		}
		p.moveOld = &old
		svc, ok := e.serviceBySKU(old.Lines[0].SKU)
		if !ok {
			return p, engine.ErrInactiveService
		}
		p.svc, p.name, p.typ = svc, old.FirstName, old.Type
	} else {
		if p.name, err = CleanName(formStr(a.Form, "first_name"), false); err != nil {
			return p, err
		}
		svc, ok := e.serviceBySKU(formStr(a.Form, "service"))
		if !ok {
			return p, engine.ErrInvalid
		}
		if !svc.Active {
			return p, engine.ErrInactiveService
		}
		if !engine.LedByPerson(svc.Service) {
			return p, errServiceNoPerson
		}
		t, err := e.findType(formStr(a.Form, "type"))
		if err != nil {
			return p, err
		}
		if t != nil {
			p.typ = t.Code
			svc.Service = engine.TypedService(svc.Service, *t)
		}
		p.svc = svc
	}
	s, ok := e.staffByID(formStr(a.Form, "staff"))
	keep := p.moveOld != nil && s.ID == p.moveOld.ResourceID // review M1
	if !ok || !s.Active || s.ProviderMastered || (!e.isWho(s) && !keep) {
		return p, engine.ErrResourceNotEligible
	}
	p.staff = s
	d, ok := parseISODate(formStr(a.Form, "date"))
	if !ok {
		return p, engine.ErrInvalid
	}
	if before(d, e.today()) {
		return p, errDatePast
	}
	p.date = d
	return p, nil
}

func (p picked) formFor(submit string, moveID string) bookingForm {
	f := bookingForm{submit: submit, moveID: moveID, staffID: p.staff.ID, sku: p.svc.SKU, date: p.date, name: p.name, typ: p.typ}
	if p.moveOld != nil {
		f.moveLead = p.moveOld.ResourceID
	}
	return f
}

// findTimes is the first step: it validates the choice and shows the free
// times, or says there are none.
func (e *env) findTimes(a Ask, moveID string) (*Document, error) {
	date := e.dateOrToday(a)
	p, err := e.pick(a, moveID)
	if err != nil {
		return e.stepOneError(a, moveID, date, err)
	}
	slots, err := e.freeSlots(p.staff.ID, mustReq(e, p), p.date, moveID, p.typ)
	if err != nil {
		return e.stepOneError(a, moveID, p.date, err)
	}
	if len(slots) == 0 && !e.canOverride() {
		return e.stepOne(a, moveID, p.date, notice("warn", e.t.lit("appt.cal.no_times", p.staff.Name, e.dateLabel(p.date))))
	}
	f := p.formFor(createAction(moveID), moveID)
	f.two, f.slots, f.override = true, slots, e.canOverride()
	return e.formDoc(moveID, p, f, notice("info", e.t.lit("appt.cal.times_for", p.staff.Name, e.dateLabel(p.date), len(slots))))
}

func createAction(moveID string) string {
	if moveID != "" {
		return "domove_" + token(moveID)
	}
	return "create"
}

func mustReq(e *env, p picked) engine.Request {
	r, _ := e.requestFor(p)
	return r
}

// requestFor is request, except that a move keeps the booked duration and
// buffer: the offered slots must fit what is stored, not the service's
// current length (a duration edit since the booking would offer a slot the
// conflict check then refuses).
func (e *env) requestFor(p picked) (engine.Request, engine.Line) {
	svc := p.svc
	if p.moveOld != nil && len(p.moveOld.Lines) > 0 {
		var dur int
		for _, l := range p.moveOld.Lines {
			dur += l.DurationMin
		}
		svc.DurationMin = dur
		svc.BufferMin = p.moveOld.BufferMin
		// an engine-v2 visit keeps its booked timing too
		svc.Segments = nil
		if len(p.moveOld.Lines) == 1 && len(p.moveOld.Lines[0].Segments) > 0 {
			svc.Segments = p.moveOld.Lines[0].Segments
		}
		if len(p.moveOld.Holds) == 0 {
			svc.Segments, svc.Requires = nil, nil // a 0.4 row moves as a 0.4 row
		}
	}
	return e.request(svc)
}

func (e *env) formDoc(moveID string, p picked, f bookingForm, lead ...Component) (*Document, error) {
	title := Key("appt.cal.new_booking")
	if moveID != "" {
		title = Key("appt.cal.move")
	}
	doc := &Document{Version: 1, Title: title}
	doc.Components = append(doc.Components, lead...)
	if moveID != "" && p.moveOld != nil {
		doc.Components = append(doc.Components, heading(e.t.lit("appt.cal.moving", e.clientName(*p.moveOld), e.span(*p.moveOld))))
	} else {
		doc.Components = append(doc.Components, heading(title))
	}
	doc.Components = append(doc.Components, e.form(f)...)
	return doc, nil
}

func (e *env) stepOne(a Ask, moveID string, date engine.Date, lead ...Component) (*Document, error) {
	if moveID == "" {
		return e.newBookingWith(bookingForm{submit: "find", date: date, staffID: formStr(a.Form, "staff"),
			sku: formStr(a.Form, "service"), name: formStr(a.Form, "first_name"), typ: formStr(a.Form, "type")}, lead...)
	}
	return e.moveStart(moveID, date, lead...)
}

func (e *env) stepOneError(a Ask, moveID string, date engine.Date, err error) (*Document, error) {
	if !isUserError(err) {
		return nil, err
	}
	return e.stepOne(a, moveID, date, e.errNotice(err))
}

func (e *env) dateOrToday(a Ask) engine.Date {
	if d, ok := parseISODate(formStr(a.Form, "date")); ok && !before(d, e.today()) {
		return d
	}
	return e.today()
}

// moveStart draws the first screen of a move: pick another staff member or day.
func (e *env) moveStart(id string, date engine.Date, lead ...Component) (*Document, error) {
	old, ok, err := e.deps.Store.Booking(id)
	if err != nil {
		return nil, err
	}
	if !ok {
		return e.dayDocument(date, e.errNotice(errGone))
	}
	if old.Source != "own" {
		return e.dayDocument(e.date(old.Start), e.errNotice(errProviderMove))
	}
	p := picked{moveOld: &old, name: old.FirstName}
	f := bookingForm{submit: "findmove_" + token(id), moveID: id, staffID: old.ResourceID, date: e.date(old.Start), moveLead: old.ResourceID}
	if before(f.date, e.today()) {
		f.date = e.today()
	}
	return e.formDoc(id, p, f, lead...)
}

// pickSlot finds the posted time option in a fresh search: same start and
// the same other resources. ok false: the time is gone (taken, or forged).
func pickSlot(slots []engine.VisitSlot, value string) (engine.VisitSlot, bool) {
	for _, v := range slots {
		if slotValue(v) == value {
			return v, true
		}
	}
	return engine.VisitSlot{}, false
}

// overridePlan is the visit placed at a time the search did not offer (a
// manager's double booking with a reason, or a time taken since): the lead
// plus the resources the post named, else the lowest-id resource of each
// other requirement, whether free or not (CheckConflict names the clash).
func (e *env) overridePlan(p picked, req engine.Request, start time.Time, posted string) []engine.Hold {
	if !isV2(p.svc.Service) {
		return nil
	}
	rs, _ := e.searchResources(p.staff.ID, p.svc.Service)
	plan := []engine.Resource{rs[0]}
	segs := req.Lines[0].Segments
	if len(segs) == 0 {
		segs, _ = engine.ServiceSegments(p.svc.Service)
	}
	if i := strings.IndexByte(posted, '|'); i >= 0 {
		named := map[string]bool{}
		for _, id := range strings.Split(posted[i+1:], ",") {
			named[id] = true
		}
		for _, r := range rs[1:] {
			if named[r.ID] {
				plan = append(plan, r)
			}
		}
		if len(plan) == len(named)+1 {
			return engine.PlanHolds(start, segs, plan)
		}
		plan = plan[:1]
	}
	for _, q := range p.svc.Requires {
		k := q.Kind
		if k == engine.ResourceStaff {
			k = engine.ResourcePractitioner
		}
		if k == engine.ResourcePractitioner {
			continue
		}
		var ids []string
		for _, r := range rs[1:] {
			if r.Kind == k {
				ids = append(ids, r.ID)
			}
		}
		sort.Strings(ids)
		for _, r := range rs[1:] {
			if len(ids) > 0 && r.ID == ids[0] {
				plan = append(plan, r)
			}
		}
	}
	return engine.PlanHolds(start, segs, plan)
}

// place writes a booking (moveID == "") or the replacement row of a move.
func (e *env) place(a Ask, moveID string) (*Document, error) {
	date := e.dateOrToday(a)
	p, err := e.pick(a, moveID)
	if err != nil {
		return e.stepOneError(a, moveID, date, err)
	}
	req, line := e.requestFor(p)
	override := formBool(a.Form, "override")
	actor := e.op.ActorID()
	if override && !e.canOverride() {
		return e.retry(a, moveID, p, e.errNotice(engine.ErrOverrideNotAllowed))
	}
	if override && actor == "" {
		return e.retry(a, moveID, p, e.errNotice(errActorRequired))
	}
	var start time.Time
	if override && formStr(a.Form, "override_time") != "" {
		start, err = e.localTime(p.date, formStr(a.Form, "override_time"))
	} else {
		v := formStr(a.Form, "time")
		ts := v
		if i := strings.IndexByte(v, '|'); i >= 0 {
			ts = v[:i]
		}
		start, err = time.Parse(time.RFC3339, ts)
		start = start.UTC()
		if err != nil {
			err = errTimeInvalid
		}
	}
	if err == nil && start.Before(ceilMinute(e.now)) {
		err = errTimeInvalid
	}
	if err != nil {
		return e.retry(a, moveID, p, e.errNotice(err))
	}
	// The posted option must be in a fresh search (checked after the
	// conflict check, so a clash is named first, as in 0.4).
	var slot engine.VisitSlot
	found := false
	if !override {
		slots, err := e.freeSlots(p.staff.ID, req, p.date, moveID, p.typ)
		if err != nil {
			return e.retry(a, moveID, p, e.errNotice(err))
		}
		slot, found = pickSlot(slots, formStr(a.Form, "time"))
	}
	cand := engine.Appointment{
		ID: e.deps.IDs(), OriginTillID: e.shop.OriginTill, Source: "own", ResourceID: p.staff.ID,
		Start: start, End: start.Add(time.Duration(line.DurationMin) * time.Minute),
		BufferMin: line.BufferMin, State: engine.Booked, Lines: []engine.Line{line}, CreatedAt: e.now,
	}
	if p.moveOld != nil {
		if cand, err = engine.Supersede(p.moveOld.Appointment, start, p.staff.ID, cand.ID, e.deps.IDs); err != nil {
			return e.dayDocument(e.date(p.moveOld.Start), e.errNotice(err))
		}
	}
	if isV2(req.Services[0]) && (p.moveOld == nil || len(p.moveOld.Holds) > 0) {
		// The visit holds what the search planned (or, for a manager's
		// placed double booking, the default plan); the service end and
		// trailing buffer follow the plan.
		if found {
			cand.Holds = slot.Holds
		} else {
			pp := p
			pp.svc.Service = req.Services[0]
			cand.Holds = e.overridePlan(pp, req, start, formStr(a.Form, "time"))
		}
		cand.End, cand.BufferMin = engine.VisitShape(start, cand.Lines[0].Segments)
	}
	from, to := e.bounds(e.date(start))
	to = to.Add(24 * time.Hour) // a late service can run past midnight
	around, err := e.deps.Store.Bookings(from.Add(-24*time.Hour), to)
	if err != nil {
		return nil, err
	}
	var ov *engine.Override
	if override {
		ov = &engine.Override{ByManager: e.op.IsManager(), Reason: formStr(a.Form, "override_reason"), ActorUserID: actor}
	}
	res, err := engine.CheckConflict(cand, engineAppts(around), e.policy, ov, clockAt{e.now}, e.deps.IDs)
	if err != nil {
		return e.conflictDoc(a, moveID, p, res, around, err)
	}
	if !override && !found {
		return e.retry(a, moveID, p, e.errNotice(errSlotTaken))
	}
	// A protected time (ut-docs#8342): the block's own type books it; any
	// other booking needs a reason, recorded with the actor.
	rules, err := e.slotRules(e.date(start), p.typ)
	if err != nil {
		return nil, err
	}
	var pov *engine.Override
	if r := strings.TrimSpace(formStr(a.Form, "protected_reason")); r != "" {
		pov = &engine.Override{Reason: r, ActorUserID: actor}
	}
	pevs, err := engine.CheckSlotRules(cand, rules, e.now, pov, clockAt{e.now}, e.deps.IDs)
	switch {
	case errors.Is(err, engine.ErrProtectedSlot):
		typ, _ := e.lockedType(rules, cand)
		return e.retry(a, moveID, p, notice("warn", e.t.lit("appt.cal.protected_need_reason", e.typeLabel(typ))))
	case errors.Is(err, engine.ErrInvalid) && pov != nil && actor == "":
		return e.retry(a, moveID, p, e.errNotice(errActorRequired))
	case err != nil:
		return e.retry(a, moveID, p, e.errNotice(err))
	}
	ev := engine.Event{ID: e.deps.IDs(), AppointmentID: cand.ID, ActorUserID: actor, At: e.now,
		Kind: engine.KindStateChange, ToState: cand.State}
	events := append(append(res.Events, pevs...), ev)
	ch := Change{Insert: &Booking{Appointment: cand, FirstName: p.name, Type: p.typ}, Events: events}
	if p.moveOld != nil {
		ch.Superseded = p.moveOld.ID
	}
	if err := e.deps.Store.Commit(ch); err != nil {
		if errors.Is(err, engine.ErrConflict) { // another event took the slot since the check
			return e.retry(a, moveID, p, e.errNotice(errSlotTaken))
		}
		return nil, err
	}
	msg := "appt.cal.booked"
	if p.moveOld != nil {
		msg = "appt.cal.moved"
	}
	return e.dayDocument(e.date(start), notice("info", e.t.lit(msg, e.clientName(Booking{FirstName: p.name}), p.staff.Name, e.hm(start))))
}

// lockedType names the type of the first block still locked for cand.
func (e *env) lockedType(rules engine.SlotRules, cand engine.Appointment) (string, bool) {
	for _, b := range rules.Blocks {
		if b.Type == rules.Type || !e.now.Before(unlockAt(b)) {
			continue
		}
		for _, h := range engine.HoldsOf(cand) {
			if h.Segment != engine.SegmentBuffer && h.ResourceID == b.ResourceID && h.Start.Before(b.End) && b.Start.Before(h.End) {
				return b.Type, true
			}
		}
	}
	return "", false
}

// localTime reads "HH:MM" as shop wall-clock time on a date. A time the clock
// skips (the spring-forward hour) is refused; a repeated time (autumn) takes
// its first occurrence.
func (e *env) localTime(d engine.Date, s string) (time.Time, error) {
	t, err := time.Parse("15:04", strings.TrimSpace(s))
	if err != nil {
		return time.Time{}, errTimeInvalid
	}
	l := time.Date(d.Y, d.M, d.D, t.Hour(), t.Minute(), 0, 0, e.loc)
	if l.Hour() != t.Hour() || l.Minute() != t.Minute() {
		return time.Time{}, errTimeInvalid
	}
	return l.UTC(), nil
}

// retry shows the time step again with a notice, keeping what was chosen.
func (e *env) retry(a Ask, moveID string, p picked, lead ...Component) (*Document, error) {
	slots, err := e.freeSlots(p.staff.ID, mustReq(e, p), p.date, moveID, p.typ)
	if err != nil {
		return e.stepOneError(a, moveID, p.date, err)
	}
	f := p.formFor(createAction(moveID), moveID)
	f.two, f.slots, f.override = true, slots, e.canOverride()
	return e.formDoc(moveID, p, f, lead...)
}

// conflictDoc answers a refused write: the overlap is named and, for a
// manager where the shop allows double booking, the override fields are shown
// (a reason is mandatory and the actor is recorded).
func (e *env) conflictDoc(a Ask, moveID string, p picked, res engine.WriteResult, around []Booking, err error) (*Document, error) {
	switch {
	case errors.Is(err, engine.ErrConflict), errors.Is(err, engine.ErrOverrideNotAllowed):
		lead := []Component{notice("error", e.t.lit("appt.cal.overlap", e.overlapNames(res.ConflictingIDs, around)))}
		lead = append(lead, e.reasonNotices(res.Reasons)...)
		if errors.Is(err, engine.ErrOverrideNotAllowed) {
			lead = append(lead, e.errNotice(err))
		}
		return e.retry(a, moveID, p, lead...)
	case isUserError(err):
		lead := []Component{e.errNotice(err)}
		if len(res.ConflictingIDs) > 0 {
			lead = append([]Component{notice("error", e.t.lit("appt.cal.overlap", e.overlapNames(res.ConflictingIDs, around)))}, lead...)
		}
		return e.retry(a, moveID, p, lead...)
	}
	return nil, err
}

// reasonKeys are the clash reasons (engine.WriteResult.Reasons) the operator
// is told about: which kind of thing is taken. A 0.4 "conflict" says no more
// than the overlap line already does.
var reasonKeys = map[string]string{
	"practitioner_busy": "appt.cal.reason.practitioner_busy",
	"room_busy":         "appt.cal.reason.room_busy",
	"chair_busy":        "appt.cal.reason.chair_busy",
	"equipment_busy":    "appt.cal.reason.equipment_busy",
}

// reasonNotices says why a write was refused, one line per kind taken (the
// person may be free while the room is not: hand test 2026-12-16).
func (e *env) reasonNotices(reasons []string) []Component {
	var out []Component
	for _, r := range reasons {
		if k, ok := reasonKeys[r]; ok {
			out = append(out, notice("error", e.t.lit(k)))
		}
	}
	return out
}

func (e *env) overlapNames(ids []string, around []Booking) string {
	var parts []string
	for _, id := range ids {
		for _, b := range around {
			if b.ID == id {
				parts = append(parts, fmt.Sprintf("%s %s", e.span(b), e.clientName(b)))
			}
		}
	}
	return strings.Join(parts, "; ")
}
