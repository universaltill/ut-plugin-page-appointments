package calendar

import (
	"strings"
	"time"

	"github.com/universaltill/ut-plugin-page-appointments/src/engine"
)

// Handle answers a ui.view.ask (a.Action == "") or a ui.action.ask. A refusal
// the operator can act on is a document with a notice; only a store failure is
// an error (the host then shows its own "can't be shown" notice).
func (d Deps) Handle(a Ask) (Answer, error) {
	e, err := d.load(a)
	if err != nil {
		return Answer{}, err
	}
	var doc *Document
	if a.Action == "" {
		doc, err = e.view(a)
	} else {
		var redirect string
		doc, redirect, err = e.act(a)
		if redirect != "" {
			return Answer{Redirect: redirect}, nil
		}
	}
	if err != nil {
		return Answer{}, err
	}
	// A flow started on the calendar (a slot, a booking's panel, +) keeps
	// coming back to it: every next step is marked (stickActions).
	if e.fromCal && doc != nil && !isCalendar(doc) {
		stickActions(doc.Components)
	}
	return Answer{Document: doc}, nil
}

// view draws the page a GET asks for.
func (e *env) view(a Ask) (*Document, error) {
	if a.View == ViewToday || a.View == ViewTill {
		// Go to sale (tillpay.go) opens the popup on that visit, once.
		if b, ok, err := e.focusedVisit(); err != nil || ok {
			if err != nil {
				return nil, err
			}
			return e.visitDocument(b)
		}
		return e.todayDocument()
	}
	if a.View == ViewBoard {
		return e.boardDocument()
	}
	if a.View == ViewWaitlist {
		return e.waitlistDocument()
	}
	// The calendar is the page; the walk-in queue is on the waiting list
	// page (the Day list is gone, owner 2026-12-16).
	s := e.calFromParams(a.Params)
	doc, err := e.calDocument(s)
	if err == nil {
		e.rememberCal(a.Params, s)
	}
	return doc, err
}

// act dispatches a posted action. A redirect is only ever the plugin's own
// calendar route.
func (e *env) act(a Ask) (*Document, string, error) {
	if a.View == ViewBoard {
		// The board is read-only: every action (refresh, or anything posted
		// to it) only redraws it.
		doc, err := e.boardDocument()
		return doc, "", err
	}
	if a.Action == "wl_show" || strings.HasPrefix(a.Action, "wl") && a.View == ViewWaitlist {
		doc, err := e.waitAct(a)
		return doc, "", err
	}
	overlay := a.View == ViewToday || a.View == ViewTill
	back := func(lead ...Component) (*Document, string, error) {
		if overlay {
			doc, err := e.todayDocument(lead...)
			return doc, "", err
		}
		doc, err := e.dayCal(e.dateOrToday(a), lead...)
		return doc, "", err
	}
	name := a.Action
	if rest, ok := strings.CutPrefix(name, stickPrefix); ok {
		name, e.fromCal = rest, true
	}
	e.fromCal = e.fromCal || name == "createcal" || strings.HasPrefix(name, "findat_")
	calAct := func(prefix string, fn func(calState) (*Document, error)) (*Document, string, error, bool) {
		rest, ok := strings.CutPrefix(name, prefix)
		if !ok {
			return nil, "", nil, false
		}
		s, ok := calFromAction(rest)
		if !ok {
			return nil, "", nil, false
		}
		doc, err := fn(s)
		return doc, "", err, true
	}
	if doc, r, err, ok := calAct("cal_", func(s calState) (*Document, error) { return e.calDocument(s) }); ok {
		return doc, r, err
	}
	if doc, r, err, ok := calAct("calsel_", func(s calState) (*Document, error) { return e.calSelect(a, s) }); ok {
		return doc, r, err
	}
	if doc, r, err, ok := calAct("calpick_", func(s calState) (*Document, error) { return e.calPick(a, s) }); ok {
		return doc, r, err
	}
	if doc, r, err, ok := calAct("calsize_", func(s calState) (*Document, error) { return e.calSize(a, s) }); ok {
		return doc, r, err
	}
	if doc, r, err, ok := calAct("calopen_", func(s calState) (*Document, error) { return e.calOpen(a, s) }); ok {
		return doc, r, err
	}
	switch {
	case strings.HasPrefix(name, "calnew_"):
		doc, err := e.calNew(strings.TrimPrefix(name, "calnew_"))
		return doc, "", err
	case strings.HasPrefix(name, "findat_"):
		at, err := time.Parse(rowKeyTime, strings.TrimPrefix(name, "findat_"))
		if err == nil {
			doc, err := e.findTimesAt(a, at.UTC())
			return doc, "", err
		}
	case name == "createcal":
		doc, err := e.place(a, "")
		return doc, "", err
	case name == "links":
		doc, err := e.linksDocument()
		return doc, "", err
	case name == "link", strings.HasPrefix(name, "unlink_"):
		doc, err := e.linkAct(a)
		return doc, "", err
	case name == "today":
		doc, err := e.dayCal(e.today())
		return doc, "", err
	case strings.HasPrefix(name, "day_"):
		if d, ok := parseCompactDate(strings.TrimPrefix(name, "day_")); ok {
			doc, err := e.dayCal(d)
			return doc, "", err
		}
	case name == "opencal":
		return nil, e.deps.Route, nil
	case name == "new":
		doc, err := e.newBooking(e.dateOrToday(a))
		return doc, "", err
	case name == "find":
		doc, err := e.findTimes(a, "")
		return doc, "", err
	case name == "create":
		doc, err := e.place(a, "")
		return doc, "", err
	case name == "queue_add":
		doc, err := e.queueAdd(a)
		return doc, "", err
	case strings.HasPrefix(name, "seat_"):
		doc, err := e.queueSeat(strings.TrimPrefix(name, "seat_"), "", false)
		return doc, "", err
	case strings.HasPrefix(name, "seatwhy_"):
		doc, err := e.queueSeat(strings.TrimPrefix(name, "seatwhy_"), formStr(a.Form, "protected_reason"), true)
		return doc, "", err
	case name == "call_next", strings.HasPrefix(name, "call_"), strings.HasPrefix(name, "recall_"), strings.HasPrefix(name, "skip_"):
		doc, err := e.queueCall(name)
		return doc, "", err
	case strings.HasPrefix(name, "drop_"):
		doc, err := e.queueDrop(strings.TrimPrefix(name, "drop_"))
		return doc, "", err
	case strings.HasPrefix(name, "open_"):
		return e.onBooking(strings.TrimPrefix(name, "open_"), back, func(b Booking) (*Document, error) { return e.detail(b), nil })
	case strings.HasPrefix(name, "begin_"):
		return e.onBooking(strings.TrimPrefix(name, "begin_"), back, e.begin)
	case strings.HasPrefix(name, "lenopen_"), strings.HasPrefix(name, "lenshut_"):
		open := strings.HasPrefix(name, "lenopen_")
		return e.onBooking(name[len("lenopen_"):], back, func(b Booking) (*Document, error) {
			if open {
				e.lenOpen = b.ID
			}
			return e.lengthAnswer(b)
		})
	case strings.HasPrefix(name, "markpaid_"):
		return e.onBooking(strings.TrimPrefix(name, "markpaid_"), back, e.markPaid)
	case strings.HasPrefix(name, "lenset_"):
		doc, err := e.lengthSet(strings.TrimPrefix(name, "lenset_"))
		return doc, "", err
	case strings.HasPrefix(name, "len_"):
		doc, err := e.lengthAct(a, strings.TrimPrefix(name, "len_"))
		return doc, "", err
	case overlay && strings.HasPrefix(name, "sel_"):
		return e.onBooking(strings.TrimPrefix(name, "sel_"), back, func(b Booking) (*Document, error) { return e.visitDocument(b) })
	case overlay && strings.HasPrefix(name, "start_"):
		return e.onBooking(strings.TrimPrefix(name, "start_"), back, e.startService)
	case strings.HasPrefix(name, SetCustomerAction):
		// owner 2026-12-16: link the booking to the customer core verified
		return e.onBooking(strings.TrimPrefix(name, SetCustomerAction), back, func(b Booking) (*Document, error) {
			nb, err := e.setCustomer(a, b)
			if err != nil && !isUserError(err) {
				return nil, err
			}
			lead := notice("info", e.t.lit("appt.cal.cust.linked", e.clientName(nb)))
			if err != nil {
				lead = e.errNotice(err)
			}
			if overlay {
				return e.visitDocument(nb, lead)
			}
			// the panel: back on the grid (tester round 3), the picker
			// folded again once linked, still open to fix a refusal
			e.custOpen = ""
			if err != nil {
				e.custOpen = b.ID
			}
			return e.lengthAnswer(nb, lead)
		})
	case strings.HasPrefix(name, "custopen_"), strings.HasPrefix(name, "custshut_"):
		open := strings.HasPrefix(name, "custopen_")
		return e.onBooking(name[len("custopen_"):], back, func(b Booking) (*Document, error) {
			if open {
				e.custOpen = b.ID
			}
			return e.lengthAnswer(b)
		})
	case overlay && name == "ovback":
		return back()
	case strings.HasPrefix(name, GoToSaleAction), strings.HasPrefix(name, "receipt_"):
		// "receipt_" is the panel's old "complete with a receipt" button: it
		// goes to the sale too (owner 2026-12-16); the picker page is gone.
		tk := strings.TrimPrefix(strings.TrimPrefix(name, GoToSaleAction), "receipt_")
		b, ok, err := e.load1(tk)
		switch {
		case err != nil:
			return nil, "", err
		case !ok:
			return back(e.errNotice(errGone))
		case !e.mineOK(b):
			return back(e.errNotice(errNotYours))
		}
		return e.goToSale(b, back)
	case strings.HasPrefix(name, "ci_"):
		doc, err := e.quickCheckIn(strings.TrimPrefix(name, "ci_"))
		return doc, "", err
	case strings.HasPrefix(name, "move_"):
		tk := strings.TrimPrefix(name, "move_")
		doc, err := e.moveStart(untoken(tk), e.dateOrToday(a))
		return doc, "", err
	case strings.HasPrefix(name, "findmove_"):
		doc, err := e.findTimes(a, untoken(strings.TrimPrefix(name, "findmove_")))
		return doc, "", err
	case strings.HasPrefix(name, "domove_"):
		doc, err := e.place(a, untoken(strings.TrimPrefix(name, "domove_")))
		return doc, "", err
	case strings.HasPrefix(name, "erasecheck_"):
		return e.onBooking(strings.TrimPrefix(name, "erasecheck_"), back, func(b Booking) (*Document, error) { return e.eraseCheck(b), nil })
	case strings.HasPrefix(name, "erase_"):
		return e.onBooking(strings.TrimPrefix(name, "erase_"), back, e.erase)
	case strings.HasPrefix(name, "ask_"), strings.HasPrefix(name, "do_"):
		ask := strings.HasPrefix(name, "ask_")
		parts := strings.SplitN(name, "_", 3)
		v, ok := verbs[parts[1]]
		if len(parts) == 3 && ok {
			return e.onBooking(parts[2], back, func(b Booking) (*Document, error) {
				if ask {
					return e.confirm(b, v), nil
				}
				return e.do(a, v, b)
			})
		}
	}
	return back(e.errNotice(engine.ErrInvalid))
}

// onBooking loads the booking an action names and runs fn on it. A booking
// that has gone (superseded, purged) is a notice, never a crash.
func (e *env) onBooking(tk string, back func(...Component) (*Document, string, error),
	fn func(Booking) (*Document, error)) (*Document, string, error) {
	b, ok, err := e.load1(tk)
	if err != nil {
		return nil, "", err
	}
	if !ok {
		return back(e.errNotice(errGone))
	}
	if !e.mineOK(b) {
		return back(e.errNotice(errNotYours))
	}
	doc, err := fn(b)
	if err != nil {
		return nil, "", err
	}
	return doc, "", nil
}
