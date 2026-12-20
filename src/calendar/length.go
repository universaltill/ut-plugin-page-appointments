package calendar

import (
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/universaltill/ut-plugin-page-appointments/src/engine"
)

// A booking's length (part C, owner 2026-12-16: "as the services have
// different timing, depending on the service it should block the time, they
// can change it and customise it"). A booking takes its service's length
// when it is made (the line keeps it, so a later change to the service never
// moves it); the desk can change one booking's length on New booking, in its
// panel (a stepper: the keyboard path) or by dragging its block's end on the
// grid. A longer booking is checked by the engine (engine.LongestVisit and
// the conflict and protected-time checks) and refused in plain words with
// the longest length that fits.

const (
	// lenStep is the stepper's step and the length search's step (minutes).
	lenStep = 5
	// lenMax bounds a length typed or dragged on the till (8 hours).
	lenMax = 480
	// lenField is the length field of New booking and of the panel.
	lenField = "minutes"
)

// lenPresets are the quick lengths offered beside the stepper.
var lenPresets = []int{15, 30, 45, 60, 90, 120}

// lengthField is the Length stepper (5-minute steps, quick lengths).
func lengthField(value int, required bool) Component {
	f := field(lenField, Key("appt.cal.len.field"), "number", required, nil, nil)
	if value > 0 {
		f["value"] = strconv.Itoa(value)
	}
	f["step"], f["min"], f["max"], f["presets"] = lenStep, lenStep, lenMax, lenPresets
	return f
}

// visitLen is a booking's service time in minutes (its buffer left out).
func visitLen(b Booking) int { return int(b.End.Sub(b.Start) / time.Minute) }

// canResize: an own booking of one service that still holds its time and
// has not started (the same states a move allows).
func (e *env) canResize(b Booking) bool {
	switch b.State {
	case engine.Booked, engine.Confirmed, engine.CheckedIn:
	default:
		return false
	}
	return b.Source == "own" && len(b.Lines) == 1
}

// lengthPanel is the panel's length form (posts len_<token>).
func (e *env) lengthPanel(b Booking) []Component {
	if !e.canResize(b) {
		return nil
	}
	return []Component{form("len_"+token(b.ID), Key("appt.cal.len.save"), lengthField(visitLen(b), true))}
}

// formLength reads a posted length: 0 when the field is empty or absent.
func formLength(f map[string]any) (int, error) {
	s := formStr(f, lenField)
	if s == "" {
		return 0, nil
	}
	n, err := strconv.Atoi(s)
	if err != nil || n < 1 || n > lenMax {
		return 0, errLength
	}
	return n, nil
}

var errLength = errors.New("length")

// limitText is the plain refusal of a length that does not fit.
func (e *env) limitText(lim engine.LengthLimit) string {
	at := e.hm(lim.At)
	var why string
	switch lim.Kind {
	case engine.LimitBooking:
		why = e.t.s("appt.cal.len.why_booking", at)
	case engine.LimitBreak:
		why = e.t.s("appt.cal.len.why_break", at)
	case engine.LimitTimeOff:
		why = e.t.s("appt.cal.len.why_away", at)
	case engine.LimitClosing:
		why = e.t.s("appt.cal.len.why_closing", at)
	default:
		why = e.t.s("appt.cal.len.why_max")
	}
	if lim.MaxMin > 0 {
		return why + " " + e.t.s("appt.cal.len.longest", lim.MaxMin)
	}
	return why
}

// resources are the visit's resources with their hours.
func (e *env) visitResources(b Booking) []engine.Resource {
	var out []engine.Resource
	seen := map[string]bool{}
	for _, h := range engine.HoldsOf(b.Appointment) {
		if seen[h.ResourceID] {
			continue
		}
		seen[h.ResourceID] = true
		if s, ok := e.staffByID(h.ResourceID); ok {
			out = append(out, s.Resource)
		}
	}
	return out
}

// lengthAnswer is where a length change answers: the calendar with the
// booking's panel open (a change made there), else the booking's page.
func (e *env) lengthAnswer(b Booking, lead ...Component) (*Document, error) {
	if e.fromCal || e.mineOnly {
		s := e.calFromParams(map[string]string{"date": isoDate(e.date(b.Start))})
		if s.mode == calMonth {
			s.mode = calDay
		}
		s.date, s.open = e.date(b.Start), b.ID
		// the answer's notices sit in the panel, under its actions, so the
		// main step stays where it was (calDocument draws them above the
		// grid only when the panel cannot open)
		e.panelNotes = append(e.panelNotes, lead...)
		return e.calDocument(s)
	}
	return e.detail(b, lead...), nil
}

// resize changes one booking's length to n minutes. A shorter length always
// fits; a longer one must fit the engine's search (hours, breaks, time off,
// other visits on any of its resources, the buffer kept) and the protected
// times, else it is refused and nothing is written.
func (e *env) resize(b Booking, n int) (*Document, error) {
	// a refusal closes the stepper and sits at the top of the panel, so it
	// is never hidden under the open length popover (tester round 2)
	refuse := func(c ...Component) (*Document, error) {
		e.lenOpen = ""
		e.panelTop = append(e.panelTop, c...)
		return e.lengthAnswer(b)
	}
	if !e.canResize(b) {
		return refuse(e.errNotice(engine.ErrTransitionNotAllowed))
	}
	if n < 1 || n > lenMax {
		return refuse(notice("warn", e.t.lit("appt.cal.len.range", lenMax)))
	}
	cur := visitLen(b)
	if n == cur {
		return refuse(notice("info", e.t.lit("appt.cal.len.same", cur)))
	}
	from, to := e.bounds(e.date(b.Start))
	around, err := e.deps.Store.Bookings(from.Add(-24*time.Hour), to.Add(24*time.Hour))
	if err != nil {
		return nil, err
	}
	if n > cur {
		lim := engine.LongestVisit(e.loc, b.Appointment, e.visitResources(b), engineAppts(around), lenStep)
		if n > lim.MaxMin {
			// what was tried stays said; the longest that fits is one tap
			c := []Component{notice("warn", Lit(e.t.s("appt.cal.len.tried", n)+" "+e.limitText(lim)))}
			if lim.MaxMin > cur {
				c = append(c, button(fmt.Sprintf("lenset_%s_%d", token(b.ID), lim.MaxMin),
					e.t.lit("appt.cal.len.use_longest", lim.MaxMin), "secondary"))
			}
			return refuse(c...)
		}
	}
	cand, err := engine.Resized(b.Appointment, n)
	if err != nil {
		if isUserError(err) {
			return refuse(e.errNotice(err))
		}
		return nil, err
	}
	cand.ID, cand.SupersedesID, cand.CreatedAt = e.deps.IDs(), b.ID, e.now
	res, err := engine.CheckConflict(cand, engineAppts(around), e.policy, nil, clockAt{e.now}, e.deps.IDs)
	if err != nil {
		if errors.Is(err, engine.ErrConflict) {
			return refuse(notice("warn", e.t.lit("appt.cal.overlap", e.overlapNames(res.ConflictingIDs, around))))
		}
		return nil, err
	}
	rules, err := e.slotRules(e.date(b.Start), b.Type)
	if err != nil {
		return nil, err
	}
	if _, err := engine.CheckSlotRules(cand, rules, e.now, nil, clockAt{e.now}, e.deps.IDs); err != nil {
		if errors.Is(err, engine.ErrProtectedSlot) {
			typ, _ := e.lockedType(rules, cand)
			return refuse(notice("warn", e.t.lit("appt.cal.len.protected", e.typeLabel(typ))))
		}
		return refuse(e.errNotice(err))
	}
	ev := engine.Event{ID: e.deps.IDs(), AppointmentID: cand.ID, ActorUserID: e.op.ActorID(), At: e.now,
		Kind: engine.KindStateChange, FromState: b.State, ToState: cand.State}
	nb := Booking{Appointment: cand, FirstName: b.FirstName, Type: b.Type, CustomerRef: b.CustomerRef, CustomerName: b.CustomerName}
	if err := e.deps.Store.Commit(Change{Insert: &nb, Superseded: b.ID, Events: []engine.Event{ev}}); err != nil {
		if errors.Is(err, engine.ErrConflict) || errors.Is(err, ErrGone) {
			return refuse(e.errNotice(errSlotTaken))
		}
		return nil, err
	}
	return e.lengthAnswer(nb, notice("info", e.t.lit("appt.cal.len.done", e.clientName(nb), e.span(nb), n)))
}

// lengthAct answers len_<token> (the panel's stepper).
func (e *env) lengthAct(a Ask, tk string) (*Document, error) {
	b, ok, err := e.load1(tk)
	if err != nil {
		return nil, err
	}
	if !ok {
		return e.calDocument(e.calFromParams(map[string]string{}), e.errNotice(errGone))
	}
	if !e.mineOK(b) {
		return e.calDocument(e.calFromParams(map[string]string{}), e.errNotice(errNotYours))
	}
	n, err := formLength(a.Form)
	if err != nil || n == 0 {
		e.panelTop = append(e.panelTop, notice("warn", e.t.lit("appt.cal.len.range", lenMax)))
		return e.lengthAnswer(b)
	}
	return e.resize(b, n)
}

// lengthSet answers lenset_<token>_<minutes> (the refusal's "Use longest
// possible" button): the same checks as a typed length.
func (e *env) lengthSet(rest string) (*Document, error) {
	i := strings.LastIndexByte(rest, '_')
	if i < 0 {
		return e.lengthAct(Ask{}, rest)
	}
	return e.lengthAct(Ask{Form: map[string]any{lenField: rest[i+1:]}}, rest[:i])
}

// calSize answers a block dragged on the grid: _row is the block's key and
// minutes its new length on the axis (its buffer included, as drawn).
func (e *env) calSize(a Ask, s calState) (*Document, error) {
	e.fromCal = true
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
	n, err := formLength(a.Form)
	if err != nil || n == 0 {
		return e.calDocument(s, notice("warn", e.t.lit("appt.cal.len.range", lenMax)))
	}
	return e.resize(b, n-b.BufferMin)
}
