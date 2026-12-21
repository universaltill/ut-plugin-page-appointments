package engine

import (
	"fmt"
	"sort"
	"strings"
)

// Merge is the deterministic apply of a batch of bookings onto the main
// till's rows: the replay of an offline outbox after a reconnect, a cloud
// batch, or desk writes. The rule is the one of appointment-v1 section 3 and
// booking-common: own rows go through CheckConflict and are refused on a
// clash; provider cache rows are never refused, an overlap is stored and
// flagged. It is
//
//   - idempotent: applying a batch again changes nothing (a known id with
//     the same booking data is a duplicate; a decided rejection stays);
//   - order-free: the batch is applied in (CreatedAt, ID, content) order,
//     whatever order it arrives in;
//   - safe: no two current holding own rows share a resource-instant, by
//     construction (merge_test.go property and fuzz tests).
//
// Limits (review 2026-12-16): a duplicate is judged on booking data only
// (time, resources, holds, source, supersedes); a changed line or name under
// the same id is dropped as a duplicate, because edits are new superseding
// rows. Order-freedom holds within one batch: a reschedule that arrives in an
// earlier batch than the row it replaces is refused as missing_target for
// good. CreatedAt comes from the writer's clock, so a till with a clock set
// back wins the earlier clashes; the main till is the only writer today
// (ADR-0086), and the cloud ADR (card 01) must fix whose clock counts.

// Rejection reasons besides the conflict reasons of ConflictReason.
const (
	ReasonInvalid       = "invalid"
	ReasonIDReused      = "id_reused"      // same id, other booking data
	ReasonSuperseded    = "superseded"     // the row it replaces is already replaced
	ReasonMissingTarget = "missing_target" // the row it replaces is unknown
)

// Rejection is one refused booking with its reason.
type Rejection struct {
	ID     string `json:"id"`
	Reason string `json:"reason"`
}

// MergeState is what a merge builds on: the stored rows and every rejection
// decided before (a decision is final, which keeps a replay idempotent).
type MergeState struct {
	Rows    []Appointment `json:"rows"`
	Decided []Rejection   `json:"decided"`
}

// MergeResult is the new state plus what this call did.
type MergeResult struct {
	MergeState
	Written      []string    // ids written, in apply order
	Duplicates   []string    // ids already known with the same data, or already rejected
	Rejected     []Rejection // refused by this call
	DoubleBooked []string    // provider rows stored over a clash
}

// fingerprint is the booking data of a row (state excluded: it is not
// booking data), used for duplicate detection and as the last sort key.
func fingerprint(a Appointment) string {
	var b strings.Builder
	fmt.Fprintf(&b, "%s|%s|%s|%d|%d|%d|%t|%s|", a.ID, a.Source, a.ResourceID,
		a.Start.UnixNano(), a.End.UnixNano(), a.BufferMin, a.WalkIn, a.SupersedesID)
	for _, h := range a.Holds {
		fmt.Fprintf(&b, "%s/%s/%s/%d/%d;", h.ResourceID, h.Kind, h.Segment, h.Start.UnixNano(), h.End.UnixNano())
	}
	return b.String()
}

// Merge applies batch onto st. The input slices are not modified.
func Merge(st MergeState, batch []Appointment) MergeResult {
	res := MergeResult{MergeState: MergeState{
		Rows:    append([]Appointment(nil), st.Rows...),
		Decided: append([]Rejection(nil), st.Decided...),
	}}
	known := map[string]string{}
	supersededBy := map[string]string{}
	for _, r := range res.Rows {
		known[r.ID] = fingerprint(r)
		if r.SupersedesID != "" {
			supersededBy[r.SupersedesID] = r.ID
		}
	}
	decided := map[string]bool{}
	for _, d := range res.Decided {
		decided[d.ID] = true
	}
	in := append([]Appointment(nil), batch...)
	keys := make(map[int]string, len(in))
	for i := range in {
		keys[i] = fingerprint(in[i])
	}
	idx := make([]int, len(in))
	for i := range idx {
		idx[i] = i
	}
	sort.SliceStable(idx, func(i, j int) bool {
		a, b := in[idx[i]], in[idx[j]]
		if !a.CreatedAt.Equal(b.CreatedAt) {
			return a.CreatedAt.Before(b.CreatedAt)
		}
		if a.ID != b.ID {
			return a.ID < b.ID
		}
		return keys[idx[i]] < keys[idx[j]]
	})
	reject := func(id, reason string) {
		r := Rejection{ID: id, Reason: reason}
		res.Rejected = append(res.Rejected, r)
		res.Decided = append(res.Decided, r)
		decided[id] = true
	}
	for _, i := range idx {
		a, fp := in[i], keys[i]
		if f, ok := known[a.ID]; ok {
			if f == fp || decided[a.ID] {
				res.Duplicates = append(res.Duplicates, a.ID)
			} else {
				reject(a.ID, ReasonIDReused)
			}
			continue
		}
		if decided[a.ID] {
			res.Duplicates = append(res.Duplicates, a.ID)
			continue
		}
		if !validCandidate(a) {
			reject(a.ID, ReasonInvalid)
			continue
		}
		if t := a.SupersedesID; t != "" {
			if _, ok := known[t]; !ok {
				reject(a.ID, ReasonMissingTarget)
				continue
			}
			if supersededBy[t] != "" {
				reject(a.ID, ReasonSuperseded)
				continue
			}
		}
		if a.State.Holds() {
			ids, reasons := clashes(a, res.Rows)
			if len(ids) > 0 {
				if a.Source != "provider" {
					reject(a.ID, strings.Join(reasons, ","))
					continue
				}
				res.DoubleBooked = append(res.DoubleBooked, a.ID)
			}
		}
		res.Rows = append(res.Rows, a)
		res.Written = append(res.Written, a.ID)
		known[a.ID] = fp
		if a.SupersedesID != "" {
			supersededBy[a.SupersedesID] = a.ID
		}
	}
	return res
}
