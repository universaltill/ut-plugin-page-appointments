package adapter_test

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/universaltill/ut-plugin-page-appointments/src/adapter"
	"github.com/universaltill/ut-plugin-page-appointments/src/store"
)

// Booking customers through the real repository (owner 2026-12-16): a
// booking saved with a customer is linked from the start, the calendar shows
// core's first name, a move keeps the link, and "Erase the name" or core's
// erasure removes it.
func TestCustomers_BookShowMoveErase(t *testing.T) {
	r := newRig(t)
	asked := 0
	r.st.Customers = func(ids []string) (map[string]string, error) {
		asked++
		out := map[string]string{}
		for _, id := range ids {
			if id == "c-ravi" {
				out[id] = "Ravi"
			}
		}
		return out, nil
	}
	start := time.Date(2026, 1, 14, 10, 0, 0, 0, time.UTC)
	doc := r.doc(r.ask("create", mgr, map[string]any{"staff": "st1", "service": "cut", "date": "2026-01-14", "customer": "c-ravi", "time": start.Format(time.RFC3339)}))
	if !strings.Contains(doc, "Booked Ravi") {
		t.Fatalf("booked message: %s", doc)
	}
	rows, _ := r.repo.Current(context.Background(), start.Add(-time.Hour), start.Add(time.Hour), "st1")
	if len(rows) != 1 || rows[0].FirstName != "" {
		t.Fatalf("rows = %+v, want one row with no name of its own", rows)
	}
	b, ok, err := r.st.Booking(rows[0].ID)
	if err != nil || !ok || b.CustomerRef != "c-ravi" || b.CustomerName != "Ravi" {
		t.Fatalf("booking = %+v %v %v", b, ok, err)
	}
	// a move keeps the customer on the new row
	newStart := time.Date(2026, 1, 14, 12, 0, 0, 0, time.UTC)
	r.ask("domove_"+tok(b.ID), mgr, map[string]any{"staff": "st1", "date": "2026-01-14", "time": newStart.Format(time.RFC3339)})
	cur, _ := r.repo.Current(context.Background(), newStart.Add(-time.Hour), newStart.Add(time.Hour), "")
	if len(cur) != 1 || cur[0].ID == b.ID {
		t.Fatalf("after move: %+v", cur)
	}
	moved, _, _ := r.st.Booking(cur[0].ID)
	if moved.CustomerRef != "c-ravi" {
		t.Fatalf("moved row lost its customer: %+v", moved)
	}
	// core erased the customer: the link goes, the booking stays
	if err := r.st.ForgetCustomer("c-ravi"); err != nil {
		t.Fatal(err)
	}
	after, ok, _ := r.st.Booking(cur[0].ID)
	if !ok || after.CustomerRef != "" || after.FirstName != "" {
		t.Fatalf("after erasure: %+v", after)
	}
	// the grant probe: CustomersOn asks core with no ids (one Store per event)
	fresh := &adapter.Store{Repo: r.repo, Customers: func(ids []string) (map[string]string, error) {
		if ids != nil {
			t.Errorf("the probe sends no ids: %v", ids)
		}
		return nil, errors.New("denied")
	}}
	if fresh.CustomersOn() {
		t.Fatal("a refused probe must read as no grant")
	}
	_ = store.CustomerSourceDesk
}
