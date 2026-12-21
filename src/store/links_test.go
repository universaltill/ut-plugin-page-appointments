package store_test

import (
	"errors"
	"testing"

	"github.com/universaltill/ut-plugin-page-appointments/src/store"
)

// Staff links (booking calendar 2026-12-17): a till sign-in is linked to one
// bookable person, and a person to one sign-in. Linking is optional; an
// unlink removes the link only.
func TestStaffLinks_LinkListUnlink(t *testing.T) {
	forEachBackend(t, func(t *testing.T, e *env) {
		if ls, err := e.repo.StaffLinks(ctx); err != nil || len(ls) != 0 {
			t.Fatalf("fresh: %+v %v", ls, err)
		}
		if err := e.repo.LinkStaff(ctx, store.StaffLink{ResourceID: "p-alex", UserID: "u-1", LinkedBy: "u-mgr", At: at(14, 9, 0)}); err != nil {
			t.Fatal(err)
		}
		if err := e.repo.LinkStaff(ctx, store.StaffLink{ResourceID: "p-jo", UserID: "u-2", LinkedBy: "u-mgr", At: at(14, 9, 5)}); err != nil {
			t.Fatal(err)
		}
		ls, err := e.repo.StaffLinks(ctx)
		if err != nil || len(ls) != 2 || ls[0].ResourceID != "p-alex" || ls[0].UserID != "u-1" || ls[0].LinkedBy != "u-mgr" || !ls[0].At.Equal(at(14, 9, 0)) {
			t.Fatalf("%+v %v", ls, err)
		}
		// one sign-in, one person: a second link of either side is refused
		if err := e.repo.LinkStaff(ctx, store.StaffLink{ResourceID: "p-sam", UserID: "u-1", At: at(14, 9, 9)}); !errors.Is(err, store.ErrLinked) {
			t.Fatalf("user linked twice: %v", err)
		}
		if err := e.repo.LinkStaff(ctx, store.StaffLink{ResourceID: "p-alex", UserID: "u-3", At: at(14, 9, 9)}); !errors.Is(err, store.ErrLinked) {
			t.Fatalf("person linked twice: %v", err)
		}
		if err := e.repo.UnlinkStaff(ctx, "p-alex"); err != nil {
			t.Fatal(err)
		}
		ls, _ = e.repo.StaffLinks(ctx)
		if len(ls) != 1 || ls[0].ResourceID != "p-jo" {
			t.Fatalf("after unlink: %+v", ls)
		}
		// after the unlink the sign-in can be linked to someone else
		if err := e.repo.LinkStaff(ctx, store.StaffLink{ResourceID: "p-sam", UserID: "u-1", At: at(14, 9, 9)}); err != nil {
			t.Fatal(err)
		}
		if err := e.repo.LinkStaff(ctx, store.StaffLink{ResourceID: "", UserID: "u-9", At: at(14, 9, 9)}); !errors.Is(err, store.ErrInvalidInput) {
			t.Fatalf("empty resource: %v", err)
		}
	})
}
