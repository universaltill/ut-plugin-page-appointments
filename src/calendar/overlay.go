package calendar

import (
	"errors"

	"github.com/universaltill/ut-plugin-page-appointments/src/checkout"
	"github.com/universaltill/ut-plugin-page-appointments/src/engine"
	"github.com/universaltill/ut-plugin-page-appointments/src/labels"
)

// overlayRows is how many upcoming bookings the sell-screen overlay lists.
const overlayRows = 8

// todayDocument is the sell-screen overlay "Today": the next bookings across
// all staff with a one-tap check-in, the number of walk-ins waiting and a
// button to the full calendar. It is small on purpose: the overlay shares the
// screen with the sale and never blocks it.
func (e *env) todayDocument(lead ...Component) (*Document, error) {
	from, to := e.bounds(e.today())
	bs, err := e.deps.Store.Bookings(from, to)
	if err != nil {
		return nil, err
	}
	sortBookings(bs)
	doc := &Document{Version: 1, Title: Key("appt.cal.today_title")}
	doc.Components = append(doc.Components, lead...)
	var up []Booking
	for _, b := range bs {
		if actionable(b.State) && b.State != engine.NoShow {
			up = append(up, b)
		}
	}
	q, err := e.deps.Store.Queue()
	if err != nil {
		return nil, err
	}
	take, err := e.takeToTill(up)
	if err != nil {
		return nil, err
	}
	doc.Components = append(doc.Components, take...)
	if len(up) == 0 {
		doc.Components = append(doc.Components, emptyState(Key("appt.cal.today_empty"), Key("appt.cal.today_empty_body")))
	} else {
		shown := up
		if len(shown) > overlayRows {
			shown = shown[:overlayRows]
		}
		rows := make([][]any, len(shown))
		for i, b := range shown {
			rows[i] = []any{e.hm(b.Start), e.clientName(b), e.staffName(b.ResourceID), e.stateWord(b.State)}
		}
		doc.Components = append(doc.Components, table(
			[]Component{Key("appt.cal.col_time"), e.word(labels.Person), e.word(labels.Practitioner), Key("appt.cal.col_status")},
			[]string{"text", "text", "text", "text"}, rows))
		for _, b := range shown {
			if tk := token(b.ID); tk != "" && (b.State == engine.Booked || b.State == engine.Confirmed) {
				doc.Components = append(doc.Components, button("ci_"+tk, e.t.lit("appt.cal.ci_button", e.hm(b.Start), e.clientName(b)), "primary"))
			}
		}
		if len(up) > len(shown) {
			doc.Components = append(doc.Components, para(e.t.lit("appt.cal.today_more", len(up)-len(shown))))
		}
	}
	if len(q) > 0 {
		doc.Components = append(doc.Components, para(e.t.lit("appt.cal.today_waiting", len(q))))
	}
	doc.Components = append(doc.Components, button("opencal", Key("appt.cal.open_calendar"), "secondary"))
	return doc, nil
}

// Limits of the "Take to till" section (ux.md section 3): three visits, eight
// services each, so the section stays on one screen of a 1024x600 till.
const (
	tillVisits   = 3
	tillServices = 8
)

// takeToTill is the "Take to till" section of the till overlay: for each
// checked-in or in-service visit of this plugin, a heading (start time and
// first name, the name the table below already shows) and one core
// suggestions component with one add_to_basket per service, ref
// "appt:<id>:<i>" from checkout.BuildLines. Only appointments.till draws it,
// and only while the setting checkout_handoff is on; otherwise the overlay is
// byte for byte the old one. up is the day's actionable bookings, sorted.
func (e *env) takeToTill(up []Booking) ([]Component, error) {
	if e.viewName != ViewTill || len(up) == 0 {
		return nil, nil
	}
	on, err := e.deps.Store.Handoff()
	if err != nil || !on {
		return nil, err
	}
	var out []Component
	more, buttons := 0, 0
	for _, b := range up {
		lines, err := checkout.BuildLines(b.Appointment)
		if errors.Is(err, checkout.ErrNotCheckoutState) || errors.Is(err, checkout.ErrNotOwn) {
			continue
		}
		if len(out) >= tillVisits*2 { // heading + body per visit
			more++
			continue
		}
		heading := e.t.lit("appt.cal.till_heading_noname", e.hm(b.Start))
		if b.FirstName != "" {
			heading = e.t.lit("appt.cal.till_heading", e.hm(b.Start), b.FirstName)
		}
		out = append(out, para(heading))
		switch {
		case err != nil:
			out = append(out, para(Key("appt.cal.till_no_lines")))
		case len(lines) > tillServices:
			out = append(out, para(Key("appt.cal.till_too_many")))
		default:
			items := make([]Component, len(lines))
			for i, l := range lines {
				name := b.Lines[i].Name
				if name == "" {
					name = l.SKU
				}
				items[i] = suggestionItem(name, e.hm(b.Start), l.SKU, l.Qty, l.Ref)
			}
			out = append(out, suggestions(items...))
			buttons++
		}
	}
	switch {
	case len(out) == 0:
		out = append(out, para(Key("appt.cal.till_hint")))
	default:
		if buttons > 0 {
			out = append(out, notice("info", Key("appt.cal.till_notice")))
		}
		if more > 0 {
			out = append(out, para(e.t.lit("appt.cal.till_more", more)))
		}
	}
	return out, nil
}

// quickCheckIn checks a client in from the overlay, one tap, no confirmation:
// a mis-tap is undone from the calendar.
func (e *env) quickCheckIn(tk string) (*Document, error) {
	b, ok, err := e.load1(tk)
	if err != nil {
		return nil, err
	}
	if !ok {
		return e.todayDocument(e.errNotice(errGone))
	}
	next, ev, err := engine.Transition(b.Appointment, engine.TransitionInput{
		To: engine.CheckedIn, ActorUserID: e.op.ActorID(), Now: e.now}, e.policy, e.deps.IDs)
	if err != nil {
		if errors.Is(err, engine.ErrTransitionNotAllowed) || isUserError(err) {
			return e.todayDocument(e.errNotice(err))
		}
		return nil, err
	}
	nb := Booking{Appointment: next, FirstName: b.FirstName}
	if err := e.deps.Store.Commit(Change{Update: &nb, From: b.State, Events: []engine.Event{ev}}); err != nil {
		if errors.Is(err, ErrGone) { // moved by another event since it was read
			return e.todayDocument(e.errNotice(errGone))
		}
		return nil, err
	}
	return e.todayDocument(notice("info", e.t.lit("appt.cal.done", e.t.s("appt.cal.v.checkin"), e.clientName(b))))
}
