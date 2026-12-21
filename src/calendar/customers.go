package calendar

import (
	"errors"
	"time"

	"github.com/universaltill/ut-plugin-page-appointments/src/store"
)

// Booking customers (owner 2026-12-16, design booking-customers 1217): the
// person who books is one of the till's customers from the moment the
// booking is saved. Core draws the customer picker (field kind "customer",
// permission customers:pick), matches a typed new customer by phone or email
// or creates it on save, and hands the plugin a verified id only. The plugin
// keeps the id (migration 0008) and asks core for the first name to show.
// A walk-in with no contact details may still be booked by first name only
// and linked later (Set customer). Online guest matching is a later phase.

var (
	// errCustomerRequired: neither a customer nor a walk-in first name.
	errCustomerRequired = errors.New("customer_required")
	// errCustomerPick: Set customer was pressed with nothing picked and no
	// new customer typed (that form has no first-name field).
	errCustomerPick = errors.New("customer_pick")
	// errCustomerOff: the till does not let this plugin pick customers.
	errCustomerOff = errors.New("customer_off")
)

// CustomerLinker is implemented by a Store that keeps booking customers.
// CustomersOn reports whether the till lets the plugin pick customers (the
// customers:pick grant); without it the forms keep the first-name field.
type CustomerLinker interface {
	CustomersOn() bool
	LinkCustomer(appointmentID, customerRef, by string, until time.Time) error
}

func (e *env) custLinker() (CustomerLinker, bool) {
	l, ok := e.deps.Store.(CustomerLinker)
	return l, ok
}

// customersOn is CustomersOn, asked once per answer.
func (e *env) customersOn() bool {
	if e.custOn == nil {
		on := false
		if l, ok := e.custLinker(); ok {
			on = l.CustomersOn()
		}
		e.custOn = &on
	}
	return *e.custOn
}

// postedCustomer reads the customer field core verified ("" none).
func postedCustomer(a Ask) (string, error) {
	c := formStr(a.Form, "customer")
	if c == "" {
		return "", nil
	}
	if !store.ValidCustomerRef(c) {
		return "", errCustomerRequired
	}
	return c, nil
}

// linkCustomer links a booking row; refused without the grant.
func (e *env) linkCustomer(b Booking, customer string) error {
	l, ok := e.custLinker()
	if !ok || !e.customersOn() {
		return errCustomerOff
	}
	if !store.ValidCustomerRef(customer) {
		return errCustomerRequired
	}
	return l.LinkCustomer(b.ID, customer, e.op.ActorID(), b.End)
}

// customerSection is the booking's customer block, in the calendar panel and
// the till popup: core's picker with the linked customer (its card: latest
// note, Notes, History) or, for a first-name-only booking, the search
// prefilled with that name ("Set customer"). Saving posts setcust_<token>.
// prompt adds the till's one-line question for a walk-in.
func (e *env) customerSection(b Booking, prompt bool) []Component {
	tk := token(b.ID)
	if !e.customersOn() || tk == "" || !e.canRingUp() {
		return nil
	}
	var out []Component
	// never "Save customer" on a linked visit (tester round 3): the one
	// button links, or relinks to another picked customer
	submit := Key("appt.cal.cust.set")
	if b.CustomerRef == "" {
		if prompt {
			out = append(out, para(Key("appt.cal.cust.prompt")))
		}
	}
	out = append(out, form(SetCustomerAction+tk, submit, customerField("customer", Key("appt.cal.cust.label"), b.CustomerRef, b.FirstName)))
	return out
}

// SetCustomerAction links the booking to the posted customer:
// "setcust_" + the booking token.
const SetCustomerAction = "setcust_"

// setCustomer links (or relinks) a booking to the customer core verified.
// Linking is a desk action on an own booking the operator may act on.
func (e *env) setCustomer(a Ask, b Booking) (Booking, error) {
	if !e.canRingUp() || !e.mineOK(b) {
		return b, errNotYours
	}
	if b.Source != "own" && b.Source != "" {
		return b, errProviderMove
	}
	c, err := postedCustomer(a)
	if err != nil {
		return b, err
	}
	if c == "" {
		return b, errCustomerPick
	}
	if err := e.linkCustomer(b, c); err != nil {
		return b, err
	}
	b.CustomerRef = c
	if fresh, ok, err := e.deps.Store.Booking(b.ID); err == nil && ok {
		b = fresh // core's first name for the new link
	}
	return b, nil
}

// panelCustomer is the booking panel's customer line (tester round 3): one
// secondary button "Customer: Lee · Change" (linked) or "Customer: Lee · Set
// customer" (a first-name booking), so the panel's one primary step stays
// near the top and there is no second green button. A tap opens the picker
// (custopen_); Set customer links and folds it again.
func (e *env) panelCustomer(b Booking) []Component {
	tk := token(b.ID)
	if !e.customersOn() || tk == "" || !e.canRingUp() {
		return nil
	}
	if e.custOpen == b.ID {
		return []Component{form(SetCustomerAction+tk, Key("appt.cal.cust.set"), customerField("customer", Key("appt.cal.cust.label"), b.CustomerRef, b.FirstName)),
			button("custshut_"+tk, Key("appt.cal.cust.close"), "secondary")}
	}
	var label string
	switch {
	case b.CustomerRef != "":
		label = e.t.s("appt.cal.cust.line_change", e.clientName(b))
	case b.FirstName != "":
		label = e.t.s("appt.cal.cust.line_set", b.FirstName)
	default:
		label = e.t.s("appt.cal.cust.line_none")
	}
	return []Component{button("custopen_"+tk, Lit(label), "secondary")}
}
