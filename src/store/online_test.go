package store_test

import (
	"errors"
	"strings"
	"testing"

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
