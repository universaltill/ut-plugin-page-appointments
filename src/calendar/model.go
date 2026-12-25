package calendar

import (
	"time"

	"github.com/universaltill/ut-plugin-page-appointments/src/engine"
	"github.com/universaltill/ut-plugin-page-appointments/src/money"
	"github.com/universaltill/ut-plugin-page-appointments/src/store"
)

// Booking is an appointment plus the one personal field the till keeps.
// There is no phone, email or note field by design (appointment-v1 section 1
// and 7): do not add one.
type Booking struct {
	engine.Appointment
	FirstName string
	// Type is the appointment type code it was booked as (ut-docs#8342), "".
	Type string
	// CustomerRef is the core customer id the booking is linked to ("" none;
	// owner 2026-12-16). Only the id is kept here; CustomerName is core's
	// first name for it, read through customers:pick when the rows load.
	// A linked booking keeps no FirstName of its own.
	CustomerRef  string
	CustomerName string
	// Online is who confirmed a booking made on the shop's public page
	// (ut-docs#8637): "main_till" or "cloud"; "" for a booking made here.
	// Only the one-booking read fills it (the panel says so).
	Online string
	// Overlap is why this visit shares its time with another one (the
	// override's reason, ut-docs#8351 review round 3); "" = it does not.
	// Only the one-booking read fills it.
	Overlap string
}

// Staff is a bookable resource with its display name. A provider-mastered
// resource takes walk-ins only; its future bookings come from the provider.
type Staff struct {
	engine.Resource
	Name             string
	ProviderMastered bool
}

// ServiceInfo is a service with the catalogue name and the live price shown
// as the quote on the booking line. NotInCatalogue marks a service switched
// on in the appointments settings that is still not bookable because the
// till's catalogue has no active item with its SKU (Active is then false).
type ServiceInfo struct {
	engine.Service
	Name           string
	Price          money.Money
	NotInCatalogue bool
}

// Shop holds the shop facts the calendar needs.
type Shop struct {
	TimeZone   string // IANA name, e.g. "Europe/London"
	OriginTill string // id of the main till writing the rows
}

// Queued is a walk-in waiting for a chair.
type Queued struct {
	engine.Walkin
	FirstName  string
	ServiceSKU string
}

// Change is one write the calendar needs. The host refuses BEGIN/COMMIT for a
// guest and runs one statement per call, so a Store cannot use a transaction:
// adapter.Store applies a Change in a crash-safe order (insert row, then
// events, then the queue entry goes; an update moves the state projection
// first, then appends events) and store.Reconcile repairs a crash in between.
// A seated walk-in reuses its queue id, so the queue never lists a walk-in
// that is already an appointment.
type Change struct {
	// Insert is a new appointment row (booking, walk-in, replacement row).
	Insert *Booking
	// Superseded is the id of the row Insert replaces; it stops holding time.
	Superseded string
	// Update replaces the projected state (and LateCancel/SaleRef) of an
	// existing row. Booking data never changes in place.
	Update *Booking
	// From is the state the decision behind Update was made on. The write is
	// guarded on it (UPDATE ... WHERE state = From): if another event moved
	// the row meanwhile, Commit returns ErrGone and nothing changes. An
	// Update without From is refused.
	From engine.State
	// Events are appended to the audit log, in order.
	Events []engine.Event
	// Dequeue removes a queued walk-in; Enqueue adds one.
	Dequeue string
	Enqueue *Queued
}

// InUse is who has a visit the calendar draws in a range: who leads one, and
// who any holds (the lead included).
type InUse struct{ Leads, Held map[string]bool }

// inUse reads InUse off bookings already read.
func inUse(bs []Booking) InUse {
	u := InUse{Leads: map[string]bool{}, Held: map[string]bool{}}
	for _, b := range bs {
		if shown(b) {
			u.Leads[b.ResourceID] = true
			for _, h := range engine.HoldsOf(b.Appointment) {
				u.Held[h.ResourceID] = true
			}
		}
	}
	return u
}

// Month is the month view's read: the visits of each day, and the first of
// them by start then id. A visit in First has only its id, resource, start,
// state, first name and customer.
type Month struct {
	Count []int
	First []Booking
}

// Store is what the calendar needs from persistence; adapter.Store implements
// it on store.Repository (ut-docs#7208). Bookings returns the current rows
// (never superseded ones, any state) that overlap [from, to). Booking returns
// a current row only: a superseded or missing row is "not found", so a
// repeated post of a move cannot act on the old row. A Store may also
// implement Eraser and ReceiptDesk (desk.go) to offer the erase and
// complete-with-receipt buttons.
type Store interface {
	Shop() (Shop, error)
	Staff() ([]Staff, error)
	Services() ([]ServiceInfo, error)
	Policy() (engine.Policy, error)
	// Handoff reports the plugin setting checkout_handoff (default off): when
	// off the overlay offers no "Take to till" suggestions (ut-docs#7115).
	Handoff() (bool, error)
	Bookings(from, to time.Time) ([]Booking, error)
	// Month reads what the month view shows of the days between bounds (each
	// day's start and, last, the end of the last day), not every visit:
	// a busy month is over a thousand. pick is told who is in use there and
	// answers whose visits (as the lead) are counted and named.
	Month(bounds []time.Time, perDay int, pick func(InUse) []string) (Month, error)
	Booking(id string) (Booking, bool, error)
	Queue() ([]Queued, error)
	Commit(Change) error
}

// Operator is the signed-in person, as the host sends it.
type Operator struct {
	UserID      string   `json:"user_id"`
	Role        string   `json:"role"`
	Permissions []string `json:"permissions"`
}

// IsManager reports whether the host's role may do manager corrections. A
// missing operator (sign-in off) means "no role limits" (plugin-views.md).
func (o *Operator) IsManager() bool {
	if o == nil {
		return true
	}
	switch o.Role {
	case "manager", "admin", "owner":
		return true
	}
	return false
}

// ActorID is the id recorded on events; empty when nobody is signed in.
func (o *Operator) ActorID() string {
	if o == nil {
		return ""
	}
	return o.UserID
}

// Ask is a ui.view.ask or ui.action.ask payload. Now is set by the host.
type Ask struct {
	View     string            `json:"view"`
	Action   string            `json:"action"`
	Form     map[string]any    `json:"form"`
	Params   map[string]string `json:"params"`
	Locale   string            `json:"locale"`
	Operator *Operator         `json:"operator"`
	// Row is core's "row": the key of the table row whose button was
	// pressed (ut-docs#7468). Core does not sign it: always re-validated.
	Row string    `json:"row"`
	Now time.Time `json:"-"`
}

// Deps are the handler's collaborators.
type Deps struct {
	Store Store
	IDs   engine.IDGen
	// Route is the plugin's own calendar page, the redirect target of the
	// sell-screen overlay's "Open calendar" button.
	Route string
	// ShopName, when set, returns the shop's name for the queue board title
	// (shop.context.v2 store_name); "" or nil shows the board's own title.
	ShopName func() string
	// Users, when set, lists the till's sign-ins (users.list.v1: id, display
	// name, active) for the manager's link page; nil or an error: the link
	// page says the till did not share the list.
	Users func() ([]TillUser, error)
}

// overlapText is the reason two visits share a time, in the shop's language:
// a reason the plugin recorded itself is shown by its key; one a manager
// typed is shown as typed (review round 4 of ut-docs#8351, B4-L2).
func (e *env) overlapText(reason string) string {
	if reason == store.OverlapOnlineTaken {
		return e.t.s("appt.cal.overlap.online_taken")
	}
	return reason
}
