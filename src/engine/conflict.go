package engine

import (
	"sort"
	"strings"
	"unicode/utf8"
)

// MaxOverrideReasonRunes bounds an override reason.
const MaxOverrideReasonRunes = 500

// Current drops every row that another row in rows supersedes (names in its
// SupersedesID). A superseded row never holds time (appointment-v1 section 3),
// so every reader of "existing" appointments (CheckConflict, Availability,
// EstimateNearestFree) applies it. A store that can only return part of a
// chain must filter superseded rows itself. The input is not modified and the
// order of the remaining rows is kept.
func Current(rows []Appointment) []Appointment {
	gone := make(map[string]bool, len(rows))
	for _, r := range rows {
		if r.SupersedesID != "" {
			gone[r.SupersedesID] = true
		}
	}
	out := make([]Appointment, 0, len(rows))
	for _, r := range rows {
		if !gone[r.ID] {
			out = append(out, r)
		}
	}
	return out
}

// WriteResult is the outcome of CheckConflict. Reasons are the stable wire
// reasons of the clash, one per kind ("room_busy", "practitioner_busy"; a
// 0.4 row gives "conflict"), sorted.
type WriteResult struct {
	Events         []Event
	ConflictingIDs []string
	Reasons        []string
}

// validCandidate checks a write's shape: an id, a resource, an end after its
// start, a buffer of 0 or more, and every hold with a resource and a length.
func validCandidate(cand Appointment) bool {
	if cand.ID == "" || cand.ResourceID == "" || !cand.End.After(cand.Start) || cand.BufferMin < 0 {
		return false
	}
	if len(cand.Holds) == 0 {
		return true
	}
	// Holds must agree with the row (review R3): inside [Start, End+Buffer),
	// the lead ResourceID among them, no two holds of one resource overlapping.
	lead := false
	for i, h := range cand.Holds {
		if h.ResourceID == "" || !h.End.After(h.Start) || h.Start.Before(cand.Start) || h.End.After(cand.holdEnd()) {
			return false
		}
		lead = lead || h.ResourceID == cand.ResourceID
		for _, o := range cand.Holds[i+1:] {
			if o.ResourceID == h.ResourceID && overlaps(h.Start, h.End, o.Start, o.End) {
				return false
			}
		}
	}
	return lead
}

// clashes lists the current holding rows of existing that share a
// resource-instant with cand, and the reasons, both sorted and unique.
func clashes(cand Appointment, existing []Appointment) (ids, reasons []string) {
	mine := HoldsOf(cand)
	seenID, seenR := map[string]bool{}, map[string]bool{}
	for _, e := range Current(existing) {
		if !e.State.Holds() || e.ID == cand.ID || (cand.SupersedesID != "" && e.ID == cand.SupersedesID) {
			continue
		}
		for _, x := range mine {
			for _, y := range HoldsOf(e) {
				if x.ResourceID != y.ResourceID || !overlaps(x.Start, x.End, y.Start, y.End) {
					continue
				}
				k := x.Kind
				if k == "" {
					k = y.Kind
				}
				if r := ConflictReason(k); !seenR[r] {
					seenR[r] = true
					reasons = append(reasons, r)
				}
				if !seenID[e.ID] {
					seenID[e.ID] = true
					ids = append(ids, e.ID)
				}
			}
		}
	}
	sort.Strings(ids)
	sort.Strings(reasons)
	return ids, reasons
}

// CheckConflict decides whether cand may be written next to existing. It does
// not check working hours or time off (a manager may book outside them). A nil
// ov means no override is attempted. With conflicts and no valid override it
// returns ErrConflict (ConflictingIDs and Reasons filled). Every resource of
// every hold is checked (engine v2: a visit may hold a practitioner and a
// room; HoldsOf gives a 0.4 row its single resource).
func CheckConflict(cand Appointment, existing []Appointment, p Policy, ov *Override,
	clock Clock, ids IDGen) (WriteResult, error) {
	if !validCandidate(cand) {
		return WriteResult{}, ErrInvalid
	}
	conflicts, reasons := clashes(cand, existing)
	if len(conflicts) == 0 {
		return WriteResult{}, nil
	}
	res := WriteResult{ConflictingIDs: conflicts, Reasons: reasons}
	if ov == nil {
		return res, ErrConflict
	}
	if !p.AllowDoubleBooking || !ov.ByManager {
		return res, ErrOverrideNotAllowed
	}
	reason := strings.TrimSpace(ov.Reason)
	if reason == "" {
		return res, ErrReasonRequired
	}
	if utf8.RuneCountInString(reason) > MaxOverrideReasonRunes {
		return res, ErrInvalid
	}
	// An override event with no actor is a weak audit record (F14).
	if strings.TrimSpace(ov.ActorUserID) == "" {
		return res, ErrInvalid
	}
	res.Events = []Event{{
		ID: ids(), AppointmentID: cand.ID, ActorUserID: ov.ActorUserID, At: clock.Now(),
		Kind: KindConflictOverride, FromState: cand.State, ToState: cand.State,
		Reason: reason, ConflictingIDs: conflicts,
	}}
	return res, nil
}
