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
