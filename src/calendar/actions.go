package calendar

import (
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/universaltill/ut-plugin-page-appointments/src/engine"
	"github.com/universaltill/ut-plugin-page-appointments/src/labels"
)

// userErrors are refusals the operator can act on; anything else is a store
// failure and goes back to the host as an error.
var userErrors = []error{
	engine.ErrConflict, engine.ErrInvalid, engine.ErrOverrideNotAllowed, engine.ErrReasonRequired,
	engine.ErrTransitionNotAllowed, engine.ErrNoShowTooEarly, engine.ErrSaleRefRequired, engine.ErrNoServices,
	engine.ErrInactiveService, engine.ErrResourceNotEligible, engine.ErrInvalidPolicy, engine.ErrDepositTooLarge,
	engine.ErrDepositInvalid, engine.ErrAmountTooLarge,
	ErrNameRequired, ErrNameTooLong, ErrNameInvalid, errCustomerRequired, errCustomerPick, errCustomerOff,
	errActorRequired, errSlotTaken, errDatePast, errTimeInvalid, errProviderMove, errNoStaff, errGone,
	errStaffAllInactive, errNoServiceAdded, errServicesInactive,
	errAckRequired, errManagerRequired, errTypeUnknown, errServiceNoPerson, errNotYours, errLength,
	engine.ErrProtectedSlot, engine.ErrSlotTaken, engine.ErrOfferExpired, engine.ErrOutsideOnlineWindow,
}

var (
	errAckRequired     = errors.New("ack_required")
	errManagerRequired = errors.New("manager_required")
)

func isUserError(err error) bool {
	for _, u := range userErrors {
		if errors.Is(err, u) {
			return true
		}
	}
	return false
}

// errNotice is an error notice whose text is the locale key of the error's
// wire code.
func (e *env) errNotice(err error) Component {
	if !isUserError(err) {
		return notice("error", Key("appt.cal.err.unknown"))
	}
	switch err {
	case errNoStaff, errStaffAllInactive: // "Add a %s ...", the pack's word
		return notice("error", e.t.lit("appt.cal.err."+err.Error(), e.noun(labels.Practitioner)))
	case errNoServiceAdded, errServicesInactive:
		return notice("error", e.t.lit("appt.cal.err."+err.Error(), e.noun(labels.Service)))
	}
	return notice("error", Key("appt.cal.err."+err.Error()))
}

// verb is a desk action on one booking.
type verb struct {
	name     string
	to       engine.State
	confirm  bool // goes through a confirm screen first
	manager  bool // only a manager may do it
	label    string
	style    string
	needsWhy func(from engine.State) bool // a reason is mandatory
}

var verbs = map[string]verb{
	"checkin": {name: "checkin", to: engine.CheckedIn, label: "appt.cal.v.checkin", style: "primary"},
	"start":   {name: "start", to: engine.InService, label: "appt.cal.v.start", style: "primary"},
	"unin":    {name: "unin", to: engine.Booked, label: "appt.cal.v.unin", style: "secondary"},
	"noshow":  {name: "noshow", to: engine.NoShow, confirm: true, label: "appt.cal.v.noshow", style: "danger"},
	"unns":    {name: "unns", to: engine.CheckedIn, confirm: true, manager: true, label: "appt.cal.v.unns", style: "primary", needsWhy: func(engine.State) bool { return true }},
	"cancelc": {name: "cancelc", to: engine.CancelledByClient, confirm: true, label: "appt.cal.v.cancelc", style: "danger"},
	"cancels": {name: "cancels", to: engine.CancelledByShop, confirm: true, label: "appt.cal.v.cancels", style: "danger", needsWhy: func(from engine.State) bool { return from == engine.InService }},
}

// verbText is a verb's button text; the person's cancel names them with
// the label pack's word ("Patient cancels", "Customer cancels").
func (e *env) verbText(v verb) string {
	if v.to == engine.CancelledByClient {
		return e.t.s(v.label, e.wordS(labels.Person))
	}
	return e.t.s(v.label)
}

// verbsFor lists the desk actions that make sense for a booking right now, in
// button order. The engine still decides; this only avoids offering buttons
// that must fail.
func (e *env) verbsFor(b Booking) []verb {
	var names []string
	switch b.State {
	case engine.Booked, engine.Confirmed:
		names = []string{"checkin"}
		if !e.now.Before(b.Start.Add(time.Duration(e.policy.NoShowGraceMin) * time.Minute)) {
			names = append(names, "noshow")
		}
		names = append(names, "cancelc", "cancels")
	case engine.CheckedIn:
		names = []string{"start", "unin", "cancelc", "cancels"}
	case engine.InService:
		names = []string{"cancels"}
	case engine.NoShow:
		names = []string{"unns"}
	}
	var out []verb
	for _, n := range names {
		v := verbs[n]
		if v.manager && !e.op.IsManager() {
			continue
		}
		out = append(out, v)
	}
	return out
}

func (e *env) detail(b Booking, lead ...Component) *Document {
	doc := &Document{Version: 1, Title: Key("appt.cal.title")}
	doc.Components = append(doc.Components, lead...)
	doc.Components = append(doc.Components, e.panelTop...)
	// Apple Calendar style (owner 2026-12-16): the person's colour dot, the
	// name and the status chip; then icon rows (when, who, what, price) with
	// no labels and nothing said twice; then ONE primary step right under
	// the info, a compact secondary row and More.
	head := heading(Lit(e.clientName(b)))
	head["tone"] = e.toneOf(b.ResourceID)
	head["chip"] = Lit(e.stateLabel(b))
	doc.Components = append(doc.Components, head, e.infoRows(b))
	if b.State == engine.Completed {
		k := "appt.cal.paid_sale"
		if b.SaleRef == "" {
			k = "appt.cal.paid_hand"
		}
		doc.Components = append(doc.Components, para(Key(k)))
	}
	// The customer box is information about the booking: with the info,
	// above the action row. Core floats a form that comes right after the
	// action row as the step that row opened (Change length), over the info
	// and the primary button (owner hand test 2026-12-16).
	if e.mineOK(b) && (b.Source == "own" || b.Source == "") {
		doc.Components = append(doc.Components, e.panelCustomer(b)...)
	}
	vs := e.verbsFor(b)
	if a := e.actionRow(b, vs); a != nil {
		doc.Components = append(doc.Components, a)
	}
	if e.lenOpen == b.ID && e.mineOK(b) {
		doc.Components = append(doc.Components, e.lengthPanel(b)...)
	}
	doc.Components = append(doc.Components, e.panelNotes...)
	if b.Source == "provider" {
		doc.Components = append(doc.Components, notice("info", Key("appt.cal.provider_note")))
	}
	if b.Online != "" {
		doc.Components = append(doc.Components, para(Key("appt.cal.booked_online")))
	}
	if b.Overlap != "" {
		doc.Components = append(doc.Components, notice("warn", e.t.lit("appt.cal.two_visits", e.overlapText(b.Overlap))))
	}
	for _, l := range b.Lines {
		// who does what changed since the booking: it stays, said plainly
		if sv, ok := e.serviceBySKU(l.SKU); ok && !engine.DoneBy(sv.Service, b.ResourceID) {
			doc.Components = append(doc.Components, notice("warn", e.t.lit("appt.cal.whodoes.no_longer", e.staffName(b.ResourceID), sv.Name)))
		}
	}
	if b.State == engine.NoShow && !e.op.IsManager() {
		doc.Components = append(doc.Components, para(Key("appt.cal.ask_manager")))
	}
	if (b.State == engine.Booked || b.State == engine.Confirmed) && !e.hasVerb(vs, "noshow") {
		at := b.Start.Add(time.Duration(e.policy.NoShowGraceMin) * time.Minute)
		doc.Components = append(doc.Components, para(e.t.lit("appt.cal.noshow_from", e.hm(at))))
	}
	doc.Components = append(doc.Components, button("day_"+compactDate(e.date(b.Start)), Key("appt.cal.back"), "secondary"))
	return doc
}

// infoRows are the booking's detail rows with core's icons: clock "Wed 16
// Dec, 10:00-10:30", person "Sam", tag "Haircut · 30 min", banknote the
// booked price (when it has one).
func (e *env) infoRows(b Booking) Component {
	d := e.date(b.Start)
	rows := list(
		e.t.lit("appt.cal.d_when", e.weekday(d), d.D, e.t.s(fmt.Sprintf("appt.cal.mons.%d", int(d.M))), e.span(b)),
		Lit(e.staffName(b.ResourceID)),
		e.t.lit("appt.cal.d_sub", e.serviceNames(b), visitLen(b)),
	)
	icons := []string{"clock", "user", "tag"}
	if total := visitTotal(b); len(b.Lines) > 0 && total > 0 {
		rows["items"] = append(rows["items"].([]Component), Lit(priceText(e.t.locale, e.currency(), total)))
		icons = append(icons, "banknote")
	}
	rows["plain"] = true
	rows["icons"] = icons
	return rows
}

func (e *env) hasVerb(vs []verb, n string) bool {
	for _, v := range vs {
		if v.name == n {
			return true
		}
	}
	return false
}

func (e *env) load1(tk string) (Booking, bool, error) {
	return e.deps.Store.Booking(untoken(tk))
}

// confirm is the confirmation screen. A reason field appears where the rules
// demand one; a no-show or cancel on a provider booking also needs the
// operator to tick that the provider may charge the client.
func (e *env) confirm(b Booking, v verb) *Document {
	doc := &Document{Version: 1, Title: Key("appt.cal.confirm")}
	tk := token(b.ID)
	doc.Components = append(doc.Components, heading(e.t.lit("appt.cal.confirm_q", e.verbText(v), e.clientName(b), e.span(b))))
	var fields []Component
	if b.Source == "provider" && (v.to == engine.NoShow || v.to == engine.CancelledByShop || v.to == engine.CancelledByClient) {
		doc.Components = append(doc.Components, notice("warn", Key("appt.cal.provider_charge")))
		fields = append(fields, field("ack", Key("appt.cal.provider_ack"), "toggle", true, false, nil))
	}
	if v.needsWhy != nil && v.needsWhy(b.State) {
		doc.Components = append(doc.Components, para(Key("appt.cal.reason_hint")))
		fields = append(fields, field("reason", Key("appt.cal.reason"), "text", true, nil, nil))
	}
	if len(fields) > 0 {
		doc.Components = append(doc.Components, form("do_"+v.name+"_"+tk, Lit(e.verbText(v)), fields...))
	} else {
		doc.Components = append(doc.Components, button("do_"+v.name+"_"+tk, Lit(e.verbText(v)), v.style))
	}
	doc.Components = append(doc.Components, button("open_"+tk, Key("appt.cal.back"), "secondary"))
	return doc
}

// do applies a desk action.
func (e *env) do(a Ask, v verb, b Booking) (*Document, error) {
	day := e.date(b.Start)
	fail := func(err error) (*Document, error) {
		if !isUserError(err) {
			return nil, err
		}
		return e.detail(b, e.errNotice(err)), nil
	}
	if v.manager && !e.op.IsManager() {
		return fail(errManagerRequired)
	}
	if b.Source == "provider" && v.confirm && (v.to == engine.NoShow || v.to == engine.CancelledByShop || v.to == engine.CancelledByClient) && !formBool(a.Form, "ack") {
		return e.confirm(b, v), nil
	}
	in := engine.TransitionInput{To: v.to, ActorUserID: e.op.ActorID(), Now: e.now,
		ByManager: e.op.IsManager(), Reason: strings.TrimSpace(formStr(a.Form, "reason"))}
	if v.needsWhy == nil || !v.needsWhy(b.State) {
		in.Reason = "" // a reason is only kept where the rules ask for one
	}
	if v.needsWhy != nil && v.needsWhy(b.State) && e.op.ActorID() == "" {
		return fail(errActorRequired)
	}
	next, ev, err := engine.Transition(b.Appointment, in, e.policy, e.deps.IDs)
	if err != nil {
		if errors.Is(err, engine.ErrReasonRequired) {
			return e.confirm(b, v).withLead(e.errNotice(err)), nil
		}
		return fail(err)
	}
	events := []engine.Event{ev}
	if b.State == engine.NoShow && v.to == engine.CheckedIn {
		// The chair is held again. The correction is always allowed for a
		// manager (a mistake must be undoable); an overlap with a booking that
		// took the slot meanwhile is written as a conflict_override event with
		// the manager's reason, whatever the double-booking setting. The same
		// rule as store.Repository.Transition.
		from, to := e.bounds(day)
		around, err := e.deps.Store.Bookings(from.Add(-24*time.Hour), to.Add(24*time.Hour))
		if err != nil {
			return nil, err
		}
		pol := e.policy
		pol.AllowDoubleBooking = true
		ov := &engine.Override{ByManager: true, Reason: in.Reason, ActorUserID: in.ActorUserID}
		res, err := engine.CheckConflict(next, engineAppts(around), pol, ov, clockAt{e.now}, e.deps.IDs)
		if err != nil {
			return fail(err)
		}
		events = append(events, res.Events...)
	}
	nb := Booking{Appointment: next, FirstName: b.FirstName, CustomerRef: b.CustomerRef, CustomerName: b.CustomerName}
	if err := e.deps.Store.Commit(Change{Update: &nb, From: b.State, Events: events}); err != nil {
		if errors.Is(err, ErrGone) { // moved by another event since it was read
			return e.dayCal(day, e.errNotice(errGone))
		}
		return nil, err
	}
	msg := notice("info", e.t.lit("appt.cal.done", e.verbText(v), e.clientName(b)))
	if next.State == engine.CancelledByClient || next.State == engine.CancelledByShop {
		// The freed time goes to the waiting list now (the offer shows on
		// the waiting-list page; staff call the person). The cancel is
		// already saved: a waiting-list failure never reports it as failed;
		// the next look at the waiting list moves the offers on.
		if e.advanceWaitlist() == nil {
			if name, ok := e.offeredTo(b.ID); ok {
				// the day page carries the Waiting list button right below
				return e.dayCal(day, msg, notice("info", e.t.lit("appt.cal.wl_offered_on_cancel", name)), button("wl_show", Key("appt.cal.wl_title"), "secondary"))
			}
		}
	}
	return e.dayCal(day, msg)
}

func (d *Document) withLead(c Component) *Document {
	d.Components = append([]Component{c}, d.Components...)
	return d
}

// verbIcons are core's action icons for the desk verbs.
var verbIcons = map[string]string{"checkin": "check", "start": "clock", "unin": "rotate-ccw", "unns": "rotate-ccw"}

// actionRow is the booking's one action row (ut-docs#8451): ONE primary
// step for its state first (Start service, then Go to sale; an undo where
// that is the only step), then compact secondary ones (Undo check-in, Move,
// Change length); Check in, Mark as paid already and every destructive step
// (no-show, cancels, erase the name) sit in the More menu, where only the
// confirm step is red. nil: none.
func (e *env) actionRow(b Booking, vs []verb) Component {
	tk := token(b.ID)
	var items, menu []Component
	item := func(action string, label Component, style, icon string) Component {
		c := Component{"action": action, "label": label, "style": style}
		if icon != "" {
			c["icon"] = icon
		}
		return c
	}
	own := b.Source == "own" || b.Source == ""
	primary := false
	add := func(action string, label Component, style, icon string) {
		if style == "primary" {
			if primary {
				style = "secondary"
			}
			primary = true
		}
		items = append(items, item(action, label, style, icon))
	}
	if own && e.canRingUp() {
		switch b.State {
		case engine.Booked, engine.Confirmed, engine.CheckedIn:
			add("begin_"+tk, Key("appt.cal.v.start"), "primary", "scissors")
		case engine.InService:
			add(GoToSaleAction+tk, Key("appt.cal.v.receipt"), "primary", "receipt")
		}
	}
	var later []Component // menu steps after Mark as paid already
	for _, v := range vs {
		act := "do_"
		if v.confirm {
			act = "ask_"
		}
		switch {
		case v.style == "danger":
			later = append(later, Component{"action": act + v.name + "_" + tk, "label": Lit(e.verbText(v))})
		case primary && v.name == "start":
			// Start service (begin_) is the primary already
		case primary && v.name == "checkin":
			menu = append(menu, Component{"action": act + v.name + "_" + tk, "label": Lit(e.verbText(v))})
		default:
			add(act+v.name+"_"+tk, Lit(e.verbText(v)), v.style, verbIcons[v.name])
		}
	}
	if b.Source == "own" && (b.State == engine.Booked || b.State == engine.Confirmed) {
		add("move_"+tk, Key("appt.cal.move"), "secondary", "pencil")
	}
	if e.canResize(b) && e.mineOK(b) {
		if e.lenOpen == b.ID {
			add("lenshut_"+tk, Key("appt.cal.len.submit"), "secondary", "clock")
		} else {
			add("lenopen_"+tk, Key("appt.cal.len.submit"), "secondary", "clock")
		}
	}
	if e.canMarkPaid(b) {
		menu = append(menu, Component{"action": "markpaid_" + tk, "label": Key("appt.cal.markpaid"),
			"confirm": Component{"text": Key("appt.cal.markpaid_q"), "ok": Key("appt.cal.markpaid")}})
	}
	menu = append(menu, later...)
	if e.canErase(b) {
		menu = append(menu, Component{"action": "erasecheck_" + tk, "label": Key("appt.cal.v.erase")})
	}
	// the primary goes first; the row keeps at most four
	for i, it := range items {
		if it["style"] == "primary" && i > 0 {
			items = append([]Component{it}, append(items[:i:i], items[i+1:]...)...)
			break
		}
	}
	if len(items) > 4 {
		for _, it := range items[4:] {
			menu = append(menu, Component{"action": it["action"], "label": it["label"]})
		}
		items = items[:4]
	}
	if len(items) == 0 && len(menu) == 0 {
		return nil
	}
	// no button left (a done visit): a row of only More, so a destructive
	// step never stands alone as a button
	c := Component{"type": "actions", "items": items}
	if items == nil {
		c["items"] = []Component{}
	}
	if len(menu) > 0 {
		c["menu"] = Component{"label": Key("appt.cal.more"), "items": menu}
	}
	return c
}

// canMarkPaid: Mark as paid already (owner 2026-12-16) is a manager's
// fallback for an own visit still holding its time whose sale never reached
// the plugin. Someone must be signed in: the event records who.
func (e *env) canMarkPaid(b Booking) bool {
	return e.op != nil && e.op.IsManager() && e.op.ActorID() != "" &&
		(b.Source == "own" || b.Source == "") && b.State.Holds()
}

// markPaid completes the visit with no sale, flagged on its event as marked
// paid by hand (engine.ReasonMarkedPaid) with who and when.
func (e *env) markPaid(b Booking) (*Document, error) {
	if e.op == nil || !e.op.IsManager() {
		return e.lengthAnswer(b, e.errNotice(errManagerRequired))
	}
	if !e.canMarkPaid(b) {
		return e.lengthAnswer(b, e.errNotice(engine.ErrTransitionNotAllowed))
	}
	next, ev, err := engine.Transition(b.Appointment, engine.TransitionInput{To: engine.Completed, MarkedPaid: true,
		ByManager: true, ActorUserID: e.op.ActorID(), Now: e.now}, e.policy, e.deps.IDs)
	if err != nil {
		if isUserError(err) {
			return e.lengthAnswer(b, e.errNotice(err))
		}
		return nil, err
	}
	nb := Booking{Appointment: next, FirstName: b.FirstName, Type: b.Type, CustomerRef: b.CustomerRef, CustomerName: b.CustomerName}
	if err := e.deps.Store.Commit(Change{Update: &nb, From: b.State, Events: []engine.Event{ev}}); err != nil {
		if errors.Is(err, ErrGone) {
			return e.lengthAnswer(b, e.errNotice(errGone))
		}
		return nil, err
	}
	return e.lengthAnswer(nb, notice("info", e.t.lit("appt.cal.markpaid_done", e.clientName(b))))
}

// begin is the panel's Start service: in the chair now (booked -> checked
// in -> in service, who and when on the events); the panel stays open on the
// next step, Go to sale.
func (e *env) begin(b Booking) (*Document, error) {
	nb, refusal, err := e.inChair(b)
	switch {
	case err != nil:
		return nil, err
	case refusal != nil:
		return e.lengthAnswer(b, e.errNotice(refusal))
	}
	return e.lengthAnswer(nb, notice("info", e.t.lit("appt.cal.till_started", e.clientName(b), e.staffName(b.ResourceID), e.hm(e.now))))
}
