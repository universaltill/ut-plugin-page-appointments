package online_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"
	_ "time/tzdata"

	"github.com/universaltill/ut-plugin-page-appointments/src/engine"
	"github.com/universaltill/ut-plugin-page-appointments/src/money"
	"github.com/universaltill/ut-plugin-page-appointments/src/online"
	"github.com/universaltill/ut-plugin-page-appointments/src/store"
	"github.com/universaltill/ut-plugin-page-appointments/src/store/memdb"
)

var ctx = context.Background()

type clock struct{ t time.Time }

func (c *clock) Now() time.Time { return c.t }

// Wednesday 2026-01-14 09:00 UTC; London is on GMT.
var now = time.Date(2026, 1, 14, 9, 0, 0, 0, time.UTC)

const (
	bid  = "9f2c0a1b3c4d5e6f708192a3b4c5d6e7"
	bid2 = "aaaa0a1b3c4d5e6f708192a3b4c5d6e7"
)

type rig struct {
	repo *store.Repository
	clk  *clock
	h    online.Handler
	n    int
}

func newRig(t *testing.T) *rig {
	t.Helper()
	r := &rig{clk: &clock{now}}
	ids := func() string { r.n++; return fmt.Sprintf("id-%d", r.n) }
	r.repo = store.New(memdb.New(), r.clk, ids, "main")
	hours := map[time.Weekday][]engine.Window{}
	for d := time.Monday; d <= time.Friday; d++ {
		hours[d] = []engine.Window{{StartMin: 9 * 60, EndMin: 17 * 60}}
	}
	must(t, r.repo.SaveResource(ctx, store.ResourceRecord{Resource: engine.Resource{ID: "st1", Kind: "staff", Active: true}, DisplayName: "Ana"}))
	must(t, r.repo.SetWorkingHours(ctx, "st1", hours))
	must(t, r.repo.SaveResource(ctx, store.ResourceRecord{Resource: engine.Resource{ID: "st2", Kind: "staff", Active: true}, DisplayName: "Bo"}))
	must(t, r.repo.SetWorkingHours(ctx, "st2", hours))
	must(t, r.repo.SaveService(ctx, engine.Service{SKU: "cut", DurationMin: 30, ResourceIDs: []string{"st1"}, Active: true}))
	must(t, r.repo.SaveService(ctx, engine.Service{SKU: "gone", DurationMin: 30, All: true, Active: true})) // not in the catalogue
	r.h = online.Handler{Repo: r.repo, IDs: ids, OriginTill: "main", Clock: r.clk,
		Services: func() ([]online.Service, error) {
			svcs, err := r.repo.Services(ctx)
			var out []online.Service
			for _, s := range svcs {
				if s.SKU == "cut" {
					out = append(out, online.Service{Service: s, Name: "Cut", Price: money.FromMinor(2700)})
				}
			}
			return out, err
		}}
	return r
}

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

// ev is a request for the cut with st1 on Thursday 15 January at h:m.
func ev(id string, h, m int, edit ...func(map[string]any)) []byte {
	s := time.Date(2026, 1, 15, h, m, 0, 0, time.UTC)
	p := map[string]any{"v": 1, "booking_id": id, "cloud_seq": 17, "status": "requested", "confirmed_by": "",
		"sku": "cut", "resource_id": "st1", "starts_at": s.Format(time.RFC3339), "ends_at": s.Add(30 * time.Minute).Format(time.RFC3339),
		"first_name": "Alex", "price_minor": 2500, "currency": "GBP",
		"created_at": now.Format(time.RFC3339), "expires_at": now.Add(2 * time.Hour).Format(time.RFC3339)}
	for _, f := range edit {
		f(p)
	}
	b, _ := json.Marshal(p)
	return b
}

func set(k string, v any) func(map[string]any) { return func(p map[string]any) { p[k] = v } }

func (r *rig) send(t *testing.T, raw []byte) string {
	t.Helper()
	out, err := r.h.Created(ctx, raw)
	if err != nil {
		t.Fatalf("Created: %v", err)
	}
	return string(out)
}

func (r *rig) day(t *testing.T) []store.Booking {
	t.Helper()
	bs, err := r.repo.Current(ctx, time.Date(2026, 1, 15, 0, 0, 0, 0, time.UTC), time.Date(2026, 1, 16, 0, 0, 0, 0, time.UTC), "")
	must(t, err)
	return bs
}

func TestRequestedFreeSlotIsBookedLikeATillBooking(t *testing.T) {
	r := newRig(t)
	if got := r.send(t, ev(bid, 10, 0)); got != `{"result":"accepted"}` {
		t.Fatalf("reply %s", got)
	}
	bs := r.day(t)
	if len(bs) != 1 {
		t.Fatalf("bookings: %+v", bs)
	}
	b := bs[0]
	if b.ID != bid || b.Source != "own" || b.OriginTillID != "main" || b.ResourceID != "st1" || b.State != engine.Booked ||
		b.FirstName != "Alex" || b.Currency != "GBP" || b.End.Sub(b.Start) != 30*time.Minute || !b.CreatedAt.Equal(now) {
		t.Fatalf("booking: %+v", b)
	}
	// the till's catalogue is the price truth, never the cloud's figure
	if len(b.Lines) != 1 || b.Lines[0].SKU != "cut" || b.Lines[0].Name != "Cut" || b.Lines[0].Amount.Minor() != 2700 {
		t.Fatalf("lines: %+v", b.Lines)
	}
	o, found, err := r.repo.OnlineBooking(ctx, bid)
	if err != nil || !found || o.AppointmentID != bid || o.CloudSeq != 17 || o.Status != "requested" || o.ConfirmedBy != "main_till" {
		t.Fatalf("online row: %+v %v %v", o, found, err)
	}
	if got, ok, _ := r.repo.OnlineOf(ctx, bid); !ok || got.BookingID != bid {
		t.Fatalf("the booking is not findable from its appointment: %+v", got)
	}
	evs, _ := r.repo.Events(ctx, bid)
	if len(evs) != 1 || evs[0].Kind != engine.KindStateChange || evs[0].ToState != engine.Booked {
		t.Fatalf("events: %+v", evs)
	}
}

func TestReplayAnswersTheSameAndWritesNothing(t *testing.T) {
	r := newRig(t)
	first := r.send(t, ev(bid, 10, 0))
	r.clk.t = now.Add(3 * time.Hour) // past expires_at: a replay must not turn into "expired"
	for i := 0; i < 3; i++ {
		if got := r.send(t, ev(bid, 10, 0)); got != first {
			t.Fatalf("replay %d answered %s, first was %s", i, got, first)
		}
	}
	if bs := r.day(t); len(bs) != 1 {
		t.Fatalf("replay wrote a booking: %+v", bs)
	}
	// even a replay that now carries other content keeps the first answer
	if got := r.send(t, ev(bid, 11, 0)); got != first || len(r.day(t)) != 1 {
		t.Fatalf("changed replay: %s", got)
	}
}

func TestTakenSlotIsDeclinedAndStaysDeclined(t *testing.T) {
	r := newRig(t)
	desk, err := r.repo.Create(ctx, store.NewBooking{FirstName: "Sam", ActorUserID: "u1", Appointment: engine.Appointment{ResourceID: "st1",
		Start: time.Date(2026, 1, 15, 10, 15, 0, 0, time.UTC), End: time.Date(2026, 1, 15, 10, 45, 0, 0, time.UTC),
		Lines: []engine.Line{{SKU: "cut", Name: "Cut", Qty: 1, DurationMin: 30}}}})
	must(t, err)
	const want = `{"result":"declined","reason":"slot_taken"}`
	if got := r.send(t, ev(bid, 10, 0)); got != want {
		t.Fatalf("reply %s", got)
	}
	if bs := r.day(t); len(bs) != 1 || bs[0].ID != desk.ID {
		t.Fatalf("a declined request stored something: %+v", bs)
	}
	if o, found, _ := r.repo.OnlineBooking(ctx, bid); !found || o.AppointmentID != "" || o.ConfirmedBy != "" {
		t.Fatalf("online row: %+v %v", o, found)
	}
	// the desk booking is cancelled; the cloud already told the client no
	_, err = r.repo.Transition(ctx, desk.ID, engine.TransitionInput{To: engine.CancelledByShop, ActorUserID: "u1"})
	must(t, err)
	if got := r.send(t, ev(bid, 10, 0)); got != want || len(r.day(t)) != 1 {
		t.Fatalf("replay after the slot freed: %s", got)
	}
}

func TestDeclineReasons(t *testing.T) {
	const unknown = `{"result":"declined","reason":"unknown_service"}`
	const taken = `{"result":"declined","reason":"slot_taken"}`
	const expired = `{"result":"declined","reason":"expired"}`
	cases := []struct {
		name string
		raw  []byte
		want string
	}{
		{"unknown sku", ev(bid, 10, 0, set("sku", "nope")), unknown},
		{"service not in the catalogue", ev(bid, 10, 0, set("sku", "gone")), unknown},
		{"unknown resource", ev(bid, 10, 0, set("resource_id", "st9")), unknown},
		{"resource does not do the service", ev(bid, 10, 0, set("resource_id", "st2")), unknown},
		{"outside working hours", ev(bid, 18, 0), taken},
		{"past expires_at", ev(bid, 10, 0, set("expires_at", now.Add(-time.Minute).Format(time.RFC3339))), expired},
		{"start already passed", ev(bid, 10, 0, set("starts_at", now.Add(-time.Hour).Format(time.RFC3339)),
			set("ends_at", now.Add(-30*time.Minute).Format(time.RFC3339))), expired},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			r := newRig(t)
			if got := r.send(t, c.raw); got != c.want {
				t.Fatalf("reply %s, want %s", got, c.want)
			}
			if bs := r.day(t); len(bs) != 0 {
				t.Fatalf("stored: %+v", bs)
			}
		})
	}
}

func TestInactiveResourceAndProtectedTimeDecline(t *testing.T) {
	r := newRig(t)
	_, err := r.repo.AddBlock(ctx, engine.ProtectedBlock{ResourceID: "st1", Type: "new",
		Start: time.Date(2026, 1, 15, 14, 0, 0, 0, time.UTC).AddDate(0, 0, 7), End: time.Date(2026, 1, 15, 15, 0, 0, 0, time.UTC).AddDate(0, 0, 7)})
	must(t, err)
	s := time.Date(2026, 1, 22, 14, 0, 0, 0, time.UTC)
	raw := ev(bid, 0, 0, set("starts_at", s.Format(time.RFC3339)), set("ends_at", s.Add(30*time.Minute).Format(time.RFC3339)),
		set("expires_at", ""))
	if got := r.send(t, raw); got != `{"result":"declined","reason":"slot_taken"}` {
		t.Fatalf("a locked protected time was booked online: %s", got)
	}
	must(t, r.repo.SaveResource(ctx, store.ResourceRecord{Resource: engine.Resource{ID: "st1", Kind: "staff", Active: false}, DisplayName: "Ana"}))
	if got := r.send(t, ev(bid2, 10, 0)); got != `{"result":"declined","reason":"unknown_service"}` {
		t.Fatalf("an inactive person was booked: %s", got)
	}
}

func TestConfirmedByCloudIsNeverRefused(t *testing.T) {
	r := newRig(t)
	desk, err := r.repo.Create(ctx, store.NewBooking{FirstName: "Sam", ActorUserID: "u1", Appointment: engine.Appointment{ResourceID: "st1",
		Start: time.Date(2026, 1, 15, 10, 15, 0, 0, time.UTC), End: time.Date(2026, 1, 15, 10, 45, 0, 0, time.UTC),
		Lines: []engine.Line{{SKU: "cut", Name: "Cut", Qty: 1, DurationMin: 30}}}})
	must(t, err)
	confirmed := []func(map[string]any){set("status", "confirmed"), set("confirmed_by", "cloud"), set("expires_at", "")}
	const dbl = `{"result":"accepted","double_booked":true}`
	if got := r.send(t, ev(bid, 10, 0, confirmed...)); got != dbl {
		t.Fatalf("reply %s", got)
	}
	bs := r.day(t)
	if len(bs) != 2 {
		t.Fatalf("both bookings must be stored: %+v", bs)
	}
	evs, _ := r.repo.Events(ctx, bid)
	flagged := false
	for _, e := range evs {
		if e.Kind == engine.KindConflictOverride && len(e.ConflictingIDs) == 1 && e.ConflictingIDs[0] == desk.ID && e.ActorUserID != "" {
			flagged = true
		}
	}
	if !flagged {
		t.Fatalf("the overlap is not flagged the way a forced overlap is: %+v", evs)
	}
	if o, _, _ := r.repo.OnlineBooking(ctx, bid); o.ConfirmedBy != "cloud" || o.Status != "confirmed" {
		t.Fatalf("online row: %+v", o)
	}
	if got := r.send(t, ev(bid, 10, 0, confirmed...)); got != dbl || len(r.day(t)) != 2 {
		t.Fatalf("replay: %s", got)
	}
	// a free time is simply booked
	if got := r.send(t, ev(bid2, 14, 0, confirmed...)); got != `{"result":"accepted","double_booked":false}` {
		t.Fatalf("free confirmed: %s", got)
	}
	// and a service the till no longer knows, outside hours, is still stored
	third := "bbbb0a1b3c4d5e6f708192a3b4c5d6e7"
	more := append([]func(map[string]any){set("sku", "old-sku"), set("resource_id", "st2")}, confirmed...)
	if got := r.send(t, ev(third, 20, 0, more...)); got != `{"result":"accepted","double_booked":false}` {
		t.Fatalf("unknown service confirmed: %s", got)
	}
	b, err := r.repo.Get(ctx, third)
	if err != nil || b.ResourceID != "st2" || b.End.Sub(b.Start) != 30*time.Minute || b.Lines[0].SKU != "old-sku" || b.Lines[0].Amount.Minor() != 2500 {
		t.Fatalf("stored: %+v %v", b, err)
	}
}

func TestBadEventsFailAndStoreNothing(t *testing.T) {
	bad := map[string][]byte{
		"not json":       []byte(`{`),
		"other version":  ev(bid, 10, 0, set("v", 2)),
		"id not hex":     ev("../../etc", 10, 0),
		"id too short":   ev("abc", 10, 0),
		"unknown status": ev(bid, 10, 0, set("status", "paid")),
		"bad start":      ev(bid, 10, 0, set("starts_at", "tomorrow")),
		"end not after":  ev(bid, 10, 0, set("ends_at", "2026-01-15T09:00:00Z")),
		"no sku":         ev(bid, 10, 0, set("sku", "")),
		"no resource":    ev(bid, 10, 0, set("resource_id", "")),
		"confirmed by the till in an instant booking": ev(bid, 10, 0, set("status", "confirmed"), set("confirmed_by", "main_till")),
	}
	for name, raw := range bad {
		t.Run(name, func(t *testing.T) {
			r := newRig(t)
			out, err := r.h.Created(ctx, raw)
			if !errors.Is(err, online.ErrBadEvent) || out != nil {
				t.Fatalf("got %s, %v; want ErrBadEvent", out, err)
			}
			if bs := r.day(t); len(bs) != 0 {
				t.Fatalf("stored: %+v", bs)
			}
			if _, found, _ := r.repo.OnlineBooking(ctx, bid); found {
				t.Fatal("a bad event left an online row")
			}
		})
	}
}

func TestFirstNameNeverCarriesContact(t *testing.T) {
	r := newRig(t)
	r.send(t, ev(bid, 10, 0, set("first_name", " Alex 07700900123 a@b.c "+strings.Repeat("x", 60))))
	b, err := r.repo.Get(ctx, bid)
	must(t, err)
	if strings.ContainsAny(b.FirstName, "0123456789@") || len([]rune(b.FirstName)) > 40 || !strings.HasPrefix(b.FirstName, "Alex") {
		t.Fatalf("first name %q", b.FirstName)
	}
}

// A crash after the appointment row and before the answer row: the next
// delivery finds the appointment and answers accepted, without a second row.
func TestCrashBetweenTheBookingAndTheAnswer(t *testing.T) {
	r := newRig(t)
	_, err := r.repo.Create(ctx, store.NewBooking{FirstName: "Alex", Appointment: engine.Appointment{ID: bid, ResourceID: "st1",
		Start: time.Date(2026, 1, 15, 10, 0, 0, 0, time.UTC), End: time.Date(2026, 1, 15, 10, 30, 0, 0, time.UTC),
		Lines: []engine.Line{{SKU: "cut", Name: "Cut", Qty: 1, Amount: money.FromMinor(2700), DurationMin: 30}}}})
	must(t, err)
	if got := r.send(t, ev(bid, 10, 0)); got != `{"result":"accepted"}` {
		t.Fatalf("reply %s", got)
	}
	if bs := r.day(t); len(bs) != 1 {
		t.Fatalf("bookings: %+v", bs)
	}
	if o, found, _ := r.repo.OnlineBooking(ctx, bid); !found || o.AppointmentID != bid {
		t.Fatalf("the answer row was not written on the retry: %+v", o)
	}
}

func TestTwoRequestsForOneSlotGiveOneBooking(t *testing.T) {
	r := newRig(t)
	a, b := r.send(t, ev(bid, 10, 0)), r.send(t, ev(bid2, 10, 0, set("cloud_seq", 18)))
	if a != `{"result":"accepted"}` || b != `{"result":"declined","reason":"slot_taken"}` || len(r.day(t)) != 1 {
		t.Fatalf("%s / %s / %d bookings", a, b, len(r.day(t)))
	}
}
