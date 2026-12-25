package store

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/universaltill/ut-plugin-page-appointments/src/lazyre"
)

// Customer links (migration 0008, owner 2026-12-16). A booking row may name
// one of the till's customers by core's opaque id; the plugin never keeps a
// customer's name, phone, email or notes. The same customer can be linked to
// many bookings; a booking has at most one customer.

// Link sources: who linked it. Only desk links exist today; my. staff
// bookings and online guest matching are later phases (legal gate).
const (
	CustomerSourceDesk   = "desk"
	CustomerSourceMy     = "my"
	CustomerSourceOnline = "online"
)

// MaxCustomerLinkIDs bounds one lookup (a day or week of the calendar).
const MaxCustomerLinkIDs = 1000

var customerRefRE = lazyre.New(`^[A-Za-z0-9-]{1,64}$`)

// ValidCustomerRef reports whether s has the shape of core's customer id.
func ValidCustomerRef(s string) bool { return customerRefRE.Get().MatchString(s) }

// CustomerLink is one booking row's customer.
type CustomerLink struct {
	AppointmentID string
	CustomerRef   string
	Source        string
	LinkedBy      string
	At            time.Time
	// Until is the visit's end: the retention purge drops the link with the
	// booking's name.
	Until time.Time
}

// LinkCustomer stores (or replaces) the customer of a booking row.
func (r *Repository) LinkCustomer(ctx context.Context, l CustomerLink) error {
	switch {
	case l.AppointmentID == "" || len(l.AppointmentID) > 128, !ValidCustomerRef(l.CustomerRef):
		return ErrInvalidInput
	case l.Source != CustomerSourceDesk && l.Source != CustomerSourceMy && l.Source != CustomerSourceOnline:
		return ErrInvalidInput
	}
	_, err := r.db.Exec(ctx, SQLUpsertCustomerLink, l.AppointmentID, l.CustomerRef, l.Source, l.LinkedBy, l.At.Unix(), l.Until.Unix())
	return err
}

// CustomerLinks returns the customer id of each linked row among ids.
func (r *Repository) CustomerLinks(ctx context.Context, ids []string) (map[string]string, error) {
	out := map[string]string{}
	if len(ids) == 0 {
		return out, nil
	}
	if len(ids) > MaxCustomerLinkIDs {
		ids = ids[:MaxCustomerLinkIDs]
	}
	raw, err := json.Marshal(ids)
	if err != nil {
		return nil, err
	}
	rows, err := query(ctx, r.db, SQLCustomerLinksFor, string(raw))
	if err != nil {
		return nil, err
	}
	for _, w := range rows {
		out[w.str("appointment_id")] = w.str("customer_ref")
	}
	return out, nil
}

// UnlinkCustomer removes a row's link (the customer stays in core).
func (r *Repository) UnlinkCustomer(ctx context.Context, appointmentID string) error {
	_, err := r.db.Exec(ctx, SQLDeleteCustomerLink, appointmentID)
	return err
}

// ForgetCustomer handles a customer core erased (customer.erased; review
// 2026-12-20 S13, owner decision): the first name on every row of each
// linked booking's chain is blanked (a purge event with reason erasure, no
// actor), then that customer's waiting-list rows lose the first name and the
// ref, then the links go. Names first, links last: a crash in between leaves
// the links, so the host's retry finds the rest. The bookings stay,
// anonymous. It returns the number of links removed.
func (r *Repository) ForgetCustomer(ctx context.Context, customerRef string) (int64, error) {
	if !ValidCustomerRef(customerRef) {
		return 0, ErrInvalidInput
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	after := ""
	for {
		rows, err := query(ctx, r.db, SQLCustomerLinkIDsOf, customerRef, after, r.page())
		if err != nil {
			return 0, err
		}
		for _, w := range rows {
			after = w.str("appointment_id")
			head, all, err := r.chainOf(ctx, after)
			if errors.Is(err, ErrNotFound) {
				continue // a link whose booking is gone: only the link goes
			}
			if err != nil {
				return 0, err
			}
			if _, err := r.blank(ctx, head.id, namedIDs(all), head.state, "", ReasonErasure); err != nil {
				return 0, err
			}
		}
		if len(rows) < r.page() {
			break
		}
	}
	if _, err := r.db.Exec(ctx, SQLForgetWaitPerson, customerRef); err != nil {
		return 0, err
	}
	return r.db.Exec(ctx, SQLDeleteCustomerLinksOf, customerRef)
}

// PurgeCustomerLinks drops the links of visits that ended before cutoff (the
// retention rule the names follow).
func (r *Repository) PurgeCustomerLinks(ctx context.Context, cutoff time.Time) (int64, error) {
	return r.db.Exec(ctx, SQLPurgeCustomerLinks, cutoff.Unix())
}
