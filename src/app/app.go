// Package app is the plugin's event router: it turns the host's events into
// calls on the calendar, the admin pages, the retention purge and the
// completion outbox, over the plugin-owned database (ABI 2 db_exec/db_query).
//
// It has no build tag, so the whole plugin runs natively in tests against the
// Go SDK's fake host; src/main.go (wasip1) only supplies the real
// collaborators. One event is one wasm instance: nothing is cached across
// events and the repository mutex only orders calls inside one event.
package app

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/universaltill/universal-till/sdk/plugin"

	"github.com/universaltill/ut-plugin-page-appointments/src/adapter"
	"github.com/universaltill/ut-plugin-page-appointments/src/admin"
	"github.com/universaltill/ut-plugin-page-appointments/src/calendar"
	"github.com/universaltill/ut-plugin-page-appointments/src/checkout"
	"github.com/universaltill/ut-plugin-page-appointments/src/engine"
	"github.com/universaltill/ut-plugin-page-appointments/src/money"
	"github.com/universaltill/ut-plugin-page-appointments/src/store"
)

// PluginID is the manifest id; the tick event and the completed event are
// named after it (a test pins both to manifest.json).
const PluginID = "com.universaltill.page-appointments"

// TickEvent is the plugin's own schedule event (manifest schedules[]).
const TickEvent = PluginID + ".tick"

// OriginTill is stored on every row: the main till is the sole writer
// (ADR-0086), so the origin is one constant.
const OriginTill = "main"

// Event types the host sends.
const (
	evViewAsk   = "ui.view.ask"
	evActionAsk = "ui.action.ask"
	// evSaleCompleted is core's sale.completed (manifest hook, ut-docs#7115).
	evSaleCompleted = "sale.completed"
	// evCustomerErased is core's customer.erased (manifest hook, owner
	// 2026-12-16): the erased customer's bookings lose their link.
	evCustomerErased = "customer.erased"
)

// Publisher is event_publish (checkout.Publisher), so tests can fake it.
type Publisher = checkout.Publisher

// Deps are the host-facing collaborators.
type Deps struct {
	DB        store.DB
	Catalogue adapter.Catalogue
	Receipts  adapter.Receipts
	Pub       Publisher
	// ShopCurrency reads the till's currency (shop.context.v2); nil skips the
	// first-run seeding of the plugin's currency setting.
	ShopCurrency func() (string, error)
	// ShopName reads the shop's name (shop.context.v2) for the queue board
	// title; nil or an error shows the board's own title.
	ShopName func() (string, error)
	// Users lists the till's sign-ins (users.list.v1) for the calendar's
	// link page; nil: the page says the till did not share them.
	Users func() ([]calendar.TillUser, error)
	// Customers reads core's first names of customer ids (customers:pick,
	// owner 2026-12-16); called with nil it only probes the grant. nil: the
	// calendar keeps first names only.
	Customers func(ids []string) (map[string]string, error)
	// Records is the plugin-records channel for the replica snapshot; nil
	// disables it.
	Records Records
	// Cloud is the plugin cloud records channel for the online booking feed
	// (ut-docs#8637); nil disables it.
	Cloud Cloud
	// Setting reads one of the plugin's own settings from the host
	// (settings_get); nil reads every setting as unset, so online booking
	// stays off.
	Setting func(key string) (string, error)
	// IDs returns unique ids; nil uses random UUIDv4 text.
	IDs engine.IDGen
	// Now overrides the event time (tests); zero uses the event's timestamp.
	Now time.Time
}

// Handlers returns the SDK handler table.
func Handlers(d Deps) plugin.Handlers {
	h := func(ev plugin.Event) (any, error) { return handle(d, ev) }
	return plugin.Handlers{evViewAsk: h, evActionAsk: h, evSaleCompleted: h, evCustomerErased: h, TickEvent: h,
		BookingCreatedEvent: h, OnlinePageEvent: h, AvailabilityWantedEvent: h,
		BookingCancelledEvent: h, BookingMoveEvent: h, MoveUndoneEvent: h}
}

type fixedClock struct{ t time.Time }

func (c fixedClock) Now() time.Time { return c.t }

// NewID is a random UUIDv4 (crypto/rand: WASI random_get in the guest).
func NewID() string {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		panic(fmt.Sprintf("appointments: no randomness: %v", err))
	}
	b[6] = b[6]&0x0f | 0x40
	b[8] = b[8]&0x3f | 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:])
}

type askPayload struct {
	View     string             `json:"view"`
	Action   string             `json:"action"`
	Form     map[string]any     `json:"form"`
	Invalid  []string           `json:"invalid"`
	Params   map[string]string  `json:"params"`
	Locale   string             `json:"locale"`
	Operator *calendar.Operator `json:"operator"`
	// Row is core's table row key (ut-docs#7468), only on a row button post.
	Row string `json:"row"`
}

func eventTime(d Deps, ev plugin.Event) time.Time {
	if !d.Now.IsZero() {
		return d.Now.UTC()
	}
	if t, err := ev.Time(); err == nil {
		return t.UTC()
	}
	return time.Now().UTC()
}

func handle(d Deps, ev plugin.Event) (any, error) {
	ctx := context.Background()
	now := eventTime(d, ev)
	ids := d.IDs
	if ids == nil {
		ids = NewID
	}
	repo := store.New(d.DB, fixedClock{now}, ids, OriginTill)
	co := &adapter.Checkout{Ctx: ctx, Repo: repo, StaffRef: staffRef(ctx, repo)}
	proc := &checkout.Processor{Store: co, Pub: d.Pub, Receipts: d.Receipts, Clock: fixedClock{now}, IDs: ids,
		Policy: policy(ctx, repo), StaffRef: co.StaffRef}

	switch ev.Type {
	case TickEvent:
		return nil, tick(ctx, repo, proc, d, now)
	case evSaleCompleted:
		return nil, onSaleCompleted(ctx, d, repo, proc, ev)
	case evCustomerErased:
		return nil, onCustomerErased(ctx, repo, ev)
	case BookingCreatedEvent, BookingCancelledEvent, BookingMoveEvent, MoveUndoneEvent:
		return onBooking(ctx, d, repo, ids, now, ev)
	case OnlinePageEvent:
		return onOnlinePage(ctx, d, repo, ev)
	case AvailabilityWantedEvent:
		return onAvailabilityWanted(ctx, d, repo, now)
	case evViewAsk, evActionAsk:
	default:
		return nil, nil
	}
	var p askPayload
	if err := ev.Decode(&p); err != nil {
		return nil, fmt.Errorf("appointments: bad ask: %w", err)
	}
	if d.isReplica() {
		if isKiosk(p.Operator) {
			// the snapshot names clients and a replica has no board (P5)
			return kioskRefusal(), nil
		}
		// A replica writes no appointment data and offers no action: every
		// page is the main till's read-only snapshot (design 7207 section 5).
		return replicaAnswer(d, p, now)
	}
	seedCurrency(ctx, repo, d)
	onPage := p.View == calendar.ViewDay // the one Appointments page
	st := &adapter.Store{Ctx: ctx, Repo: repo, Catalogue: d.Catalogue, OriginTill: OriginTill, Customers: d.Customers}
	linked, err := calendar.Deps{Store: st}.LinkedOnly(p.Operator)
	if err != nil {
		return nil, err
	}
	// The one role -> sections rule (allowed) guards every section's view
	// and action, with or without its section code, before it runs.
	guard := sectionOf(p)
	sec := pickSection(&p)
	if sec != nil {
		guard = sec
	} else if guard != nil && guard.view == calendar.ViewBoard {
		// the board's own refresh, posted bare: the board answers it,
		// never the calendar (final review 2026-12-21 S1)
		sec, p.View = guard, calendar.ViewBoard
	}
	kiosk := isKiosk(p.Operator)
	if !allowedAs(guard, p.Operator.IsManager(), linked, kiosk) {
		if kiosk {
			return kioskRefusal(), nil
		}
		return refusal(guard), nil
	}
	ans, err := answer(ctx, d, repo, proc, ev, p, ids, now)
	if err != nil || !onPage {
		return ans, err
	}
	// the kiosk's board has no section navigation (nothing else to open)
	return decorate(ans, sec, p.Operator, linked || kiosk)
}

// answer asks the calendar or the admin pages.
func answer(ctx context.Context, d Deps, repo *store.Repository, proc *checkout.Processor, ev plugin.Event, p askPayload, ids func() string, now time.Time) (any, error) {
	if isCalendar(p.View) {
		if ev.Type == evViewAsk {
			// Only the cheap, day-bounded part of the retention purge runs on
			// the interactive path (yesterday's walk-in queue, first names).
			// The scan of the appointment table belongs to the schedule tick
			// (hourly), so an open never pays for a large database (#7268).
			_ = purgeQueue(ctx, repo)
			_ = proc.Flush()
		}
		st := &adapter.Desk{Store: &adapter.Store{Ctx: ctx, Repo: repo, Catalogue: d.Catalogue, OriginTill: OriginTill, Customers: d.Customers},
			Proc: proc, Source: d.Receipts}
		deps := calendar.Deps{Store: st, IDs: ids, Route: "/plugin/appointments", ShopName: shopName(d), Users: d.Users}
		a := calendar.Ask{View: p.View, Form: p.Form, Params: p.Params, Locale: p.Locale, Operator: p.Operator, Row: p.Row, Now: now}
		if ev.Type == evActionAsk {
			a.Action = p.Action
		}
		ans, err := deps.Handle(a)
		if err != nil {
			return nil, err // never encode the empty answer of a failed ask
		}
		if ev.Type == evActionAsk {
			_ = publishSnapshot(ctx, repo, d, now) // never blocks the operator
			_ = publishFeed(ctx, repo, d, now)
		}
		return ans, nil
	}
	h := &admin.Handler{Repo: repo, NewID: ids, Prices: prices(d), Names: names(d), OnlinePage: onlinePage(ctx, d, repo),
		CloudTakes: func(f string) bool {
			takes, err := cloudTakes(ctx, repo)
			return err == nil && takes(f)
		},
		UploadRefused: uploadRefused(d)}
	op := toAdminOperator(p.Operator)
	var (
		resp admin.Response
		err  error
	)
	defer func() { // a changed resource or service reaches replicas too
		if ev.Type == evActionAsk && err == nil {
			_ = publishSnapshot(ctx, repo, d, now)
			_ = publishFeed(ctx, repo, d, now) // hours, services, settings feed the online page
		}
	}()
	if ev.Type == evViewAsk {
		resp, err = h.HandleView(ctx, admin.ViewRequest{View: p.View, Params: p.Params, Locale: p.Locale, Operator: op})
	} else {
		resp, err = h.HandleAction(ctx, admin.ActionRequest{View: p.View, Action: p.Action, Row: p.Row, Form: p.Form, Invalid: p.Invalid, Locale: p.Locale, Operator: op})
	}
	if err != nil {
		return nil, err
	}
	return resp, nil
}

func isCalendar(view string) bool {
	return view == calendar.ViewDay || view == calendar.ViewToday || view == calendar.ViewTill || view == calendar.ViewBoard ||
		view == calendar.ViewWaitlist
}

// shopName adapts the host's shop name for the board title: an error (the
// host refused the view) shows the board's own title, never an error page.
func shopName(d Deps) func() string {
	if d.ShopName == nil {
		return nil
	}
	return func() string {
		n, err := d.ShopName()
		if err != nil {
			return ""
		}
		return n
	}
}

func toAdminOperator(o *calendar.Operator) *admin.Operator {
	if o == nil {
		return nil
	}
	return &admin.Operator{UserID: o.UserID, Role: o.Role, Permissions: o.Permissions}
}

// onSaleCompleted completes the visits whose service lines were all in a paid
// sale (ut-docs#7115). Off by default (setting checkout_handoff): then it
// returns without touching any data, and "Complete with a receipt" is the way
// to finish a visit. A replica never completes: the appointment data lives on
// the main till, and the line ref is not part of the sale sync. Only a store
// failure is an error (the host treats the event as best effort and logs it);
// a payload that does not decode is dropped, never retried.
func onSaleCompleted(ctx context.Context, d Deps, repo *store.Repository, proc *checkout.Processor, ev plugin.Event) error {
	if d.isReplica() {
		return nil
	}
	set, err := repo.Settings(ctx)
	if err != nil {
		return err
	}
	if !set.CheckoutHandoff {
		return nil
	}
	var s checkout.SaleCompleted
	if err := ev.Decode(&s); err != nil {
		return nil
	}
	if _, err = proc.HandleSaleCompleted(s, s.CashierID); errors.Is(err, engine.ErrSaleRefRequired) {
		return nil // no sale id: nothing to complete, nothing to retry
	}
	return err
}

// tick is the schedule event: retention purge (names and the day's queue),
// the reconcile of any state projection a crash left behind, and the
// republish of unpublished completions.
func tick(ctx context.Context, repo *store.Repository, proc *checkout.Processor, d Deps, now time.Time) error {
	var errs []string
	if err := purge(ctx, repo); err != nil {
		errs = append(errs, "purge: "+err.Error())
	}
	if _, err := repo.Reconcile(ctx); err != nil {
		errs = append(errs, "reconcile: "+err.Error())
	}
	if err := proc.Flush(); err != nil {
		errs = append(errs, "flush: "+err.Error())
	}
	if err := publishSnapshot(ctx, repo, d, now); err != nil {
		errs = append(errs, "snapshot: "+err.Error())
	}
	if err := publishFeed(ctx, repo, d, now); err != nil {
		errs = append(errs, "feed: "+err.Error())
	}
	if len(errs) > 0 {
		return fmt.Errorf("appointments tick: %s", strings.Join(errs, "; "))
	}
	return nil
}

func purge(ctx context.Context, repo *store.Repository) error {
	_, err := repo.Purge(ctx)
	return err
}

func purgeQueue(ctx context.Context, repo *store.Repository) error {
	day, err := repo.DayStart(ctx)
	if err != nil {
		return err
	}
	_, err = repo.PurgeQueue(ctx, day)
	return err
}

func policy(ctx context.Context, repo *store.Repository) engine.Policy {
	set, err := repo.Settings(ctx)
	if err != nil {
		return engine.DefaultPolicy()
	}
	return set.Policy
}

// staffRef maps a resource to its logbook staff reference, "" when unmapped.
func staffRef(ctx context.Context, repo *store.Repository) func(string) string {
	return func(id string) string {
		r, err := repo.Resource(ctx, id)
		if err != nil {
			return ""
		}
		return r.LogbookStaffRef
	}
}

// seedCurrency stores the till's currency as the plugin's default the first
// time, instead of the GB default of a shop that never opened the settings
// page (N15). A failure leaves the default; it never blocks the page.
func seedCurrency(ctx context.Context, repo *store.Repository, d Deps) {
	if d.ShopCurrency == nil {
		return
	}
	if stored, err := repo.SettingStored(ctx, "currency"); err != nil || stored {
		return
	}
	if code, err := d.ShopCurrency(); err == nil && len(code) == 3 {
		_ = repo.SeedCurrency(ctx, strings.ToUpper(code))
	}
}

func prices(d Deps) admin.PriceLookup {
	if d.Catalogue == nil {
		return nil
	}
	return func(sku string) (money.Money, bool) {
		items, err := d.Catalogue.Items([]string{sku})
		it, ok := items[sku]
		if err != nil || !ok {
			return 0, false
		}
		return it.Price, true
	}
}

// names reads a service's catalogue name for the admin pages (nil: none).
func names(d Deps) func(string) (string, bool) {
	if d.Catalogue == nil {
		return nil
	}
	return func(sku string) (string, bool) {
		items, err := d.Catalogue.Items([]string{sku})
		it, ok := items[sku]
		if err != nil || !ok {
			return "", false
		}
		return it.Name, true
	}
}

// Marshal is a helper for tests: an answer as the host would read it.
func Marshal(a any) string { b, _ := json.Marshal(a); return string(b) }
