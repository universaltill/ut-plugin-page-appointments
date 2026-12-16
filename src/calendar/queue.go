package calendar

import (
	"errors"
	"strings"
	"time"

	"github.com/universaltill/ut-plugin-page-appointments/src/engine"
	"github.com/universaltill/ut-plugin-page-appointments/src/labels"
)

// anyStaff is the select value for "first free chair".
const anyStaff = "any"

func ceilMinute(t time.Time) time.Time {
	r := t.Truncate(time.Minute)
	if r.Before(t) {
		r = r.Add(time.Minute)
	}
	return r
}

// servesWalkIns reports whether a resource can be "who" serves a walk-in:
// the isWho rule. A room, chair (in a shop with people) or piece of equipment
// never serves anyone (hand test 2026-12-16: a walk-in was estimated on the
// "Colour room", then on the "Backwash chair").
func (e *env) servesWalkIns(s Staff) bool { return e.isWho(s) }

func (e *env) resources() []engine.Resource {
	out := make([]engine.Resource, 0, len(e.staff))
	for _, s := range e.staff {
		if e.servesWalkIns(s) {
			out = append(out, s.Resource)
		}
	}
	return out
}

// scoped narrows a walk-in for "anyone" to the people who do its service
// (the service's own list unless every resource is eligible).
func (e *env) scoped(w Queued) engine.Walkin {
	wk := w.Walkin
	if len(wk.ResourceIDs) > 0 {
		return wk
	}
	if svc, ok := e.serviceBySKU(w.ServiceSKU); ok && !svc.All && len(svc.ResourceIDs) > 0 {
		wk.ResourceIDs = append([]string(nil), svc.ResourceIDs...)
	}
	return wk
}

// orderedQueue returns the queue in arrival order with the engine walk-ins
// split out, so estimates and the table agree.
func (e *env) orderedQueue() ([]Queued, error) {
	q, err := e.deps.Store.Queue()
	if err != nil {
		return nil, err
	}
	byID := map[string]Queued{}
	ws := make([]engine.Walkin, len(q))
	for i, x := range q {
		byID[x.ID] = x
		ws[i] = x.Walkin
	}
	out := make([]Queued, 0, len(q))
	for _, w := range engine.OrderQueue(ws) {
		out = append(out, byID[w.ID])
	}
	return out, nil
}

// queueEst is a walk-in's estimate; Holds is the whole visit of an
// engine-v2 service (the lead person first, then its room, chair or
// equipment), empty for a 0.4 service (the person alone).
type queueEst struct {
	engine.Estimate
	Holds []engine.Hold
}

// estimates returns, per queued walk-in in order, its nearest free start
// given everyone ahead of it is placed first. An engine-v2 service is placed
// as a whole visit (engine.EstimateVisit, hand test round 3): it waits for
// the room it needs, never "now with Alex" while the room is busy. Each
// walk-in ahead is placed as an appointment, so the next one sees its person
// and its room taken.
func (e *env) estimates(q []Queued) ([]queueEst, error) {
	if len(q) == 0 {
		return nil, nil
	}
	from, _ := e.bounds(e.today())
	to, _ := e.bounds(addDays(e.today(), 9))
	bs, err := e.deps.Store.Bookings(from, to)
	if err != nil {
		return nil, err
	}
	existing := engineAppts(bs)
	res := e.resources()
	out := make([]queueEst, len(q))
	for i, w := range q {
		wk := e.scoped(w)
		all := append(append([]engine.Appointment(nil), existing...), placedAhead(q[:i], out[:i])...)
		if svc, ok := e.serviceBySKU(w.ServiceSKU); ok && isV2(svc.Service) {
			out[i] = e.visitEstimate(wk, svc, all)
			continue
		}
		out[i] = queueEst{Estimate: engine.EstimateNearestFree(e.loc, res, all, nil, wk, e.policy, e.now)}
	}
	return out, nil
}

// placedAhead turns the estimates of the walk-ins ahead into appointments
// that hold what each would take (the person, plus the visit's places).
func placedAhead(q []Queued, ests []queueEst) []engine.Appointment {
	var out []engine.Appointment
	for i, est := range ests {
		if !est.OK {
			continue
		}
		w := q[i]
		a := engine.Appointment{ID: "queue:" + w.ID, State: engine.Booked, ResourceID: est.ResourceID,
			Start: est.Start, End: est.Start.Add(time.Duration(w.DurationMin) * time.Minute), BufferMin: w.BufferMin}
		if len(est.Holds) > 0 {
			a.Holds = est.Holds
			a.End = est.Start
			for _, h := range est.Holds {
				if h.Segment != engine.SegmentBuffer && h.End.After(a.End) {
					a.End = h.End
				}
			}
			a.BufferMin = 0
		}
		out = append(out, a)
	}
	return out
}

// visitEstimate places an engine-v2 walk-in as a whole visit: the people who
// may serve it (the walk-in's own choice or the service's list) and every
// bookable room, chair or piece of equipment. A service no person can lead
// has no estimate (the seat refuses it with the reason).
func (e *env) visitEstimate(wk engine.Walkin, svc ServiceInfo, existing []engine.Appointment) queueEst {
	if !engine.LedByPerson(svc.Service) {
		return queueEst{}
	}
	var rs []engine.Resource
	people := map[string]bool{}
	for _, r := range e.resources() {
		if len(wk.ResourceIDs) == 0 || contains(wk.ResourceIDs, r.ID) {
			rs = append(rs, r)
			people[r.ID] = true
		}
	}
	for _, o := range e.bookableStaff() {
		if !people[o.ID] && !engine.IsPerson(o.Kind) {
			rs = append(rs, o.Resource)
		}
	}
	req, _ := e.request(svc)
	req.Services[0].All, req.Services[0].ResourceIDs = true, nil // the people are chosen above
	v, ok, err := engine.EstimateVisit(e.loc, rs, req, existing, e.policy, e.now)
	if err != nil || !ok {
		return queueEst{}
	}
	return queueEst{Estimate: engine.Estimate{OK: true, ResourceID: v.Holds[0].ResourceID, Start: v.Start}, Holds: v.Holds}
}

func contains(xs []string, x string) bool {
	for _, v := range xs {
		if v == x {
			return true
		}
	}
	return false
}

func (e *env) queueName(w Queued) string {
	if w.FirstName == "" {
		return e.wordS(labels.Walkin)
	}
	return w.FirstName
}

func (e *env) estimateText(est queueEst) string {
	if !est.OK {
		return e.t.s("appt.cal.q_no_chair")
	}
	return e.whenText(est.Start) + " " + e.estNames(est)
}

// estNames is who serves, then the visit's places: "Ana · Room 1".
func (e *env) estNames(est queueEst) string {
	names := e.staffName(est.ResourceID)
	seen := map[string]bool{est.ResourceID: true}
	for _, h := range est.Holds {
		if !seen[h.ResourceID] {
			seen[h.ResourceID] = true
			names += " · " + e.staffName(h.ResourceID)
		}
	}
	return names
}

// whenText is a clock time, with the day when it is not today (round 3: a
// wait past closing read "from 09:00" with no day): "Thu 09:00", or the
// full date from six days on (the weekday would repeat).
func (e *env) whenText(t time.Time) string {
	d := e.date(t)
	switch {
	case d == e.today():
		return e.hm(t)
	case !before(addDays(e.today(), 5), d):
		return e.weekday(d) + " " + e.hm(t)
	}
	return e.dateLabel(d) + " " + e.hm(t)
}

// maxQueueButtons caps the seat and drop buttons (two per entry) so a long
// queue on a busy day stays under the view format's component limit; the
// rest of the queue is still listed in the table, in order (N15).
const maxQueueButtons = 20

// queuePanel is the walk-in queue: who waits, the estimated start of each,
// the buttons to seat or remove one, and the form to add one.
func (e *env) queuePanel() ([]Component, error) {
	q, err := e.orderedQueue()
	if err != nil {
		return nil, err
	}
	ests, err := e.estimates(q)
	if err != nil {
		return nil, err
	}
	out := []Component{heading(Key("appt.cal.queue"))}
	calls, by, err := e.queueCalls(q)
	if err != nil {
		return nil, err
	}
	out = append(out, calls...)
	if len(q) == 0 {
		out = append(out, emptyState(Key("appt.cal.q_empty"), Key("appt.cal.q_empty_body")))
	} else {
		rows := make([][]any, len(q))
		for i, w := range q {
			rows[i] = []any{float64(w.Seq), e.queueRowName(w, by), e.serviceLabel(w.ServiceSKU), e.estimateText(ests[i])}
		}
		out = append(out, table(
			[]Component{Key("appt.cal.q_pos"), e.word(labels.Person), e.word(labels.Service), Key("appt.cal.q_estimate")},
			[]string{"number", "text", "text", "text"}, rows))
		for i, w := range q {
			tk := token(w.ID)
			if tk == "" {
				continue
			}
			if i >= maxQueueButtons {
				out = append(out, notice("warn", e.t.lit("appt.cal.q_too_many", maxQueueButtons)))
				break
			}
			out = append(out,
				button("seat_"+tk, e.t.lit("appt.cal.q_seat", e.queueName(w)), "primary"),
				button("drop_"+tk, e.t.lit("appt.cal.q_drop", e.queueName(w)), "danger"))
		}
	}
	if f := e.queueForm(); f != nil {
		out = append(out, f)
	}
	return out, nil
}

// queueRowName is the staff table's name cell, marked when the entry was
// called or skipped.
func (e *env) queueRowName(w Queued, by map[string]Call) string {
	c, ok := by[w.ID]
	switch {
	case !ok:
		return e.queueName(w)
	case c.Skipped:
		return e.t.s("appt.cal.q_row_skipped", e.queueName(w))
	}
	return e.t.s("appt.cal.q_row_called", e.queueName(w))
}

func (e *env) serviceLabel(sku string) string {
	if s, ok := e.serviceBySKU(sku); ok {
		return s.Name
	}
	return sku
}

func (e *env) activeServiceOptions() []Component {
	var out []Component
	for _, s := range e.services {
		if s.Active {
			out = append(out, option(s.SKU, Lit(s.Name)))
		}
	}
	return out
}

func (e *env) queueForm() Component {
	svcs := e.activeServiceOptions()
	if len(svcs) == 0 {
		return nil
	}
	chairs := []Component{option(anyStaff, e.word(labels.AnyResource))}
	for _, s := range e.staff {
		if s.Active && e.servesWalkIns(s) {
			chairs = append(chairs, option(s.ID, Lit(s.Name)))
		}
	}
	return form("queue_add", Key("appt.cal.q_add"),
		field("first_name", Key("appt.cal.first_name_only"), "text", false, nil, nil),
		field("service", e.word(labels.Service), "select", true, nil, svcs),
		field("staff", e.word(labels.Practitioner), "select", true, anyStaff, chairs))
}

func (e *env) nextSeq(q []Queued) int64 {
	var m int64
	for _, w := range q {
		if w.Seq > m {
			m = w.Seq
		}
	}
	return m + 1
}

// queueAdd adds a walk-in to the queue.
func (e *env) queueAdd(a Ask) (*Document, error) {
	name, err := CleanName(formStr(a.Form, "first_name"), true)
	if err != nil {
		return e.dayDocument(e.today(), e.errNotice(err))
	}
	svc, ok := e.serviceBySKU(formStr(a.Form, "service"))
	if !ok || !svc.Active {
		return e.dayDocument(e.today(), e.errNotice(engine.ErrInactiveService))
	}
	var ids []string
	if sid := formStr(a.Form, "staff"); sid != "" && sid != anyStaff {
		if s, ok := e.staffByID(sid); !ok || !s.Active || !e.servesWalkIns(s) {
			return e.dayDocument(e.today(), e.errNotice(engine.ErrInvalid))
		}
		ids = []string{sid}
	}
	q, err := e.deps.Store.Queue()
	if err != nil {
		return nil, err
	}
	seq := e.nextSeq(q)
	if qc, ok := e.caller(); ok {
		// the daily counter: a ticket number is never handed out twice a day,
		// even after every walk-in was seated and the queue emptied
		if seq, err = qc.NextTicket(seq - 1); err != nil {
			return nil, err
		}
	}
	w := Queued{FirstName: name, ServiceSKU: svc.SKU, Walkin: engine.Walkin{
		ID: e.deps.IDs(), Seq: seq, Arrived: e.now,
		DurationMin: svc.DurationMin, BufferMin: svc.BufferMin, ResourceIDs: ids,
	}}
	if err := e.deps.Store.Commit(Change{Enqueue: &w}); err != nil {
		return nil, err
	}
	return e.dayDocument(e.today(), notice("info", e.t.lit("appt.cal.q_added", e.queueName(w))))
}

// queueDrop removes a walk-in who left.
func (e *env) queueDrop(tk string) (*Document, error) {
	q, err := e.deps.Store.Queue()
	if err != nil {
		return nil, err
	}
	for _, w := range q {
		if token(w.ID) == tk {
			if err := e.deps.Store.Commit(Change{Dequeue: w.ID}); err != nil {
				return nil, err
			}
			return e.dayDocument(e.today(), notice("info", e.t.lit("appt.cal.q_dropped", e.queueName(w))))
		}
	}
	return e.dayDocument(e.today(), e.errNotice(errGone))
}

// queueSeat turns a queued walk-in into a checked-in own walk-in on the chair
// the estimate named, but only when that chair is free right now: seating
// never double-books and never needs an override. A seat that runs into a
// kept (protected) time needs a recorded reason, as a booking does (owner
// rule, hand test round 3): the first tap asks for it (seatReason), the
// reason form posts seatwhy_ with withReason set.
func (e *env) queueSeat(tk, reason string, withReason bool) (*Document, error) {
	q, err := e.orderedQueue()
	if err != nil {
		return nil, err
	}
	ests, err := e.estimates(q)
	if err != nil {
		return nil, err
	}
	for i, w := range q {
		if token(w.ID) != tk {
			continue
		}
		est := ests[i]
		if !est.OK {
			return e.dayDocument(e.today(), notice("warn", Key("appt.cal.q_no_chair")))
		}
		if est.Start.After(ceilMinute(e.now)) {
			return e.dayDocument(e.today(), notice("warn", e.t.lit("appt.cal.q_not_yet", e.whenText(est.Start), e.estNames(est))))
		}
		svc, _ := e.serviceBySKU(w.ServiceSKU)
		draft := engine.Appointment{
			// The seated row reuses the queue id: the queue never lists an id that is
			// an appointment, so a crash before Dequeue cannot seat a walk-in twice.
			ID: w.ID, OriginTillID: e.shop.OriginTill, ResourceID: est.ResourceID,
			Start: est.Start, End: est.Start.Add(time.Duration(w.DurationMin) * time.Minute),
			BufferMin: w.BufferMin,
			Lines: []engine.Line{{SKU: w.ServiceSKU, Name: svc.Name, Qty: 1, Amount: svc.Price,
				DurationMin: w.DurationMin, BufferMin: w.BufferMin}},
		}
		who := e.staffName(est.ResourceID)
		if isV2(svc.Service) {
			// An engine-v2 service also holds its room, chair or equipment
			// (hand test 2026-12-16): placed at this exact start, or not
			// seated at all.
			placed, names, ok, err := e.seatPlan(est, svc, &draft)
			if err != nil {
				return e.dayDocument(e.today(), e.errNotice(err))
			}
			if !ok {
				return e.dayDocument(e.today(), notice("warn", e.t.lit("appt.cal.q_place_busy", who)))
			}
			draft, who = placed, names
		}
		walk, ev, err := engine.NewWalkIn(draft, e.op.ActorID(), e.now, e.deps.IDs)
		if err != nil {
			return e.dayDocument(e.today(), e.errNotice(err))
		}
		from, to := est.Start, walk.End.Add(time.Duration(w.BufferMin)*time.Minute)
		others, err := e.deps.Store.Bookings(from, to)
		if err != nil {
			return nil, err
		}
		if _, err := engine.CheckConflict(walk, engineAppts(others), e.policy, nil, clockAt{e.now}, e.deps.IDs); err != nil {
			return e.dayDocument(e.today(), e.errNotice(err))
		}
		rules, err := e.slotRules(e.date(est.Start), "")
		if err != nil {
			return nil, err
		}
		var pov *engine.Override
		if withReason {
			pov = &engine.Override{Reason: strings.TrimSpace(reason), ActorUserID: e.op.ActorID()}
		}
		pevs, err := engine.CheckSlotRules(walk, rules, e.now, pov, clockAt{e.now}, e.deps.IDs)
		switch {
		case errors.Is(err, engine.ErrProtectedSlot), errors.Is(err, engine.ErrReasonRequired):
			return e.seatReason(w, walk, rules), nil
		case errors.Is(err, engine.ErrInvalid) && e.op.ActorID() == "":
			return e.dayDocument(e.today(), e.errNotice(errActorRequired))
		case err != nil:
			return e.dayDocument(e.today(), e.errNotice(err))
		}
		b := Booking{Appointment: walk, FirstName: w.FirstName}
		if err := e.deps.Store.Commit(Change{Insert: &b, Events: append(pevs, ev), Dequeue: w.ID}); err != nil {
			if errors.Is(err, engine.ErrConflict) { // another event took the chair since the check
				return e.dayDocument(e.today(), e.errNotice(errSlotTaken))
			}
			return nil, err
		}
		return e.dayDocument(e.date(est.Start), notice("info", e.t.lit("appt.cal.q_seated", e.queueName(w), who)))
	}
	return e.dayDocument(e.today(), e.errNotice(errGone))
}

// seatReason asks for the reason to seat a walk-in into a kept time: which
// type the time is kept for, the neutral no-personal-details hint in the
// shop's label pack words, and the reason form (recorded with the actor as a
// conflict_override event naming the block, as a booking's reason is).
func (e *env) seatReason(w Queued, walk engine.Appointment, rules engine.SlotRules) *Document {
	typ, _ := e.lockedType(rules, walk)
	tk := token(w.ID)
	return &Document{Version: 1, Title: Key("appt.cal.title"), Components: []Component{
		notice("warn", e.t.lit("appt.cal.q_kept_need_reason", e.typeLabel(typ))),
		para(e.t.lit("appt.cal.q_kept_hint", e.wordS(labels.Person))),
		form("seatwhy_"+tk, e.t.lit("appt.cal.q_seat", e.queueName(w)),
			field("protected_reason", Key("appt.cal.protected_reason"), "text", true, nil, nil)),
		button("day_"+compactDate(e.today()), Key("appt.cal.back"), "secondary"),
	}}
}

// seatPlan places an engine-v2 walk-in at the estimated start with the
// estimated person and the first free room, chair or equipment it needs
// (engine.VisitAt): the draft gets the holds, the timing snapshot on its
// line and the visit's end. names is "Ana · Room 2" for the notice. ok false:
// what the service also needs is taken now.
func (e *env) seatPlan(est queueEst, svc ServiceInfo, draft *engine.Appointment) (engine.Appointment, string, bool, error) {
	if !engine.LedByPerson(svc.Service) {
		return engine.Appointment{}, "", false, errServiceNoPerson
	}
	rs, ok := e.searchResources(est.ResourceID, svc.Service)
	if !ok {
		return engine.Appointment{}, "", false, engine.ErrResourceNotEligible
	}
	req, line := e.request(svc)
	from, to := e.bounds(e.date(est.Start))
	bs, err := e.deps.Store.Bookings(from.Add(-24*time.Hour), to.Add(24*time.Hour))
	if err != nil {
		return engine.Appointment{}, "", false, err
	}
	// only the estimated person leads
	req.Services[0].All, req.Services[0].ResourceIDs = true, nil
	// The places the estimate counted on come first (review M1, round 3):
	// the walk-ins behind were estimated around them. Only when one of
	// them is taken now does the seat fall back to the first free place.
	var v engine.VisitSlot
	ok = false
	if len(est.Holds) > 0 {
		var mine []engine.Resource
		for _, r := range rs {
			if engine.HoldsResource(engine.Appointment{Holds: est.Holds}, r.ID) {
				mine = append(mine, r)
			}
		}
		if v, ok, err = engine.VisitAt(e.loc, e.date(est.Start), mine, req, engineAppts(bs), est.Start); err != nil {
			return engine.Appointment{}, "", false, err
		}
	}
	if !ok {
		if v, ok, err = engine.VisitAt(e.loc, e.date(est.Start), rs, req, engineAppts(bs), est.Start); err != nil {
			return engine.Appointment{}, "", false, err
		}
	}
	if !ok || v.Holds[0].ResourceID != est.ResourceID {
		return engine.Appointment{}, "", false, nil
	}
	a := *draft
	a.Lines = []engine.Line{line}
	a.Holds = v.Holds
	a.End, a.BufferMin = v.End, v.BufferMin
	names := e.staffName(est.ResourceID)
	seen := map[string]bool{est.ResourceID: true}
	for _, h := range v.Holds {
		if !seen[h.ResourceID] {
			seen[h.ResourceID] = true
			names += " · " + e.staffName(h.ResourceID)
		}
	}
	return a, names, true, nil
}

type clockAt struct{ t time.Time }

func (c clockAt) Now() time.Time { return c.t }

var errGone = errors.New("gone")

// ErrGone is what a Store returns when the row an action names is superseded,
// missing or no longer in the state the operator saw (a stale or repeated
// post): the operator sees "no longer available", never a host error.
var ErrGone = errGone

func formStr(f map[string]any, k string) string {
	s, _ := f[k].(string)
	return strings.TrimSpace(s)
}

func formBool(f map[string]any, k string) bool {
	b, _ := f[k].(bool)
	return b
}
