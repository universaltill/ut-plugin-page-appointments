package engine

import "testing"

func TestErrors_WireCodes(t *testing.T) {
	want := map[error]string{
		ErrConflict: "conflict", ErrInvalid: "invalid", ErrOverrideNotAllowed: "override_not_allowed",
		ErrReasonRequired: "reason_required", ErrTransitionNotAllowed: "transition_not_allowed",
		ErrNoShowTooEarly: "no_show_too_early", ErrSaleRefRequired: "sale_ref_required",
		ErrNoServices: "no_services", ErrInactiveService: "inactive_service",
		ErrResourceNotEligible: "resource_not_eligible", ErrInvalidPolicy: "invalid_policy",
		ErrDepositTooLarge: "deposit_too_large", ErrDepositInvalid: "deposit_invalid",
		ErrAmountTooLarge: "amount_too_large",
		// engine v2 (ut-docs#8341, #8342)
		ErrProtectedSlot: "protected_slot", ErrTypeNotOnline: "type_not_online",
		ErrNewPersonNotOnline: "new_person_not_online", ErrOutsideOnlineWindow: "outside_online_window",
		ErrSlotTaken: "slot_taken", ErrOfferExpired: "offer_expired",
	}
	if len(want) != 20 {
		t.Fatal("expected 20 sentinels")
	}
	for e, s := range want {
		if e.Error() != s {
			t.Errorf("%v != %q", e, s)
		}
	}
}
