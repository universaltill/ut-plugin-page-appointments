package engine

import (
	"errors"
	"testing"
	"time"
)

// Mark as paid already (owner 2026-12-16): a manager closes a visit that was
// paid at the till before, when sale.completed never arrived (lost, switch
// off, a replica till). The visit is completed with NO sale ref, and its event
// says so (ReasonMarkedPaid) with who and when.
func TestTransitions_MarkedPaidByManager(t *testing.T) {
	start := jan14(t, 10, 0)
	now := start.Add(40 * time.Minute)
	for _, from := range []State{Booked, Confirmed, CheckedIn, InService} {
		a := appt("a1", "r1", from, start, 30, 0)
		got, ev, err := Transition(a, TransitionInput{To: Completed, MarkedPaid: true, ByManager: true, ActorUserID: "u-boss", Now: now}, DefaultPolicy(), counterIDs("ev"))
		if err != nil {
			t.Fatalf("%s: %v", from, err)
		}
		if got.State != Completed || got.SaleRef != "" {
			t.Fatalf("%s: state %s sale %q", from, got.State, got.SaleRef)
		}
		if ev.Reason != ReasonMarkedPaid || ev.ActorUserID != "u-boss" || !ev.At.Equal(now) || ev.FromState != from || ev.ToState != Completed || ev.Kind != KindStateChange {
			t.Fatalf("%s: event %+v", from, ev)
		}
	}
	a := appt("a1", "r1", InService, start, 30, 0)
	cases := []struct {
		name string
		a    Appointment
		in   TransitionInput
		want error
	}{
		{"not a manager", a, TransitionInput{To: Completed, MarkedPaid: true, ActorUserID: "u1", Now: now}, ErrOverrideNotAllowed},
		{"nobody signed in", a, TransitionInput{To: Completed, MarkedPaid: true, ByManager: true, Now: now}, ErrInvalid},
		{"with a sale too", a, TransitionInput{To: Completed, MarkedPaid: true, ByManager: true, ActorUserID: "u1", SaleRef: "s-1", Now: now}, ErrInvalid},
		{"not a completion", a, TransitionInput{To: CancelledByShop, MarkedPaid: true, ByManager: true, ActorUserID: "u1", Reason: "x", Now: now}, ErrInvalid},
	}
	for _, from := range []State{Completed, NoShow, CancelledByClient, CancelledByShop} {
		cases = append(cases, struct {
			name string
			a    Appointment
			in   TransitionInput
			want error
		}{"from " + string(from), appt("a1", "r1", from, start, 30, 0), TransitionInput{To: Completed, MarkedPaid: true, ByManager: true, ActorUserID: "u1", Now: now}, ErrTransitionNotAllowed})
	}
	for _, c := range cases {
		got, ev, err := Transition(c.a, c.in, DefaultPolicy(), counterIDs("ev"))
		if !errors.Is(err, c.want) || got.State != c.a.State || ev.ID != "" {
			t.Errorf("%s: err %v state %s ev %q, want %v and nothing changed", c.name, err, got.State, ev.ID, c.want)
		}
	}
	// a plain completion still needs its sale
	if _, _, err := Transition(a, TransitionInput{To: Completed, ActorUserID: "u1", Now: now}, DefaultPolicy(), counterIDs("ev")); !errors.Is(err, ErrSaleRefRequired) {
		t.Fatalf("plain completion without a sale: %v", err)
	}
}
