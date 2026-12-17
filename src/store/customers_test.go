package store_test

import (
	"errors"
	"testing"

	"github.com/universaltill/ut-plugin-page-appointments/src/store"
)

// Customer links (owner 2026-12-16): a booking row names a core customer id;
// a move copies it, erasure in core and retention delete it.
func TestCustomerLinks_LinkReplaceForgetPurge(t *testing.T) {
	forEachBackend(t, func(t *testing.T, e *env) {
		l := store.CustomerLink{AppointmentID: "a1", CustomerRef: "c-ravi", Source: store.CustomerSourceDesk, LinkedBy: "u1", At: at(14, 9, 0), Until: at(14, 11, 0)}
		if err := e.repo.LinkCustomer(ctx, l); err != nil {
			t.Fatal(err)
		}
		l2 := l
		l2.AppointmentID, l2.Until = "a2", at(20, 11, 0)
		if err := e.repo.LinkCustomer(ctx, l2); err != nil {
			t.Fatal(err)
		}
		got, err := e.repo.CustomerLinks(ctx, []string{"a1", "a2", "a3"})
		if err != nil || len(got) != 2 || got["a1"] != "c-ravi" {
			t.Fatalf("links = %v %v", got, err)
		}
		// replace: a booking has one customer
		l.CustomerRef = "c-tom"
		if err := e.repo.LinkCustomer(ctx, l); err != nil {
			t.Fatal(err)
		}
		if got, _ = e.repo.CustomerLinks(ctx, []string{"a1"}); got["a1"] != "c-tom" {
			t.Fatalf("replaced = %v", got)
		}
		// erased in core: every link to that customer goes, others stay
		if n, err := e.repo.ForgetCustomer(ctx, "c-ravi"); err != nil || n != 1 {
			t.Fatalf("forget = %d %v", n, err)
		}
		if got, _ = e.repo.CustomerLinks(ctx, []string{"a1", "a2"}); len(got) != 1 || got["a1"] != "c-tom" {
			t.Fatalf("after forget = %v", got)
		}
		// retention: links of visits that ended before the cutoff go
		if _, err := e.repo.PurgeCustomerLinks(ctx, at(15, 0, 0)); err != nil {
			t.Fatal(err)
		}
		if got, _ = e.repo.CustomerLinks(ctx, []string{"a1"}); len(got) != 0 {
			t.Fatalf("after purge = %v", got)
		}
		for _, bad := range []store.CustomerLink{
			{AppointmentID: "a9", CustomerRef: "x' OR 1=1", Source: "desk"},
			{AppointmentID: "a9", CustomerRef: "c-1", Source: "web"},
			{AppointmentID: "", CustomerRef: "c-1", Source: "desk"},
		} {
			if err := e.repo.LinkCustomer(ctx, bad); !errors.Is(err, store.ErrInvalidInput) {
				t.Errorf("%+v: %v, want invalid", bad, err)
			}
		}
		if _, err := e.repo.ForgetCustomer(ctx, "bad ref"); !errors.Is(err, store.ErrInvalidInput) {
			t.Errorf("forget bad ref: %v", err)
		}
	})
}

// "Erase the name" removes the booking's customer link (the customer stays
// in core) even when the booking holds no name of its own.
func TestCustomerLinks_EraseRemovesLink(t *testing.T) {
	forEachBackend(t, func(t *testing.T, e *env) {
		b := mustCreate(t, e, "p-alex", at(14, 10, 0), "")
		if err := e.repo.LinkCustomer(ctx, store.CustomerLink{AppointmentID: b.ID, CustomerRef: "c-ravi", Source: "desk", At: at(14, 9, 0), Until: b.End}); err != nil {
			t.Fatal(err)
		}
		n, err := e.repo.Erase(ctx, b.ID, "u-mgr")
		if err != nil || n == 0 {
			t.Fatalf("erase = %d %v, want the link counted", n, err)
		}
		if got, _ := e.repo.CustomerLinks(ctx, []string{b.ID}); len(got) != 0 {
			t.Fatalf("link survived erase: %v", got)
		}
	})
}
