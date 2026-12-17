package adapter_test

import (
	"errors"
	"strings"
	"testing"

	"github.com/universaltill/ut-plugin-page-appointments/src/adapter"
	"github.com/universaltill/ut-plugin-page-appointments/src/calendar"
)

var _ calendar.StaffLinker = (*adapter.Store)(nil)

// Staff links through the repository: a manager links a person to a till
// sign-in; that sign-in then sees only that person's bookings; one to one;
// an unlink takes the calendar back, never the till user.
func TestStaffLinksThroughTheRepository(t *testing.T) {
	r := newRig(t)
	mgr := &calendar.Operator{UserID: "u-m", Role: "manager"}
	cash := &calendar.Operator{UserID: "u-c", Role: "cashier"}
	r.d.Users = func() ([]calendar.TillUser, error) {
		return []calendar.TillUser{{ID: "u-c", Name: "Casey", Active: true}, {ID: "u-d", Name: "Dana", Active: true}}, nil
	}
	if got := r.doc(r.ask("link", mgr, map[string]any{"person": "st1", "user": "u-c"})); !strings.Contains(got, "ST1 is linked to Casey.") {
		t.Fatalf("link: %s", got)
	}
	if err := r.st.LinkStaff(calendar.StaffLink{ResourceID: "st2", UserID: "u-c"}); !errors.Is(err, calendar.ErrLinked) {
		t.Fatalf("second link of one sign-in: %v", err)
	}
	if err := r.st.LinkStaff(calendar.StaffLink{ResourceID: "st1", UserID: "u-d"}); !errors.Is(err, calendar.ErrLinked) {
		t.Fatalf("second link of one person: %v", err)
	}
	ls, err := r.st.StaffLinks()
	if err != nil || len(ls) != 1 || ls[0].LinkedBy != "u-m" {
		t.Fatalf("%+v %v", ls, err)
	}
	r.ask("unlink_st1", mgr, nil)
	if got := r.doc(r.ask("cal_d_20260114_me", cash, nil)); !strings.Contains(got, "appt.cal.my.not_linked") {
		t.Fatalf("after unlink: %s", got)
	}
}
