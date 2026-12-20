package labels

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/universaltill/ut-plugin-page-appointments/locales"
)

func TestIDs_StableOrderGenericFirst(t *testing.T) {
	got := strings.Join(IDs(), ",")
	if got != "generic,salon,barber,clinic" {
		t.Fatalf("IDs() = %s", got)
	}
	if Default != "generic" {
		t.Fatalf("Default = %s", Default)
	}
}

func TestGet_UnknownFallsBackToDefault(t *testing.T) {
	for _, id := range []string{"", "nope", "SALON", "../x"} {
		if p := Get(id); p.ID != Default {
			t.Errorf("Get(%q).ID = %q, want %q", id, p.ID, Default)
		}
	}
	if Get("clinic").ID != "clinic" {
		t.Fatal("clinic not found")
	}
	if Valid("nope") || !Valid("barber") {
		t.Fatal("Valid wrong")
	}
}

// Every pack has English text for every noun and every status, so switching
// the pack can never show a raw key.
func TestEveryPackHasEveryKey(t *testing.T) {
	en := locales.Bundles()["en"]
	for _, id := range IDs() {
		p := Get(id)
		if en[p.NameKey()] == "" {
			t.Errorf("%s: no name text %s", id, p.NameKey())
		}
		for _, n := range Nouns() {
			if en[p.Key(n)] == "" {
				t.Errorf("%s: no text for noun %s (%s)", id, n, p.Key(n))
			}
		}
		for _, s := range Statuses() {
			if en[p.StatusKey(s)] == "" {
				t.Errorf("%s: no text for status %s (%s)", id, s, p.StatusKey(s))
			}
		}
	}
}

// The pack words differ where the card says they do (salon client/stylist,
// clinic patient/treatment/practitioner), so a pack is not a no-op.
func TestPackWords(t *testing.T) {
	en := locales.Bundles()["en"]
	w := func(id string, n Noun) string { return en[Get(id).Key(n)] }
	cases := []struct {
		id   string
		n    Noun
		want string
	}{
		{"salon", Person, "Client"}, {"salon", Practitioner, "Stylist"}, {"salon", Place, "Chair"},
		{"barber", Practitioner, "Barber"},
		{"clinic", Person, "Patient"}, {"clinic", Service, "Treatment"}, {"clinic", Practitioner, "Practitioner"},
		{"generic", Person, "Customer"},
	}
	for _, c := range cases {
		if got := w(c.id, c.n); got != c.want {
			t.Errorf("%s %s = %q, want %q", c.id, c.n, got, c.want)
		}
	}
	if en[Get("clinic").StatusKey(CheckedIn)] != "Waiting room" {
		t.Errorf("clinic checked_in = %q", en[Get("clinic").StatusKey(CheckedIn)])
	}
}

// Switching a pack changes words only: the status set is the same neutral
// set for every pack (labels map over the same states, never new data).
func TestStatusesAreNeutralStates(t *testing.T) {
	want := "booked,confirmed,checked_in,in_service,handed_to_till,completed"
	var got []string
	for _, s := range Statuses() {
		got = append(got, string(s))
	}
	if strings.Join(got, ",") != want {
		t.Fatalf("Statuses() = %v", got)
	}
}

func TestQueueDefaults(t *testing.T) {
	if !Get("barber").QueueByDefault || Get("clinic").QueueByDefault {
		t.Fatal("walk-in queue default: on for barbers, off for clinics")
	}
}

// ResourceNoun maps a stored resource kind to the pack noun, unknown kinds to
// the practitioner noun.
func TestResourceNoun(t *testing.T) {
	if ResourceNoun("chair") != Place || ResourceNoun("room") != Place || ResourceNoun("staff") != Practitioner || ResourceNoun("x") != Practitioner {
		t.Fatal("ResourceNoun")
	}
}

// Card ut-docs#8354: no vertical word in the engine or the store; words live
// only in the label packs (locales). "chair" is a neutral resource kind and is
// allowed; whole words only.
func TestGuard_NoVerticalWordsInEngineOrStore(t *testing.T) {
	bad := regexp.MustCompile(`(?i)\b(hair|hairdresser|stylists?|salons?|dental|dentists?)\b`)
	for _, dir := range []string{"../engine", "../store"} {
		err := filepath.Walk(dir, func(p string, i os.FileInfo, err error) error {
			if err != nil || i.IsDir() || strings.HasSuffix(p, "_test.go") {
				return err
			}
			if !strings.HasSuffix(p, ".go") && !strings.HasSuffix(p, ".sql") {
				return nil
			}
			b, err := os.ReadFile(p)
			if err != nil {
				return err
			}
			if m := bad.FindString(string(b)); m != "" {
				t.Errorf("%s: vertical word %q outside the label packs", p, m)
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
}

// Hand test round 2 (2026-12-16): the calendar screens (appt.cal.*, and the
// replica's appt.replica.*) take who serves and who is served from the label
// pack, so their own English text never says Staff or Client; a pack says
// Barber, Stylist, Patient... A new hard-coded "Staff" header fails here.
func TestGuard_CalendarTextHasNoStaffOrClientWords(t *testing.T) {
	bad := regexp.MustCompile(`(?i)\b(staff|client|clients|barbers?|stylists?|patients?)\b`)
	for k, v := range locales.Bundles()["en"] {
		if !strings.HasPrefix(k, "appt.cal.") && !strings.HasPrefix(k, "appt.replica.") {
			continue
		}
		if m := bad.FindString(v); m != "" {
			t.Errorf("%s = %q says %q: use the label pack's word", k, v, m)
		}
	}
}

// The calendar source never draws a label-pack noun from a fixed key: the
// retired keys appt.cal.staff, appt.cal.service and the "Client" column are
// gone from the screens that know the shop's pack.
func TestGuard_CalendarScreensUsePackWords(t *testing.T) {
	retired := regexp.MustCompile(`"appt\.cal\.(staff|service|d_staff|d_service)"`)
	files, err := filepath.Glob("../calendar/*.go")
	if err != nil || len(files) == 0 {
		t.Fatalf("no calendar sources: %v", err)
	}
	for _, f := range files {
		if strings.HasSuffix(f, "_test.go") {
			continue
		}
		b, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		if m := retired.FindString(string(b)); m != "" {
			t.Errorf("%s uses %s: draw the label pack's word (env.word)", f, m)
		}
		// the replica too draws the pack carried in its snapshot (round 3)
		if strings.Contains(string(b), `"appt.cal.col_client"`) || strings.Contains(string(b), `"appt.cal.walkin_client"`) {
			t.Errorf("%s uses appt.cal.col_client: draw labels.Person", f)
		}
	}
}

// Hand test round 3 (2026-12-16): the setup pages (appointments.admin.*),
// the menu labels and the uninstall text take who serves from the label pack
// too (kindKey in src/admin), so their own English never says Staff or
// Client. Left out: the pack names and the pack help (they name example
// words on purpose) and the conflict-override hint, whose text is binding
// (appointment-v1 section 1, store.OverrideReasonHint).
func TestGuard_AdminTextHasNoStaffOrClientWords(t *testing.T) {
	bad := regexp.MustCompile(`(?i)\b(staff|client|clients|barbers?|stylists?|patients?)\b`)
	skip := map[string]bool{
		"appointments.admin.settings.display_help": true,
		"appointments.override.reason_hint":        true,
	}
	for k, v := range locales.Bundles()["en"] {
		if !strings.HasPrefix(k, "appointments.") || strings.HasPrefix(k, "appointments.label.") || skip[k] {
			continue
		}
		if m := bad.FindString(v); m != "" {
			t.Errorf("%s = %q says %q: use the label pack's word or neutral wording", k, v, m)
		}
	}
}

// The admin source names a resource kind only through kindKey (src/admin/v2.go),
// so a person who serves is always the pack's word.
func TestGuard_AdminKindsThroughThePack(t *testing.T) {
	files, err := filepath.Glob("../admin/*.go")
	if err != nil || len(files) == 0 {
		t.Fatalf("no admin sources: %v", err)
	}
	for _, f := range files {
		if strings.HasSuffix(f, "_test.go") {
			continue
		}
		b, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		n := strings.Count(string(b), `"appointments.admin.resources.kind."`)
		if want := map[bool]int{true: 1, false: 0}[strings.HasSuffix(f, "v2.go")]; n != want {
			t.Errorf("%s builds %d kind keys by hand, want %d (use kindKey)", f, n, want)
		}
	}
}
