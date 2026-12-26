package online

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/universaltill/ut-plugin-page-appointments/src/engine"
	"github.com/universaltill/ut-plugin-page-appointments/src/lazyre"
	"github.com/universaltill/ut-plugin-page-appointments/src/store"
)

// The client's own cancel and move of an online booking (ut-docs#8351,
// ADR-0267 amendment 2026-12-24 b). The cloud has already cancelled a
// cancelled booking and only tells the till; a move is asked, and until the
// till says yes the visit stays where it is.
//
// The answer to a change is kept in online_bookings under the change's own
// id (128 random bits of the cloud, like a booking id) with no appointment,
// so a change delivered twice is answered twice and applied once.

// Decline reasons of a change, beside ReasonSlotTaken and ReasonExpired.
const (
	ReasonVisitStarted   = "visit_started"
	ReasonChangedByShop  = "changed_by_shop"
	ReasonUnknownBooking = "unknown_booking"
)

// ClientActor is the actor recorded on a change the client made online.
const ClientActor = "online-client"

var changeIDRe = lazyre.New(`^[0-9a-f]{32}$`)

// Change is the payload of booking.cancelled and booking.move (version 1).
// A cancel carries no more than the ids and the time the cloud knew.
type Change struct {
	V            int    `json:"v"`
	ChangeID     string `json:"change_id"`
	BookingID    string `json:"booking_id"`
	FromStartsAt string `json:"from_starts_at"`
	StartsAt     string `json:"starts_at"`
	EndsAt       string `json:"ends_at"`
	ResourceID   string `json:"resource_id"`
	ExpiresAt    string `json:"expires_at"`
}

func parseChange(raw []byte) (Change, error) {
	var ev Change
	if err := json.Unmarshal(raw, &ev); err != nil {
		return Change{}, fmt.Errorf("%w: %v", ErrBadEvent, err)
	}
	switch {
	case ev.V != 1:
		return Change{}, fmt.Errorf("%w: version", ErrBadEvent)
	case !changeIDRe.Get().MatchString(ev.ChangeID):
		return Change{}, fmt.Errorf("%w: change_id", ErrBadEvent)
	case !bookingIDRe.Get().MatchString(ev.BookingID) || ev.BookingID == ev.ChangeID:
		return Change{}, fmt.Errorf("%w: booking_id", ErrBadEvent)
	}
	return ev, nil
}

// answerOnce gives the stored answer to a change, or decides and stores it.
func (h Handler) answerOnce(ctx context.Context, id string, decide func() (Reply, error)) (json.RawMessage, error) {
	if o, found, err := h.Repo.OnlineBooking(ctx, id); err != nil {
		return nil, err
	} else if found {
		return json.RawMessage(o.Reply), nil
	}
	reply, err := decide()
	if err != nil {
		return nil, err
	}
	out := encode(reply)
	if err := h.remember(ctx, id, out); err != nil && reply.Result != "accepted" {
		return nil, err // a no that cannot be remembered is not given
	}
	return out, nil
}

func (h Handler) remember(ctx context.Context, id string, reply json.RawMessage) error {
	return h.Repo.SaveOnlineBooking(ctx, store.OnlineBooking{BookingID: id, Status: store.OnlineRequested, Reply: string(reply), At: h.Clock.Now().UTC()})
}

// visit is the live row of the visit an online booking became; found is
// false when the till has none.
func (h Handler) visit(ctx context.Context, bookingID string) (b store.Booking, found bool, err error) {
	id, err := h.Repo.HeadOf(ctx, bookingID) // the appointment has the booking's id
	if err != nil {
		return store.Booking{}, false, err
	}
	b, err = h.Repo.Get(ctx, id)
	if errors.Is(err, store.ErrNotFound) {
		return store.Booking{}, false, nil
	}
	return b, err == nil, err
}

// Cancelled applies one booking.cancelled event: the client cancelled. It
// follows a visit staff moved. Only a visit that has begun is kept.
func (h Handler) Cancelled(ctx context.Context, raw []byte) (json.RawMessage, error) {
	ev, err := parseChange(raw)
	if err != nil {
		return nil, err
	}
	return h.answerOnce(ctx, ev.ChangeID, func() (Reply, error) {
		b, found, err := h.visit(ctx, ev.BookingID)
		if err != nil {
			return Reply{}, err
		}
		if !found {
			// Declined before, or not arrived yet: a booking that comes
			// after its own cancel is not made. The first answer stays.
			return Reply{Result: "accepted"}, h.remember(ctx, ev.BookingID, encode(declined(ReasonExpired)))
		}
		switch b.State {
		case engine.Booked, engine.Confirmed:
			_, err := h.Repo.Transition(ctx, b.ID, engine.TransitionInput{To: engine.CancelledByClient, ActorUserID: ClientActor, Now: h.Clock.Now()})
			return Reply{Result: "accepted"}, err
		case engine.CancelledByClient, engine.CancelledByShop, engine.NoShow:
			return Reply{Result: "accepted"}, nil
		}
		return declined(ReasonVisitStarted), nil
	})
}

// Move applies one booking.move event: yes, and the visit stands at the new
// time; or no, and nothing changed. The new time is checked by the same
// rules as a new online booking, as if the visit were not there. A visit
// staff changed in any way is not moved by a client who does not know that.
func (h Handler) Move(ctx context.Context, raw []byte) (json.RawMessage, error) {
	ev, err := parseChange(raw)
	if err != nil {
		return nil, err
	}
	var ts [4]time.Time
	for i, s := range []string{ev.FromStartsAt, ev.StartsAt, ev.EndsAt, ev.ExpiresAt} {
		if ts[i], err = time.Parse(time.RFC3339, s); err != nil {
			return nil, fmt.Errorf("%w: time", ErrBadEvent)
		}
	}
	from, start, end, expires := ts[0].UTC(), ts[1].UTC().Truncate(time.Minute), ts[2].UTC().Truncate(time.Minute), ts[3]
	if !refRe.Get().MatchString(ev.ResourceID) || !end.After(start) {
		return nil, fmt.Errorf("%w: slot", ErrBadEvent)
	}
	return h.answerOnce(ctx, ev.ChangeID, func() (Reply, error) {
		// Written before and not remembered (a crash between the two).
		if _, err := h.Repo.Get(ctx, ev.ChangeID); err == nil {
			return Reply{Result: "accepted"}, nil
		} else if !errors.Is(err, store.ErrNotFound) {
			return Reply{}, err
		}
		b, found, err := h.visit(ctx, ev.BookingID)
		switch {
		case err != nil:
			return Reply{}, err
		case !found:
			return declined(ReasonUnknownBooking), nil
		case b.State == engine.CheckedIn || b.State == engine.InService || b.State == engine.Completed:
			return declined(ReasonVisitStarted), nil
		case b.State != engine.Booked && b.State != engine.Confirmed, !b.Start.Equal(from), len(b.Lines) != 1:
			return declined(ReasonChangedByShop), nil
		}
		now := h.Clock.Now()
		if !now.Before(expires) || !start.After(now) {
			return declined(ReasonExpired), nil
		}
		cand, reason, err := h.plan(ctx, booking{ev: Created{BookingID: ev.ChangeID, SKU: b.Lines[0].SKU, ResourceID: ev.ResourceID}, start: start, end: end}, b.ID)
		switch {
		case err != nil:
			return Reply{}, err
		case reason != "":
			return declined(ReasonSlotTaken), nil
		case cand.End.Sub(cand.Start) != b.End.Sub(b.Start) || cand.BufferMin != b.BufferMin:
			return declined(ReasonChangedByShop), nil // staff gave it another length
		}
		switch _, err := h.Repo.RescheduleAs(ctx, b.ID, ev.ChangeID, start, ev.ResourceID, ClientActor, nil); {
		case err == nil:
			return Reply{Result: "accepted"}, nil
		case errors.Is(err, engine.ErrConflict):
			return declined(ReasonSlotTaken), nil // taken since the check
		default:
			return Reply{}, err
		}
	})
}

// undoReason is the override reason of a visit put back by the cloud: a fixed
// text, never client detail.
const undoReason = "Move undone online: the cloud kept the old time"

// Undo is the payload of booking.move_undone (version 1).
type Undo struct {
	V             int    `json:"v"`
	UndoID        string `json:"undo_id"`
	ChangeID      string `json:"change_id"`
	BookingID     string `json:"booking_id"`
	MovedStartsAt string `json:"moved_starts_at"`
	StartsAt      string `json:"starts_at"`
	EndsAt        string `json:"ends_at"`
	ResourceID    string `json:"resource_id"`
}

// MoveUndone applies one booking.move_undone event (review 2026-12-24, round
// 2): this till said yes to a move, but its answer reached the cloud after the
// move ran out and the new time had been confirmed to another client, so the
// cloud kept the visit at its old time. The visit goes back there, by force
// like a booking the cloud confirmed (the cloud holds that time for it), so
// the till, the client's page and the shop's diary agree. A visit staff
// changed or began since is left as it is and the cloud is told.
func (h Handler) MoveUndone(ctx context.Context, raw []byte) (json.RawMessage, error) {
	var ev Undo
	if err := json.Unmarshal(raw, &ev); err != nil {
		return nil, fmt.Errorf("%w: %v", ErrBadEvent, err)
	}
	switch {
	case ev.V != 1:
		return nil, fmt.Errorf("%w: version", ErrBadEvent)
	case !changeIDRe.Get().MatchString(ev.UndoID) || !changeIDRe.Get().MatchString(ev.ChangeID) || ev.UndoID == ev.ChangeID:
		return nil, fmt.Errorf("%w: undo_id", ErrBadEvent)
	case !bookingIDRe.Get().MatchString(ev.BookingID) || !refRe.Get().MatchString(ev.ResourceID):
		return nil, fmt.Errorf("%w: booking_id", ErrBadEvent)
	}
	var ts [2]time.Time
	for i, s := range []string{ev.MovedStartsAt, ev.StartsAt} {
		t, err := time.Parse(time.RFC3339, s)
		if err != nil {
			return nil, fmt.Errorf("%w: time", ErrBadEvent)
		}
		ts[i] = t.UTC().Truncate(time.Minute)
	}
	moved, back := ts[0], ts[1]
	return h.answerOnce(ctx, ev.UndoID, func() (Reply, error) {
		if _, err := h.Repo.Get(ctx, ev.UndoID); err == nil {
			return Reply{Result: "accepted"}, nil // written before and not remembered
		} else if !errors.Is(err, store.ErrNotFound) {
			return Reply{}, err
		}
		b, found, err := h.visit(ctx, ev.BookingID)
		switch {
		case err != nil:
			return Reply{}, err
		case !found:
			return declined(ReasonUnknownBooking), nil
		case b.Start.Equal(back) && b.ResourceID == ev.ResourceID:
			return Reply{Result: "accepted"}, nil // already where the cloud has it
		case b.State == engine.CheckedIn || b.State == engine.InService || b.State == engine.Completed:
			return declinedAt(ReasonVisitStarted, b), nil
		case b.State != engine.Booked && b.State != engine.Confirmed, !b.Start.Equal(moved):
			return declinedAt(ReasonChangedByShop, b), nil
		case !back.After(h.Clock.Now()):
			// The old time has begun: the visit stays where it is and the
			// cloud tells the shop (review round 3, B3-L3).
			return declinedAt(ReasonExpired, b), nil
		}
		if err := h.putBack(ctx, b, ev.UndoID, back, ev.ResourceID); err != nil {
			return Reply{}, err
		}
		// The client the cloud confirmed at the new time no longer shares it
		// (review round 3, B3-M2).
		return Reply{Result: "accepted"}, h.Repo.ClearOverlaps(ctx, b.ID, b.Start, b.End, ForcedActor, clearReason, h.Clock.Now().UTC(), h.IDs)
	})
}

// clearReason is the reason of the event that clears an override: a fixed
// text, never client detail.
const clearReason = store.OverlapCleared

// declinedAt is a declined undo answer that says where the visit is.
func declinedAt(reason string, b store.Booking) Reply {
	rep := declined(reason)
	if b.State.Holds() {
		rep.Holds = &Holds{StartsAt: b.Start.UTC().Format(time.RFC3339), EndsAt: b.End.UTC().Format(time.RFC3339), ResourceID: b.ResourceID}
	}
	return rep
}

// putBack supersedes visit b with the same visit at start on resource,
// stored even where it overlaps a live booking, with an override event
// naming the other one (as force does for a booking the cloud confirmed).
func (h Handler) putBack(ctx context.Context, b store.Booking, id string, start time.Time, resource string) error {
	n, err := engine.Supersede(b.Appointment, start, resource, id, h.IDs)
	if err != nil {
		return fmt.Errorf("%w: %v", ErrBadEvent, err)
	}
	now := h.Clock.Now().UTC()
	n.CreatedAt = now
	around, err := h.Repo.Current(ctx, n.Start.Add(-24*time.Hour), n.End.Add(24*time.Hour), "")
	if err != nil {
		return err
	}
	var existing []engine.Appointment
	for _, a := range around {
		if a.ID != b.ID {
			existing = append(existing, a.Appointment)
		}
	}
	events := []engine.Event{{ID: h.IDs(), AppointmentID: n.ID, ActorUserID: ForcedActor, At: now, Kind: engine.KindStateChange, ToState: n.State}}
	res, err := engine.CheckConflict(n, existing, engine.Policy{}, nil, h.Clock, h.IDs)
	switch {
	case errors.Is(err, engine.ErrConflict):
		events = append(events, engine.Event{ID: h.IDs(), AppointmentID: n.ID, ActorUserID: ForcedActor, At: now,
			Kind: engine.KindConflictOverride, FromState: n.State, ToState: n.State, Reason: undoReason, ConflictingIDs: res.ConflictingIDs})
	case err != nil:
		return fmt.Errorf("%w: %v", ErrBadEvent, err)
	}
	return h.Repo.Insert(ctx, store.Booking{Appointment: n, FirstName: b.FirstName, Currency: b.Currency, Type: b.Type}, events)
}
