package calendar

import (
	"time"

	"github.com/universaltill/ut-plugin-page-appointments/src/engine"
)

// SlotRuler is implemented by a Store that keeps protected blocks and
// appointment types (ut-docs#8342; adapter.Store on migration 0005). A Store
// without it shows neither. AppointmentTypes lists the active types only.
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
