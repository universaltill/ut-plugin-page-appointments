package feed

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"
	_ "time/tzdata"

	"github.com/universaltill/ut-plugin-page-appointments/src/engine"
)

// strictProjection mirrors ut-cloud internal/bookinghost.Projection (the
// contract of 2026-12-23, section A). The cloud decodes strictly, so a field
// this mirror does not know fails the test the way it would fail the upload.
type strictProjection struct {
	Rev           int64     `json:"rev"`
	AsOf          time.Time `json:"as_of"`
	EngineVersion string    `json:"engine_version"`
	Timezone      string    `json:"timezone"`
	Policy        struct {
		Mode               string `json:"mode"`
		StepMin            int    `json:"step_min"`
		LeadMin            int    `json:"lead_min"`
		HorizonDays        int    `json:"horizon_days"`
		RequestTTLMin      int    `json:"request_ttl_min"`
		InstantMaxAgeHours int    `json:"instant_max_age_hours"`
		InstantMinLeadMin  int    `json:"instant_min_lead_min"`
	} `json:"policy"`
	Resources []struct {
		ID     string `json:"id"`
		Label  string `json:"label"`
		Kind   string `json:"kind"`
		Active bool   `json:"active"`
	} `json:"resources"`
	Hours []struct {
		ResourceID string `json:"resource_id"`
		Weekday    int    `json:"weekday"`
		Start      string `json:"start"`
		End        string `json:"end"`
	} `json:"hours"`
	Services []struct {
		SKU           string   `json:"sku"`
		Name          string   `json:"name"`
		PriceMinor    int64    `json:"price_minor"`
		Currency      string   `json:"currency"`
		ActiveMin     int      `json:"active_min"`
		ProcessingMin int      `json:"processing_min"`
		BufferMin     int      `json:"buffer_min"`
		ResourceIDs   []string `json:"resource_ids"`
		Online        bool     `json:"online"`
	} `json:"services"`
	Busy []struct {
		ResourceID string    `json:"resource_id"`
		Start      time.Time `json:"start"`
		End        time.Time `json:"end"`
	} `json:"busy"`
	Released      []string   `json:"released,omitempty"`
	ReleasedMoved []MovedRow `json:"released_moved,omitempty"`
}

func decodeStrict(t *testing.T, b []byte) strictProjection {
	t.Helper()
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.DisallowUnknownFields()
	var p strictProjection
	if err := dec.Decode(&p); err != nil {
		t.Fatalf("the cloud would refuse this snapshot: %v\n%s", err, b)
	}
	return p
}

func london(t *testing.T) *time.Location {
	t.Helper()
	loc, err := time.LoadLocation("Europe/London")
	if err != nil {
		t.Fatal(err)
	}
	return loc
}

func weekHours(w ...engine.Window) map[time.Weekday][]engine.Window {
	out := map[time.Weekday][]engine.Window{}
	for d := time.Monday; d <= time.Friday; d++ {
		out[d] = append([]engine.Window(nil), w...)
	}
	return out
}

// Wednesday 2026-01-14 09:00 UTC (London is on GMT).
var now = time.Date(2026, 1, 14, 9, 0, 0, 0, time.UTC)

func shop(t *testing.T) Input {
	t.Helper()
	ana := engine.Resource{ID: "st1", Kind: engine.ResourceStaff, Active: true,
		WorkingHours: weekHours(engine.Window{StartMin: 9 * 60, EndMin: 17*60 + 30}),
		Breaks:       map[time.Weekday][]engine.Window{time.Wednesday: {{StartMin: 13 * 60, EndMin: 14 * 60}}}}
	room := engine.Resource{ID: "room1", Kind: engine.ResourceRoom, Active: true,
		WorkingHours: weekHours(engine.Window{StartMin: 9 * 60, EndMin: 17 * 60})}
	cut := engine.Service{SKU: "cut", DurationMin: 30, BufferMin: 10, All: true, Active: true}
	at := func(h, m int) time.Time { return time.Date(2026, 1, 15, h, m, 0, 0, time.UTC) }
	return Input{
		Now: now, Zone: london(t), ZoneName: "Europe/London", Version: "0.6.0", Mode: "request",
		StepMin: 15, LeadMin: 60, HorizonDays: 7, Currency: "GBP",
		Resources: []Resource{{Resource: ana, Label: "Ana"}, {Resource: room, Label: "Room 1"}},
		Services:  []Service{{Service: cut, Name: "Cut", PriceMinor: 2500}},
		Existing: []engine.Appointment{
			{ID: "secret-booking-id", ResourceID: "st1", Start: at(10, 0), End: at(10, 30), BufferMin: 10, State: engine.Booked},
			{ID: "gone", ResourceID: "st1", Start: at(12, 0), End: at(12, 30), State: engine.CancelledByClient},
			{ID: "noshow", ResourceID: "st1", Start: at(15, 0), End: at(15, 30), State: engine.NoShow},
		},
	}
}

func build(t *testing.T, in Input) (Projection, []byte) {
	t.Helper()
	p, err := Build(in)
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	b, err := Encode(p)
	if err != nil {
		t.Fatalf("Encode: %v", err)
	}
	return p, b
}

func TestBuildIsExactlyTheContractShape(t *testing.T) {
	_, raw := build(t, shop(t))
	p := decodeStrict(t, raw)
	if p.Rev != now.Unix() || !p.AsOf.Equal(now) || p.EngineVersion != "0.6.0" || p.Timezone != "Europe/London" {
		t.Fatalf("head: %+v", p)
	}
	if !strings.Contains(string(raw), `"as_of":"2026-01-14T09:00:00Z"`) {
		t.Fatalf("as_of is not RFC 3339 UTC: %s", raw)
	}
	pol := p.Policy
	if pol.Mode != "request" || pol.StepMin != 15 || pol.LeadMin != 60 || pol.HorizonDays != 7 ||
		pol.RequestTTLMin != 120 || pol.InstantMaxAgeHours != 24 || pol.InstantMinLeadMin != 180 {
		t.Fatalf("policy: %+v", pol)
	}
	// only who serves is listed: the room is never offered
	if len(p.Resources) != 1 || p.Resources[0].ID != "st1" || p.Resources[0].Label != "Ana" || !p.Resources[0].Active {
		t.Fatalf("resources: %+v", p.Resources)
	}
	// Wednesday's break splits the day in two windows; other days have one
	var wed []string
	for _, h := range p.Hours {
		if h.ResourceID != "st1" {
			t.Fatalf("hours of an unlisted resource: %+v", h)
		}
		if h.Weekday == 3 {
			wed = append(wed, h.Start+"-"+h.End)
		}
	}
	if len(p.Hours) != 6 || strings.Join(wed, ",") != "09:00-13:00,14:00-17:30" {
		t.Fatalf("hours: %+v", p.Hours)
	}
	if len(p.Services) != 1 {
		t.Fatalf("services: %+v", p.Services)
	}
	s := p.Services[0]
	if s.SKU != "cut" || s.Name != "Cut" || s.PriceMinor != 2500 || s.Currency != "GBP" || s.ActiveMin != 30 ||
		s.ProcessingMin != 0 || s.BufferMin != 10 || len(s.ResourceIDs) != 1 || s.ResourceIDs[0] != "st1" || !s.Online {
		t.Fatalf("service: %+v", s)
	}
	// one live booking, its buffer included; cancelled and no-show are not busy
	if len(p.Busy) != 1 || p.Busy[0].ResourceID != "st1" ||
		!p.Busy[0].Start.Equal(time.Date(2026, 1, 15, 10, 0, 0, 0, time.UTC)) ||
		!p.Busy[0].End.Equal(time.Date(2026, 1, 15, 10, 40, 0, 0, time.UTC)) {
		t.Fatalf("busy: %+v", p.Busy)
	}
	for _, leak := range []string{"secret-booking-id", "gone", "noshow", "Room", "reason"} {
		if strings.Contains(string(raw), leak) {
			t.Fatalf("%q leaked into the snapshot: %s", leak, raw)
		}
	}
}

func TestEmptyListsAreArraysNeverNull(t *testing.T) {
	in := shop(t)
	in.Existing, in.Services = nil, nil
	_, raw := build(t, in)
	if strings.Contains(string(raw), "null") {
		t.Fatalf("null in the snapshot: %s", raw)
	}
}

func TestNoResourceThatServesIsNoSnapshot(t *testing.T) {
	in := shop(t)
	in.Resources = in.Resources[1:] // the room only
	if _, err := Build(in); err != ErrNothingToOffer {
		t.Fatalf("got %v, want ErrNothingToOffer", err)
	}
}

func TestChairsServeInAShopWithNoPerson(t *testing.T) {
	in := shop(t)
	in.Resources = []Resource{{Resource: engine.Resource{ID: "ch1", Kind: engine.ResourceChair, Active: true,
		WorkingHours: weekHours(engine.Window{StartMin: 600, EndMin: 720})}, Label: "Chair 1"}}
	in.Existing = nil
	p, _ := build(t, in)
	if len(p.Resources) != 1 || p.Resources[0].ID != "ch1" {
		t.Fatalf("resources: %+v", p.Resources)
	}
}

func TestTimeOffProtectedTimesAndRotaAreBusy(t *testing.T) {
	in := shop(t)
	in.Existing = nil
	in.HorizonDays = 14
	st := &in.Resources[0]
	st.Breaks = nil
	// week A works Monday to Friday, week B not at all
	st.Rota = &engine.Rota{Anchor: engine.Date{Y: 2026, M: 1, D: 12}, Weeks: []map[time.Weekday][]engine.Window{
		weekHours(engine.Window{StartMin: 540, EndMin: 1020}), {}}}
	st.TimeOff = []engine.TimeOff{{From: time.Date(2026, 1, 16, 0, 0, 0, 0, time.UTC), To: time.Date(2026, 1, 17, 0, 0, 0, 0, time.UTC), Reason: "holiday"}}
	in.Blocks = []engine.ProtectedBlock{{ID: "b1", ResourceID: "st1", Type: "new",
		Start: time.Date(2026, 1, 16, 9, 0, 0, 0, time.UTC).AddDate(0, 0, 11), End: time.Date(2026, 1, 16, 10, 0, 0, 0, time.UTC).AddDate(0, 0, 11)}}
	p, raw := build(t, in)
	has := func(from, to time.Time) bool {
		for _, b := range p.Busy {
			if b.ResourceID == "st1" && !b.Start.After(from) && !b.End.Before(to) {
				return true
			}
		}
		return false
	}
	d := func(day, h int) time.Time { return time.Date(2026, 1, day, h, 0, 0, 0, time.UTC) }
	if !has(d(16, 0), d(17, 0)) {
		t.Fatalf("time off is not busy: %s", raw)
	}
	if !has(d(19, 9), d(19, 17)) { // Monday of week B: the weekly hours say open, the rota says off
		t.Fatalf("the rota's off week is not busy: %s", raw)
	}
	if has(d(15, 9), d(15, 10)) { // Thursday of week A is worked
		t.Fatalf("a worked day is busy: %s", raw)
	}
	if !has(d(27, 9), d(27, 10)) {
		t.Fatalf("a locked protected time is not busy: %s", raw)
	}
	if strings.Contains(string(raw), "holiday") || strings.Contains(string(raw), "b1") {
		t.Fatalf("a reason or a block id leaked: %s", raw)
	}
	for _, b := range p.Busy {
		if !b.End.After(b.Start) || b.End.Sub(b.Start) > 31*24*time.Hour {
			t.Fatalf("bad busy interval %+v", b)
		}
	}
}

func TestLongTimeOffIsSplitUnder31Days(t *testing.T) {
	in := shop(t)
	in.Existing = nil
	in.HorizonDays = 90
	in.Resources[0].TimeOff = []engine.TimeOff{{From: now.AddDate(0, 0, 2), To: now.AddDate(0, 0, 80)}}
	p, _ := build(t, in)
	var total time.Duration
	for _, b := range p.Busy {
		if b.End.Sub(b.Start) > 31*24*time.Hour {
			t.Fatalf("interval longer than 31 days: %+v", b)
		}
		total += b.End.Sub(b.Start)
	}
	if total != 78*24*time.Hour {
		t.Fatalf("time off covered %v, want 78 days", total)
	}
}

func TestBoundsAreClamped(t *testing.T) {
	in := shop(t)
	in.StepMin, in.LeadMin, in.HorizonDays, in.Mode = 1, -5, 999, "weird"
	in.Resources[0].Label = strings.Repeat("é", 60) // 120 bytes
	in.Resources = append(in.Resources, Resource{Resource: engine.Resource{ID: "bad id!", Kind: engine.ResourceStaff, Active: true}, Label: "X"})
	in.Services = append(in.Services,
		Service{Service: engine.Service{SKU: "long", DurationMin: 800, All: true, Active: true}, Name: "Long", PriceMinor: 1},
		Service{Service: engine.Service{SKU: "off", DurationMin: 30, All: true}, Name: "Off", PriceMinor: 1},
		Service{Service: engine.Service{SKU: "bad sku", DurationMin: 30, All: true, Active: true}, Name: "Bad", PriceMinor: 1})
	p, raw := build(t, in)
	if p.Policy.StepMin != 5 || p.Policy.LeadMin != 0 || p.Policy.HorizonDays != 180 || p.Policy.Mode != "request" {
		t.Fatalf("policy: %+v", p.Policy)
	}
	if len(p.Resources) != 1 || len(p.Resources[0].Label) > 64 || !strings.HasPrefix(p.Resources[0].Label, "é") {
		t.Fatalf("resources: %+v", p.Resources)
	}
	if len(p.Services) != 1 || p.Services[0].SKU != "cut" {
		t.Fatalf("services: %s", raw)
	}
}

func TestTooManyBusyRowsShortensTheHorizon(t *testing.T) {
	in := shop(t)
	in.HorizonDays = 180
	in.Resources[0].WorkingHours = map[time.Weekday][]engine.Window{}
	for d := time.Sunday; d <= time.Saturday; d++ {
		in.Resources[0].WorkingHours[d] = []engine.Window{{StartMin: 0, EndMin: 1439}}
	}
	in.Resources[0].Breaks = nil
	in.Existing = nil
	for i := 0; i < 180*40; i++ { // 40 short visits a day
		s := time.Date(2026, 1, 14, 0, 0, 0, 0, time.UTC).Add(time.Duration(i*36) * time.Minute)
		in.Existing = append(in.Existing, engine.Appointment{ID: fmt.Sprint("a", i), ResourceID: "st1", Start: s, End: s.Add(20 * time.Minute), State: engine.Booked})
	}
	p, raw := build(t, in)
	if len(p.Busy) > MaxBusy || len(raw) > MaxBytes {
		t.Fatalf("%d busy rows, %d bytes", len(p.Busy), len(raw))
	}
	if p.Policy.HorizonDays >= 180 || p.Policy.HorizonDays < 1 {
		t.Fatalf("horizon %d was not shortened", p.Policy.HorizonDays)
	}
	// every day the cloud may offer is fully described
	end := time.Date(2026, 1, 14+p.Policy.HorizonDays+1, 0, 0, 0, 0, london(t)) // local midnight (BST from 29 March)
	last := p.Busy[len(p.Busy)-1]
	if last.End.Before(end.Add(-37 * time.Minute)) {
		t.Fatalf("busy stops at %v, the horizon ends %v", last.End, end)
	}
}

func TestHashIgnoresRevAndAsOfOnly(t *testing.T) {
	in := shop(t)
	a, _ := build(t, in)
	in.Now = in.Now.Add(15 * time.Minute)
	b, _ := build(t, in)
	if Hash(a) != Hash(b) {
		t.Fatal("the hash moved with the clock alone")
	}
	in.Existing = append(in.Existing, engine.Appointment{ID: "n", ResourceID: "st1",
		Start: time.Date(2026, 1, 16, 10, 0, 0, 0, time.UTC), End: time.Date(2026, 1, 16, 10, 30, 0, 0, time.UTC), State: engine.Booked})
	c, _ := build(t, in)
	if Hash(a) == Hash(c) {
		t.Fatal("a new booking did not change the hash")
	}
}

func TestBuildIsDeterministic(t *testing.T) {
	in := shop(t)
	_, a := build(t, in)
	in.Resources[0], in.Resources[1] = in.Resources[1], in.Resources[0]
	in.Existing[0], in.Existing[2] = in.Existing[2], in.Existing[0]
	_, b := build(t, in)
	if string(a) != string(b) {
		t.Fatalf("input order changed the snapshot:\n%s\n%s", a, b)
	}
}

// Cancel from the till (ut-docs#8692): the feed lists the cloud's own booking
// ids whose visit no longer holds its time. With none to list the field is
// absent, so the bytes are what they were before the field existed; a list
// changes the content hash, so the cancel is uploaded at once.
func TestReleasedIdsAreListedBoundedAndHashed(t *testing.T) {
	a, b := strings.Repeat("ab", 16), strings.Repeat("cd", 16)
	plain, rawPlain := build(t, shop(t))
	if strings.Contains(string(rawPlain), "released") || plain.Released != nil {
		t.Fatalf("no released visit, yet the feed has the field: %s", rawPlain)
	}
	in := shop(t)
	in.Released = []string{b, a, b, "ABCDEFABCDEFABCDEFABCDEFABCDEFAB", "desk-booking-1", "", a + "0", strings.Repeat("9", 31)}
	p, raw := build(t, in)
	if got := decodeStrict(t, raw).Released; len(got) != 2 || got[0] != b || got[1] != a {
		t.Fatalf("released = %v, want the two cloud ids in the given order", got)
	}
	if !strings.Contains(string(raw), `"released":["`+b+`","`+a+`"]`) {
		t.Fatalf("wire shape: %s", raw)
	}
	for _, leak := range []string{"secret-booking-id", "desk-booking-1", "gone", "noshow"} {
		if strings.Contains(string(raw), leak) {
			t.Fatalf("the feed carries a local id %q: %s", leak, raw)
		}
	}
	if Hash(p) == Hash(plain) {
		t.Fatal("a released id did not change the content hash")
	}
	one := shop(t)
	one.Released = []string{a}
	if q, _ := build(t, one); Hash(q) == Hash(p) || Hash(q) == Hash(plain) {
		t.Fatal("another list has the same content hash")
	}
	// the same list at another moment is the same content
	later := shop(t)
	later.Released, later.Now = in.Released, in.Now.Add(time.Minute)
	if q, _ := build(t, later); Hash(q) != Hash(p) {
		t.Fatal("the hash depends on the moment")
	}
	many := shop(t)
	for i := 0; i < MaxReleased+40; i++ {
		many.Released = append(many.Released, fmt.Sprintf("%032x", i+1))
	}
	q, raw := build(t, many)
	if len(q.Released) != MaxReleased || q.Released[0] != many.Released[0] || q.Released[MaxReleased-1] != many.Released[MaxReleased-1] {
		t.Fatalf("%d released ids, want the first %d", len(q.Released), MaxReleased)
	}
	if len(raw) > MaxBytes {
		t.Fatalf("%d bytes", len(raw))
	}
}

// The clients' cut-off goes up only when the shop set one: a cloud that does
// not know the field refuses the whole snapshot (ut-docs#8351).
func TestSelfCutoffIsSentOnlyWhenSet(t *testing.T) {
	in := shop(t)
	p, err := Build(in)
	if err != nil {
		t.Fatal(err)
	}
	if b, _ := json.Marshal(p); strings.Contains(string(b), "self_cutoff_min") {
		t.Fatalf("sent without a setting: %s", b)
	}
	for set, want := range map[int]string{0: `"self_cutoff_min":0`, -1: `"self_cutoff_min":-1`, 120: `"self_cutoff_min":120`, 99999: `"self_cutoff_min":20160`} {
		in.SelfCutoffMin = &set
		p, err := Build(in)
		if err != nil {
			t.Fatal(err)
		}
		if b, _ := json.Marshal(p); !strings.Contains(string(b), want) {
			t.Errorf("%d: no %s in %s", set, want, b)
		}
	}
}

// A shop whose clients' details may reveal health data says so: the cloud
// then gives no client link and imports no client list (ut-docs#8351, #8286).
// Absent otherwise, so a cloud that does not know the field is only refused
// by such a shop.
func TestSpecialCategoryIsSentOnlyWhenTrue(t *testing.T) {
	in := shop(t)
	p, err := Build(in)
	if err != nil {
		t.Fatal(err)
	}
	if b, _ := json.Marshal(p); strings.Contains(string(b), "special_category") {
		t.Fatalf("sent for an ordinary shop: %s", b)
	}
	in.SpecialCategory = true
	if p, err = Build(in); err != nil {
		t.Fatal(err)
	}
	if b, _ := json.Marshal(p); !strings.Contains(string(b), `"special_category":true`) {
		t.Fatalf("not sent: %s", b)
	}
}
