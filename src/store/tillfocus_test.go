package store_test

import (
	"errors"
	"testing"

	"github.com/universaltill/ut-plugin-page-appointments/src/store"
)

// Go to sale (owner 2026-12-16): the visit a sign-in sent to the sale is kept
// per sign-in until the till popup reads and clears it.
func TestTillFocus_SaveReadClear(t *testing.T) {
	forEachBackend(t, func(t *testing.T, e *env) {
		if v, err := e.repo.TillFocus(ctx, "u-1"); err != nil || v != "" {
			t.Fatalf("fresh %q %v", v, err)
		}
		if err := e.repo.SaveTillFocus(ctx, "u-1", "appt-9"); err != nil {
			t.Fatal(err)
		}
		if err := e.repo.SaveTillFocus(ctx, "u-2", "appt-7"); err != nil {
			t.Fatal(err)
		}
		if v, _ := e.repo.TillFocus(ctx, "u-1"); v != "appt-9" {
			t.Fatalf("u-1 %q", v)
		}
		if err := e.repo.SaveTillFocus(ctx, "u-1", ""); err != nil {
			t.Fatal(err)
		}
		if v, _ := e.repo.TillFocus(ctx, "u-1"); v != "" {
			t.Fatalf("cleared %q", v)
		}
		if v, _ := e.repo.TillFocus(ctx, "u-2"); v != "appt-7" {
			t.Fatalf("u-2 %q", v)
		}
		for _, bad := range [][2]string{{"", "a"}, {string(make([]byte, 65)), "a"}, {"u", string(make([]byte, 65))}} {
			if err := e.repo.SaveTillFocus(ctx, bad[0], bad[1]); !errors.Is(err, store.ErrInvalidInput) {
				t.Errorf("%q: %v", bad, err)
			}
		}
	})
}
