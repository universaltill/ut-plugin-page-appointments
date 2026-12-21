package engine

import (
	"sort"
	"strings"
	"time"
	"unicode/utf8"
)

// Slot rules (ut-docs#8342): appointment types, protected blocks and the
// shop's online-booking rules. The same functions answer the till and, later,
// the cloud, so both say the same thing about the same slot.

// AppointmentType is a kind of visit a service can be booked as: built-in
// codes "new", "repeat", "emergency" or a shop-defined code. DurationMin, when
// set, is the default length (TypedService); Online says whether a person may
// book it online. Name is the shop's own label for a shop-defined code.
type AppointmentType struct {
	Code        string `json:"code"`
	Name        string `json:"name,omitempty"`
	DurationMin int    `json:"duration_min,omitempty"`
	Online      bool   `json:"online"`
}

// DefaultUnlockBeforeMin is the default time before a protected block's start
// at which any type may use it (24 hours).
const DefaultUnlockBeforeMin = 24 * 60

// ProtectedBlock keeps [Start, End) of one resource for one appointment type
// until UnlockBeforeMin minutes before Start (0 = the 24 hour default); after
// that any type may use it. Staff may always book it with a reason.
type ProtectedBlock struct {
	ID              string    `json:"id"`
	ResourceID      string    `json:"resource_id"`
	Type            string    `json:"type"`
	Start           time.Time `json:"start"`
	End             time.Time `json:"end"`
	UnlockBeforeMin int       `json:"unlock_before_min,omitempty"`
}

// lockedAt reports whether the block still refuses other types at now.
func (b ProtectedBlock) lockedAt(now time.Time) bool {
	u := b.UnlockBeforeMin
	if u <= 0 {
		u = DefaultUnlockBeforeMin
	}
	return now.Before(b.Start.Add(-minutes(u)))
}

// Booking channels. The zero value is staff (the till's desk).
const (
	ChannelStaff  = "staff"
	ChannelOnline = "online"
)

// OnlineRules are the shop's online-booking settings: LeadMin (earliest
// start from now), HorizonDays (latest start from now, 0 = no limit),
// AutoConfirm (else a staff member approves), NewPersonsOnline (whether a
// person with no earlier visit may book online).
type OnlineRules struct {
	LeadMin          int  `json:"lead_min"`
	HorizonDays      int  `json:"horizon_days"`
	AutoConfirm      bool `json:"auto_confirm"`
	NewPersonsOnline bool `json:"new_persons_online"`
}

// SlotRules is the context of one availability question or write: who asks
// (Channel), for which appointment type, the protected blocks in reach and
// the online rules (used for the online channel only).
type SlotRules struct {
	Channel string           `json:"channel,omitempty"`
	Type    string           `json:"type,omitempty"`
	Blocks  []ProtectedBlock `json:"blocks,omitempty"`
	Online  OnlineRules      `json:"online"`
}

// onlineAllows applies the lead time and horizon to a start (online only).
func (r SlotRules) onlineAllows(start, now time.Time) bool {
	if r.Channel != ChannelOnline {
		return true
	}
	// A negative lead never opens the past; the horizon counts 24-hour days
	// (UTC), so a clock change does not stretch it (review R8).
	if start.Before(now.Add(minutes(max(r.Online.LeadMin, 0)))) {
		return false
	}
	return r.Online.HorizonDays <= 0 || !start.After(now.UTC().Add(time.Duration(r.Online.HorizonDays)*24*time.Hour))
}

// lockedBy returns the type of the first (by start, then id) block that a
// non-buffer hold overlaps and that is still locked for the asked type.
func (r SlotRules) lockedBy(hs []Hold, now time.Time) (string, bool) {
	var best *ProtectedBlock
	for i := range r.Blocks {
		b := &r.Blocks[i]
		if b.Type == r.Type || !b.lockedAt(now) {
			continue
		}
		for _, h := range hs {
			if h.Segment != SegmentBuffer && h.ResourceID == b.ResourceID && overlaps(h.Start, h.End, b.Start, b.End) {
				if best == nil || b.Start.Before(best.Start) || (b.Start.Equal(best.Start) && b.ID < best.ID) {
					best = b
				}
				break
			}
		}
	}
	if best == nil {
		return "", false
	}
	return best.Type, true
}

// CheckSlotRules is the write-side twin of VisitAvailability's rules for one
// candidate: online, a start outside the lead time or horizon is
// ErrOutsideOnlineWindow and a locked protected block is ErrProtectedSlot,
// with no override. Staff may book a locked block with an override carrying
// a reason (at most MaxOverrideReasonRunes) and an actor; no manager role is
// needed (owner's card: "staff can always override with a reason"). The
// override is returned as a conflict_override event naming the block id.
func CheckSlotRules(cand Appointment, rules SlotRules, now time.Time, ov *Override,
	clock Clock, ids IDGen) ([]Event, error) {
	if !rules.onlineAllows(cand.Start, now) {
		return nil, ErrOutsideOnlineWindow
	}
	var blocked []string
	hs := HoldsOf(cand)
	for _, b := range rules.Blocks {
		if b.Type == rules.Type || !b.lockedAt(now) {
			continue
		}
		for _, h := range hs {
			if h.Segment != SegmentBuffer && h.ResourceID == b.ResourceID && overlaps(h.Start, h.End, b.Start, b.End) {
				blocked = append(blocked, b.ID)
				break
			}
		}
	}
	if len(blocked) == 0 {
		return nil, nil
	}
	sort.Strings(blocked)
	if ov == nil || rules.Channel == ChannelOnline {
		return nil, ErrProtectedSlot
	}
	reason := strings.TrimSpace(ov.Reason)
	if reason == "" {
		return nil, ErrReasonRequired
	}
	if utf8.RuneCountInString(reason) > MaxOverrideReasonRunes || strings.TrimSpace(ov.ActorUserID) == "" {
		return nil, ErrInvalid
	}
	return []Event{{ID: ids(), AppointmentID: cand.ID, ActorUserID: ov.ActorUserID, At: clock.Now(),
		Kind: KindConflictOverride, FromState: cand.State, ToState: cand.State,
		Reason: reason, ConflictingIDs: blocked}}, nil
}

// CheckOnlineRequest applies the online rules that do not depend on the slot:
// the type must be bookable online and a new person needs NewPersonsOnline.
func CheckOnlineRequest(r OnlineRules, t *AppointmentType, newPerson bool) error {
	if r.LeadMin < 0 || r.HorizonDays < 0 {
		return ErrInvalidPolicy
	}
	if t != nil && !t.Online {
		return ErrTypeNotOnline
	}
	if newPerson && !r.NewPersonsOnline {
		return ErrNewPersonNotOnline
	}
	return nil
}

// OnlineInitialState is the state of a new online booking: confirmed when the
// shop auto-confirms, else booked and waiting for a staff approval.
func OnlineInitialState(r OnlineRules) (State, bool) {
	if r.AutoConfirm {
		return Confirmed, false
	}
	return Booked, true
}
