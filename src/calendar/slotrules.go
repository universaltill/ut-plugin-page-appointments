package calendar

import (
	"time"

	"github.com/universaltill/ut-plugin-page-appointments/src/engine"
)

// SlotRuler is implemented by a Store that keeps protected blocks and
// appointment types (ut-docs#8342). A Store without it shows neither: the
// 0.4 store has no table for them yet (appointment-v2 and migration 0004,
// ut-docs#8354).
type SlotRuler interface {
	// ProtectedBlocks returns the blocks that overlap [from, to).
	ProtectedBlocks(from, to time.Time) ([]engine.ProtectedBlock, error)
	AppointmentTypes() ([]engine.AppointmentType, error)
}

func (e *env) protectedBlocks(from, to time.Time) ([]engine.ProtectedBlock, error) {
	r, ok := e.deps.Store.(SlotRuler)
	if !ok {
		return nil, nil
	}
	return r.ProtectedBlocks(from, to)
}

// typeLabel is a built-in type's English text, the shop's own name for its
// own type, or the code.
func (e *env) typeLabel(code string) string {
	switch code {
	case "new", "repeat", "emergency":
		return e.t.s("appt.cal.type." + code)
	}
	if r, ok := e.deps.Store.(SlotRuler); ok {
		if ts, err := r.AppointmentTypes(); err == nil {
			for _, t := range ts {
				if t.Code == code && t.Name != "" {
					return t.Name
				}
			}
		}
	}
	return code
}

func unlockAt(b engine.ProtectedBlock) time.Time {
	u := b.UnlockBeforeMin
	if u <= 0 {
		u = engine.DefaultUnlockBeforeMin
	}
	return b.Start.Add(-time.Duration(u) * time.Minute)
}

// blockText says what a block keeps and until when, or that it is open now.
func (e *env) blockText(b engine.ProtectedBlock) string {
	span := e.hm(b.Start) + "-" + e.hm(b.End)
	at := unlockAt(b)
	if !e.now.Before(at) {
		return e.t.s("appt.cal.protected_open", span, e.typeLabel(b.Type))
	}
	return e.t.s("appt.cal.protected_block", span, e.typeLabel(b.Type), e.dateLabel(e.date(at))+" "+e.hm(at))
}

// slotMarks returns, per slot start, the label of the still-locked block the
// slot runs into on that resource. Staff see the time, marked; the online
// page (cloud, later) never shows it (engine.VisitAvailability).
func (e *env) slotMarks(resourceID string, slots []engine.Slot) map[time.Time]string {
	if len(slots) == 0 {
		return nil
	}
	blocks, err := e.protectedBlocks(slots[0].Start, slots[len(slots)-1].End)
	if err != nil || len(blocks) == 0 {
		return nil
	}
	out := map[time.Time]string{}
	for _, s := range slots {
		for _, b := range blocks {
			if b.ResourceID == resourceID && e.now.Before(unlockAt(b)) && s.Start.Before(b.End) && b.Start.Before(s.End) {
				out[s.Start] = e.t.s("appt.cal.slot_protected", e.typeLabel(b.Type))
				break
			}
		}
	}
	return out
}
