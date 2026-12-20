package adapter

import "github.com/universaltill/ut-plugin-page-appointments/src/calendar"

var (
	_ calendar.ShopCurrency = (*Store)(nil)
	_ calendar.TillFocus    = (*Store)(nil)
)

// ShopCurrency is the currency the booked prices are in (setting currency).
func (s *Store) ShopCurrency() (string, error) {
	set, err := s.Repo.Settings(s.ctx())
	return set.Currency, err
}

// TillFocus is the visit a sign-in sent to the sale (Go to sale).
func (s *Store) TillFocus(userID string) (string, error) { return s.Repo.TillFocus(s.ctx(), userID) }

// SaveTillFocus remembers or clears it.
func (s *Store) SaveTillFocus(userID, appointmentID string) error {
	return s.Repo.SaveTillFocus(s.ctx(), userID, appointmentID)
}
