package admin_test

import (
	"encoding/json"
	"regexp"
	"strings"
	"testing"

	"github.com/universaltill/ut-plugin-page-appointments/locales"
	"github.com/universaltill/ut-plugin-page-appointments/src/admin"
)

var keyRef = regexp.MustCompile(`"key":"([^"]+)"`)

// englishText is a document as the operator reads it: every key resolved to
// its English text, literals as they are.
func englishText(t *testing.T, d admin.Document) string {
	t.Helper()
	b, err := json.Marshal(d)
	if err != nil {
		t.Fatal(err)
	}
	return keyRef.ReplaceAllStringFunc(string(b), func(m string) string {
		k := keyRef.FindStringSubmatch(m)[1]
		// the pack picker and its help name each pack's example words
		if k == "appointments.admin.settings.display_help" || strings.HasPrefix(k, "appointments.label.") && strings.HasSuffix(k, ".name") {
			return `"text":"(label pack example words)"`
		}
		return `"text":` + mustJSON(locales.Lookup("en", k))
	})
}

func mustJSON(s string) string {
	b, _ := json.Marshal(s)
	return string(b)
}

// Hand test round 3 (2026-12-16): the setup pages use the shop's label pack
// for who serves (Staff member -> Barber, Practitioner...) and never say
// Staff or Client in their own words.
func TestAdmin_PagesUseTheLabelPack(t *testing.T) {
	h, repo := newHandler(t)
	form := map[string]any{"slot_step_min": "15", "no_show_grace_min": "15", "late_cancel_hours": "24", "overrun_min": "10",
		"retention_days": "90", "shop_zone": "Europe/London", "currency": "GBP", "label_pack": "barber", "board_names": "initial"}
	wantNotice(t, act(t, h, admin.ViewSettings, admin.ActSaveSettings, form), "info", "appointments.admin.saved")
	wantNotice(t, act(t, h, admin.ViewResources, admin.ActSaveResource, map[string]any{"resource": "_new", "name": "Alex", "kind": "practitioner"}), "info", "appointments.admin.saved")
	wantNotice(t, act(t, h, admin.ViewResources, admin.ActSaveResource, map[string]any{"resource": "_new", "name": "Old Sam", "kind": "staff"}), "info", "appointments.admin.saved")
	wantNotice(t, act(t, h, admin.ViewResources, admin.ActSaveResource, map[string]any{"resource": "_new", "name": "Colour room", "kind": "room"}), "info", "appointments.admin.saved")

	res := englishText(t, view(t, h, admin.ViewResources, ""))
	// the kind column and the kind picker say Barber for a person who serves
	if strings.Count(res, `"Barber"`) < 2 {
		t.Fatalf("resources page does not name people Barber: %s", res)
	}
	// a new resource defaults to a person who serves, and the 0.4 "staff"
	// kind is not offered for a new one
	b, _ := json.Marshal(view(t, h, admin.ViewResources, ""))
	if strings.Contains(string(b), `"value":"staff"`) {
		t.Fatalf("the old staff kind is offered for a new resource: %s", b)
	}
	rs, _ := repo.Resources(ctx)
	var oldID string
	for _, r := range rs {
		if r.DisplayName == "Old Sam" {
			oldID = r.ID
		}
	}
	// a resource stored with the old kind keeps it on its own form
	if b, _ := json.Marshal(view(t, h, admin.ViewResources, oldID)); !strings.Contains(string(b), `"value":"staff"`) {
		t.Fatalf("the old kind is not shown for a resource that has it: %s", b)
	}

	bad := regexp.MustCompile(`(?i)\b(staff|client|clients)\b`)
	for _, v := range []string{admin.ViewResources, admin.ViewServices, admin.ViewHours, admin.ViewTimeOff, admin.ViewSettings, admin.ViewTypes} {
		txt := englishText(t, view(t, h, v, ""))
		if m := bad.FindString(txt); m != "" {
			i := strings.Index(txt, m)
			t.Errorf("%s says %q: ...%s...", v, m, txt[max(0, i-80):min(len(txt), i+40)])
		}
	}
	// a clinic says Practitioner
	form["label_pack"] = "clinic"
	wantNotice(t, act(t, h, admin.ViewSettings, admin.ActSaveSettings, form), "info", "appointments.admin.saved")
	if res := englishText(t, view(t, h, admin.ViewResources, "")); !strings.Contains(res, `"Practitioner"`) || strings.Contains(res, `"Barber"`) {
		t.Fatalf("clinic pack: %s", res)
	}
}
