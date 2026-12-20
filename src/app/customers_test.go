//go:build !wasip1

package app_test

import (
	"context"
	"testing"
	"time"

	"github.com/universaltill/ut-plugin-page-appointments/src/store"
)

// core's customer.erased (owner 2026-12-16): every booking linked to the
// erased customer loses the link; other links stay; a malformed id is
// ignored.
func TestCustomerErased_DropsTheLinksOnly(t *testing.T) {
	r := newRig(t)
	repo := store.New(r.db, nil, nil, "main")
	ctx := context.Background()
	until := time.Now().Add(time.Hour)
	for id, ref := range map[string]string{"a1": "c-ravi", "a2": "c-ravi", "a3": "c-tom"} {
		if err := repo.LinkCustomer(ctx, store.CustomerLink{AppointmentID: id, CustomerRef: ref, Source: "desk", At: time.Now(), Until: until}); err != nil {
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
}
