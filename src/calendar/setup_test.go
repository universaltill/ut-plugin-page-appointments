package calendar

import (
	"strings"
	"testing"
)

// Bug 1220: "New booking" said "Set up a staff member and a service first"
// whenever no staff member was bookable OR no service was active, so a shop
// with both set up was told to set up both when, say, the service's SKU had
// no active item in the till's catalogue. Each gap now has its own message,
// and nothing is said when booking is possible.
func TestNewBooking_SetupNoticeNamesTheRealGap_1220(t *testing.T) {
	now := jan14(t, 9, 5)
	cases := []struct {
		name    string
		edit    func(f *fakeStore)
		want    string
		notWant []string
	}{
		{"no staff", func(f *fakeStore) { f.staff = nil },
			"Add a staff member in the appointments settings first.", []string{"and a service"}},
		{"only provider staff", func(f *fakeStore) { f.staff = f.staff[2:] },
			"Add a staff member in the appointments settings first.", []string{"and a service"}},
		{"staff all inactive", func(f *fakeStore) { f.staff[0].Active, f.staff[1].Active = false, false },
			"Every staff member is set to inactive.", []string{"Set up a staff member"}},
		{"no services", func(f *fakeStore) { f.services = nil },
			"Add a service in the appointments settings first.", []string{"staff member"}},
		{"services all switched off", func(f *fakeStore) {
			for i := range f.services {
				f.services[i].Active = false
			}
		}, "Every service is set to inactive.", []string{"staff member"}},
		{"service SKU not in catalogue", func(f *fakeStore) {
			for i := range f.services {
				f.services[i].Active = false
			}
			f.services[0].NotInCatalogue = true
		}, "No service can be booked: the till's catalogue has no active item with SKU cut.", []string{"staff member"}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			f := newFake(t)
			c.edit(f)
			doc := run(t, newDeps(f), ask("new", now, manager, nil)).Document
			has(t, doc, c.want)
			for _, bad := range c.notWant {
				if strings.Contains(text(doc), bad) {
					t.Errorf("notice also says %q:\n%s", bad, text(doc))
				}
			}
		})
	}
	t.Run("all set up", func(t *testing.T) {
		doc := run(t, newDeps(newFake(t)), ask("new", now, manager, nil)).Document
		for _, bad := range []string{"Set up a staff member", "appointments settings first", "set to inactive", "No service can be booked"} {
			if strings.Contains(text(doc), bad) {
				t.Fatalf("setup notice shown with staff and services in place: %q", bad)
			}
		}
		if fieldNames(doc) == nil {
			t.Fatal("no booking form")
		}
	})
}

// The day view's empty state says only what is missing: staff.
func TestDayView_NoStaffEmptyStateNamesStaffOnly_1220(t *testing.T) {
	f := newFake(t)
	f.staff = nil
	doc := run(t, newDeps(f), ask("", jan14(t, 9, 5), manager, nil)).Document
	has(t, doc, "Add a staff member in the appointments settings first.")
	if strings.Contains(text(doc), "and a service") {
		t.Fatalf("empty state also asks for a service:\n%s", text(doc))
	}
}
