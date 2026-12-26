package store

import (
	"context"
	"encoding/json"
	"slices"
	"time"

	"github.com/universaltill/ut-plugin-page-appointments/src/engine"
)

// Two visits at one time (review round 3 of ut-docs#8351, B3-M2). A visit
// stored beside another one carries a conflict_override event naming the
// other's row. An override event naming no row clears it: the overlap ended
// (the other visit went back to its time). The events stay as they are: the
// record of what happened is never rewritten.

// OverlapOnlineTaken is the reason recorded on a visit the cloud confirmed
// while its time was taken: a fixed English text kept in the record, never
// shown as it is (the calendar shows appt.cal.overlap.online_taken, review
// round 4, B4-L2). OverlapCleared is the reason of the event that clears it.
const (
	OverlapOnlineTaken = "Confirmed online while this time was taken"
	OverlapCleared     = "No longer two visits at this time: the other visit went back to its time"
)

// lastOverride is the latest conflict_override event of a row.
func (r *Repository) lastOverride(ctx context.Context, id string) (engine.Event, bool, error) {
	evs, err := r.Events(ctx, id)
	if err != nil {
		return engine.Event{}, false, err
	}
	for i := len(evs) - 1; i >= 0; i-- {
		if evs[i].Kind == engine.KindConflictOverride {
			return evs[i], true, nil
		}
	}
	return engine.Event{}, false, nil
}

// liveAround are the current rows that hold time and meet [from, to).
func (r *Repository) liveAround(ctx context.Context, from, to time.Time) ([]Booking, error) {
	rows, err := r.listCurrent(ctx, from, to, "")
	if err != nil {
		return nil, err
	}
	out := rows[:0]
	for _, b := range rows {
		if b.State.Holds() && b.Start.Before(to) && from.Before(b.End) {
			out = append(out, b)
		}
	}
	return out, nil
}

// OverlapReason is why the current row id shares its time with another live
// visit: the reason of its own override while a row it names is still there,
// else the reason of another row's override that names it. "" = none.
func (r *Repository) OverlapReason(ctx context.Context, id string) (string, error) {
	b, err := r.get(ctx, id)
	if err != nil {
		return "", err
	}
	if cur, err := r.isCurrent(ctx, id); err != nil || !cur || !b.State.Holds() {
		return "", err
	}
	around, err := r.liveAround(ctx, b.Start, b.End)
	if err != nil {
		return "", err
	}
	reasons, err := r.OverlapReasons(ctx, around)
	return reasons[id], err
}

// OverlapReasons is OverlapReason for every row of a view, keyed by row id;
// a row without a reason is absent. rows are the view's current rows in the
// order Current lists them (by start). Only live rows that share staff or a
// room at the same time are looked at: an override names no other. Their
// overrides are read in ONE host call, whatever the number of rows, and in
// none when no two rows share anything (review round 5, H1: some calls for
// each visit passed the host's deadline on an ordinary day).
func (r *Repository) OverlapReasons(ctx context.Context, rows []Booking) (map[string]string, error) {
	beside := map[string][]string{} // row id -> the rows it shares with, in order
	for i, a := range rows {
		if !a.State.Holds() {
			continue
		}
		for _, b := range rows[i+1:] {
			if !b.Start.Before(a.End) {
				break // by start: no later row meets a
			}
			if b.State.Holds() && a.Start.Before(b.End) && engine.Overlap(a.Appointment, b.Appointment) {
				beside[a.ID] = append(beside[a.ID], b.ID)
				beside[b.ID] = append(beside[b.ID], a.ID)
			}
		}
	}
	if len(beside) == 0 {
		return nil, nil
	}
	ids := make([]string, 0, len(beside))
	for id := range beside {
		ids = append(ids, id)
	}
	slices.Sort(ids)
	raw, err := json.Marshal(ids)
	if err != nil {
		return nil, err
	}
	found, err := query(ctx, r.db, SQLListOverridesFor, string(raw))
	if err != nil {
		return nil, err
	}
	last := make(map[string]engine.Event, len(found))
	for _, w := range found { // in insert order: the last one of a row stays
		e := engine.Event{Reason: w.str("reason")}
		_ = json.Unmarshal([]byte(w.str("conflicting_ids")), &e.ConflictingIDs)
		last[w.str("appointment_id")] = e
	}
	out := map[string]string{}
	for id, others := range beside {
		if e := last[id]; slices.ContainsFunc(others, func(o string) bool { return slices.Contains(e.ConflictingIDs, o) }) {
			out[id] = e.Reason
			continue
		}
		for _, o := range others {
			if e := last[o]; slices.Contains(e.ConflictingIDs, id) {
				out[id] = e.Reason
				break
			}
		}
	}
	return out, nil
}

// ClearOverlaps writes the clearing override event on every live row whose
// override named gone (a row superseded by a move back) and that now meets no
// row it named. from/to is where gone was.
func (r *Repository) ClearOverlaps(ctx context.Context, gone string, from, to time.Time, actor, reason string, now time.Time, ids engine.IDGen) error {
	around, err := r.liveAround(ctx, from, to)
	if err != nil {
		return err
	}
	for _, o := range around {
		e, ok, err := r.lastOverride(ctx, o.ID)
		if err != nil {
			return err
		}
		if !ok || !slices.Contains(e.ConflictingIDs, gone) {
			continue
		}
		near, err := r.liveAround(ctx, o.Start, o.End)
		if err != nil {
			return err
		}
		if slices.ContainsFunc(near, func(n Booking) bool { return n.ID != o.ID && slices.Contains(e.ConflictingIDs, n.ID) }) {
			continue // still beside a visit it names
		}
		r.mu.Lock()
		err = r.insertEvent(ctx, engine.Event{ID: ids(), AppointmentID: o.ID, ActorUserID: actor, At: now,
			Kind: engine.KindConflictOverride, FromState: o.State, ToState: o.State, Reason: reason})
		r.mu.Unlock()
		if err != nil {
			return err
		}
	}
	return nil
}
