package adapter

import (
	"errors"
	"time"

	"github.com/universaltill/ut-plugin-page-appointments/src/calendar"
	"github.com/universaltill/ut-plugin-page-appointments/src/engine"
	"github.com/universaltill/ut-plugin-page-appointments/src/store"
)

// Engine v2 on the till (ut-docs#8341, #8342): protected blocks, appointment
// types and the waiting list, all on migration 0005.

var (
	_ calendar.SlotRuler  = (*Store)(nil)
	_ calendar.Waitlister = (*Store)(nil)
)

// ProtectedBlocks returns the blocks overlapping [from, to).
func (s *Store) ProtectedBlocks(from, to time.Time) ([]engine.ProtectedBlock, error) {
	return s.Repo.Blocks(s.ctx(), from, to)
}

// AppointmentTypes returns the active appointment types, by code.
func (s *Store) AppointmentTypes() ([]engine.AppointmentType, error) {
	recs, err := s.Repo.Types(s.ctx())
	if err != nil {
		return nil, err
	}
	var out []engine.AppointmentType
	for _, r := range recs {
		if r.Active {
			out = append(out, r.AppointmentType)
		}
	}
	return out, nil
}

// Waitlist lists the entries whose window has not ended at now.
func (s *Store) Waitlist(now time.Time) ([]engine.WaitEntry, error) {
	return s.Repo.Waitlist(s.ctx(), now)
}

// AddWait stores an entry (the repository assigns the id and the number).
func (s *Store) AddWait(e engine.WaitEntry) (engine.WaitEntry, error) {
	return s.Repo.AddWait(s.ctx(), e)
}

// RemoveWait deletes an entry and its offers.
func (s *Store) RemoveWait(id string) error { return s.Repo.RemoveWait(s.ctx(), id) }

// CloseWait marks an entry booked.
func (s *Store) CloseWait(id string) error { return s.Repo.CloseWait(s.ctx(), id) }

// Offers lists every offer.
func (s *Store) Offers() ([]engine.Offer, error) { return s.Repo.Offers(s.ctx()) }

// SaveOffers writes the engine's answer; a lost race is calendar.ErrGone (a
// state moved meanwhile) or engine.ErrSlotTaken (the store's unique indexes
// refused a second open or accepted offer for one freed time).
func (s *Store) SaveOffers(before, after []engine.Offer) error {
	err := s.Repo.SaveOffers(s.ctx(), before, after)
	switch {
	case errors.Is(err, store.ErrStale):
		return calendar.ErrGone
	case errors.Is(err, store.ErrOfferTaken):
		return engine.ErrSlotTaken
	}
	return err
}

// Freed lists the current cancelled bookings starting in [from, to).
func (s *Store) Freed(from, to time.Time) ([]calendar.Booking, error) {
	rows, err := s.Repo.Freed(s.ctx(), from, to)
	if err != nil {
		return nil, err
	}
	out := make([]calendar.Booking, len(rows))
	for i, b := range rows {
		out[i] = toCalendar(b)
	}
	return out, nil
}

// OfferTTLMin is how long an offer stays open (setting offer_ttl_min).
func (s *Store) OfferTTLMin() (int, error) {
	set, err := s.Repo.Settings(s.ctx())
	if err != nil {
		return 0, err
	}
	return set.OfferTTLMin, nil
}
