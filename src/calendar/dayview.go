package calendar

import (
	"github.com/universaltill/ut-plugin-page-appointments/src/engine"
	"github.com/universaltill/ut-plugin-page-appointments/src/labels"
)

// actionable reports whether a booking still has something to do at the desk.
// A no-show stays actionable so a mistaken tap can be undone.
func actionable(s engine.State) bool {
	return s.Holds() || s == engine.NoShow
}

func (e *env) stateLabel(b Booking) string {
	s := e.stateWord(b.State)
	if b.WalkIn {
		s += " (" + e.t.s("appt.cal.tag.walkin") + ")"
	}
	if b.Source == "provider" {
		s += " (" + e.t.s("appt.cal.tag.provider") + ")"
	}
	if b.LateCancel {
		s += " (" + e.t.s("appt.cal.tag.late") + ")"
	}
	return s
}

// dayCal is the calendar's Day view on d (the Day list is gone, owner
// 2026-12-16); lead components (a result or error notice) come first.
func (e *env) dayCal(d engine.Date, lead ...Component) (*Document, error) {
	s := e.calFromParams(map[string]string{"date": isoDate(d)})
	s.mode = calDay
	return e.calDocument(s, lead...)
}

// stateWord names a state in the shop's label pack (clinic: "Waiting room"
// for checked in); a state the packs do not name keeps its own text, and a
// cancel by the person served names them with the pack's word.
func (e *env) stateWord(s engine.State) string { return stateIn(e.t, e.pack, s) }

// stateIn is stateWord for a pack and a translator (the replica has no env).
func stateIn(t tr, pack labels.Pack, s engine.State) string {
	if s == engine.CancelledByClient {
		return t.s("appt.cal.state.cancelled_by_person", t.s(pack.Key(labels.Person)))
	}
	for _, st := range labels.Statuses() {
		if string(st) == string(s) {
			return t.s(pack.StatusKey(st))
		}
	}
	return t.s("appt.cal.state." + string(s))
}
