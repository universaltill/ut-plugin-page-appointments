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
