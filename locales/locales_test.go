package locales

import (
	"sort"
	"strings"
	"testing"
)

func TestLookup_FallsBackToEnglish(t *testing.T) {
	const k = "appointments.admin.saved"
	if Lookup("en", k) == "" || Lookup("en", k) == k {
		t.Fatal("en key missing")
	}
	for _, loc := range []string{"", "xx", "de-DE", "en_GB"} {
		if Lookup(loc, k) != Lookup("en", k) {
			t.Errorf("locale %q did not fall back to English", loc)
		}
	}
	if Lookup("en", "no.such.key") != "no.such.key" {
		t.Error("an unknown key must come back as itself")
	}
}

func TestVerbs(t *testing.T) {
	if !SameVerbs("Hello %s, %d left", "Hallo %s, noch %d") {
		t.Error("same verbs refused")
	}
	if !SameVerbs("100%% of %s", "100%% von %s") {
		t.Error("escaped percent mishandled")
	}
	for _, bad := range []string{"Hallo %s", "Hallo %s %s %d", "Hallo %d, %s", "%!s(MISSING)", "Hallo %"} {
		if SameVerbs("Hello %s, %d left", bad) {
			t.Errorf("%q accepted", bad)
		}
	}
}

// Every key of every other bundle keeps the verbs of the English text, in
// order, so a translator cannot make Sprintf print %!s(MISSING).
func TestEveryBundleKeepsEnglishVerbs(t *testing.T) {
	en := Bundles()["en"]
	if len(en) == 0 {
		t.Fatal("no English bundle")
	}
	var bad []string
	for loc, b := range Bundles() {
		if loc == "en" {
			continue
		}
		for k, v := range b {
			if e, ok := en[k]; ok && !SameVerbs(e, v) {
				bad = append(bad, loc+":"+k)
			}
		}
	}
	sort.Strings(bad)
	if len(bad) > 0 {
		t.Errorf("verbs differ from English: %s", strings.Join(bad, ", "))
	}
}

// #7267: the denial notice names the plugin's own sales access (consent), not
// the operator's role, and says who can fix it.
func TestReceiptsDeniedNamesPluginConsent_7267(t *testing.T) {
	got := Lookup("en", "appt.cal.err.receipts_denied")
	// The fix path is the till's real one: Plugins, the plugin's Settings
	// page, its Permissions section, grant view:sales (plugin_management,
	// manager/admin only).
	for _, want := range []string{"plugin's access to sales is off", "A manager can grant view:sales", "Settings, Permissions"} {
		if !strings.Contains(got, want) {
			t.Fatalf("receipts_denied = %q, want it to contain %q", got, want)
		}
	}
	if strings.Contains(got, "sign-in") {
		t.Fatalf("receipts_denied still blames the sign-in: %q", got)
	}
}

// ut-docs#8637, owner decision 2026-12-23: an online booking for a free time
// is confirmed automatically, nobody presses Accept, and staff can cancel it.
// The setting's help says so.
func TestOnlineModeHelpSaysConfirmedAutomatically_8637(t *testing.T) {
	got := Lookup("en", "appointments.setting.online_mode.help")
	for _, want := range []string{"confirmed automatically", "Nobody has to accept it", "cancel it on the calendar"} {
		if !strings.Contains(got, want) {
			t.Errorf("online mode help lacks %q: %s", want, got)
		}
	}
}

// ADR-0270 gate G2 (legal review 2026-12-23, ut-docs#8692): the switch's help
// is where a manager learns what leaves the till. It names who receives it,
// the booking reference sent when an online booking is cancelled or marked a
// no-show (the manifest's client_ref), what is never sent, and what Off
// really does: the page can go on for up to 3 days, and Paused stops it.
func TestOnlineEnabledHelpSaysWhatIsSent_G2(t *testing.T) {
	got := Lookup("en", "appointments.setting.online_enabled.help")
	for _, want := range []string{
		"Universal Till's cloud service, which runs your booking page",
		"working hours and when they are busy or off (no reason is sent)",
		"cancelled or marked a no-show on this till",
		"that booking's reference",
		"never sends the name, phone number or email",
		"up to 3 days",
		"Paused",
		"deleted after 90 days",
		// independent pass 2026-12-23: Off still answers a booking that
		// arrives, a cancel made while Off does not reach the page, Paused
		// follows on the next tick, and backups outlive the 90 days
		"it still answers each booking that arrives from the page",
		"A booking you cancel while this is off stays booked on the page",
		"within about 15 minutes",
		"backup copies expire later",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("online enabled help lacks %q: %s", want, got)
		}
	}
	// No claim the product does not keep, and none ADR-0270 G2 forbids.
	for _, not := range []string{"Off: nothing is sent and the page takes no bookings", "sends nothing more", "no personal data", "sealed", "secure", "private", "compliant", "anonymous"} {
		if strings.Contains(strings.ToLower(got), strings.ToLower(not)) {
			t.Errorf("online enabled help must not say %q: %s", not, got)
		}
	}
}

// Legal review 2026-12-23 (ut-docs#8692): cancelling an online booking on the
// till frees the time on the page, and nobody tells the person who booked.
// The help says so, so the shop knows it has to.
func TestOnlineModeHelpSaysCancelSendsNoMessage_8692(t *testing.T) {
	got := Lookup("en", "appointments.setting.online_mode.help")
	for _, want := range []string{"frees the time on your booking page", "no message is sent to the person who booked",
		"this till does not hold their phone number or email"} {
		if !strings.Contains(got, want) {
			t.Errorf("online mode help lacks %q: %s", want, got)
		}
	}
}
