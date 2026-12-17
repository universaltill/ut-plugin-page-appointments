package adapter

import (
	"time"

	"github.com/universaltill/ut-plugin-page-appointments/src/calendar"
	"github.com/universaltill/ut-plugin-page-appointments/src/store"
)

// Booking customers (owner 2026-12-16): the link table (migration 0008)
// holds core customer ids; names come from core on every read.

var _ calendar.CustomerLinker = (*Store)(nil)

// CustomersOn reports whether the till lets this plugin pick customers.
func (s *Store) CustomersOn() bool {
	if s.custOn == nil {
		on := false
		if s.Customers != nil {
			_, err := s.Customers(nil)
			on = err == nil
		}
		s.custOn = &on
	}
	return *s.custOn
}

// LinkCustomer links a booking row to a core customer (desk).
func (s *Store) LinkCustomer(appointmentID, customerRef, by string, until time.Time) error {
	return s.Repo.LinkCustomer(s.ctx(), store.CustomerLink{AppointmentID: appointmentID, CustomerRef: customerRef,
		Source: store.CustomerSourceDesk, LinkedBy: by, At: time.Now().UTC(), Until: until})
}

// ForgetCustomer drops every link to a customer core erased.
func (s *Store) ForgetCustomer(customerRef string) error {
	_, err := s.Repo.ForgetCustomer(s.ctx(), customerRef)
	return err
}

// withCustomers fills CustomerRef and CustomerName of each row. Names are
// best effort: a refused or failed name lookup leaves the id (the row then
// reads "Customer"), never an error that would hide the calendar.
func (s *Store) withCustomers(bs []calendar.Booking) error {
	if len(bs) == 0 {
		return nil
	}
	ids := make([]string, len(bs))
	for i, b := range bs {
		ids[i] = b.ID
	}
	links, err := s.Repo.CustomerLinks(s.ctx(), ids)
	if err != nil || len(links) == 0 {
		return err
	}
	refs := make([]string, 0, len(links))
	seen := map[string]bool{}
	for i := range bs {
		if ref, ok := links[bs[i].ID]; ok {
			bs[i].CustomerRef = ref
			if !seen[ref] {
				seen[ref] = true
				refs = append(refs, ref)
			}
		}
	}
	if s.Customers == nil {
		return nil
	}
	names, err := s.Customers(refs)
	if err != nil {
		return nil
	}
	for i := range bs {
		bs[i].CustomerName = names[bs[i].CustomerRef]
	}
	return nil
}

// linkInserted writes the customer link of a new row: the one the booking
// was made with, or, for a replacement row (a move or a new length), the
// replaced row's link, so the chain's newest row keeps its customer.
func (s *Store) linkInserted(ch calendar.Change) error {
	ref := ch.Insert.CustomerRef
	if ref == "" && ch.Superseded != "" {
		old, err := s.Repo.CustomerLinks(s.ctx(), []string{ch.Superseded})
		if err != nil {
			return err
		}
		ref = old[ch.Superseded]
	}
	if ref == "" {
		return nil
	}
	by := ""
	if n := len(ch.Events); n > 0 {
		by = ch.Events[n-1].ActorUserID
	}
	return s.LinkCustomer(ch.Insert.ID, ref, by, ch.Insert.End)
}
