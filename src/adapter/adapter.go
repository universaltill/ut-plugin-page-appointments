// Package adapter implements calendar.Store on store.Repository (ut-docs#7208,
// review items B4, N9, N13). The calendar decides (availability, conflicts,
// overrides, transitions) and hands the adapter prepared rows and events; the
// repository owns the write order, because the host refuses BEGIN/COMMIT and
// runs one statement per call:
//
//   - insert: lines, then the appointment row (the commit point; a superseding
//     row also retires the old one, the unique index admits one superseder),
//     then the events, then the queue entry is removed. A crash after the row
//     leaves a booking with missing events (store.Reconcile repairs it) and,
//     for a seated walk-in, a queue entry the queue never lists because its id
//     is an appointment id.
//   - update: the state projection moves first, guarded on the state the
//     caller decided on (Change.From; UPDATE ... WHERE state = From, 0 rows
//     = refused), then the events.
//
// A row that is superseded, missing or already moved is calendar.ErrGone.
package adapter

import (
	"context"
	"errors"
	"slices"
	"sort"
	"time"

	"github.com/universaltill/ut-plugin-page-appointments/src/calendar"
	"github.com/universaltill/ut-plugin-page-appointments/src/engine"
	"github.com/universaltill/ut-plugin-page-appointments/src/money"
	"github.com/universaltill/ut-plugin-page-appointments/src/store"
)

// Item is what the till's catalogue says about a service SKU.
type Item struct {
	Name   string
	Price  money.Money
	Active bool
}

// Catalogue resolves service SKUs to catalogue items (the host's
// catalog.items.v1 view). A SKU the catalogue does not know is absent from
// the map: the service is then not bookable.
type Catalogue interface {
	Items(skus []string) (map[string]Item, error)
}

// Store is calendar.Store over a repository.
type Store struct {
	Ctx        context.Context
	Repo       *store.Repository
	Catalogue  Catalogue
	OriginTill string
	// Customers reads core's first names of customer ids (customers_names,
	// customers:pick; owner 2026-12-16). Called with nil it only asks
	// whether the grant is there. nil: no customer links are shown or made.
	Customers func(ids []string) (map[string]string, error)

	custOn *bool
}

var _ calendar.Store = (*Store)(nil)

func (s *Store) ctx() context.Context {
	if s.Ctx == nil {
		return context.Background()
	}
	return s.Ctx
}

var errNoFrom = errors.New("adapter: update without the decided-on state")

func gone(err error) error {
	if errors.Is(err, store.ErrNotCurrent) || errors.Is(err, store.ErrStale) || errors.Is(err, store.ErrNotFound) {
		return calendar.ErrGone
	}
	return err
}

// Shop returns the shop zone and the till that writes the rows.
func (s *Store) Shop() (calendar.Shop, error) {
	set, err := s.Repo.Settings(s.ctx())
	if err != nil {
		return calendar.Shop{}, err
	}
	return calendar.Shop{TimeZone: set.ShopZone, OriginTill: s.OriginTill}, nil
}

// Policy returns the scheduling policy.
func (s *Store) Policy() (engine.Policy, error) {
	set, err := s.Repo.Settings(s.ctx())
	return set.Policy, err
}

// Handoff reports the checkout_handoff setting (ut-docs#7115, default off).
func (s *Store) Handoff() (bool, error) {
	set, err := s.Repo.Settings(s.ctx())
	return set.CheckoutHandoff, err
}

// Staff returns every resource with its hours and time off. No resource is
// provider-mastered yet: provider calendars are not built (ADR-0221).
func (s *Store) Staff() ([]calendar.Staff, error) {
	recs, err := s.Repo.Resources(s.ctx())
	if err != nil {
		return nil, err
	}
	out := make([]calendar.Staff, len(recs))
	for i, r := range recs {
		name := r.DisplayName
		if name == "" {
			name = r.ID
		}
		out[i] = calendar.Staff{Resource: r.Resource, Name: name}
	}
	return out, nil
}

// Services returns the configured services with the catalogue's name and live
// price. A service whose item is gone or inactive in the catalogue is
// returned inactive, so it can still be shown on old bookings but not booked.
func (s *Store) Services() ([]calendar.ServiceInfo, error) {
	svcs, err := s.Repo.Services(s.ctx())
	if err != nil {
		return nil, err
	}
	skus := make([]string, len(svcs))
	for i, v := range svcs {
		skus[i] = v.SKU
	}
	items := map[string]Item{}
	if len(skus) > 0 && s.Catalogue != nil {
		if items, err = s.Catalogue.Items(skus); err != nil {
			return nil, err
		}
	}
	out := make([]calendar.ServiceInfo, len(svcs))
	for i, v := range svcs {
		it, ok := items[v.SKU]
		if !ok {
			it = Item{Name: v.SKU}
		}
		missing := v.Active && !(ok && it.Active)
		v.Active = v.Active && !missing
		out[i] = calendar.ServiceInfo{Service: v, Name: it.Name, Price: it.Price, NotInCatalogue: missing}
	}
	return out, nil
}

func toCalendar(b store.Booking) calendar.Booking {
	return calendar.Booking{Appointment: b.Appointment, FirstName: b.FirstName, Type: b.Type}
}

// Bookings returns the current (never superseded) rows overlapping [from, to).
func (s *Store) Bookings(from, to time.Time) ([]calendar.Booking, error) {
	rows, err := s.Repo.Current(s.ctx(), from, to, "")
	if err != nil {
		return nil, err
	}
	online, err := s.Repo.OnlineIn(s.ctx(), from, to, "")
	if err != nil {
		return nil, err
	}
	out := make([]calendar.Booking, len(rows))
	for i, b := range rows {
		out[i] = toCalendar(b)
		out[i].Online = online[b.ID]
	}
	// Why two visits share a time, for the day view (review round 4 of
	// ut-docs#8351, B4-L2): one host call for the whole view, and none when
	// no two visits share staff or a room (round 5, H1).
	reasons, err := s.Repo.OverlapReasons(s.ctx(), rows)
	if err != nil {
		return nil, err
	}
	for i := range out {
		out[i].Overlap = reasons[out[i].ID]
	}
	return out, s.withCustomers(out)
}

// Month returns what the month view shows of the days between bounds: how
// many visits each day has and the first perDay of them, not every visit
// (ut-docs#8351). pick chooses whose visits count, from who has any.
func (s *Store) Month(bounds []time.Time, perDay int, pick func(calendar.InUse) []string) (calendar.Month, error) {
	leads, held, err := s.Repo.ResourcesInUse(s.ctx(), bounds[0], bounds[len(bounds)-1])
	if err != nil {
		return calendar.Month{}, err
	}
	who := pick(calendar.InUse{Leads: leads, Held: held})
	out := calendar.Month{Count: make([]int, len(bounds)-1)}
	if len(who) == 0 {
		return out, nil
	}
	counts, err := s.Repo.MonthCounts(s.ctx(), bounds)
	if err != nil {
		return calendar.Month{}, err
	}
	for _, c := range counts {
		if slices.Contains(who, c.ResourceID) {
			out.Count[c.Day] += c.N
		}
	}
	rows, err := s.Repo.MonthFirst(s.ctx(), bounds, who, perDay)
	if err != nil {
		return calendar.Month{}, err
	}
	out.First = make([]calendar.Booking, len(rows))
	for i, b := range rows {
		out.First[i] = toCalendar(b)
	}
	return out, s.withCustomers(out.First)
}

// Booking returns one current row. A superseded row is "not found" (N13): a
// repeated post of a move must not act on the old row.
func (s *Store) Booking(id string) (calendar.Booking, bool, error) {
	b, err := s.Repo.Get(s.ctx(), id)
	if errors.Is(err, store.ErrNotFound) {
		return calendar.Booking{}, false, nil
	}
	if err != nil {
		return calendar.Booking{}, false, err
	}
	cur, err := s.Repo.IsCurrent(s.ctx(), id)
	if err != nil || !cur {
		return calendar.Booking{}, false, err
	}
	one := []calendar.Booking{toCalendar(b)}
	if err := s.withCustomers(one); err != nil {
		return calendar.Booking{}, false, err
	}
	// Booked on the public page? A move keeps the first row's id in its
	// chain; only the row the cloud's booking became is marked.
	if o, found, err := s.Repo.OnlineOf(s.ctx(), id); err != nil {
		return calendar.Booking{}, false, err
	} else if found {
		one[0].Online = o.ConfirmedBy
	}
	if one[0].Overlap, err = s.Repo.OverlapReason(s.ctx(), id); err != nil {
		return calendar.Booking{}, false, err
	}
	return one[0], true, nil
}

// Queue returns today's waiting walk-ins in arrival order.
func (s *Store) Queue() ([]calendar.Queued, error) {
	day, err := s.Repo.DayStart(s.ctx())
	if err != nil {
		return nil, err
	}
	rows, err := s.Repo.Queue(s.ctx(), day)
	if err != nil {
		return nil, err
	}
	out := make([]calendar.Queued, len(rows))
	for i, q := range rows {
		out[i] = calendar.Queued{FirstName: q.FirstName, ServiceSKU: q.ServiceSKU, Walkin: engine.Walkin{
			ID: q.ID, Seq: q.Seq, Arrived: q.Arrived, DurationMin: q.DurationMin, BufferMin: q.BufferMin, ResourceIDs: q.ResourceIDs}}
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Seq < out[j].Seq })
	return out, nil
}

// Commit applies one change in the crash-safe order described on the package.
func (s *Store) Commit(ch calendar.Change) error {
	ctx := s.ctx()
	switch {
	case ch.Insert != nil:
		b := store.Booking{Appointment: ch.Insert.Appointment, FirstName: ch.Insert.FirstName, Type: ch.Insert.Type}
		if ch.Superseded != "" {
			if b.SupersedesID == "" {
				b.SupersedesID = ch.Superseded
			}
			old, err := s.Repo.Get(ctx, ch.Superseded)
			if err != nil {
				return gone(err)
			}
			b.Currency = old.Currency // a move never changes the record's currency
		}
		if err := s.Repo.Insert(ctx, b, ch.Events); err != nil {
			return gone(err)
		}
		if err := s.linkInserted(ch); err != nil {
			return err
		}
		if ch.Dequeue != "" {
			return s.Repo.Dequeue(ctx, ch.Dequeue)
		}
		return nil
	case ch.Update != nil:
		if ch.From == "" {
			return errNoFrom
		}
		// Guarded on the state the calendar decided on, never a fresh read: a
		// row another event moved meanwhile is refused (ErrStale -> ErrGone).
		return gone(s.Repo.SetState(ctx, ch.Update.ID, ch.From, ch.Update.Appointment, ch.Events))
	case ch.Enqueue != nil:
		w := ch.Enqueue
		return s.Repo.Enqueue(ctx, store.QueueEntry{ID: w.ID, Seq: w.Seq, Arrived: w.Arrived, FirstName: w.FirstName,
			ServiceSKU: w.ServiceSKU, DurationMin: w.DurationMin, BufferMin: w.BufferMin, ResourceIDs: w.ResourceIDs})
	case ch.Dequeue != "":
		return s.Repo.Dequeue(ctx, ch.Dequeue)
	}
	return nil
}

var (
	_ calendar.QueueCaller  = (*Store)(nil)
	_ calendar.DisplayPrefs = (*Store)(nil)
)

// Calls returns today's queue calls and skips, newest first (ut-docs#8344).
func (s *Store) Calls() ([]calendar.Call, error) {
	day, err := s.Repo.DayStart(s.ctx())
	if err != nil {
		return nil, err
	}
	rows, err := s.Repo.Calls(s.ctx(), day)
	if err != nil {
		return nil, err
	}
	out := make([]calendar.Call, len(rows))
	for i, c := range rows {
		out[i] = calendar.Call{QueueID: c.QueueID, Seq: c.Seq, ResourceID: c.ResourceID, At: c.At, Count: c.Count, Skipped: c.Skipped}
	}
	return out, nil
}

// RecordCall stores a call or a recall.
func (s *Store) RecordCall(c calendar.Call) error {
	return s.Repo.CallQueued(s.ctx(), store.CallEntry{QueueID: c.QueueID, Seq: c.Seq, ResourceID: c.ResourceID, At: c.At})
}

// Skip marks a queue entry as passed over.
func (s *Store) Skip(queueID string, seq int64, at time.Time) error {
	return s.Repo.SkipQueued(s.ctx(), queueID, seq, at)
}

// NextTicket hands out today's next ticket number.
func (s *Store) NextTicket(floor int64) (int64, error) { return s.Repo.NextTicket(s.ctx(), floor) }

// Display returns the label pack and board name settings.
func (s *Store) Display() (calendar.Prefs, error) {
	set, err := s.Repo.Settings(s.ctx())
	if err != nil {
		return calendar.Prefs{}, err
	}
	return calendar.Prefs{LabelPack: set.LabelPack, BoardNames: set.BoardNames, BoardRefreshS: set.BoardRefreshS}, nil
}
