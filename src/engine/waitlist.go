package engine

import (
	"sort"
	"time"
)

// Waitlist / short-notice list (ut-docs#8342): when a booking is cancelled,
// the freed time is offered to the first matching entry, one offer at a time;
// the first to accept wins and an unanswered offer expires and moves on.
//
// No contact data here or on the till (ADR-0221 section 7): an entry names a
// person by first name and an opaque PersonRef (the customer record link,
// card 10); sending the offer is the cloud's job, which holds the sealed
// contact. Accepting an offer does not book: the caller still runs
// CheckConflict, which is what makes a double booking impossible.

// WaitEntry is one person waiting for a time. DurationMin is the length of
// the wanted services (the caller sums them); ResourceIDs, when set, limits
// whom or what the person accepts; [From, To) is the wanted window.
type WaitEntry struct {
	ID          string    `json:"id"`
	Seq         int64     `json:"seq"`
	FirstName   string    `json:"first_name"`
	PersonRef   string    `json:"person_ref,omitempty"`
	SKUs        []string  `json:"skus,omitempty"`
	DurationMin int       `json:"duration_min"`
	ResourceIDs []string  `json:"resource_ids,omitempty"`
	From        time.Time `json:"from"`
	To          time.Time `json:"to"`
	Active      bool      `json:"active"`
	CreatedAt   time.Time `json:"created_at"`
}

// FreedSlot is time released by a cancellation: ID is the cancelled
// appointment, ResourceIDs what it held.
type FreedSlot struct {
	ID          string    `json:"id"`
	Start       time.Time `json:"start"`
	End         time.Time `json:"end"`
	ResourceIDs []string  `json:"resource_ids"`
}

// OfferState is the life of an offer.
type OfferState string

// Offer states.
const (
	OfferOpen     OfferState = "open"
	OfferAccepted OfferState = "accepted"
	OfferExpired  OfferState = "expired"
	OfferDeclined OfferState = "declined"
)

// Offer is the freed slot SlotID offered to entry EntryID until ExpiresAt.
type Offer struct {
	ID        string     `json:"id"`
	EntryID   string     `json:"entry_id"`
	SlotID    string     `json:"slot_id"`
	At        time.Time  `json:"at"`
	ExpiresAt time.Time  `json:"expires_at"`
	State     OfferState `json:"state"`
}

// matches reports whether the entry can take the slot.
func (w WaitEntry) matches(s FreedSlot) bool {
	if !w.Active || w.DurationMin <= 0 || s.End.Sub(s.Start) < minutes(w.DurationMin) {
		return false
	}
	if s.Start.Before(w.From) || s.Start.Add(minutes(w.DurationMin)).After(w.To) {
		return false
	}
	if len(w.ResourceIDs) == 0 {
		return true
	}
	want := idSet(w.ResourceIDs)
	for _, id := range s.ResourceIDs {
		if want[id] {
			return true
		}
	}
	return false
}

// MatchingEntries lists the entries that can take the slot, in offer order:
// Seq, then CreatedAt, then id.
func MatchingEntries(s FreedSlot, entries []WaitEntry) []WaitEntry {
	var out []WaitEntry
	for _, e := range entries {
		if e.matches(s) {
			out = append(out, e)
		}
	}
	sort.SliceStable(out, func(i, j int) bool {
		a, b := out[i], out[j]
		if a.Seq != b.Seq {
			return a.Seq < b.Seq
		}
		if !a.CreatedAt.Equal(b.CreatedAt) {
			return a.CreatedAt.Before(b.CreatedAt)
		}
		return a.ID < b.ID
	})
	return out
}

// AdvanceWaitlist moves a freed slot's offers on at now: open offers past
// their expiry become expired; then, unless an offer is accepted or still
// open, or the slot has started, the first matching entry not yet offered
// this slot and not holding a live open offer for another slot (one person,
// one open offer) gets a new open offer for ttlMin minutes. It returns the updated
// offers (a copy) and the new offer, if any.
func AdvanceWaitlist(s FreedSlot, entries []WaitEntry, offers []Offer, now time.Time,
	ttlMin int, ids IDGen) ([]Offer, *Offer) {
	out := append([]Offer(nil), offers...)
	offered := map[string]bool{}
	holding := map[string]bool{} // entries with a live open offer elsewhere
	busy := false
	for i := range out {
		o := &out[i]
		if o.SlotID != s.ID {
			if o.State == OfferOpen && now.Before(o.ExpiresAt) {
				holding[o.EntryID] = true
			}
			continue
		}
		if o.State == OfferOpen && !now.Before(o.ExpiresAt) {
			o.State = OfferExpired
		}
		offered[o.EntryID] = true
		busy = busy || o.State == OfferOpen || o.State == OfferAccepted
	}
	if busy || ttlMin <= 0 || !now.Before(s.Start) {
		return out, nil
	}
	for _, e := range MatchingEntries(s, entries) {
		if offered[e.ID] || holding[e.ID] {
			continue
		}
		o := Offer{ID: ids(), EntryID: e.ID, SlotID: s.ID, At: now, ExpiresAt: now.Add(minutes(ttlMin)), State: OfferOpen}
		out = append(out, o)
		return out, &out[len(out)-1]
	}
	return out, nil
}

// AcceptOffer accepts offer id at now. The slot already taken by another
// accepted offer is ErrSlotTaken (checked first, so a late second accept
// says "slot taken"); an offer that is not open or is past its expiry is
// ErrOfferExpired; an unknown id is ErrInvalid. Returns the updated copy.
func AcceptOffer(id string, offers []Offer, now time.Time) ([]Offer, error) {
	i := findOffer(id, offers)
	if i < 0 {
		return nil, ErrInvalid
	}
	for _, o := range offers {
		if o.SlotID == offers[i].SlotID && o.State == OfferAccepted {
			return nil, ErrSlotTaken
		}
	}
	if offers[i].State != OfferOpen || !now.Before(offers[i].ExpiresAt) {
		return nil, ErrOfferExpired
	}
	out := append([]Offer(nil), offers...)
	out[i].State = OfferAccepted
	return out, nil
}

// DeclineOffer declines an open offer, so AdvanceWaitlist moves on at once.
func DeclineOffer(id string, offers []Offer) ([]Offer, error) {
	i := findOffer(id, offers)
	if i < 0 {
		return nil, ErrInvalid
	}
	if offers[i].State != OfferOpen {
		return nil, ErrOfferExpired
	}
	out := append([]Offer(nil), offers...)
	out[i].State = OfferDeclined
	return out, nil
}

func findOffer(id string, offers []Offer) int {
	for i, o := range offers {
		if o.ID == id {
			return i
		}
	}
	return -1
}
