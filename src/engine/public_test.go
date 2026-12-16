package engine

import (
	"encoding/json"
	"os"
	"reflect"
	"strings"
	"testing"
	"time"
)

// The public availability snapshot (online booking readiness, round 3): the
// free starts per service and day and the busy time per resource, with no
// personal data, as the input of the cloud booking host's feed P
// (temp/booking-design/ADR-online-booking-service.md section 4).

func pubService(sku string, segs []Segment, kinds ...string) Service {
	s := Service{SKU: sku, Active: true, All: true, Segments: segs}
	for _, k := range kinds {
		s.Requires = append(s.Requires, Requirement{Kind: k})
	}
	return s
}

func pubInput(t *testing.T) PublicInput {
	alex, room := person("alex"), place("room", ResourceRoom)
	alex.TimeOff = []TimeOff{{From: jan14(t, 16, 0), To: jan14(t, 17, 0), Reason: "doctor"}}
	visit := booked(t, "appt-secret-id", jan14(t, 10, 0), []Segment{seg(SegmentActive, 30), seg(SegmentBuffer, 15)}, alex, room)
	return PublicInput{
		From: jan14Date, Days: 2,
		Resources: []Resource{alex, room},
		Services: []Service{
			pubService("cut", []Segment{seg(SegmentActive, 30)}, ResourcePractitioner),
			pubService("colour", []Segment{seg(SegmentActive, 30), seg(SegmentProcessing, 30), seg(SegmentActive, 15)}, ResourcePractitioner, ResourceRoom),
			pubService("room-only", []Segment{seg(SegmentActive, 30)}, ResourceRoom),
			{SKU: "off", DurationMin: 30, All: true, Active: false},
		},
		Existing: []Appointment{visit},
		Policy:   Policy{SlotStepMin: 60, NoShowGraceMin: 15, LateCancelHours: 24, OverrunMin: 5},
	}
}

func TestPublicAvailability_FreeAndBusyPerDay(t *testing.T) {
	loc := london(t)
	got, err := PublicAvailability(loc, pubInput(t), jan14(t, 8, 0))
	if err != nil {
		t.Fatal(err)
	}
	if got.V != PublicVersion || got.Zone != "Europe/London" || len(got.Days) != 2 || got.Days[0].Date != "2026-01-14" || got.Days[1].Date != "2026-01-15" {
		t.Fatalf("header/days = %+v", got)
	}
	d := got.Days[0]
	// only bookable services, in SKU order: inactive and place-only are left out
	var skus []string
	for _, s := range d.Services {
		skus = append(skus, s.SKU)
	}
	if strings.Join(skus, ",") != "colour,cut" {
		t.Fatalf("services = %v", skus)
	}
	cut := d.Services[1]
	var hours []string
	for _, s := range cut.Slots {
		hours = append(hours, s.Start.In(loc).Format("15:04"))
	}
	// 09:00-17:00 on the hour; 10:00 taken (visit + buffer to 10:45 also
	// blocks 10:00 only, 11:00 is free); 16:00 is time off
	if want := "09:00,11:00,12:00,13:00,14:00,15:00"; strings.Join(hours, ",") != want {
		t.Fatalf("cut starts = %s, want %s", strings.Join(hours, ","), want)
	}
	if cut.Slots[0].Lead != "alex" || !cut.Slots[0].End.Equal(jan14(t, 9, 30)) {
		t.Fatalf("slot = %+v", cut.Slots[0])
	}
	// busy: merged per resource, buffer included, no appointment id
	want := []PublicBusy{
		{ResourceID: "alex", Start: jan14(t, 10, 0), End: jan14(t, 10, 45)},
		{ResourceID: "room", Start: jan14(t, 10, 0), End: jan14(t, 10, 45)},
	}
	if !reflect.DeepEqual(d.Busy, want) {
		t.Fatalf("busy = %+v", d.Busy)
	}
	if len(got.Days[1].Busy) != 0 {
		t.Fatalf("day 2 busy = %+v", got.Days[1].Busy)
	}
	// a service no person can lead is never offered, and named
	if !reflect.DeepEqual(got.Skipped, []string{"room-only"}) {
		t.Fatalf("skipped = %v", got.Skipped)
	}
}

// No personal data crosses: no appointment id, no time-off reason, no
// first name, no service name or price; the JSON has a closed key set.
func TestPublicAvailability_NoPersonalData(t *testing.T) {
	got, err := PublicAvailability(london(t), pubInput(t), jan14(t, 8, 0))
	if err != nil {
		t.Fatal(err)
	}
	raw, err := json.Marshal(got)
	if err != nil {
		t.Fatal(err)
	}
	for _, bad := range []string{"appt-secret-id", "doctor", "Name", "amount", "Amount"} {
		if strings.Contains(string(raw), bad) {
			t.Errorf("snapshot carries %q: %s", bad, raw)
		}
	}
	var top map[string]json.RawMessage
	if err := json.Unmarshal(raw, &top); err != nil {
		t.Fatal(err)
	}
	var keys []string
	for k := range top {
		keys = append(keys, k)
	}
	sortStrings(keys)
	if strings.Join(keys, ",") != "as_of,days,skipped,v,zone" {
		t.Fatalf("top keys = %v", keys)
	}
}

// Deterministic: the same input gives the same bytes, whatever the order of
// resources, services and bookings.
func TestPublicAvailability_Deterministic(t *testing.T) {
	in := pubInput(t)
	a, _ := PublicAvailability(london(t), in, jan14(t, 8, 0))
	in.Resources = []Resource{in.Resources[1], in.Resources[0]}
	in.Services = []Service{in.Services[3], in.Services[2], in.Services[1], in.Services[0]}
	b, _ := PublicAvailability(london(t), in, jan14(t, 8, 0))
	ra, _ := json.Marshal(a)
	rb, _ := json.Marshal(b)
	if string(ra) != string(rb) {
		t.Fatalf("order changed the output\n%s\n%s", ra, rb)
	}
}

// Online rules apply: lead time and protected blocks still locked are not
// offered; a service that cannot be planned is named in skipped.
func TestPublicAvailability_OnlineRules(t *testing.T) {
	in := pubInput(t)
	in.Rules = SlotRules{Online: OnlineRules{LeadMin: 120},
		Blocks: []ProtectedBlock{{ID: "b", ResourceID: "alex", Type: "new", Start: jan14(t, 14, 0), End: jan14(t, 15, 0), UnlockBeforeMin: 60}}}
	in.Services = append(in.Services, pubService("bad", []Segment{seg(SegmentActive, 30)}, ResourceRoom, ResourceRoom))
	got, err := PublicAvailability(london(t), in, jan14(t, 8, 0))
	if err != nil {
		t.Fatal(err)
	}
	var cut []string
	for _, s := range got.Days[0].Services {
		if s.SKU == "cut" {
			for _, x := range s.Slots {
				cut = append(cut, x.Start.Format("15:04"))
			}
		}
	}
	if strings.Join(cut, ",") != "11:00,12:00,13:00,15:00" {
		t.Fatalf("cut = %v (lead 2 h hides 09:00; the protected 14:00 is hidden online)", cut)
	}
	if !reflect.DeepEqual(got.Skipped, []string{"bad", "room-only"}) {
		t.Fatalf("skipped = %v", got.Skipped)
	}
}

func TestPublicAvailability_Bounds(t *testing.T) {
	in := pubInput(t)
	for _, days := range []int{0, -1, MaxPublicDays + 1} {
		in.Days = days
		if _, err := PublicAvailability(london(t), in, jan14(t, 8, 0)); err != ErrInvalid {
			t.Errorf("days %d: err = %v", days, err)
		}
	}
	in.Days = 1
	in.Policy.SlotStepMin = 7
	if _, err := PublicAvailability(london(t), in, jan14(t, 8, 0)); err != ErrInvalidPolicy {
		t.Errorf("policy: err = %v", err)
	}
	if _, err := PublicAvailability(nil, pubInput(t), jan14(t, 8, 0)); err != ErrInvalid {
		t.Errorf("nil zone: err = %v", err)
	}
}

func sortStrings(xs []string) {
	for i := 1; i < len(xs); i++ {
		for j := i; j > 0 && xs[j] < xs[j-1]; j-- {
			xs[j], xs[j-1] = xs[j-1], xs[j]
		}
	}
}

// ---- shared vectors ---------------------------------------------------------

const publicVectorFile = "testdata/public_availability_v1.json"

type publicVector struct {
	Name  string         `json:"name"`
	Zone  string         `json:"zone"`
	Now   time.Time      `json:"now"`
	Input PublicInput    `json:"input"`
	Want  PublicSnapshot `json:"want"`
	Error string         `json:"error,omitempty"`
}

func runPublic(v publicVector) (PublicSnapshot, string) {
	loc, err := time.LoadLocation(v.Zone)
	if err != nil {
		return PublicSnapshot{}, err.Error()
	}
	s, err := PublicAvailability(loc, v.Input, v.Now)
	if err != nil {
		return PublicSnapshot{}, err.Error()
	}
	return s, ""
}

func publicCases(t *testing.T) []publicVector {
	base := pubInput(t)
	online := pubInput(t)
	online.Rules = SlotRules{Online: OnlineRules{LeadMin: 120, HorizonDays: 1},
		Blocks: []ProtectedBlock{{ID: "b", ResourceID: "alex", Type: "new", Start: jan14(t, 14, 0), End: jan14(t, 15, 0), UnlockBeforeMin: 60}}}
	dst := pubInput(t)
	dst.From, dst.Days = Date{2026, time.March, 28}, 2
	dst.Existing = nil
	return []publicVector{
		{Name: "two_days_room_and_gap", Zone: "Europe/London", Now: jan14(t, 8, 0), Input: base},
		{Name: "online_lead_horizon_protected", Zone: "Europe/London", Now: jan14(t, 8, 0), Input: online},
		{Name: "spring_forward_day", Zone: "Europe/London", Now: time.Date(2026, 3, 27, 0, 0, 0, 0, time.UTC), Input: dst},
	}
}

func TestPublicVectors(t *testing.T) {
	var built []publicVector
	for _, v := range publicCases(t) {
		v.Want, v.Error = runPublic(v)
		built = append(built, v)
	}
	if *update {
		b, err := json.MarshalIndent(built, "", " ")
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(publicVectorFile, append(b, '\n'), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	raw, err := os.ReadFile(publicVectorFile)
	if err != nil {
		t.Fatalf("%v (run with -update once)", err)
	}
	var file []publicVector
	if err := json.Unmarshal(raw, &file); err != nil {
		t.Fatal(err)
	}
	if len(file) != len(built) {
		t.Fatalf("file has %d vectors, code %d", len(file), len(built))
	}
	for i, v := range file {
		got, errS := runPublic(v) // replay from the file's own JSON, as the cloud does
		gb, _ := json.Marshal(got)
		wb, _ := json.Marshal(v.Want)
		bb, _ := json.Marshal(built[i].Want)
		if errS != v.Error || string(gb) != string(wb) {
			t.Errorf("%s: replay differs\n got %s %q\nwant %s %q", v.Name, gb, errS, wb, v.Error)
		}
		if v.Name != built[i].Name || string(wb) != string(bb) {
			t.Errorf("%s: file is stale against the Go cases (run -update after an intended change)", v.Name)
		}
	}
	// spot checks independent of the file
	if n := len(built[1].Want.Days); n != 2 || len(built[1].Want.Days[1].Services) == 0 {
		t.Fatalf("online vector days = %d", n)
	}
	for _, s := range built[1].Want.Days[1].Services {
		if len(s.Slots) != 0 {
			t.Errorf("horizon 1 day: day 2 still offers %s", s.SKU)
		}
	}
	if built[2].Error != "" || len(built[2].Want.Days) != 2 {
		t.Fatalf("dst vector: %q", built[2].Error)
	}
}
