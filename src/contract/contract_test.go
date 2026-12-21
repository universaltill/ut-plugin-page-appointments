package contract

import (
	"encoding/json"
	"errors"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/universaltill/ut-plugin-page-appointments/src/engine"
	"github.com/universaltill/ut-plugin-page-appointments/src/money"
)

func at(h, m int) time.Time { return time.Date(2026, time.January, 14, h, m, 0, 0, time.UTC) }

func TestNegotiate(t *testing.T) {
	cases := []struct {
		accept []int
		want   int
		err    error
	}{
		{[]int{1, 2}, 2, nil},
		{[]int{2, 1}, 2, nil},
		{[]int{1}, 1, nil},
		{[]int{2}, 2, nil},
		{[]int{3, 2}, 2, nil},
		{nil, 1, nil}, // a reader that names nothing is a v1 reader
		{[]int{3}, 0, ErrNoCommonVersion},
		{[]int{0, -1}, 0, ErrNoCommonVersion},
	}
	for _, c := range cases {
		got, err := Negotiate(c.accept)
		if got != c.want || !errors.Is(err, c.err) {
			t.Errorf("Negotiate(%v) = %d, %v; want %d, %v", c.accept, got, err, c.want, c.err)
		}
	}
}

func TestNeutralKind(t *testing.T) {
	for in, want := range map[string]string{
		"staff": "practitioner", "practitioner": "practitioner", "room": "room",
		"chair": "chair", "equipment": "equipment", "other": "other", "": "other", "desk": "other",
	} {
		if got := NeutralKind(in); got != want {
			t.Errorf("NeutralKind(%q) = %q, want %q", in, got, want)
		}
	}
	// v1 knows staff and chair only; anything else has no v1 form.
	for in, want := range map[string]string{"staff": "staff", "practitioner": "staff", "chair": "chair", "room": "", "equipment": "", "other": ""} {
		if got := V1Kind(in); got != want {
			t.Errorf("V1Kind(%q) = %q, want %q", in, got, want)
		}
	}
}

// A two-resource visit with a processing gap, as v2 and as the v1 downgrade.
func TestAppointment_V2AndV1(t *testing.T) {
	segs := []engine.Segment{{Kind: engine.SegmentActive, Min: 30}, {Kind: engine.SegmentProcessing, Min: 30}, {Kind: engine.SegmentActive, Min: 15}}
	ana := engine.Resource{ID: "ana", Kind: "staff"}
	rm := engine.Resource{ID: "rm1", Kind: "room"}
	a := engine.Appointment{ID: "a1", OriginTillID: "t1", Source: "own", ResourceID: "ana",
		Start: at(9, 0), End: at(10, 15), State: engine.Booked, CreatedAt: at(8, 0),
		Holds: engine.PlanHolds(at(9, 0), segs, []engine.Resource{ana, rm}),
		Lines: []engine.Line{{SKU: "col", Name: "Colour", Qty: 1, Amount: money.FromMinor(4500), DurationMin: 75, Segments: segs}}}
	v2 := FromEngine(a, "Sam", "GBP", "repeat", nil)
	if v2.V != 2 || v2.Person.FirstName != "Sam" || v2.Type != "repeat" || v2.ResourceID != "ana" {
		t.Fatalf("%+v", v2)
	}
	// holds: 2 practitioner (staff read as practitioner) + 3 room
	if len(v2.Holds) != 5 || v2.Holds[0].Kind != "practitioner" || v2.Holds[2].Kind != "room" || v2.Holds[3].Segment != "processing" {
		t.Fatalf("holds %+v", v2.Holds)
	}
	if v2.Holds[3].StartUTC != "2026-01-14T09:30:00Z" || v2.Holds[3].EndUTC != "2026-01-14T10:00:00Z" {
		t.Fatalf("processing hold %+v", v2.Holds[3])
	}
	if !reflect.DeepEqual(v2.Lines[0].Segments, segs) || v2.Lines[0].AmountMinor != 4500 {
		t.Fatalf("line %+v", v2.Lines[0])
	}
	b, _ := json.Marshal(v2)
	for _, bad := range []string{"client", "phone", "email", "note", "chair\"", "staff"} {
		if strings.Contains(string(b), bad) {
			t.Errorf("v2 JSON carries %q: %s", bad, b)
		}
	}
	v1 := ToV1(v2)
	if v1.ResourceID != "ana" || v1.ClientFirstName != "Sam" || v1.BufferMin != 0 || v1.EndUTC != "2026-01-14T10:15:00Z" || v1.Source != "own" {
		t.Fatalf("v1 %+v", v1)
	}
	b1, _ := json.Marshal(v1)
	if strings.Contains(string(b1), "holds") || strings.Contains(string(b1), "segments") || !strings.Contains(string(b1), `"client_first_name":"Sam"`) {
		t.Fatalf("v1 JSON %s", b1)
	}

	// A 0.4 row: one hold of its resource, active then buffer.
	old := engine.Appointment{ID: "o1", ResourceID: "c1", Source: "own", Start: at(9, 0), End: at(9, 30), BufferMin: 10, State: engine.Booked,
		Lines: []engine.Line{{SKU: "cut", Name: "Cut", Qty: 1, Amount: money.FromMinor(2000), DurationMin: 30, BufferMin: 10}}}
	o2 := FromEngine(old, "", "GBP", "", map[string]string{"c1": "chair"})
	if len(o2.Holds) != 2 || o2.Holds[1].Segment != "buffer" || o2.Holds[1].EndUTC != "2026-01-14T09:40:00Z" ||
		o2.Holds[0].Kind != "chair" || o2.Holds[1].Kind != "chair" {
		t.Fatalf("0.4 holds %+v", o2.Holds)
	}
	// review 2026-12-16 finding 9: a 0.4 staff row's implied hold is a
	// practitioner, never "other"; an unknown resource is "other"
	if k := FromEngine(old, "", "GBP", "", map[string]string{"c1": "staff"}).Holds[0].Kind; k != "practitioner" {
		t.Fatalf("staff hold kind %q", k)
	}
	if k := FromEngine(old, "", "GBP", "", nil).Holds[0].Kind; k != "other" {
		t.Fatalf("unknown hold kind %q", k)
	}
	if v := ToV1(o2); v.BufferMin != 10 || v.ResourceID != "c1" {
		t.Fatalf("0.4 round trip %+v", v)
	}
}

func TestResource_V2AndV1(t *testing.T) {
	r := FromResource(engine.Resource{ID: "rm1", Kind: "room", Active: true}, "Room 1")
	if r.Kind != "room" || r.Label != "Room 1" {
		t.Fatalf("%+v", r)
	}
	if _, ok := DowngradeResource(r); ok {
		t.Fatal("a room has no v1 form: a v1 reader must not see it as staff")
	}
	s, ok := DowngradeResource(FromResource(engine.Resource{ID: "s1", Kind: "practitioner", Active: true}, "Ana"))
	if !ok || s.Kind != "staff" || s.DisplayName != "Ana" || s.Status != "active" {
		t.Fatalf("%+v %v", s, ok)
	}
}

func TestExtensionField_Declarations(t *testing.T) {
	ok := []FieldDecl{
		{Key: "com.example.referral.source", Entity: "appointment", Type: "text", LabelKey: "com.example.referral.label", Sensitivity: "none"},
		{Key: "com.example.payer.ref", Entity: "person", Type: "text", LabelKey: "com.example.payer.label", Sensitivity: "personal"},
		{Key: "com.example.room.colour", Entity: "service", Type: "choice", LabelKey: "k", Sensitivity: "none", Choices: []string{"red", "blue"}},
	}
	for _, d := range ok {
		if err := ValidateDecl(d); err != nil {
			t.Errorf("%s: %v", d.Key, err)
		}
	}
	bad := []struct {
		d    FieldDecl
		want error
	}{
		// health / special-category data is refused, whoever declares it (no
		// plugin meets the clinical preconditions ADR, ut-docs#8355).
		{FieldDecl{Key: "com.example.allergy", Entity: "person", Type: "text", LabelKey: "k", Sensitivity: "health"}, ErrSensitiveRefused},
		{FieldDecl{Key: "com.example.allergy", Entity: "person", Type: "text", LabelKey: "k", Sensitivity: "special"}, ErrSensitiveRefused},
		{FieldDecl{Key: "com.example.x", Entity: "person", Type: "text", LabelKey: "k", Sensitivity: ""}, ErrInvalidDecl},
		{FieldDecl{Key: "nonamespace", Entity: "person", Type: "text", LabelKey: "k", Sensitivity: "none"}, ErrInvalidDecl},
		{FieldDecl{Key: "Com.Example.x", Entity: "person", Type: "text", LabelKey: "k", Sensitivity: "none"}, ErrInvalidDecl},
		{FieldDecl{Key: "com.example.x", Entity: "resource", Type: "text", LabelKey: "k", Sensitivity: "none"}, ErrInvalidDecl},
		{FieldDecl{Key: "com.example.x", Entity: "person", Type: "blob", LabelKey: "k", Sensitivity: "none"}, ErrInvalidDecl},
		{FieldDecl{Key: "com.example.x", Entity: "person", Type: "text", LabelKey: "", Sensitivity: "none"}, ErrInvalidDecl},
		{FieldDecl{Key: "com.example.x", Entity: "person", Type: "choice", LabelKey: "k", Sensitivity: "none"}, ErrInvalidDecl},
	}
	for _, c := range bad {
		if err := ValidateDecl(c.d); !errors.Is(err, c.want) {
			t.Errorf("%+v: %v, want %v", c.d, err, c.want)
		}
	}
	if !errors.Is(ErrSensitiveRefused, ErrSensitiveRefused) || ErrSensitiveRefused.Error() != "sensitive_refused" {
		t.Fatal("wire code")
	}
}

func TestExtensionField_Values(t *testing.T) {
	decls := []FieldDecl{
		{Key: "com.example.referral.source", Entity: "appointment", Type: "text", LabelKey: "k", Sensitivity: "none"},
		{Key: "com.example.visits", Entity: "appointment", Type: "number", LabelKey: "k", Sensitivity: "none"},
		{Key: "com.example.vip", Entity: "appointment", Type: "bool", LabelKey: "k", Sensitivity: "none"},
		{Key: "com.example.seen", Entity: "appointment", Type: "date", LabelKey: "k", Sensitivity: "none"},
		{Key: "com.example.tier", Entity: "appointment", Type: "choice", LabelKey: "k", Sensitivity: "none", Choices: []string{"a", "b"}},
		{Key: "com.example.payer", Entity: "person", Type: "text", LabelKey: "k", Sensitivity: "personal"},
	}
	good := map[string]string{"com.example.referral.source": "Walk past", "com.example.visits": "3", "com.example.vip": "true", "com.example.seen": "2026-01-14", "com.example.tier": "b"}
	if err := ValidateValues("appointment", decls, good); err != nil {
		t.Fatal(err)
	}
	for _, v := range []map[string]string{
		{"com.example.unknown": "x"},                                          // undeclared
		{"com.example.payer": "x"},                                            // other entity
		{"com.example.visits": "three"},                                       // not a number
		{"com.example.vip": "yes"},                                            // not a bool
		{"com.example.seen": "14/01/2026"},                                    // not a date
		{"com.example.tier": "c"},                                             // not a choice
		{"com.example.referral.source": strings.Repeat("x", MaxValueRunes+1)}, // too long
	} {
		if err := ValidateValues("appointment", decls, v); !errors.Is(err, ErrInvalidValue) {
			t.Errorf("%v: %v", v, err)
		}
	}
}
