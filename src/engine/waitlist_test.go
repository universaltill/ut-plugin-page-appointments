package engine

import (
	"errors"
	"testing"
	"time"
)

// Waitlist / short-notice list (ut-docs#8342). The engine holds no contact
// data: an entry names a person by first name and an opaque reference only.

func waitSetup(t *testing.T) (FreedSlot, []WaitEntry) {
	slot := FreedSlot{ID: "cancelled-1", Start: jan14(t, 15, 0), End: jan14(t, 15, 30), ResourceIDs: []string{"p1"}}
	entries := []WaitEntry{
		{ID: "late", Seq: 1, FirstName: "Ana", DurationMin: 30, From: jan14(t, 16, 0), To: jan14(t, 18, 0), Active: true},
		{ID: "first", Seq: 2, FirstName: "Bo", DurationMin: 30, From: jan14(t, 14, 0), To: jan14(t, 17, 0), Active: true},
		{ID: "second", Seq: 3, FirstName: "Cy", DurationMin: 20, From: jan14(t, 9, 0), To: jan14(t, 17, 0), ResourceIDs: []string{"p1"}, Active: true},
		{ID: "long", Seq: 0, FirstName: "Dee", DurationMin: 45, From: jan14(t, 9, 0), To: jan14(t, 17, 0), Active: true},
		{ID: "other", Seq: 0, FirstName: "Eve", DurationMin: 30, From: jan14(t, 9, 0), To: jan14(t, 17, 0), ResourceIDs: []string{"p2"}, Active: true},
		{ID: "gone", Seq: 0, FirstName: "Flo", DurationMin: 30, From: jan14(t, 9, 0), To: jan14(t, 17, 0), Active: false},
	}
	return slot, entries
}

// AC #8342: a cancel at 10:00 for 15:00 creates one offer to the first
// matching entry; a second accept gets "slot taken"; an expired offer moves
// to the next entry.
func TestWaitlist_OfferFlow(t *testing.T) {
	slot, entries := waitSetup(t)
	ids := counterIDs("o")
	const ttl = 15
	offers, made := AdvanceWaitlist(slot, entries, nil, jan14(t, 10, 0), ttl, ids)
	if made == nil || made.EntryID != "first" || len(offers) != 1 || made.State != OfferOpen ||
		!made.ExpiresAt.Equal(jan14(t, 10, 15)) || made.SlotID != "cancelled-1" {
		t.Fatalf("first offer: %+v %+v", made, offers)
	}
	// One offer at a time: nothing new while it is open.
	offers, made = AdvanceWaitlist(slot, entries, offers, jan14(t, 10, 14), ttl, ids)
	if made != nil || len(offers) != 1 {
		t.Fatalf("second offer while the first is open: %+v", made)
	}
	// At expiry the offer expires and the next entry gets one.
	offers, made = AdvanceWaitlist(slot, entries, offers, jan14(t, 10, 15), ttl, ids)
	if made == nil || made.EntryID != "second" || offers[0].State != OfferExpired || len(offers) != 2 {
		t.Fatalf("after expiry: %+v %+v", made, offers)
	}
	firstID, secondID := offers[0].ID, offers[1].ID
	// The expired offer cannot be accepted.
	if _, err := AcceptOffer(firstID, offers, jan14(t, 10, 16)); !errors.Is(err, ErrOfferExpired) {
		t.Fatalf("accept expired: %v", err)
	}
	offers, err := AcceptOffer(secondID, offers, jan14(t, 10, 20))
	if err != nil || offers[1].State != OfferAccepted {
		t.Fatalf("accept: %v %+v", err, offers)
	}
	// Second accept of the same slot: slot taken (checked before expiry).
	if _, err := AcceptOffer(firstID, offers, jan14(t, 10, 21)); !errors.Is(err, ErrSlotTaken) {
		t.Fatalf("second accept: %v", err)
	}
	if _, err := AcceptOffer(secondID, offers, jan14(t, 10, 21)); !errors.Is(err, ErrSlotTaken) {
		t.Fatalf("repeat accept: %v", err)
	}
	// Nothing more is offered once taken.
	if _, made := AdvanceWaitlist(slot, entries, offers, jan14(t, 11, 0), ttl, ids); made != nil {
		t.Fatalf("offer after accept: %+v", made)
	}
	if _, err := AcceptOffer("nope", offers, jan14(t, 11, 0)); !errors.Is(err, ErrInvalid) {
		t.Fatalf("unknown offer: %v", err)
	}
}

func TestWaitlist_RunsOutAndDeclines(t *testing.T) {
	slot, entries := waitSetup(t)
	ids := counterIDs("o")
	offers, _ := AdvanceWaitlist(slot, entries, nil, jan14(t, 10, 0), 15, ids)
	offers, err := DeclineOffer(offers[0].ID, offers)
	if err != nil || offers[0].State != OfferDeclined {
		t.Fatalf("decline: %v %+v", err, offers)
	}
	if _, err := DeclineOffer(offers[0].ID, offers); !errors.Is(err, ErrOfferExpired) {
		t.Fatalf("decline twice: %v", err)
	}
	if _, err := DeclineOffer("nope", offers); !errors.Is(err, ErrInvalid) {
		t.Fatalf("decline unknown: %v", err)
	}
	offers, made := AdvanceWaitlist(slot, entries, offers, jan14(t, 10, 1), 15, ids)
	if made == nil || made.EntryID != "second" {
		t.Fatalf("after decline: %+v", made)
	}
	offers, made = AdvanceWaitlist(slot, entries, offers, jan14(t, 10, 16), 15, ids)
	if made != nil || offers[1].State != OfferExpired {
		t.Fatalf("list exhausted, got %+v", made)
	}
	// A slot already started is never offered; a bad TTL offers nothing.
	if _, made := AdvanceWaitlist(slot, entries, nil, jan14(t, 15, 0), 15, ids); made != nil {
		t.Fatal("offered a slot in the past")
	}
	if _, made := AdvanceWaitlist(slot, entries, nil, jan14(t, 10, 0), 0, ids); made != nil {
		t.Fatal("offered with ttl 0")
	}
}

func TestWaitlist_MatchOrder(t *testing.T) {
	slot, entries := waitSetup(t)
	// Equal Seq: earlier CreatedAt first, then id.
	entries = append(entries,
		WaitEntry{ID: "z", Seq: 2, DurationMin: 30, From: jan14(t, 9, 0), To: jan14(t, 17, 0), Active: true, CreatedAt: jan14(t, 7, 0)},
		WaitEntry{ID: "a", Seq: 2, DurationMin: 30, From: jan14(t, 9, 0), To: jan14(t, 17, 0), Active: true, CreatedAt: jan14(t, 8, 0)})
	entries[1].CreatedAt = jan14(t, 9, 0)
	got := MatchingEntries(slot, entries)
	want := []string{"z", "a", "first", "second"}
	if len(got) != len(want) {
		t.Fatalf("%v", got)
	}
	for i := range want {
		if got[i].ID != want[i] {
			t.Fatalf("order %v", got)
		}
	}
	_ = time.Minute
}

// Review 2026-12-16 finding 2: one person holds at most one open offer, so
// two freed times are never both offered (and booked) to the same person.
func TestWaitlist_OneOpenOfferPerPerson(t *testing.T) {
	slot, entries := waitSetup(t)
	ids := counterIDs("o")
	other := slot
	other.ID = "cancelled-2"
	offers, made := AdvanceWaitlist(slot, entries, nil, jan14(t, 10, 0), 15, ids)
	if made == nil || made.EntryID != "first" {
		t.Fatalf("%+v", made)
	}
	offers, made = AdvanceWaitlist(other, entries, offers, jan14(t, 10, 1), 15, ids)
	if made == nil || made.EntryID != "second" {
		t.Fatalf("second slot went to %+v, want the next person", made)
	}
	// once the first offer expired, "first" may be offered again elsewhere
	third := slot
	third.ID = "cancelled-3"
	offers, made = AdvanceWaitlist(third, entries, offers, jan14(t, 10, 15), 15, ids)
	if made == nil || made.EntryID != "first" {
		t.Fatalf("after expiry: %+v (%+v)", made, offers)
	}
}
