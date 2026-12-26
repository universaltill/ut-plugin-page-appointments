package locales

import (
	"sort"
	"strings"
	"testing"

	"github.com/universaltill/ut-plugin-page-appointments/src/flat"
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
// really does: the till asks the cloud to delete what it sent.
func TestOnlineEnabledHelpSaysWhatIsSent_G2(t *testing.T) {
	got := Lookup("en", "appointments.setting.online_enabled.help")
	for _, want := range []string{
		"Universal Till's cloud service, which runs your booking page",
		"working hours and when they are busy or off (no reason is sent)",
		"cancelled or marked a no-show on this till",
		"that booking's reference",
		"never sends the name, phone number or email",
		// Off, as built after ADR-0270 section 5 won over the first code
		// (core e3e51c514, cloud 70928c77e, plugin ddb32c6): the till asks
		// the cloud to delete what it sent; online, the page closes and the
		// details go straight away; offline, the older limits hold.
		"Off: this till tells the cloud service to delete the details it sent",
		"the page closes and the details are deleted straight away",
		"up to 3 days",
		"deleted after 90 days at the latest",
		"Backup copies expire later",
		"Bookings already made are not deleted",
		"still answers one made before the page closed",
		"A booking you cancel while this is off is passed on only when you switch this on again",
		"Your page link stays the same",
		"within about 15 minutes",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("online enabled help lacks %q: %s", want, got)
		}
	}
	// No claim the product does not keep, and none ADR-0270 G2 forbids.
	for _, not := range []string{"Off: nothing is sent and the page takes no bookings", "sends nothing more", "The page can still take bookings for up to 3 days", "What was already sent is deleted after 90 days", "no personal data", "sealed", "secure", "private", "compliant", "anonymous"} {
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

// Every text of every bundle is found by its line as encoding/json reads it,
// and a bundle laid out otherwise is read whole (ut-docs#8351).
func TestLookup_ReadsLinesAsEncodingJSON(t *testing.T) {
	for loc, all := range Bundles() {
		b := open(loc)
		if len(b.quoted) != len(all) {
			t.Errorf("%s: %d lines, %d texts: not one text on a line", loc, len(b.quoted), len(all))
		}
		for k, want := range all {
			if q, ok := flat.Text(b.quoted[k]); !ok || q != want {
				t.Errorf("%s: %s: line reads %q (%v), want %q", loc, k, q, ok, want)
			}
		}
	}
	for _, raw := range []string{
		`{"a": "x", "b": "y"}`,
		"{\n  \"a\": \"x\", \"b\": \"y\"\n}",
		"{\n  \"a\":\"x\",\n  \"b\":\"y\"\n}\n",
		"{\r\n  \"a\": \"x\",\r\n  \"b\": \"y\"\r\n}\r\n",
	} {
		b := &bundle{raw: []byte(raw)}
		b.quoted, _ = lines(raw)
		if v, _ := b.text("a"); v != "x" {
			t.Errorf("%q: a = %q", raw, v)
		}
		if v, _ := b.text("b"); v != "y" && b.quoted == nil {
			t.Errorf("%q: b = %q", raw, v)
		}
	}
}
