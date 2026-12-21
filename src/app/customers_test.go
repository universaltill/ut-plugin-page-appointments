//go:build !wasip1

package app_test

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/universaltill/ut-plugin-page-appointments/src/engine"
	"github.com/universaltill/ut-plugin-page-appointments/src/money"
	"github.com/universaltill/ut-plugin-page-appointments/src/store"
)

// core's customer.erased (owner 2026-12-16; review 2026-12-20 S13, owner
// decision): every booking linked to the erased customer loses the link AND
// the first name on every row of its chain, and that customer's waiting-list
// rows lose their first name and ref; other customers' rows stay; a
// malformed id is ignored.
func TestCustomerErased_BlanksNamesAndDropsLinks(t *testing.T) {
	r := newRig(t)
	seedShop(t, r)
	repo := store.New(r.db, fixedNow{r.now}, func() string { r.n++; return fmt.Sprintf("x-%d", r.n) }, "main")
	ctx := context.Background()
	until := r.now.Add(time.Hour)
	for i, c := range []struct{ id, name, ref string }{{"a1", "Ravi", "c-ravi"}, {"a2", "Ravi", "c-ravi"}, {"a3", "Tom", "c-tom"}} {
		start := r.now.Add(time.Duration(i+1) * time.Hour)
		if _, err := repo.Create(ctx, store.NewBooking{FirstName: c.name, ActorUserID: "u1", Appointment: engine.Appointment{
			ID: c.id, ResourceID: "st1", Start: start, End: start.Add(30 * time.Minute),
			Lines: []engine.Line{{SKU: "cut", Name: "Cut", Qty: 1, Amount: money.FromMinor(2500), DurationMin: 30}}}}); err != nil {
			t.Fatal(err)
		}
		if err := repo.LinkCustomer(ctx, store.CustomerLink{AppointmentID: c.id, CustomerRef: c.ref, Source: "desk", At: r.now, Until: until}); err != nil {
			t.Fatal(err)
		}
	}
	for _, w := range []engine.WaitEntry{{FirstName: "Ravi", PersonRef: "c-ravi"}, {FirstName: "Tom", PersonRef: "c-tom"}} {
		w.DurationMin, w.From, w.To = 30, r.now, r.now.Add(48*time.Hour)
		if _, err := repo.AddWait(ctx, w); err != nil {
			t.Fatal(err)
		}
	}
	if out := r.send(t, "customer.erased", map[string]any{"customer_id": "c-ravi"}); out != "" {
		t.Fatalf("answered %q", out)
	}
	r.send(t, "customer.erased", map[string]any{"customer_id": "x' OR 1=1"})
	got, err := repo.CustomerLinks(ctx, []string{"a1", "a2", "a3"})
	if err != nil || len(got) != 1 || got["a3"] != "c-tom" {
		t.Fatalf("links after erasure = %v %v", got, err)
	}
	for id, want := range map[string]string{"a1": "", "a2": "", "a3": "Tom"} {
		b, err := repo.Get(ctx, id)
		if err != nil || b.FirstName != want {
			t.Errorf("%s first name after erasure = %q (%v), want %q", id, b.FirstName, err, want)
		}
	}
	ws, err := repo.Waitlist(ctx, r.now)
	if err != nil || len(ws) != 2 {
		t.Fatalf("waitlist = %v %v", ws, err)
	}
	for _, w := range ws {
		if w.FirstName == "Ravi" || w.PersonRef == "c-ravi" {
			t.Errorf("waitlist row keeps the erased customer: %+v", w)
		}
	}
	if !strings.Contains(fmt.Sprint(ws), "Tom") {
		t.Errorf("another customer's waitlist row was blanked: %+v", ws)
	}
	if strings.Contains(fmt.Sprint(r.db.Dump()), "Ravi") {
		t.Errorf("the plugin database still holds the erased first name")
	}
}
