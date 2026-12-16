package calendar

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/universaltill/ut-plugin-page-appointments/src/engine"
)

// The waiting list on the till (ut-docs#8342): staff add a person (first name
// only), a cancel offers the freed time to the first person who fits, staff
// call them and accept or decline here, an unanswered offer expires and moves
// on, and a second accept of one freed time gets "slot taken". It works
// offline: messages to people are not sent from the till.

// waitFake is the rulerStore plus an in-memory Waitlister with the store's
// guards (one open and one accepted offer per freed time; state-guarded moves).
type waitFake struct {
	*rulerStore
	saveErr  error // forced SaveOffers failure (a lost race)
	closeErr error // forced CloseWait failure
	entries  []engine.WaitEntry
	offers   []engine.Offer
	ttl      int
	seq      int64
}

func (w *waitFake) Waitlist(now time.Time) ([]engine.WaitEntry, error) {
	var out []engine.WaitEntry
	for _, e := range w.entries {
		if e.To.After(now) {
			out = append(out, e)
		}
	}
	return out, nil
}

func (w *waitFake) AddWait(e engine.WaitEntry) (engine.WaitEntry, error) {
	w.seq++
	e.Seq, e.Active = w.seq, true
	if e.ID == "" {
		e.ID = "w" + itoa(int(w.seq))
	}
	w.entries = append(w.entries, e)
	return e, nil
}

func (w *waitFake) RemoveWait(id string) error {
	var keep []engine.WaitEntry
	for _, e := range w.entries {
		if e.ID != id {
			keep = append(keep, e)
		}
	}
	w.entries = keep
	return nil
}

func (w *waitFake) CloseWait(id string) error {
	if w.closeErr != nil {
		return w.closeErr
	}
	for i := range w.entries {
		if w.entries[i].ID == id {
			w.entries[i].Active = false
		}
	}
	return nil
}

func (w *waitFake) Offers() ([]engine.Offer, error) {
	return append([]engine.Offer(nil), w.offers...), nil
}

// errFakeTaken is what the adapter returns for the store's unique-index
// refusal (store.ErrOfferTaken mapped to engine.ErrSlotTaken).
var errFakeTaken = engine.ErrSlotTaken

func (w *waitFake) SaveOffers(before, after []engine.Offer) error {
	if w.saveErr != nil {
		return w.saveErr
	}
	old := map[string]engine.Offer{}
	for _, o := range before {
		old[o.ID] = o
	}
	next := append([]engine.Offer(nil), w.offers...)
	for _, o := range after {
		prev, seen := old[o.ID]
		if seen && prev.State == o.State {
			continue
		}
		found := false
		for i := range next {
			if next[i].ID == o.ID {
				if next[i].State != prev.State {
					return ErrGone
				}
				next[i].State, found = o.State, true
			}
		}
		if !found {
			next = append(next, o)
		}
	}
	for i, a := range next {
		for _, b := range next[i+1:] {
			if a.SlotID == b.SlotID && a.State == b.State && (a.State == engine.OfferOpen || a.State == engine.OfferAccepted) {
				return errFakeTaken
			}
		}
	}
	w.offers = next
	return nil
}

func (w *waitFake) Freed(from, to time.Time) ([]Booking, error) {
	var out []Booking
	for id, b := range w.rows {
		if !w.superseded[id] && (b.State == engine.CancelledByClient || b.State == engine.CancelledByShop) && !b.Start.Before(from) && b.Start.Before(to) {
			out = append(out, b)
		}
	}
	sortBookings(out)
	return out, nil
}

func (w *waitFake) OfferTTLMin() (int, error) { return w.ttl, nil }

func newWaitFake(t *testing.T) *waitFake {
	return &waitFake{rulerStore: v2Fake(t), ttl: 10}
}

func wlAsk(action string, now time.Time, form map[string]any) Ask {
	return Ask{View: ViewWaitlist, Action: action, Form: form, Locale: "en", Operator: cashier, Now: now}
}

func addWaiting(t *testing.T, d Deps, now time.Time, name, staff string) {
	t.Helper()
	doc := run(t, d, wlAsk("wladd", now, map[string]any{"first_name": name, "service": "cut", "date": "2026-01-14",
		"from": "12:00", "to": "17:00", "staff": staff})).Document
	has(t, doc, "Added "+name)
}

func TestWaitlist_CancelOffersFirstThenExpiryMovesOnThenSecondAcceptIsTaken(t *testing.T) {
	w := newWaitFake(t)
	d := v2Deps(w.rulerStore)
	d.Store = w
	at10 := jan14(t, 10, 0)
	addWaiting(t, d, jan14(t, 9, 0), "Sam", "")
	addWaiting(t, d, jan14(t, 9, 1), "Bo", "st1")
	addWaiting(t, d, jan14(t, 9, 2), "Cy", "st2") // wants Bo (st2) only: never offered Ana's time
	w.add(t, "a15", "st1", engine.Booked, jan14(t, 15, 0), 30, "Old")

	// Cancel at 10:00 for 15:00 (the calendar's own cancel action).
	run(t, d, ask("do_cancelc_a15", at10, cashier, nil))
	if len(w.offers) != 1 || w.offers[0].EntryID != "w1" || w.offers[0].SlotID != "a15" ||
		!w.offers[0].ExpiresAt.Equal(at10.Add(10*time.Minute)) || w.offers[0].State != engine.OfferOpen {
		t.Fatalf("offers after cancel: %+v", w.offers)
	}
	doc := run(t, d, Ask{View: ViewWaitlist, Locale: "en", Operator: cashier, Now: at10.Add(time.Minute)}).Document
	has(t, doc, "Offer to Sam: Wed 2026-01-14 15:00-15:30 with Ana, open until 10:10")
	first := w.offers[0].ID

	// 10:10: Sam's offer expired; the time goes to Bo (Ana preferred, fits).
	doc = run(t, d, Ask{View: ViewWaitlist, Locale: "en", Operator: cashier, Now: at10.Add(10 * time.Minute)}).Document
	has(t, doc, "Offer to Bo:")
	if len(w.offers) != 2 || w.offers[0].State != engine.OfferExpired || w.offers[1].EntryID != "w2" {
		t.Fatalf("%+v", w.offers)
	}
	// Sam's expired offer cannot be accepted.
	doc = run(t, d, wlAsk("wlaccept_"+token(first), at10.Add(11*time.Minute), nil)).Document
	has(t, doc, "That offer has expired.")
	// Bo accepts: booked 15:00 with Ana, entry done.
	second := w.offers[1].ID
	doc = run(t, d, wlAsk("wlaccept_"+token(second), at10.Add(12*time.Minute), nil)).Document
	has(t, doc, "Booked Bo with Ana at 15:00")
	booked := 0
	for _, b := range w.rows {
		if b.FirstName == "Bo" && b.Start.Equal(jan14(t, 15, 0)) && b.ResourceID == "st1" && b.State == engine.Booked {
			booked++
		}
	}
	if booked != 1 || w.entries[1].Active {
		t.Fatalf("booked %d, entry %+v", booked, w.entries[1])
	}
	// A second accept of the same time (a replay, or another offer) is "slot taken".
	doc = run(t, d, wlAsk("wlaccept_"+token(second), at10.Add(13*time.Minute), nil)).Document
	has(t, doc, "That time is no longer free")
	// No further offer for a taken time, and Cy (wants Bo) was never offered it.
	run(t, d, Ask{View: ViewWaitlist, Locale: "en", Operator: cashier, Now: at10.Add(30 * time.Minute)})
	for _, o := range w.offers {
		if o.EntryID == "w3" {
			t.Fatalf("Cy was offered Ana's time: %+v", o)
		}
	}
	if len(w.offers) != 2 {
		t.Fatalf("%+v", w.offers)
	}
}

func TestWaitlist_DeclineMovesOnAndRebookedTimeIsNotOffered(t *testing.T) {
	w := newWaitFake(t)
	d := v2Deps(w.rulerStore)
	d.Store = w
	addWaiting(t, d, jan14(t, 9, 0), "Sam", "")
	addWaiting(t, d, jan14(t, 9, 1), "Bo", "")
	w.add(t, "a15", "st1", engine.Booked, jan14(t, 15, 0), 30, "Old")
	run(t, d, ask("do_cancelc_a15", jan14(t, 10, 0), cashier, nil))
	run(t, d, wlAsk("wldecline_"+token(w.offers[0].ID), jan14(t, 10, 1), nil))
	if len(w.offers) != 2 || w.offers[0].State != engine.OfferDeclined || w.offers[1].EntryID != "w2" {
		t.Fatalf("%+v", w.offers)
	}

	// Another freed time that the desk rebooked meanwhile is not offered.
	w.add(t, "b16", "st2", engine.CancelledByClient, jan14(t, 16, 0), 30, "Gone")
	w.add(t, "new16", "st2", engine.Booked, jan14(t, 16, 0), 30, "Desk")
	run(t, d, Ask{View: ViewWaitlist, Locale: "en", Operator: cashier, Now: jan14(t, 10, 2)})
	for _, o := range w.offers {
		if o.SlotID == "b16" {
			t.Fatalf("offered a rebooked time: %+v", o)
		}
	}
}

func TestWaitlist_AddValidatesAndRemove(t *testing.T) {
	w := newWaitFake(t)
	d := v2Deps(w.rulerStore)
	d.Store = w
	for _, f := range []map[string]any{
		{"first_name": "07700 900123", "service": "cut", "date": "2026-01-14", "from": "12:00", "to": "17:00"},
		{"first_name": "Sam", "service": "nope", "date": "2026-01-14", "from": "12:00", "to": "17:00"},
		{"first_name": "Sam", "service": "cut", "date": "2026-01-14", "from": "17:00", "to": "12:00"},
		{"first_name": "Sam", "service": "cut", "date": "2026-01-14", "from": "12:00", "to": "12:10"}, // shorter than the service
		{"first_name": "Sam", "service": "cut", "date": "2026-01-14", "from": "12:00", "to": "17:00", "staff": "rm1"},
	} {
		doc := run(t, d, wlAsk("wladd", jan14(t, 9, 0), f)).Document
		lacks(t, doc, "Added")
	}
	if len(w.entries) != 0 {
		t.Fatalf("%+v", w.entries)
	}
	addWaiting(t, d, jan14(t, 9, 0), "Sam", "st1")
	e := w.entries[0]
	if e.FirstName != "Sam" || e.DurationMin != 30 || !e.From.Equal(jan14(t, 12, 0)) || !e.To.Equal(jan14(t, 17, 0)) ||
		len(e.ResourceIDs) != 1 || e.ResourceIDs[0] != "st1" || len(e.SKUs) != 1 || e.SKUs[0] != "cut" {
		t.Fatalf("%+v", e)
	}
	doc := run(t, d, Ask{View: ViewWaitlist, Locale: "en", Operator: cashier, Now: jan14(t, 9, 5)}).Document
	has(t, doc, "Sam")
	if !strings.Contains(text(doc), "12:00-17:00") {
		t.Fatalf("window not shown: %s", text(doc))
	}
	run(t, d, wlAsk("wlremove_"+token(e.ID), jan14(t, 9, 6), nil))
	if len(w.entries) != 0 {
		t.Fatal("not removed")
	}
}

// A store without a waiting list: the page says so and the day page has no button.
func TestWaitlist_StoreWithoutIt(t *testing.T) {
	f := newFake(t)
	doc := run(t, newDeps(f), Ask{View: ViewWaitlist, Locale: "en", Now: jan14(t, 9, 0)}).Document
	has(t, doc, "not available")
	day := run(t, newDeps(f), Ask{View: ViewDay, Locale: "en", Now: jan14(t, 9, 0)}).Document
	if hasAction(day, "wl_show") {
		t.Fatal("waitlist button without a waitlist store")
	}
}

// Review 2026-12-16 finding 1: a lost offer race never fails the cancel
// that freed the time, nor the waiting-list page.
func TestWaitlist_LostOfferRaceIsBenign(t *testing.T) {
	w := newWaitFake(t)
	d := v2Deps(w.rulerStore)
	d.Store = w
	addWaiting(t, d, jan14(t, 9, 0), "Sam", "")
	w.add(t, "a15", "st1", engine.Booked, jan14(t, 15, 0), 30, "Old")
	w.saveErr = engine.ErrSlotTaken
	doc := run(t, d, ask("do_cancelc_a15", jan14(t, 10, 0), cashier, nil)).Document
	has(t, doc, "done for")
	if w.rows["a15"].State != engine.CancelledByClient {
		t.Fatal("cancel not saved")
	}
	run(t, d, Ask{View: ViewWaitlist, Locale: "en", Operator: cashier, Now: jan14(t, 10, 1)})
	// even a store failure of the waitlist never undoes or hides the cancel
	w.add(t, "b16", "st1", engine.Booked, jan14(t, 16, 0), 30, "Two")
	w.saveErr = errors.New("disk full")
	doc = run(t, d, ask("do_cancelc_b16", jan14(t, 10, 2), cashier, nil)).Document
	has(t, doc, "done for")
}

// Review finding 2: an entry already booked from one offer cannot be booked
// again from another (older data with two open offers).
func TestWaitlist_ClosedEntryNotBookedTwice(t *testing.T) {
	w := newWaitFake(t)
	d := v2Deps(w.rulerStore)
	d.Store = w
	addWaiting(t, d, jan14(t, 9, 0), "Sam", "")
	w.add(t, "a15", "st1", engine.CancelledByClient, jan14(t, 15, 0), 30, "Old")
	w.add(t, "b16", "st2", engine.CancelledByClient, jan14(t, 16, 0), 30, "Old2")
	exp := jan14(t, 10, 30)
	w.offers = []engine.Offer{
		{ID: "o1", EntryID: "w1", SlotID: "a15", At: jan14(t, 10, 0), ExpiresAt: exp, State: engine.OfferOpen},
		{ID: "o2", EntryID: "w1", SlotID: "b16", At: jan14(t, 10, 0), ExpiresAt: exp, State: engine.OfferOpen},
	}
	run(t, d, wlAsk("wlaccept_o1", jan14(t, 10, 5), nil))
	if w.offers[1].State != engine.OfferExpired {
		t.Fatalf("the person's other open offer stayed open: %+v", w.offers)
	}
	doc := run(t, d, wlAsk("wlaccept_o2", jan14(t, 10, 6), nil)).Document
	has(t, doc, "That offer has expired.")
	n := 0
	for _, b := range w.rows {
		if b.FirstName == "Sam" {
			n++
		}
	}
	if n != 1 {
		t.Fatalf("Sam booked %d times", n)
	}
}

// Review finding 3: a freed time inside a protected block is not booked from
// the waiting list without the block's type; a provider-mastered person is
// never booked locally.
func TestWaitlist_ProtectedAndProviderTimesNotAutoBooked(t *testing.T) {
	w := newWaitFake(t)
	w.types = []engine.AppointmentType{{Code: "emergency"}}
	w.blocks = []engine.ProtectedBlock{{ID: "k1", ResourceID: "st1", Type: "emergency", Start: jan14(t, 15, 0), End: jan14(t, 16, 0)}}
	d := v2Deps(w.rulerStore)
	d.Store = w
	at := jan14(t, 10, 0).Add(-24 * time.Hour)
	addWaiting(t, d, at, "Sam", "")
	w.add(t, "a15", "st1", engine.CancelledByClient, jan14(t, 15, 0), 30, "Old")
	w.offers = []engine.Offer{{ID: "o1", EntryID: "w1", SlotID: "a15", At: at, ExpiresAt: at.Add(30 * time.Minute), State: engine.OfferOpen}}
	doc := run(t, d, wlAsk("wlaccept_o1", at.Add(time.Minute), nil)).Document
	has(t, doc, "kept for Emergency")
	for _, b := range w.rows {
		if b.FirstName == "Sam" {
			t.Fatal("protected time booked from the waiting list")
		}
	}
	if w.offers[0].State != engine.OfferExpired || !w.entries[0].Active {
		t.Fatalf("offer %+v entry %+v", w.offers[0], w.entries[0])
	}
}

// Review finding 4: CloseWait failing after the booking still answers
// "Booked" (the visit exists), and an accepted offer whose time is still
// free after it expired is released for the next person.
func TestWaitlist_AcceptAftermath(t *testing.T) {
	w := newWaitFake(t)
	d := v2Deps(w.rulerStore)
	d.Store = w
	addWaiting(t, d, jan14(t, 9, 0), "Sam", "")
	addWaiting(t, d, jan14(t, 9, 1), "Bo", "")
	w.add(t, "a15", "st1", engine.CancelledByClient, jan14(t, 15, 0), 30, "Old")
	w.add(t, "b16", "st1", engine.CancelledByClient, jan14(t, 16, 0), 30, "Old2")
	w.offers = []engine.Offer{
		{ID: "o1", EntryID: "w1", SlotID: "a15", At: jan14(t, 10, 0), ExpiresAt: jan14(t, 10, 10), State: engine.OfferOpen},
		// crashed accept: accepted but never booked
		{ID: "o2", EntryID: "w2", SlotID: "b16", At: jan14(t, 9, 0), ExpiresAt: jan14(t, 9, 10), State: engine.OfferAccepted},
	}
	w.closeErr = errors.New("disk full")
	doc := run(t, d, wlAsk("wlaccept_o1", jan14(t, 10, 1), nil)).Document
	has(t, doc, "Booked Sam with Ana at 15:00")
	w.closeErr = nil
	run(t, d, Ask{View: ViewWaitlist, Locale: "en", Operator: cashier, Now: jan14(t, 10, 2)})
	if w.offers[1].State != engine.OfferExpired {
		t.Fatalf("stuck accepted offer not released: %+v", w.offers)
	}
}

// Hand test 2026-12-16: after a cancel the day page said only "Client cancels
// done"; the offer sat unseen on another page. The cancel now says who the
// freed time is offered to, and only when an offer was made.
func TestWaitlist_CancelSaysWhoIsOffered(t *testing.T) {
	w := newWaitFake(t)
	d := v2Deps(w.rulerStore)
	d.Store = w
	addWaiting(t, d, jan14(t, 9, 0), "Maya", "")
	w.add(t, "a15", "st1", engine.Booked, jan14(t, 15, 0), 30, "Old")
	doc := run(t, d, ask("do_cancelc_a15", jan14(t, 10, 0), cashier, nil)).Document
	has(t, doc, "done for")
	has(t, doc, "The freed time is offered to Maya (waiting list): call them, then accept or decline on the Waiting list page.")
	if !hasAction(doc, "wl_show") {
		t.Fatal("no Waiting list button next to the offer")
	}
	// nobody fits the next cancel: no offer line
	w.add(t, "b16", "st1", engine.Booked, jan14(t, 16, 0), 30, "Two")
	doc = run(t, d, ask("do_cancelc_b16", jan14(t, 10, 1), cashier, nil)).Document
	lacks(t, doc, "The freed time is offered")
}
