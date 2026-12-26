package store_test

import (
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/universaltill/ut-plugin-page-appointments/src/engine"
	"github.com/universaltill/ut-plugin-page-appointments/src/store"
)

// Online bookings (ut-docs#8637): the first reply to a cloud booking id is
// kept and never replaced, so a replayed event is answered the same.
func TestOnline_FirstReplyIsKept(t *testing.T) {
	forEachBackend(t, func(t *testing.T, e *env) {
		if _, found, err := e.repo.OnlineBooking(ctx, "b1"); err != nil || found {
			t.Fatalf("unknown id: found=%v err=%v", found, err)
		}
		first := store.OnlineBooking{BookingID: "b1", AppointmentID: "b1", CloudSeq: 17, Status: "requested",
			ConfirmedBy: "main_till", Reply: `{"result":"accepted"}`, At: at(14, 8, 0)}
		if err := e.repo.SaveOnlineBooking(ctx, first); err != nil {
			t.Fatal(err)
		}
		again := first
		again.Reply, again.CloudSeq = `{"result":"declined","reason":"slot_taken"}`, 99
		if err := e.repo.SaveOnlineBooking(ctx, again); err != nil {
			t.Fatal(err)
		}
		got, found, err := e.repo.OnlineBooking(ctx, "b1")
		if err != nil || !found || got != first {
			t.Fatalf("got %+v found=%v err=%v, want %+v", got, found, err, first)
		}
		// a declined request stores no appointment
		dec := store.OnlineBooking{BookingID: "b2", CloudSeq: 18, Status: "requested", Reply: `{"result":"declined","reason":"slot_taken"}`, At: at(14, 8, 1)}
		if err := e.repo.SaveOnlineBooking(ctx, dec); err != nil {
			t.Fatal(err)
		}
		if got, found, _ := e.repo.OnlineBooking(ctx, "b2"); !found || got != dec {
			t.Fatalf("declined: %+v %v", got, found)
		}
		for _, bad := range []store.OnlineBooking{
			{BookingID: "", Status: "requested", Reply: `{}`, At: at(14, 8, 0)},
			{BookingID: "b3", Status: "weird", Reply: `{}`, At: at(14, 8, 0)},
			{BookingID: "b3", Status: "confirmed", ConfirmedBy: "someone", Reply: `{}`, At: at(14, 8, 0)},
			{BookingID: "b3", Status: "confirmed", Reply: strings.Repeat("x", 301), At: at(14, 8, 0)},
		} {
			if err := e.repo.SaveOnlineBooking(ctx, bad); !errors.Is(err, store.ErrInvalidInput) {
				t.Fatalf("%+v accepted: %v", bad, err)
			}
		}
		if strings.Contains(e.dump(), "phone") || strings.Contains(e.dump(), "email") {
			t.Fatal("a contact column in the dump")
		}
	})
}

// Notes are small values the plugin keeps beside its settings (the last
// feed hash, the public page link); they never disturb the settings.
func TestOnline_NotesRoundTripBesideSettings(t *testing.T) {
	forEachBackend(t, func(t *testing.T, e *env) {
		if v, err := e.repo.Note(ctx, "feed_hash"); err != nil || v != "" {
			t.Fatalf("unset note: %q %v", v, err)
		}
		if err := e.repo.SaveNote(ctx, "feed_hash", "abc"); err != nil {
			t.Fatal(err)
		}
		if err := e.repo.SaveNote(ctx, "feed_hash", "def"); err != nil {
			t.Fatal(err)
		}
		if v, _ := e.repo.Note(ctx, "feed_hash"); v != "def" {
			t.Fatalf("note = %q", v)
		}
		if err := e.repo.SaveNote(ctx, "", "x"); !errors.Is(err, store.ErrInvalidInput) {
			t.Fatalf("empty key: %v", err)
		}
		if err := e.repo.SaveNote(ctx, "k", strings.Repeat("x", 513)); !errors.Is(err, store.ErrInvalidInput) {
			t.Fatalf("long value: %v", err)
		}
		set, err := e.repo.Settings(ctx)
		if err != nil || set.Currency != "GBP" || set.ShopZone != "Europe/London" {
			t.Fatalf("settings disturbed: %+v %v", set, err)
		}
		if err := e.repo.SaveSettings(ctx, set); err != nil {
			t.Fatal(err)
		}
		if v, _ := e.repo.Note(ctx, "feed_hash"); v != "def" {
			t.Fatalf("saving the settings lost the note: %q", v)
		}
	})
}

// Occupied reads what holds time over a long range (the online feed looks
// 60 to 180 days ahead) in windows, so no single result nears the host's
// 1 MiB cap; every row comes back once, without its lines.
func TestOccupied_LongRangeInWindowsEachRowOnce(t *testing.T) {
	forEachBackendWith(t, capped(6000), func(t *testing.T, e *env) {
		var want []string
		for d := 0; d < 60; d += 2 { // 30 bookings over two months; one result of all of them is over the cap
			b, err := e.repo.Create(ctx, store.NewBooking{Appointment: draft("r1", at(15+d, 10, 0), 30, 10), FirstName: "Ann", ActorUserID: "u1"})
			if err != nil {
				t.Fatal(err)
			}
			want = append(want, b.ID)
		}
		// a cancelled one holds nothing but is still a current row
		if _, err := e.repo.Transition(ctx, want[0], engine.TransitionInput{To: engine.CancelledByShop, ActorUserID: "u1"}); err != nil {
			t.Fatal(err)
		}
		if _, err := e.repo.Current(ctx, at(14, 0, 0), at(14+90, 0, 0), ""); err == nil {
			t.Fatal("the test's cap is too high to prove anything: one read of the whole range fitted")
		}
		got, err := e.repo.Occupied(ctx, at(14, 0, 0), at(14+90, 0, 0))
		if err != nil {
			t.Fatalf("Occupied over 90 days: %v", err)
		}
		if len(got) != len(want) {
			t.Fatalf("%d rows, want %d", len(got), len(want))
		}
		seen := map[string]bool{}
		for i, a := range got {
			if seen[a.ID] || len(a.Lines) != 0 || (i > 0 && a.Start.Before(got[i-1].Start)) {
				t.Fatalf("row %d: %+v", i, a)
			}
			seen[a.ID] = true
		}
		if got[0].State != engine.CancelledByShop || got[1].BufferMin != 10 {
			t.Fatalf("rows: %+v %+v", got[0], got[1])
		}
		// a booking that crosses a window edge is listed once
		if again, _ := e.repo.Occupied(ctx, at(15, 10, 15), at(15, 10, 20)); len(again) != 1 {
			t.Fatalf("narrow range: %+v", again)
		}
	})
}

// OnlineIn marks, in one query, the rows of a window that came from the
// public page (the calendar panel reads the day's list, not one row).
func TestOnline_InWindowMarksOnlyThoseRows(t *testing.T) {
	forEachBackend(t, func(t *testing.T, e *env) {
		web := mustCreate(t, e, "r1", at(15, 10, 0), "Ann")
		desk := mustCreate(t, e, "r1", at(15, 11, 0), "Bea")
		later := mustCreate(t, e, "r1", at(17, 10, 0), "Cy")
		for i, o := range []store.OnlineBooking{
			{BookingID: "c1", AppointmentID: web.ID, Status: "confirmed", ConfirmedBy: "cloud", Reply: `{"result":"accepted"}`, At: at(14, 8, 0)},
			{BookingID: "c2", AppointmentID: later.ID, Status: "requested", ConfirmedBy: "main_till", Reply: `{"result":"accepted"}`, At: at(14, 8, 0)},
			{BookingID: "c3", Status: "requested", Reply: `{"result":"declined","reason":"slot_taken"}`, At: at(14, 8, 0)},
		} {
			if err := e.repo.SaveOnlineBooking(ctx, o); err != nil {
				t.Fatalf("%d: %v", i, err)
			}
		}
		got, err := e.repo.OnlineIn(ctx, at(15, 0, 0), at(16, 0, 0), "")
		if err != nil {
			t.Fatal(err)
		}
		if len(got) != 1 || got[web.ID] != "cloud" || got[desk.ID] != "" {
			t.Fatalf("online in window: %+v", got)
		}
		if other, err := e.repo.OnlineIn(ctx, at(15, 0, 0), at(16, 0, 0), "r2"); err != nil || len(other) != 0 {
			t.Fatalf("another person's window: %+v %v", other, err)
		}
	})
}

// ReleasedOnline lists the cloud's booking ids whose visit no longer holds
// its time on the till (ut-docs#8692): cancelled by the shop or the client,
// or a no-show. A moved visit is followed to its live row. A desk booking,
// a live or completed visit, a declined request and a visit outside the
// window are never listed. Bounded: the soonest upcoming visits first (their
// times are what the page can still sell), then the most recent past ones,
// so a full list drops the oldest history, never a cancel that matters.
func TestOnline_ReleasedListsOnlyOnlineVisitsThatStoppedHolding(t *testing.T) {
	forEachBackend(t, func(t *testing.T, e *env) {
		online := func(bookingID string, b store.Booking) {
			t.Helper()
			if err := e.repo.SaveOnlineBooking(ctx, store.OnlineBooking{BookingID: bookingID, AppointmentID: b.ID, Status: "requested",
				ConfirmedBy: "main_till", Reply: `{"result":"accepted"}`, At: at(14, 8, 0)}); err != nil {
				t.Fatal(err)
			}
		}
		to := func(id string, s engine.State) {
			t.Helper()
			if _, err := e.repo.Transition(ctx, id, engine.TransitionInput{To: s, ActorUserID: "u1", ByManager: true, Reason: "mistake"}); err != nil {
				t.Fatalf("%s -> %s: %v", id, s, err)
			}
		}
		var movedAt map[string]time.Time
		released := func() string {
			t.Helper()
			got, moved, err := e.repo.ReleasedOnline(ctx, at(13, 0, 0), at(14, 9, 0), at(30, 0, 0), 500)
			if err != nil {
				t.Fatal(err)
			}
			movedAt = moved
			return strings.Join(got, " ")
		}
		live := mustCreate(t, e, "r1", at(15, 9, 0), "Ann")
		shop := mustCreate(t, e, "r1", at(15, 10, 0), "Bea")
		client := mustCreate(t, e, "r1", at(16, 10, 0), "Cy")
		moved := mustCreate(t, e, "r1", at(15, 12, 0), "Di")
		desk := mustCreate(t, e, "r1", at(15, 13, 0), "Ed")
		absent := mustCreate(t, e, "r1", at(14, 8, 0), "Flo")
		old := mustCreate(t, e, "r1", at(12, 10, 0), "Gus")
		far := mustCreate(t, e, "r1", at(31, 10, 0), "Hal")
		online("c-live", live)
		online("c-shop", shop)
		online("c-client", client)
		online("c-moved", moved)
		online("c-absent", absent)
		online("c-old", old)
		online("c-far", far)
		if err := e.repo.SaveOnlineBooking(ctx, store.OnlineBooking{BookingID: "c-declined", Status: "requested",
			Reply: `{"result":"declined","reason":"slot_taken"}`, At: at(14, 8, 0)}); err != nil {
			t.Fatal(err)
		}
		if got := released(); got != "" {
			t.Fatalf("nothing is cancelled, yet released = %q", got)
		}
		to(shop.ID, engine.CancelledByShop)
		to(client.ID, engine.CancelledByClient)
		to(desk.ID, engine.CancelledByShop) // a desk booking: never listed
		to(old.ID, engine.CancelledByShop)  // before the window
		to(far.ID, engine.CancelledByShop)  // after the window
		if got := released(); got != "c-shop c-client" {
			t.Fatalf("released = %q, want the two cancelled online visits, soonest first", got)
		}
		// a move releases nothing: the visit holds its new time
		next, err := e.repo.Reschedule(ctx, moved.ID, at(16, 14, 0), "r1", "u1", nil)
		if err != nil {
			t.Fatal(err)
		}
		if got := released(); got != "c-shop c-client" {
			t.Fatalf("after a move released = %q", got)
		}
		// the moved visit is then cancelled: its cloud id is listed, by the
		// time of the row it became
		to(next.ID, engine.CancelledByShop)
		if got := released(); got != "c-shop c-client c-moved" {
			t.Fatalf("after cancelling the moved visit released = %q", got)
		}
		// ... with the time it stood at, and only for the visit that moved
		if len(movedAt) != 1 || !movedAt["c-moved"].Equal(at(16, 14, 0)) {
			t.Fatalf("moved = %v, want c-moved at its new time", movedAt)
		}
		// a no-show stops holding; the manager's correction holds again
		e.clk.t = at(14, 9, 0)
		to(absent.ID, engine.NoShow)
		if got := released(); got != "c-shop c-client c-moved c-absent" {
			t.Fatalf("after a no-show released = %q", got)
		}
		to(absent.ID, engine.CheckedIn)
		if got := released(); got != "c-shop c-client c-moved" {
			t.Fatalf("after the no-show was corrected released = %q", got)
		}
		// past visits come after every upcoming one, the most recent first
		recent := mustCreate(t, e, "r2", at(14, 8, 30), "Ida")
		earlier := mustCreate(t, e, "r2", at(13, 10, 0), "Jo")
		online("c-recent", recent)
		online("c-earlier", earlier)
		to(recent.ID, engine.CancelledByClient)
		to(earlier.ID, engine.CancelledByClient)
		if got := released(); got != "c-shop c-client c-moved c-recent c-earlier" {
			t.Fatalf("with past visits released = %q", got)
		}
		// a full list keeps the soonest upcoming, then the most recent past
		for limit, want := range map[int]string{2: "c-shop c-client", 4: "c-shop c-client c-moved c-recent", 0: ""} {
			got, _, err := e.repo.ReleasedOnline(ctx, at(13, 0, 0), at(14, 9, 0), at(30, 0, 0), limit)
			if err != nil || strings.Join(got, " ") != want {
				t.Fatalf("limit %d: %v %v, want %q", limit, got, err, want)
			}
		}
		// history outside the window is never walked into the answer: many
		// old online bookings, live, moved and cancelled, change nothing
		for i := 0; i < 30; i++ {
			b := mustCreate(t, e, "r3", at(1, 9, 0).Add(time.Duration(i)*time.Hour), "Old")
			online(fmt.Sprintf("c-hist-%02d", i), b)
			if i%3 == 0 {
				to(b.ID, engine.CancelledByShop)
			}
		}
		if got := released(); got != "c-shop c-client c-moved c-recent c-earlier" {
			t.Fatalf("with old history released = %q", got)
		}
	})
}
