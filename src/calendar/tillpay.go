package calendar

import (
	"errors"
	"strconv"
	"strings"

	"github.com/universaltill/ut-plugin-page-appointments/src/checkout"
	"github.com/universaltill/ut-plugin-page-appointments/src/engine"
	"github.com/universaltill/ut-plugin-page-appointments/src/labels"
	"github.com/universaltill/ut-plugin-page-appointments/src/money"
)

// The sale-screen "Appointments today" popup (owner 2026-12-16): each row says
// what the visit is booked for; a tap opens the visit with the one next step:
// Start service (booked/confirmed/checked in -> in service, who and when on
// the events), then Add to basket (core suggestions, one per service, ref
// appt:<id>:<i>; core adds each at the catalogue price, never twice while the
// line is in the basket, and the paid sale completes the visit through
// sale.completed). Ringing sales is every till role's job (#3079), so a
// signed-in operator may do both; a linked sign-in only on its own visits
// (mineOK), and the self-order kiosk sign-in never.

// ShopCurrency is an optional Store capability: the ISO code the booked
// prices are in. Without it prices show as plain amounts.
type ShopCurrency interface {
	ShopCurrency() (string, error)
}

// kioskUserID (links.go) is core's self-order kiosk sign-in (never a member of staff).

// canRingUp reports whether the operator may start a service or add it to
// the basket: anyone who rings sales on this till, never the kiosk.
func (e *env) canRingUp() bool {
	return e.op == nil || e.op.UserID != kioskUserID
}

func (e *env) currency() string {
	if c, ok := e.deps.Store.(ShopCurrency); ok {
		if cur, err := c.ShopCurrency(); err == nil {
			return cur
		}
	}
	return ""
}

// priceSymbols are the currencies drawn with a symbol; any other code is
// written out ("CHF 5.00").
var priceSymbols = map[string]string{"GBP": "£", "EUR": "€", "USD": "$", "TRY": "₺"}

// commaLocales write the decimal comma and the symbol after the amount.
var commaLocales = map[string]bool{"de": true, "fr": true, "es": true, "it": true, "pt": true, "nl": true, "tr": true, "pl": true}

// priceText formats a booked price for a row: the plugin's own words, as the
// popup is text, not a money table cell.
func priceText(locale, currency string, m money.Money) string {
	amount := m.Format()
	comma := commaLocales[locale]
	if comma {
		amount = strings.Replace(amount, ".", ",", 1)
	}
	switch sym, ok := priceSymbols[currency]; {
	case currency == "":
		return amount
	case ok && comma:
		return amount + " " + sym
	case ok:
		return sym + amount
	case comma:
		return amount + " " + currency
	default:
		return currency + " " + amount
	}
}

// visitTotal is the booked price of the whole visit (each line's amount is
// the line's total).
func visitTotal(b Booking) money.Money {
	var t money.Money
	for _, l := range b.Lines {
		t = t.Add(l.Amount)
	}
	return t
}

func (e *env) minutes(n int) string { return e.t.s("appt.cal.till_min", n) }

// visitWhat is "Haircut + Beard trim 45 min": the services and the visit's
// length as booked (a resized visit shows its new length).
func (e *env) visitWhat(b Booking) string {
	names := make([]string, 0, len(b.Lines))
	for _, l := range b.Lines {
		names = append(names, l.Name)
	}
	what := strings.Join(names, " + ")
	mins := int(b.End.Sub(b.Start).Minutes())
	if what == "" {
		return e.minutes(mins)
	}
	return what + " " + e.minutes(mins)
}

// visitRow is one popup row: time, first name, what, price, who, state. A tap
// opens the visit.
func (e *env) visitRow(b Booking) Component {
	parts := []string{e.hm(b.Start), e.clientName(b), e.visitWhat(b)}
	if len(b.Lines) > 0 {
		parts = append(parts, priceText(e.t.locale, e.currency(), visitTotal(b)))
	}
	parts = append(parts, e.staffName(b.ResourceID), e.stateWord(b.State))
	label := strings.Join(parts, " · ")
	tk := token(b.ID)
	if tk == "" {
		return para(Lit(label))
	}
	return button("sel_"+tk, Lit(label), "secondary")
}

// visitDocument is one visit in the popup, with its next step.
func (e *env) visitDocument(b Booking, lead ...Component) (*Document, error) {
	doc := &Document{Version: 1, Title: Key("appt.cal.today_title")}
	doc.Components = append(doc.Components, lead...)
	cur := e.currency()
	items := make([]Component, 0, len(b.Lines)+2)
	for _, l := range b.Lines {
		name := l.Name
		if l.Qty > 1 {
			name = strconv.Itoa(l.Qty) + " × " + name
		}
		items = append(items, Lit(name+" · "+e.minutes(l.DurationMin)+" · "+priceText(e.t.locale, cur, l.Amount)))
	}
	items = append(items,
		e.t.lit("appt.cal.d_labelled", e.wordS(labels.Practitioner), e.staffName(b.ResourceID)),
		e.t.lit("appt.cal.d_state", e.stateWord(b.State)))
	// The next step first, right under the name (the popup is short on a
	// till: what to press must not need a scroll), the details after it.
	doc.Components = append(doc.Components, heading(Lit(e.hm(b.Start)+" "+e.clientName(b))))
	details := list(items...)
	if b.State == engine.Completed {
		doc.Components = append(doc.Components, notice("info", Key("appt.cal.till_paid")), details)
		doc.Components = append(doc.Components, button("ovback", Key("appt.cal.till_back"), "secondary"))
		return doc, nil
	}
	// The till charges today's catalogue price: a change since booking is
	// said before paying, never hidden.
	for _, l := range b.Lines {
		if sv, ok := e.serviceBySKU(l.SKU); ok && !sv.Price.IsZero() && l.Qty > 0 && sv.Price.Scale(int64(l.Qty)) != l.Amount {
			doc.Components = append(doc.Components, notice("warn", e.t.lit("appt.cal.till_price_changed",
				priceText(e.t.locale, cur, l.Amount), priceText(e.t.locale, cur, sv.Price.Scale(int64(l.Qty))), l.Name)))
		}
	}
	tk := token(b.ID)
	// owner 2026-12-16: a linked visit carries its customer onto the sale
	// with the services; a first-name-only visit (a walk-in) is asked once,
	// skippable: "Add a customer to this sale?"
	custFirst := b.State == engine.CheckedIn || b.State == engine.InService
	if custFirst && b.CustomerRef == "" && (b.Source == "own" || b.Source == "") {
		doc.Components = append(doc.Components, e.customerSection(b, true)...)
	}
	if e.canRingUp() && tk != "" {
		switch b.State {
		case engine.Booked, engine.Confirmed, engine.CheckedIn:
			doc.Components = append(doc.Components, button("start_"+tk, Key("appt.cal.v.start"), "primary"))
		}
		if b.State == engine.CheckedIn || b.State == engine.InService {
			add, err := e.addToBasket(b)
			if err != nil {
				return nil, err
			}
			doc.Components = append(doc.Components, add...)
		}
	}
	doc.Components = append(doc.Components, details)
	if !custFirst || b.CustomerRef != "" {
		doc.Components = append(doc.Components, e.customerSection(b, false)...)
	}
	doc.Components = append(doc.Components, button("ovback", Key("appt.cal.till_back"), "secondary"))
	return doc, nil
}

// addToBasket is the visit's Add to basket step: core suggestions on the
// till overlay with the switch on; otherwise how to pay without it.
func (e *env) addToBasket(b Booking) ([]Component, error) {
	on := false
	if e.viewName == ViewTill {
		var err error
		if on, err = e.deps.Store.Handoff(); err != nil {
			return nil, err
		}
	}
	if !on {
		return []Component{para(Key("appt.cal.till_pay_manual"))}, nil
	}
	lines, err := checkout.BuildLines(b.Appointment)
	switch {
	case errors.Is(err, checkout.ErrNotOwn):
		return []Component{para(Key("appt.cal.provider_note"))}, nil
	case err != nil:
		return []Component{para(Key("appt.cal.till_no_lines"))}, nil
	case len(lines) > tillServices:
		return []Component{para(Key("appt.cal.till_too_many"))}, nil
	}
	cust := ""
	if e.customersOn() {
		cust = b.CustomerRef
	}
	items := make([]Component, 0, len(lines)+1)
	for i, l := range lines {
		name := b.Lines[i].Name
		if name == "" {
			name = l.SKU
		}
		items = append(items, suggestionItem(name, e.t.s("appt.cal.till_add", e.minutes(b.Lines[i].DurationMin)), l.SKU, l.Qty, l.Ref, cust))
	}
	if cust != "" {
		// the customer on the sale by itself too (core shows "On the sale"
		// once it is; never replaces a customer the cashier chose)
		items = append(items, customerItem(e.clientName(b), e.t.s("appt.cal.cust.to_sale"), cust))
	}
	return []Component{suggestions(items...), notice("info", Key("appt.cal.till_notice"))}, nil
}

// inChair moves the visit to in service: booked or confirmed visits are
// checked in first, so the log reads check-in then start, both by this
// operator at this time. One guarded write: a visit moved meanwhile is
// refused, nothing half-done. refusal is an operator error (nil = done);
// err is a store failure.
func (e *env) inChair(b Booking) (nb Booking, refusal error, err error) {
	if !e.canRingUp() {
		return b, errNotYours, nil
	}
	cur := b.Appointment
	var evs []engine.Event
	steps := []engine.State{engine.InService}
	if b.State == engine.Booked || b.State == engine.Confirmed {
		steps = []engine.State{engine.CheckedIn, engine.InService}
	}
	for _, to := range steps {
		next, ev, terr := engine.Transition(cur, engine.TransitionInput{To: to, ActorUserID: e.op.ActorID(), Now: e.now}, e.policy, e.deps.IDs)
		if terr != nil {
			if isUserError(terr) {
				return b, terr, nil
			}
			return b, nil, terr
		}
		cur, evs = next, append(evs, ev)
	}
	nb = Booking{Appointment: cur, FirstName: b.FirstName, Type: b.Type, CustomerRef: b.CustomerRef, CustomerName: b.CustomerName}
	if cerr := e.deps.Store.Commit(Change{Update: &nb, From: b.State, Events: evs}); cerr != nil {
		if errors.Is(cerr, ErrGone) {
			return b, errGone, nil
		}
		return b, nil, cerr
	}
	return nb, nil, nil
}

// startService is the popup's Start service.
func (e *env) startService(b Booking) (*Document, error) {
	nb, refusal, err := e.inChair(b)
	switch {
	case err != nil:
		return nil, err
	case errors.Is(refusal, errGone):
		return e.todayDocument(e.errNotice(errGone))
	case refusal != nil:
		return e.visitDocument(b, e.errNotice(refusal))
	}
	return e.visitDocument(nb, notice("info", e.t.lit("appt.cal.till_started", e.clientName(b), e.staffName(b.ResourceID), e.hm(e.now))))
}

// TillFocus is an optional Store capability: the visit a sign-in sent to the
// sale (Go to sale), which the till popup opens on its next draw, once.
type TillFocus interface {
	TillFocus(userID string) (string, error)
	SaveTillFocus(userID, appointmentID string) error
}

// focusUser is the focus key of the operator ("-" when sign-in is off).
func (e *env) focusUser() string {
	if id := e.op.ActorID(); id != "" {
		return id
	}
	return "-"
}

// TillRouteSuffix is the till popup's page route under the plugin route
// (manifest entry "till", overlay_only).
const TillRouteSuffix = "/till"

// GoToSaleAction is the action a booking's panel posts to take the visit to
// the sale: "paygo_" + the booking token. goToSale puts the visit in the
// chair if it is not yet, remembers it for this sign-in and answers a
// redirect to the overlay-only till page, which core turns into the sell
// screen with the popup open on this visit (Add to basket, one tap per
// service: core never lets a plugin fill the basket by itself).
const GoToSaleAction = "paygo_"

func (e *env) goToSale(b Booking, back func(...Component) (*Document, string, error)) (*Document, string, error) {
	switch {
	case b.State == engine.Completed:
		return back(notice("info", Key("appt.cal.till_paid")))
	case b.Source != "own" && b.Source != "":
		return back(notice("info", Key("appt.cal.provider_note")))
	case !e.canRingUp():
		return back(e.errNotice(errNotYours))
	}
	if b.State != engine.InService {
		nb, refusal, err := e.inChair(b)
		if err != nil {
			return nil, "", err
		}
		if refusal != nil {
			return back(e.errNotice(refusal))
		}
		b = nb
	}
	if tf, ok := e.deps.Store.(TillFocus); ok {
		if err := tf.SaveTillFocus(e.focusUser(), b.ID); err != nil {
			return nil, "", err
		}
	}
	return nil, e.deps.Route + TillRouteSuffix, nil
}

// focusedVisit is the visit this sign-in sent to the sale, read once: the
// popup opens on it, later draws show the list.
func (e *env) focusedVisit() (Booking, bool, error) {
	tf, ok := e.deps.Store.(TillFocus)
	if !ok || e.viewName != ViewTill {
		return Booking{}, false, nil
	}
	id, err := tf.TillFocus(e.focusUser())
	if err != nil || id == "" {
		return Booking{}, false, err
	}
	if err := tf.SaveTillFocus(e.focusUser(), ""); err != nil {
		return Booking{}, false, err
	}
	b, ok, err := e.deps.Store.Booking(id)
	if err != nil || !ok || !e.mineOK(b) {
		return Booking{}, false, err
	}
	return b, true, nil
}
