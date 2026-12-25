// Package online applies a booking made on the shop's public page to the
// main till (ADR-0267 sections 3, 5 and 6; shared contract of 2026-12-23,
// section C1). The cloud asks, the main till answers: a request is booked
// only when the time is still free by the till's own rules, and a booking
// the cloud already confirmed to the client is never refused.
//
// The appointment is written through the same repository calls as a booking
// made at the desk (same tables, same conflict check, same guarded insert),
// so the calendar, the sale handoff and the replica snapshot treat it like
// any other. Where it came from is kept in online_bookings (migration 0009),
// keyed by the cloud's booking id: a replayed event is answered from that
// row and writes nothing.
package online

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/universaltill/ut-plugin-page-appointments/src/engine"
	"github.com/universaltill/ut-plugin-page-appointments/src/lazyre"
	"github.com/universaltill/ut-plugin-page-appointments/src/money"
	"github.com/universaltill/ut-plugin-page-appointments/src/store"
)

// ErrBadEvent: the event is not a booking this version understands. Nothing
// is stored and no answer is given; the host reports the directive failed
// and the cloud leaves the booking as it is.
var ErrBadEvent = errors.New("online: bad booking event")

// Decline reasons of the contract.
const (
	ReasonSlotTaken      = "slot_taken"
	ReasonUnknownService = "unknown_service"
	ReasonExpired        = "expired"
)

// ForcedActor is the actor recorded on the override event of a booking the
// cloud confirmed over another one (an override event needs an actor).
const ForcedActor = "online-booking"

// forcedReason is that event's reason: a fixed text, never client detail.
const forcedReason = store.OverlapOnlineTaken

var (
	bookingIDRe = lazyre.New(`^[0-9a-f][0-9a-f-]{15,63}$`)
	refRe       = lazyre.New(`^[A-Za-z0-9._:-]{1,64}$`)
)

// Created is the payload of the booking.created event (version 1).
type Created struct {
	V           int    `json:"v"`
	BookingID   string `json:"booking_id"`
	CloudSeq    int64  `json:"cloud_seq"`
	Status      string `json:"status"`
	ConfirmedBy string `json:"confirmed_by"`
	SKU         string `json:"sku"`
	ResourceID  string `json:"resource_id"`
	StartsAt    string `json:"starts_at"`
	EndsAt      string `json:"ends_at"`
	FirstName   string `json:"first_name"`
	PriceMinor  int64  `json:"price_minor"`
	Currency    string `json:"currency"`
	CreatedAt   string `json:"created_at"`
	ExpiresAt   string `json:"expires_at"`
}

// Reply is the answer the host posts back as the directive result.
type Reply struct {
	Result       string `json:"result"`
	Reason       string `json:"reason,omitempty"`
	DoubleBooked *bool  `json:"double_booked,omitempty"`
	// Holds is where this till has the visit, in a declined
	// booking.move_undone answer, so the cloud shows the client that time
	// (review round 3, B3-M1); nil when the visit holds no time here.
	Holds *Holds `json:"holds,omitempty"`
}

// Holds is a visit's time and staff on this till. EndsAt is the end of the
// visit WITHOUT the cleanup time after it (decided 2026-12-25, review round 5
// of ut-docs#8351, H2): a 25 minute service with 5 minutes of cleanup at 15:00
// ends at 15:25, although the till keeps the staff until 15:30. The cloud
// must compare it with the service length without its cleanup time.
type Holds struct {
	StartsAt   string `json:"starts_at"`
	EndsAt     string `json:"ends_at"`
	ResourceID string `json:"resource_id"`
}

// Service is a service of the shop that can be sold now (in the catalogue
// and active there), with the catalogue's name and price.
type Service struct {
	engine.Service
	Name  string
	Price money.Money
}

// Handler applies booking events. Only the main till has one.
type Handler struct {
	Repo *store.Repository
	// Services lists the sellable services (the till's catalogue is the
	// price truth, ADR-0162).
	Services   func() ([]Service, error)
	IDs        engine.IDGen
	Clock      engine.Clock
	OriginTill string
}

type booking struct {
	ev         Created
	start, end time.Time
	expires    time.Time // zero: none
	name       string
}

// firstName keeps what a first name may hold on the till: no digit, no '@',
// no control character, at most 40 characters. Anything else is dropped, so
// a phone number or an address typed into the name field never lands here.
func firstName(s string) string {
	s = strings.Map(func(r rune) rune {
		if r == '@' || unicode.IsDigit(r) || unicode.IsNumber(r) || unicode.IsControl(r) || r == utf8.RuneError {
			return -1
		}
		return r
	}, s)
	s = strings.Join(strings.Fields(s), " ")
	if rs := []rune(s); len(rs) > store.MaxFirstNameRunes {
		s = strings.TrimSpace(string(rs[:store.MaxFirstNameRunes]))
	}
	if n, err := store.ValidateFirstName(s); err == nil {
		return n
	}
	return ""
}

func parse(raw []byte) (booking, error) {
	var ev Created
	if err := json.Unmarshal(raw, &ev); err != nil {
		return booking{}, fmt.Errorf("%w: %v", ErrBadEvent, err)
	}
	bad := func(what string) (booking, error) { return booking{}, fmt.Errorf("%w: %s", ErrBadEvent, what) }
	switch {
	case ev.V != 1:
		return bad("version")
	case !bookingIDRe.Get().MatchString(ev.BookingID):
		return bad("booking_id")
	case !refRe.Get().MatchString(ev.SKU):
		return bad("sku")
	case !refRe.Get().MatchString(ev.ResourceID):
		return bad("resource_id")
	case ev.CloudSeq < 0 || ev.PriceMinor < 0:
		return bad("number")
	}
	switch ev.Status {
	case store.OnlineRequested:
	case store.OnlineConfirmed:
		if ev.ConfirmedBy != store.ConfirmedByCloud {
			return bad("confirmed_by")
		}
	default:
		return bad("status")
	}
	b := booking{ev: ev, name: firstName(ev.FirstName)}
	var err error
	if b.start, err = time.Parse(time.RFC3339, ev.StartsAt); err != nil {
		return bad("starts_at")
	}
	if b.end, err = time.Parse(time.RFC3339, ev.EndsAt); err != nil {
		return bad("ends_at")
	}
	b.start, b.end = b.start.UTC().Truncate(time.Minute), b.end.UTC().Truncate(time.Minute)
	if !b.end.After(b.start) || b.end.Sub(b.start) > engine.MaxVisitMin*time.Minute {
		return bad("ends_at")
	}
	if ev.ExpiresAt != "" {
		if b.expires, err = time.Parse(time.RFC3339, ev.ExpiresAt); err != nil {
			return bad("expires_at")
		}
	}
	return b, nil
}

func encode(r Reply) json.RawMessage {
	b, _ := json.Marshal(r)
	return b
}

func accepted(b booking, double bool) Reply {
	if b.ev.Status == store.OnlineConfirmed {
		return Reply{Result: "accepted", DoubleBooked: &double}
	}
	return Reply{Result: "accepted"}
}

func declined(reason string) Reply { return Reply{Result: "declined", Reason: reason} }

// Created applies one booking.created event and returns the reply. The same
// booking id always gets the reply it got first.
func (h Handler) Created(ctx context.Context, raw []byte) (json.RawMessage, error) {
	b, err := parse(raw)
	if err != nil {
		return nil, err
	}
	if o, found, err := h.Repo.OnlineBooking(ctx, b.ev.BookingID); err != nil {
		return nil, err
	} else if found {
		return json.RawMessage(o.Reply), nil
	}
	var reply Reply
	stored := ""
	switch _, err := h.Repo.Get(ctx, b.ev.BookingID); {
	case err == nil:
		// the appointment was written and the answer row was not (a crash
		// between the two): it is booked; say so and write the row now
		double, err := h.flagged(ctx, b.ev.BookingID)
		if err != nil {
			return nil, err
		}
		reply, stored = accepted(b, double), b.ev.BookingID
	case !errors.Is(err, store.ErrNotFound):
		return nil, err
	case b.ev.Status == store.OnlineConfirmed:
		double, err := h.force(ctx, b)
		if err != nil {
			return nil, err
		}
		reply, stored = accepted(b, double), b.ev.BookingID
	default:
		reason, err := h.request(ctx, b)
		if err != nil {
			return nil, err
		}
		if reason != "" {
			reply = declined(reason)
		} else {
			reply, stored = accepted(b, false), b.ev.BookingID
		}
	}
	out := encode(reply)
	row := store.OnlineBooking{BookingID: b.ev.BookingID, AppointmentID: stored, CloudSeq: b.ev.CloudSeq, Status: b.ev.Status,
		Reply: string(out), At: h.Clock.Now().UTC()}
	if stored != "" {
		row.ConfirmedBy = store.ConfirmedByTill
		if b.ev.Status == store.OnlineConfirmed {
			row.ConfirmedBy = store.ConfirmedByCloud
		}
	}
	if err := h.Repo.SaveOnlineBooking(ctx, row); err != nil && stored == "" {
		// A decline that cannot be remembered is not given: the next
		// delivery decides again. (An accepted booking is found by its id.)
		return nil, err
	}
	return out, nil
}

// flagged reports whether the stored booking carries an override event (it
// was written over another booking).
func (h Handler) flagged(ctx context.Context, id string) (bool, error) {
	evs, err := h.Repo.Events(ctx, id)
	if err != nil {
		return false, err
	}
	for _, e := range evs {
		if e.Kind == engine.KindConflictOverride {
			return true, nil
		}
	}
	return false, nil
}

// isV2 is the calendar's own test for an engine-v2 service.
func isV2(s engine.Service) bool { return len(s.Segments) > 0 || len(s.Requires) > 0 }

// plan builds the appointment the desk would write for this service, person
// and start, or the reason it cannot be booked. It mirrors the calendar's
// booking form: the till's own service timing and catalogue price, working
// hours, breaks, time off, existing bookings (engine.VisitAt) and locked
// protected times. The visit except, if any, is taken as not there (the one
// a client moves).
func (h Handler) plan(ctx context.Context, b booking, except string) (engine.Appointment, string, error) {
	none := engine.Appointment{}
	set, err := h.Repo.Settings(ctx)
	if err != nil {
		return none, "", err
	}
	loc, err := set.Location()
	if err != nil {
		return none, "", err
	}
	svcs, err := h.Services()
	if err != nil {
		return none, "", err
	}
	var svc *Service
	for i := range svcs {
		if svcs[i].SKU == b.ev.SKU && svcs[i].Active {
			svc = &svcs[i]
		}
	}
	recs, err := h.Repo.Resources(ctx)
	if err != nil {
		return none, "", err
	}
	person := false
	for _, r := range recs {
		person = person || engine.IsPerson(r.Kind)
	}
	var lead *engine.Resource
	rs := []engine.Resource{}
	for i, r := range recs {
		if r.ID == b.ev.ResourceID {
			// who serves: a person; a chair only in a shop with no person
			if r.Active && (engine.IsPerson(r.Kind) || (!person && r.Kind == engine.ResourceChair)) {
				lead = &recs[i].Resource
			}
			continue
		}
		if r.Active && !engine.IsPerson(r.Kind) {
			rs = append(rs, r.Resource) // rooms, chairs, equipment a visit may also need
		}
	}
	if svc == nil || lead == nil || !engine.LedByPerson(svc.Service) || !engine.DoneBy(svc.Service, lead.ID) {
		return none, ReasonUnknownService, nil
	}
	line := engine.Line{SKU: svc.SKU, Name: svc.Name, Qty: 1, Amount: svc.Price, DurationMin: svc.DurationMin, BufferMin: svc.BufferMin}
	v2 := isV2(svc.Service)
	search := []engine.Resource{*lead}
	if v2 {
		segs, err := engine.ServiceSegments(svc.Service)
		if err != nil {
			return none, ReasonUnknownService, nil
		}
		end, buf := engine.VisitShape(time.Time{}, segs)
		line.Segments, line.DurationMin, line.BufferMin = segs, int(end.Sub(time.Time{})/time.Minute), buf
		search = append(search, rs...)
	}
	y, m, d := b.start.In(loc).Date()
	day := engine.Date{Y: y, M: m, D: d}
	around, err := h.Repo.Current(ctx, b.start.Add(-24*time.Hour), b.start.Add(48*time.Hour), "")
	if err != nil {
		return none, "", err
	}
	existing := make([]engine.Appointment, 0, len(around))
	for _, a := range around {
		if a.ID != except {
			existing = append(existing, a.Appointment)
		}
	}
	req := engine.Request{Services: []engine.Service{svc.Service}, Lines: []engine.Line{line}}
	slot, ok, err := engine.VisitAt(loc, day, search, req, existing, b.start)
	if err != nil {
		return none, ReasonUnknownService, nil // the service cannot be planned as configured
	}
	if !ok {
		return none, ReasonSlotTaken, nil
	}
	cand := engine.Appointment{ID: b.ev.BookingID, OriginTillID: h.OriginTill, Source: "own", ResourceID: lead.ID,
		Start: b.start, End: b.start.Add(time.Duration(line.DurationMin) * time.Minute), BufferMin: line.BufferMin,
		State: engine.Booked, Lines: []engine.Line{line}}
	if v2 {
		cand.Holds = slot.Holds
		cand.End, cand.BufferMin = engine.VisitShape(b.start, line.Segments)
	}
	blocks, err := h.Repo.Blocks(ctx, cand.Start, cand.End.Add(time.Duration(cand.BufferMin)*time.Minute))
	if err != nil {
		return none, "", err
	}
	// a protected time still kept for its type is not for an online booking
	if _, err := engine.CheckSlotRules(cand, engine.SlotRules{Channel: engine.ChannelStaff, Blocks: blocks},
		h.Clock.Now(), nil, h.Clock, h.IDs); err != nil {
		return none, ReasonSlotTaken, nil
	}
	return cand, "", nil
}

// request handles a booking the till decides on: "" when it was booked,
// else the decline reason.
func (h Handler) request(ctx context.Context, b booking) (string, error) {
	now := h.Clock.Now()
	if (!b.expires.IsZero() && !now.Before(b.expires)) || !b.start.After(now) {
		return ReasonExpired, nil
	}
	cand, reason, err := h.plan(ctx, b, "")
	if err != nil || reason != "" {
		return reason, err
	}
	switch _, err := h.Repo.Create(ctx, store.NewBooking{Appointment: cand, FirstName: b.name}); {
	case err == nil:
		return "", nil
	case errors.Is(err, engine.ErrConflict):
		return ReasonSlotTaken, nil // another event took the time since the check
	default:
		return "", err
	}
}

// force handles a booking the cloud already confirmed to the client: it is
// always stored (ADR-0267 section 5, never reject). When the time is free
// it is an ordinary booking; when it overlaps a live booking it is stored
// beside it with an override event naming the other one, the same flag a
// manager's forced double booking carries. It reports whether it overlaps.
func (h Handler) force(ctx context.Context, b booking) (bool, error) {
	cand, reason, err := h.plan(ctx, b, "")
	if err != nil {
		return false, err
	}
	if reason == "" {
		switch _, err := h.Repo.Create(ctx, store.NewBooking{Appointment: cand, FirstName: b.name}); {
		case err == nil:
			return false, nil
		case !errors.Is(err, engine.ErrConflict):
			return false, err
		}
	}
	// It cannot be booked the ordinary way (taken, outside hours, a service
	// or person the till no longer has): store what the client was promised,
	// on the person named, for the time named.
	line := engine.Line{SKU: b.ev.SKU, Name: b.ev.SKU, Qty: 1, Amount: money.FromMinor(b.ev.PriceMinor),
		DurationMin: int(b.end.Sub(b.start) / time.Minute)}
	if svcs, err := h.Services(); err == nil {
		for _, s := range svcs {
			if s.SKU == b.ev.SKU {
				line.Name, line.Amount = s.Name, s.Price
			}
		}
	}
	now := h.Clock.Now().UTC()
	cand = engine.Appointment{ID: b.ev.BookingID, OriginTillID: h.OriginTill, Source: "own", ResourceID: b.ev.ResourceID,
		Start: b.start, End: b.end, State: engine.Booked, Lines: []engine.Line{line}, CreatedAt: now}
	around, err := h.Repo.Current(ctx, b.start.Add(-24*time.Hour), b.end.Add(24*time.Hour), "")
	if err != nil {
		return false, err
	}
	existing := make([]engine.Appointment, len(around))
	for i, a := range around {
		existing[i] = a.Appointment
	}
	events := []engine.Event{{ID: h.IDs(), AppointmentID: cand.ID, At: now, Kind: engine.KindStateChange, ToState: engine.Booked}}
	res, err := engine.CheckConflict(cand, existing, engine.Policy{}, nil, h.Clock, h.IDs)
	switch {
	case errors.Is(err, engine.ErrConflict):
		events = append(events, engine.Event{ID: h.IDs(), AppointmentID: cand.ID, ActorUserID: ForcedActor, At: now,
			Kind: engine.KindConflictOverride, FromState: engine.Booked, ToState: engine.Booked,
			Reason: forcedReason, ConflictingIDs: res.ConflictingIDs})
	case err != nil:
		return false, fmt.Errorf("%w: %v", ErrBadEvent, err)
	}
	if err := h.Repo.Insert(ctx, store.Booking{Appointment: cand, FirstName: b.name}, events); err != nil {
		return false, err
	}
	return len(res.ConflictingIDs) > 0, nil
}
