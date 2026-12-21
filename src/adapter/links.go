package adapter

import (
	"errors"

	"github.com/universaltill/ut-plugin-page-appointments/src/calendar"
	"github.com/universaltill/ut-plugin-page-appointments/src/store"
)

var (
	_ calendar.StaffLinker = (*Store)(nil)
	_ calendar.CalPrefs    = (*Store)(nil)
)

// CalPref is a sign-in's last calendar choice (view and person).
func (s *Store) CalPref(userID string) (string, error) { return s.Repo.CalPref(s.ctx(), userID) }

// SaveCalPref remembers a sign-in's calendar choice.
func (s *Store) SaveCalPref(userID, value string) error {
	return s.Repo.SaveCalPref(s.ctx(), userID, value)
}

// StaffLinks lists the person <-> till sign-in links (migration 0007).
func (s *Store) StaffLinks() ([]calendar.StaffLink, error) {
	ls, err := s.Repo.StaffLinks(s.ctx())
	if err != nil {
		return nil, err
	}
	out := make([]calendar.StaffLink, len(ls))
	for i, l := range ls {
		out[i] = calendar.StaffLink{ResourceID: l.ResourceID, UserID: l.UserID, LinkedBy: l.LinkedBy, At: l.At}
	}
	return out, nil
}

// LinkStaff stores a link; a person or sign-in already linked is
// calendar.ErrLinked.
func (s *Store) LinkStaff(l calendar.StaffLink) error {
	err := s.Repo.LinkStaff(s.ctx(), store.StaffLink{ResourceID: l.ResourceID, UserID: l.UserID, LinkedBy: l.LinkedBy, At: l.At})
	if errors.Is(err, store.ErrLinked) {
		return calendar.ErrLinked
	}
	return err
}

// UnlinkStaff removes a person's link (the till user is never touched).
func (s *Store) UnlinkStaff(resourceID string) error {
	return s.Repo.UnlinkStaff(s.ctx(), resourceID)
}
