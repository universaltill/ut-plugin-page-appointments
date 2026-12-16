package engine

import (
	"encoding/json"
	"flag"
	"os"
	"reflect"
	"testing"
	"time"
)

// Shared test vectors for engine v2 (ut-docs#8341, #8342). The file
// testdata/vectors_v2.json holds plain-JSON inputs and expected outputs, so
// another runner (the cloud, once the engine is its own module) can replay
// them. Regenerate after an intended change with:
//
//	go test ./src/engine -run 'TestVectors|TestPublicVectors' -update
//
// (the flag also rewrites testdata/public_availability_v1.json, the public
// availability vectors of public_test.go).
var update = flag.Bool("update", false, "rewrite the files under testdata/")

const vectorFile = "testdata/vectors_v2.json"

type vectorInput struct {
	Zone      string        `json:"zone"`
	Day       Date          `json:"day"`
	Now       time.Time     `json:"now"`
	Resources []Resource    `json:"resources"`
	Request   Request       `json:"request"`
	Existing  []Appointment `json:"existing,omitempty"`
	ExcludeID string        `json:"exclude_id,omitempty"`
	Rules     SlotRules     `json:"rules"`
	Policy    Policy        `json:"policy"`
}

type vectorSlot struct {
	Start         string   `json:"start"` // RFC 3339 UTC
	Resources     []string `json:"resources"`
	Protected     bool     `json:"protected,omitempty"`
	ProtectedType string   `json:"protected_type,omitempty"`
}

type vector struct {
	Name  string       `json:"name"`
	Input vectorInput  `json:"input"`
	Want  []vectorSlot `json:"want"`
	Error string       `json:"error,omitempty"`
}

func runVector(in vectorInput) ([]vectorSlot, string) {
	loc, err := time.LoadLocation(in.Zone)
	if err != nil {
		return nil, err.Error()
	}
	ss, err := VisitAvailability(loc, in.Day, in.Resources, in.Request, in.Existing, in.ExcludeID, in.Rules, in.Policy, in.Now)
	if err != nil {
		return nil, err.Error()
	}
	out := []vectorSlot{}
	for _, s := range ss {
		v := vectorSlot{Start: s.Start.UTC().Format(time.RFC3339), Protected: s.Protected, ProtectedType: s.ProtectedType}
		seen := map[string]bool{}
		for _, h := range s.Holds {
			if !seen[h.ResourceID] {
				seen[h.ResourceID] = true
				v.Resources = append(v.Resources, h.ResourceID)
			}
		}
		out = append(out, v)
	}
	return out, ""
}

func vectorCases(t *testing.T) []vectorInput {
	p1, c1, c2 := person("p1"), place("c1", ResourceChair), place("c2", ResourceChair)
	d1, d2, r1 := person("d1"), person("d2"), place("r1", ResourceRoom)
	colour := []Segment{seg(SegmentActive, 30), seg(SegmentProcessing, 30), seg(SegmentActive, 15)}
	exam := []Segment{seg(SegmentActive, 30)}
	brk := person("p1")
	brk.Breaks = map[time.Weekday][]Window{time.Wednesday: {{StartMin: 12 * 60, EndMin: 13 * 60}}}
	rota := person("p1")
	rota.Rota = &Rota{Anchor: Date{2026, time.January, 5}, Weeks: []map[time.Weekday][]Window{
		{time.Monday: {{StartMin: 9 * 60, EndMin: 17 * 60}}}, {time.Monday: {{StartMin: 13 * 60, EndMin: 17 * 60}}}}}
	blk := ProtectedBlock{ID: "blk1", ResourceID: "p1", Type: "emergency", Start: jan14(t, 15, 0), End: jan14(t, 16, 0)}
	dst := func(id, kind string) Resource { r := res(id, 0, 4*60); r.Kind = kind; return r }
	base := vectorInput{Zone: "Europe/London", Day: jan14Date, Now: jan14(t, 8, 0), Policy: DefaultPolicy()}
	with := func(f func(*vectorInput)) vectorInput { v := base; f(&v); return v }
	return []vectorInput{
		with(func(v *vectorInput) { // processing gap: a cut at 09:30 on p1 + c2
			v.Resources = []Resource{p1, c1, c2}
			v.Existing = []Appointment{booked(t, "colour", jan14(t, 9, 0), colour, p1, c1)}
			v.Request = visitReq(exam, ResourcePractitioner, ResourceChair)
		}),
		with(func(v *vectorInput) { // two practitioners, one room
			v.Resources = []Resource{d1, d2, r1}
			v.Existing = []Appointment{booked(t, "first", jan14(t, 10, 0), exam, d1, r1)}
			v.Request = visitReq(exam, ResourcePractitioner, ResourceRoom)
		}),
		with(func(v *vectorInput) { // a break blocks 11:45-12:59
			v.Resources = []Resource{brk}
			v.Request = visitReq(exam, ResourcePractitioner)
		}),
		with(func(v *vectorInput) { // week B Monday: from 13:00
			v.Resources = []Resource{rota}
			v.Day = Date{2026, time.January, 12}
			v.Now = time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
			v.Request = visitReq(exam, ResourcePractitioner)
		}),
		with(func(v *vectorInput) { // protected block, online, 24 h 1 min before: hidden
			v.Resources = []Resource{p1}
			v.Now = jan14(t, 14, 59).Add(-24 * time.Hour)
			v.Rules = SlotRules{Channel: ChannelOnline, Blocks: []ProtectedBlock{blk}}
			v.Request = visitReq(exam, ResourcePractitioner)
		}),
		with(func(v *vectorInput) { // same block, staff: shown, marked
			v.Resources = []Resource{p1}
			v.Now = jan14(t, 14, 59).Add(-24 * time.Hour)
			v.Rules = SlotRules{Blocks: []ProtectedBlock{blk}}
			v.Request = visitReq(exam, ResourcePractitioner)
		}),
		with(func(v *vectorInput) { // spring-forward day
			v.Resources = []Resource{dst("p1", ResourcePractitioner), dst("r1", ResourceRoom)}
			v.Day = Date{2026, time.March, 29}
			v.Now = time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
			v.Request = visitReq([]Segment{seg(SegmentActive, 60)}, ResourcePractitioner, ResourceRoom)
		}),
		with(func(v *vectorInput) { // fall-back day
			v.Resources = []Resource{dst("p1", ResourcePractitioner), dst("r1", ResourceRoom)}
			v.Day = Date{2026, time.October, 25}
			v.Now = time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
			v.Request = visitReq([]Segment{seg(SegmentActive, 60)}, ResourcePractitioner, ResourceRoom)
		}),
		with(func(v *vectorInput) { // one kind twice: invalid
			v.Resources = []Resource{p1, c1}
			v.Request = visitReq(exam, ResourceChair, ResourceChair)
		}),
	}
}

var vectorNames = []string{
	"processing_gap_second_client", "two_practitioners_one_room", "break_blocks_slots", "rota_week_b",
	"protected_online_hidden", "protected_staff_marked", "dst_spring_forward", "dst_fall_back", "duplicate_kind_invalid",
}

func TestVectors(t *testing.T) {
	ins := vectorCases(t)
	var built []vector
	for i, in := range ins {
		got, errS := runVector(in)
		built = append(built, vector{Name: vectorNames[i], Input: in, Want: got, Error: errS})
	}
	if *update {
		b, err := json.MarshalIndent(built, "", " ")
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(vectorFile, append(b, '\n'), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	raw, err := os.ReadFile(vectorFile)
	if err != nil {
		t.Fatalf("%v (run with -update once)", err)
	}
	var file []vector
	if err := json.Unmarshal(raw, &file); err != nil {
		t.Fatal(err)
	}
	if len(file) != len(built) {
		t.Fatalf("file has %d vectors, code %d", len(file), len(built))
	}
	for i, v := range file {
		// Replay from the file's own JSON inputs: what another runner does.
		got, errS := runVector(v.Input)
		if errS != v.Error || !reflect.DeepEqual(got, v.Want) {
			t.Errorf("%s: replay differs\n got %v %q\nwant %v %q", v.Name, got, errS, v.Want, v.Error)
		}
		if v.Name != built[i].Name || !reflect.DeepEqual(v.Want, built[i].Want) || v.Error != built[i].Error {
			t.Errorf("%s: file is stale against the Go cases (run -update after an intended change)", v.Name)
		}
	}
	// Spot checks that pin the acceptance values independently of the file.
	has := func(vs []vectorSlot, start string, rs ...string) bool {
		for _, s := range vs {
			if s.Start == start && reflect.DeepEqual(s.Resources, rs) {
				return true
			}
		}
		return false
	}
	if !has(built[0].Want, "2026-01-14T09:30:00Z", "p1", "c2") {
		t.Error("vector 0: no 09:30 on p1 + c2")
	}
	if has(built[1].Want, "2026-01-14T10:00:00Z", "d2", "r1") {
		t.Error("vector 1: d2 offered the busy room")
	}
	if has(built[4].Want, "2026-01-14T15:00:00Z", "p1") {
		t.Error("vector 4: protected 15:00 visible online")
	}
	if built[8].Error != "invalid" {
		t.Errorf("vector 8: %q", built[8].Error)
	}
}
