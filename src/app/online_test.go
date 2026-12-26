//go:build !wasip1

package app_test

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/universaltill/universal-till/sdk/plugin"

	"github.com/universaltill/ut-plugin-page-appointments/src/app"
	"github.com/universaltill/ut-plugin-page-appointments/src/engine"
	"github.com/universaltill/ut-plugin-page-appointments/src/feed"
	"github.com/universaltill/ut-plugin-page-appointments/src/store"
)

// onlineRig is a main till with the cloud records channel declared as the
// manifest declares it and online booking switched on by a manager.
func onlineRig(t *testing.T) (*rig, *plugin.FakeHost) {
	t.Helper()
	return onlineRigWith(t, app.HostCloud{})
}

// onlineRigWith is onlineRig with the cloud channel a test passes.
func onlineRigWith(t *testing.T, cloud app.Cloud) (*rig, *plugin.FakeHost) {
	t.Helper()
	h := plugin.NewFakeHost()
	h.SnapshotCollections = []string{"calendar"}
	h.CloudSnapshotMax = map[string]int{"availability": 262144}
	h.Settings["online_booking_enabled"] = "true"
	plugin.UseFakeHost(t, h)
	r := &rig{db: newRig(t).db, now: time.Date(2026, 1, 14, 9, 0, 0, 0, time.UTC)}
	r.h = app.Handlers(app.Deps{DB: r.db, Catalogue: cat{}, Receipts: rec{}, Pub: &pub{}, Records: app.HostRecords{},
		Cloud: cloud, Setting: plugin.SettingsGet,
		IDs: func() string { r.n++; return fmt.Sprintf("id-%d", r.n) }})
	repo := store.New(r.db, nil, nil, "main")
	ctx := context.Background()
	hours := map[time.Weekday][]engine.Window{}
	for d := time.Monday; d <= time.Friday; d++ {
		hours[d] = []engine.Window{{StartMin: 9 * 60, EndMin: 17 * 60}}
	}
	if err := repo.SaveResource(ctx, store.ResourceRecord{Resource: engine.Resource{ID: "st1", Kind: "staff", Active: true}, DisplayName: "Ana"}); err != nil {
		t.Fatal(err)
	}
	if err := repo.SetWorkingHours(ctx, "st1", hours); err != nil {
		t.Fatal(err)
	}
	if err := repo.SaveService(ctx, engine.Service{SKU: "cut", DurationMin: 30, All: true, Active: true}); err != nil {
		t.Fatal(err)
	}
	return r, h
}

func queued(t *testing.T, h *plugin.FakeHost) feed.Projection {
	t.Helper()
	raw, ok := h.CloudQueue["availability"]
	if !ok {
		t.Fatal("no availability snapshot was put")
	}
	dec := json.NewDecoder(strings.NewReader(string(raw)))
	dec.DisallowUnknownFields()
	var p feed.Projection
	if err := dec.Decode(&p); err != nil {
		t.Fatalf("snapshot: %v\n%s", err, raw)
	}
	return p
}

const onlineID = "9f2c0a1b3c4d5e6f708192a3b4c5d6e7"

func bookingEvent(id string, h, m int, edit ...func(map[string]any)) map[string]any {
	s := time.Date(2026, 1, 15, h, m, 0, 0, time.UTC)
	p := map[string]any{"v": 1, "booking_id": id, "cloud_seq": 3, "status": "requested", "confirmed_by": "",
		"sku": "cut", "resource_id": "st1", "starts_at": s.Format(time.RFC3339), "ends_at": s.Add(30 * time.Minute).Format(time.RFC3339),
		"first_name": "Alex", "price_minor": 2500, "currency": "GBP", "created_at": "2026-01-14T08:59:00Z", "expires_at": "2026-01-14T11:00:00Z"}
	for _, f := range edit {
		f(p)
	}
	return p
}

// The tick puts feed P once, then only when the content changes or six
// hours have passed (the cloud takes at most 12 uploads an hour).
func TestTickPutsTheFeedOnChangeAndEverySixHours(t *testing.T) {
	r, h := onlineRig(t)
	r.send(t, app.TickEvent, map[string]any{})
	p := queued(t, h)
	if p.Timezone != "Europe/London" || p.EngineVersion != app.Version || p.Policy.Mode != "request" ||
		len(p.Resources) != 1 || p.Resources[0].Label != "Ana" || len(p.Services) != 1 || p.Services[0].Name != "Cut" ||
		p.Services[0].PriceMinor != 2500 || len(p.Hours) != 5 || !p.AsOf.Equal(r.now) {
		t.Fatalf("feed: %+v", p)
	}
	if h.Calls["cloud_snapshot_put"] != 1 {
		t.Fatalf("%d puts", h.Calls["cloud_snapshot_put"])
	}
	for i := 0; i < 8; i++ { // two quiet hours: nothing changed, nothing sent
		r.now = r.now.Add(15 * time.Minute)
		r.send(t, app.TickEvent, map[string]any{})
	}
	if h.Calls["cloud_snapshot_put"] != 1 {
		t.Fatalf("an unchanged tick put the feed again (%d puts)", h.Calls["cloud_snapshot_put"])
	}
	r.now = r.now.Add(4*time.Hour + time.Minute) // six hours since the put: freshness
	r.send(t, app.TickEvent, map[string]any{})
	if h.Calls["cloud_snapshot_put"] != 2 || !queued(t, h).AsOf.Equal(r.now) {
		t.Fatalf("no freshness put after six hours (%d puts)", h.Calls["cloud_snapshot_put"])
	}
	// a desk change is put at once
	out := r.send(t, "ui.action.ask", map[string]any{"view": "appointments.settings", "action": "save_settings", "locale": "en",
		"operator": map[string]any{"user_id": "u1", "role": "manager"},
		"form": map[string]any{"slot_step_min": "30", "no_show_grace_min": "15", "late_cancel_hours": "24", "overrun_min": "5",
			"retention_days": "90", "shop_zone": "Europe/London", "currency": "GBP"}})
	if strings.Contains(out, "error") {
		t.Fatalf("save: %s", out)
	}
	if h.Calls["cloud_snapshot_put"] != 3 || queued(t, h).Policy.StepMin != 30 {
		t.Fatalf("the changed step was not put (%d puts, %+v)", h.Calls["cloud_snapshot_put"], queued(t, h).Policy)
	}
}

// Off (the default), a closed gate, a replica: nothing is queued and nothing
// fails; a closed gate is tried again on the next tick.
func TestFeedStaysHomeUnlessTheShopSwitchedItOn(t *testing.T) {
	r, h := onlineRig(t)
	delete(h.Settings, "online_booking_enabled") // never set: off
	r.send(t, app.TickEvent, map[string]any{})
	h.Settings["online_booking_enabled"] = "false"
	r.send(t, app.TickEvent, map[string]any{})
	if h.Calls["cloud_snapshot_put"] != 0 || len(h.CloudQueue) != 0 {
		t.Fatalf("the feed left the till while off: %d puts", h.Calls["cloud_snapshot_put"])
	}
	h.Settings["online_booking_enabled"] = "true"
	h.CloudBlocked = true // plan or first-party gate says no
	r.send(t, app.TickEvent, map[string]any{})
	if len(h.CloudQueue) != 0 {
		t.Fatal("queued through a closed gate")
	}
	h.CloudBlocked = false
	r.now = r.now.Add(15 * time.Minute)
	r.send(t, app.TickEvent, map[string]any{})
	if len(h.CloudQueue) != 1 {
		t.Fatal("the gate opened and the next tick did not put")
	}
	// the mode setting reaches the policy
	h.Settings["online_booking_mode"] = "pause"
	r.now = r.now.Add(15 * time.Minute)
	r.send(t, app.TickEvent, map[string]any{})
	if queued(t, h).Policy.Mode != "pause" {
		t.Fatalf("mode: %+v", queued(t, h).Policy)
	}
}

func TestFeedErrorsNeverBlockTheDesk(t *testing.T) {
	r, h := onlineRig(t)
	h.Deny["cloud_snapshot_put"] = true // an older install without the grant
	out := r.send(t, "ui.action.ask", map[string]any{"view": "appointments.day", "action": "queue_add", "locale": "en",
		"form": map[string]any{"first_name": "Sam", "service": "cut", "staff": "any"}})
	if !strings.Contains(out, "Sam added to the queue") {
		t.Fatalf("action failed with the cloud channel denied: %s", out)
	}
}

// The booking event books the visit, answers per the contract, shows on the
// till's calendar, and the feed then says the time is busy.
func TestBookingEventBooksAnswersAndRefreshesTheFeed(t *testing.T) {
	r, h := onlineRig(t)
	out := r.send(t, app.BookingCreatedEvent, bookingEvent(onlineID, 10, 0))
	if out != `{"result":"accepted"}` {
		t.Fatalf("reply %s", out)
	}
	p := queued(t, h)
	if len(p.Busy) != 1 || !p.Busy[0].Start.Equal(time.Date(2026, 1, 15, 10, 0, 0, 0, time.UTC)) || p.Busy[0].ResourceID != "st1" {
		t.Fatalf("the booked time is not busy in the feed: %+v", p.Busy)
	}
	if strings.Contains(string(h.CloudQueue["availability"]), "Alex") || strings.Contains(string(h.CloudQueue["availability"]), onlineID) {
		t.Fatal("the feed carries the client's name or the booking id")
	}
	// it is on the till's calendar like a desk booking
	cal := r.send(t, "ui.view.ask", map[string]any{"view": "appointments.day", "locale": "en", "params": map[string]string{"date": "2026-01-15"},
		"operator": map[string]any{"user_id": "u1", "role": "manager"}})
	if !strings.Contains(cal, "Alex") {
		t.Fatalf("the online booking is not on the calendar: %s", cal)
	}
	if _, ok := h.Snapshots["calendar"]; !ok {
		t.Fatal("the replica snapshot was not refreshed")
	}
	// redelivery: the same answer, still one booking
	if again := r.send(t, app.BookingCreatedEvent, bookingEvent(onlineID, 10, 0)); again != out {
		t.Fatalf("redelivery answered %s", again)
	}
	repo := store.New(r.db, nil, nil, "main")
	bs, _ := repo.Current(context.Background(), time.Date(2026, 1, 15, 0, 0, 0, 0, time.UTC), time.Date(2026, 1, 16, 0, 0, 0, 0, time.UTC), "")
	if len(bs) != 1 || bs[0].ID != onlineID {
		t.Fatalf("bookings: %+v", bs)
	}
	// a second client for the same time is refused per the contract
	other := "aaaa0a1b3c4d5e6f708192a3b4c5d6e7"
	if got := r.send(t, app.BookingCreatedEvent, bookingEvent(other, 10, 15)); got != `{"result":"declined","reason":"slot_taken"}` {
		t.Fatalf("second booking: %s", got)
	}
}

func TestBookingEventOnAReplicaOrMalformedIsAnError(t *testing.T) {
	r, h := onlineRig(t)
	send := func(payload any) error {
		pl, _ := json.Marshal(payload)
		ev, _ := json.Marshal(map[string]any{"id": "e1", "type": app.BookingCreatedEvent, "timestamp": r.now.Format(time.RFC3339), "payload": json.RawMessage(pl)})
		_, err := plugin.Dispatch(r.h, ev, "")
		return err
	}
	if err := send(map[string]any{"v": 9}); err == nil {
		t.Fatal("a payload of another version was answered")
	}
	h.Replica = true
	if err := send(bookingEvent(onlineID, 10, 0)); err == nil {
		t.Fatal("a replica applied a booking")
	}
	repo := store.New(r.db, nil, nil, "main")
	if _, err := repo.Get(context.Background(), onlineID); err == nil {
		t.Fatal("the replica stored the booking")
	}
}

// The cloud tells the till the shop's public page; the Settings section
// shows it as text to copy. Only an https link is ever shown.
func TestOnlinePageLinkIsStoredAndShown(t *testing.T) {
	r, _ := onlineRig(t)
	settings := func() string {
		return r.send(t, "ui.view.ask", map[string]any{"view": "appointments.settings", "locale": "en",
			"operator": map[string]any{"user_id": "u1", "role": "manager"}})
	}
	if strings.Contains(settings(), "booking.universaltill.com") {
		t.Fatal("a link before the cloud sent one")
	}
	key := strings.Repeat("ab", 16)
	out := r.send(t, app.OnlinePageEvent, map[string]any{"v": 1, "public_key": key, "url": "https://booking.universaltill.com/" + key})
	if out != `{"result":"ok"}` {
		t.Fatalf("reply %s", out)
	}
	if page := settings(); !strings.Contains(page, "https://booking.universaltill.com/"+key) {
		t.Fatalf("the link is not on the settings page: %s", page)
	}
	// an empty url (no public host configured) shows nothing
	r.send(t, app.OnlinePageEvent, map[string]any{"v": 1, "public_key": key, "url": ""})
	if strings.Contains(settings(), "booking.universaltill.com") {
		t.Fatal("the link stayed after the cloud withdrew it")
	}
	for _, bad := range []string{"javascript:alert(1)", "http://booking.universaltill.com/x", "https://user:pw@evil.example/x", "https://a b/x"} {
		r.send(t, app.OnlinePageEvent, map[string]any{"v": 1, "public_key": key, "url": bad})
		if page := settings(); strings.Contains(page, "javascript") || strings.Contains(page, "evil") || strings.Contains(page, "http://") || strings.Contains(page, "a b/x") {
			t.Fatalf("%q reached the settings page: %s", bad, page)
		}
	}
}

// The names and bounds the code uses are the ones the signed manifest
// declares (contract of 2026-12-23, section A).
func TestOnlineNamesMatchTheManifest(t *testing.T) {
	b, err := os.ReadFile("../../manifest.json")
	if err != nil {
		t.Fatal(err)
	}
	var m struct {
		Version      string   `json:"version"`
		Permissions  []string `json:"permissions"`
		CloudRecords struct {
			Snapshots []struct {
				Name            string   `json:"name"`
				MaxBytes        int      `json:"max_bytes"`
				Purpose         string   `json:"purpose"`
				Personal        []string `json:"personal"`
				RequiresCap     string   `json:"requires_cap"`
				RequiresSetting string   `json:"requires_setting"`
			} `json:"snapshots"`
		} `json:"cloud_records"`
		Settings []struct {
			Key     string `json:"key"`
			Type    string `json:"type"`
			Default any    `json:"default_value"`
			Options []struct {
				Value string `json:"value"`
			} `json:"options"`
		} `json:"settings"`
		Hooks []struct {
			Event string `json:"event"`
		} `json:"hooks"`
	}
	if err := json.Unmarshal(b, &m); err != nil {
		t.Fatal(err)
	}
	if m.Version != app.Version {
		t.Fatalf("manifest version %s, the feed says %s", m.Version, app.Version)
	}
	perms := strings.Join(m.Permissions, " ")
	if !strings.Contains(perms, "cloud:records") || !strings.Contains(perms, "cloud:directive") {
		t.Fatalf("permissions %v", m.Permissions)
	}
	if len(m.CloudRecords.Snapshots) != 1 {
		t.Fatalf("cloud_records %+v", m.CloudRecords)
	}
	s := m.CloudRecords.Snapshots[0]
	if s.Name != feed.Name || s.MaxBytes != feed.MaxBytes || s.Purpose != "function" || strings.Join(s.Personal, ",") != "staff,client_ref" ||
		s.RequiresCap != "online_booking" || s.RequiresSetting != app.SettingOnlineEnabled {
		t.Fatalf("snapshot declaration %+v", s)
	}
	// client_ref (ADR-0270 section 1, ADR-0267 section 4): since ut-docs#8692
	// the feed carries the cloud's own booking ids of released visits, ids
	// the cloud can link to a client. The declaration must say so.
	seen := map[string]bool{}
	for _, st := range m.Settings {
		switch st.Key {
		case app.SettingOnlineEnabled:
			if st.Type != "bool" || st.Default != false {
				t.Fatalf("the online switch must be a bool, off by default: %+v", st)
			}
		case app.SettingOnlineMode:
			var vals []string
			for _, o := range st.Options {
				vals = append(vals, o.Value)
			}
			if st.Type != "choice" || st.Default != "request" || strings.Join(vals, ",") != "request,instant,pause" {
				t.Fatalf("mode setting %+v", st)
			}
		}
		seen[st.Key] = true
	}
	if !seen[app.SettingOnlineEnabled] || !seen[app.SettingOnlineMode] {
		t.Fatalf("settings %+v", m.Settings)
	}
	hooks := map[string]bool{}
	for _, hk := range m.Hooks {
		hooks[hk.Event] = true
	}
	if !hooks[app.BookingCreatedEvent] || !hooks[app.OnlinePageEvent] || !hooks[app.AvailabilityWantedEvent] ||
		!hooks[app.BookingCancelledEvent] || !hooks[app.BookingMoveEvent] || !hooks[app.MoveUndoneEvent] {
		t.Fatalf("hooks %+v", m.Hooks)
	}
	if app.BookingCreatedEvent != app.PluginID+".booking.created" || app.OnlinePageEvent != app.PluginID+".online.page" ||
		app.AvailabilityWantedEvent != app.PluginID+".availability.wanted" ||
		app.BookingCancelledEvent != app.PluginID+".booking.cancelled" || app.BookingMoveEvent != app.PluginID+".booking.move" ||
		app.MoveUndoneEvent != app.PluginID+".booking.move_undone" {
		t.Fatal("event names differ from the contract")
	}
}

// Staff can see where a booking came from: its panel says it was booked
// online; a desk booking's panel does not.
func TestOnlineBookingIsMarkedOnItsPanel(t *testing.T) {
	r, _ := onlineRig(t)
	r.send(t, app.BookingCreatedEvent, bookingEvent(onlineID, 10, 0))
	open := func(id string) string {
		return r.send(t, "ui.action.ask", map[string]any{"view": "appointments.day", "action": "open_" + strings.ReplaceAll(id, "-", "_"), "locale": "en",
			"operator": map[string]any{"user_id": "u1", "role": "manager"}})
	}
	if page := open(onlineID); !strings.Contains(page, "Alex") || !strings.Contains(page, "appt.cal.booked_online") {
		t.Fatalf("the panel does not say it was booked online: %s", page)
	}
	repo := store.New(r.db, fixedNow{r.now}, func() string { return "desk-1" }, "main")
	desk, err := repo.Create(context.Background(), store.NewBooking{FirstName: "Sam", ActorUserID: "u1", Appointment: engine.Appointment{ResourceID: "st1",
		Start: time.Date(2026, 1, 15, 14, 0, 0, 0, time.UTC), End: time.Date(2026, 1, 15, 14, 30, 0, 0, time.UTC),
		Lines: []engine.Line{{SKU: "cut", Name: "Cut", Qty: 1, DurationMin: 30}}}})
	if err != nil {
		t.Fatal(err)
	}
	if page := open(desk.ID); !strings.Contains(page, "Sam") || strings.Contains(page, "appt.cal.booked_online") {
		t.Fatalf("a desk booking is marked online: %s", page)
	}
}

// The panel beside the calendar (a tapped block) takes the booking from the
// day's list, not the single lookup: it says "booked online" too, and a desk
// booking's panel on the same day does not (debug till 2026-12-23).
func TestOnlineBookingIsMarkedOnTheCalendarPanel(t *testing.T) {
	r, _ := onlineRig(t)
	r.send(t, app.BookingCreatedEvent, bookingEvent(onlineID, 10, 0))
	repo := store.New(r.db, fixedNow{r.now}, func() string { return "desk-1" }, "main")
	desk, err := repo.Create(context.Background(), store.NewBooking{FirstName: "Sam", ActorUserID: "u1", Appointment: engine.Appointment{ResourceID: "st1",
		Start: time.Date(2026, 1, 15, 14, 0, 0, 0, time.UTC), End: time.Date(2026, 1, 15, 14, 30, 0, 0, time.UTC),
		Lines: []engine.Line{{SKU: "cut", Name: "Cut", Qty: 1, DurationMin: 30}}}})
	if err != nil {
		t.Fatal(err)
	}
	tap := func(id string) string {
		return r.send(t, "ui.action.ask", map[string]any{"view": "appointments.day", "action": "calopen_d_20260115_all", "row": "b" + id, "locale": "en",
			"operator": map[string]any{"user_id": "u1", "role": "manager"}})
	}
	if page := tap(onlineID); !strings.Contains(page, `"side_panel":true`) || !strings.Contains(page, "appt.cal.booked_online") {
		t.Fatalf("the calendar panel does not say it was booked online: %s", page)
	}
	if page := tap(desk.ID); !strings.Contains(page, `"side_panel":true`) || strings.Contains(page, "appt.cal.booked_online") {
		t.Fatalf("a desk booking's calendar panel is marked online: %s", page)
	}
}

// rigClock is the rig's clock for a repository a test drives directly.
type rigClock struct{ r *rig }

func (c rigClock) Now() time.Time { return c.r.now }

// Cancel from the till (ut-docs#8692). Staff cancel a visit that was booked
// on the public page: the very next feed lists the cloud's booking id, so
// the cloud frees the time on the page. Its content hash differs, so the
// put is not held back as unchanged. A desk booking's cancel and a move
// list nothing; a no-show lists the id and the manager's correction takes
// it out again. Only the cloud's own id travels: no name, no local id.
func TestCancelOnTheTillReleasesTheOnlineBooking(t *testing.T) {
	r, h := onlineRig(t)
	mgr := map[string]any{"user_id": "u1", "role": "manager"}
	act := func(action string, form map[string]any) string {
		t.Helper()
		return r.send(t, "ui.action.ask", map[string]any{"view": "appointments.day", "action": action, "locale": "en", "operator": mgr, "form": form})
	}
	if out := r.send(t, app.BookingCreatedEvent, bookingEvent(onlineID, 10, 0)); out != `{"result":"accepted"}` {
		t.Fatalf("reply %s", out)
	}
	other := "aaaa0a1b3c4d5e6f708192a3b4c5d6e7"
	if out := r.send(t, app.BookingCreatedEvent, bookingEvent(other, 11, 0)); out != `{"result":"accepted"}` {
		t.Fatalf("reply %s", out)
	}
	repo := store.New(r.db, rigClock{r}, func() string { r.n++; return fmt.Sprintf("id-%d", r.n) }, "main")
	ctx := context.Background()
	desk, err := repo.Create(ctx, store.NewBooking{Appointment: engine.Appointment{ResourceID: "st1",
		Start: time.Date(2026, 1, 15, 14, 0, 0, 0, time.UTC), End: time.Date(2026, 1, 15, 14, 30, 0, 0, time.UTC),
		Lines: []engine.Line{{SKU: "cut", Name: "Cut", Qty: 1, DurationMin: 30}}}, FirstName: "Dee", ActorUserID: "u1"})
	if err != nil {
		t.Fatal(err)
	}
	r.send(t, app.TickEvent, map[string]any{})
	before := queued(t, h)
	if len(before.Released) != 0 || strings.Contains(string(h.CloudQueue["availability"]), "released") {
		t.Fatalf("nothing is cancelled, yet the feed lists %v", before.Released)
	}
	puts := h.Calls["cloud_snapshot_put"]

	// a desk booking's cancel is put (the time is free) but lists nothing
	act("do_cancels_"+strings.ReplaceAll(desk.ID, "-", "_"), nil)
	if p := queued(t, h); h.Calls["cloud_snapshot_put"] != puts+1 || len(p.Released) != 0 {
		t.Fatalf("desk cancel: %d puts, released %v", h.Calls["cloud_snapshot_put"]-puts, p.Released)
	}
	// a move lists nothing
	moved, err := repo.Reschedule(ctx, other, time.Date(2026, 1, 15, 15, 0, 0, 0, time.UTC), "st1", "u1", nil)
	if err != nil {
		t.Fatal(err)
	}
	r.send(t, app.TickEvent, map[string]any{})
	if p := queued(t, h); len(p.Released) != 0 {
		t.Fatalf("a move released %v", p.Released)
	}
	puts = h.Calls["cloud_snapshot_put"]
	held := feed.Hash(queued(t, h))

	// the online booking is cancelled at the desk: listed in the same action
	out := act("do_cancels_"+onlineID, nil)
	if strings.Contains(out, `"error"`) {
		t.Fatalf("cancel: %s", out)
	}
	p := queued(t, h)
	if h.Calls["cloud_snapshot_put"] != puts+1 {
		t.Fatalf("the cancel put the feed %d times, want once", h.Calls["cloud_snapshot_put"]-puts)
	}
	if len(p.Released) != 1 || p.Released[0] != onlineID {
		t.Fatalf("released = %v, want the cancelled booking's cloud id", p.Released)
	}
	if feed.Hash(p) == held {
		t.Fatal("the content hash did not change: the upload would be held back")
	}
	for _, b := range p.Busy {
		if b.Start.Equal(time.Date(2026, 1, 15, 10, 0, 0, 0, time.UTC)) {
			t.Fatalf("the cancelled time is still busy: %+v", p.Busy)
		}
	}
	raw := string(h.CloudQueue["availability"])
	if strings.Contains(raw, "released_moved") {
		t.Fatalf("a visit that was not moved names a time: %s", raw)
	}
	for _, leak := range []string{"Alex", "Dee", desk.ID, moved.ID, other} {
		if strings.Contains(raw, leak) {
			t.Fatalf("the feed carries %q: %s", leak, raw)
		}
	}
	// nothing new: the next tick is not put again
	r.now = r.now.Add(15 * time.Minute)
	r.send(t, app.TickEvent, map[string]any{})
	if h.Calls["cloud_snapshot_put"] != puts+1 {
		t.Fatal("an unchanged tick put the feed again")
	}
	// the moved visit is cancelled by the client: listed too, soonest first
	act("do_cancelc_"+strings.ReplaceAll(moved.ID, "-", "_"), nil)
	if p := queued(t, h); len(p.Released) != 2 || p.Released[0] != onlineID || p.Released[1] != other {
		t.Fatalf("released = %v", p.Released)
	}
	// The cloud knows only the time that was booked: a cancelled visit that
	// had been moved names the time it stood at, the other one does not.
	if raw := string(h.CloudQueue["availability"]); !strings.Contains(raw, `"released_moved":[{"id":"`+other+`","start":"2026-01-15T15:00:00Z"}]`) {
		t.Fatalf("the moved visit's time is not in the feed: %s", raw)
	}
	// past the window (two days after the visit) the ids are dropped
	r.now = time.Date(2026, 1, 17, 15, 31, 0, 0, time.UTC)
	r.send(t, app.TickEvent, map[string]any{})
	if p := queued(t, h); len(p.Released) != 0 {
		t.Fatalf("released after the window = %v", p.Released)
	}
}

// A no-show stops holding the time, so its cloud id is listed; when a
// manager corrects the no-show the id leaves the list (the cloud keeps the
// booking cancelled; the till's busy time covers the visit).
func TestNoShowReleasesAndItsCorrectionWithdraws(t *testing.T) {
	r, h := onlineRig(t)
	if out := r.send(t, app.BookingCreatedEvent, bookingEvent(onlineID, 10, 0)); out != `{"result":"accepted"}` {
		t.Fatalf("reply %s", out)
	}
	repo := store.New(r.db, rigClock{r}, func() string { r.n++; return fmt.Sprintf("id-%d", r.n) }, "main")
	ctx := context.Background()
	r.now = time.Date(2026, 1, 15, 10, 40, 0, 0, time.UTC)
	if _, err := repo.Transition(ctx, onlineID, engine.TransitionInput{To: engine.NoShow, ActorUserID: "u1", Now: r.now}); err != nil {
		t.Fatal(err)
	}
	r.send(t, app.TickEvent, map[string]any{})
	if p := queued(t, h); len(p.Released) != 1 || p.Released[0] != onlineID {
		t.Fatalf("no-show: released = %v", p.Released)
	}
	if _, err := repo.Transition(ctx, onlineID, engine.TransitionInput{To: engine.CheckedIn, ActorUserID: "u1", ByManager: true, Reason: "arrived late", Now: r.now}); err != nil {
		t.Fatal(err)
	}
	r.now = r.now.Add(15 * time.Minute)
	r.send(t, app.TickEvent, map[string]any{})
	if p := queued(t, h); len(p.Released) != 0 || len(p.Busy) != 1 {
		t.Fatalf("corrected no-show: released = %v busy = %+v", p.Released, p.Busy)
	}
}

// refusingCloud is the host's cloud channel with the upload state a test
// sets: the code the cloud last refused the snapshot with (the SDK's fake
// host has no refusals).
type refusingCloud struct {
	app.HostCloud
	refusal string
	asked   int
}

func (c *refusingCloud) LastRefusal(string) string { c.asked++; return c.refusal }

// A cloud that does not know the released list yet refuses every snapshot
// that carries it (400 invalid_request), and the till never resends a
// refused revision: without care the page would get no availability at all
// while a cancelled visit is in the window, and after 72 hours take no
// bookings. So when the last snapshot carried the list and was refused that
// way, the feed is put again WITHOUT it, at once, and the list is held back
// for six hours before one more try. Availability stays fresh; the cancel is
// simply late.
func TestRefusedReleasedListFallsBackToAPlainFeed(t *testing.T) {
	cloud := &refusingCloud{}
	r, h := onlineRigWith(t, cloud)
	mgr := map[string]any{"user_id": "u1", "role": "manager"}
	tick := func(after time.Duration) feed.Projection {
		t.Helper()
		r.now = r.now.Add(after)
		r.send(t, app.TickEvent, map[string]any{})
		return queued(t, h)
	}
	puts := func() int { return h.Calls["cloud_snapshot_put"] }
	if out := r.send(t, app.BookingCreatedEvent, bookingEvent(onlineID, 10, 0)); out != `{"result":"accepted"}` {
		t.Fatalf("reply %s", out)
	}
	if cloud.asked != 0 {
		t.Fatal("the upload state was read with nothing released")
	}
	// another code is not this problem: nothing is held back
	r.send(t, "ui.action.ask", map[string]any{"view": "appointments.day", "action": "do_cancels_" + onlineID, "locale": "en", "operator": mgr})
	if p := queued(t, h); len(p.Released) != 1 {
		t.Fatalf("released = %v", p.Released)
	}
	cloud.refusal = "rate_limited"
	n := puts()
	if p := tick(15 * time.Minute); len(p.Released) != 1 || puts() != n {
		t.Fatalf("another refusal code changed the feed: released %v, %d puts", p.Released, puts()-n)
	}
	// the cloud refused the list: the very next trigger puts a plain feed
	cloud.refusal = "invalid_request"
	p := tick(15 * time.Minute)
	if puts() != n+1 || p.Released != nil || strings.Contains(string(h.CloudQueue["availability"]), "released") {
		t.Fatalf("no plain feed after the refusal: %d puts, %s", puts()-n, h.CloudQueue["availability"])
	}
	if len(p.Busy) != 0 || !p.AsOf.Equal(r.now) {
		t.Fatalf("the plain feed is not the current availability: %+v", p)
	}
	// the plain feed was accepted; the list stays held back, nothing flaps
	cloud.refusal = ""
	n = puts()
	for i := 0; i < 5; i++ { // five more hours
		if p := tick(time.Hour); p.Released != nil || puts() != n {
			t.Fatalf("tick %d: released %v, %d puts", i, p.Released, puts()-n)
		}
	}
	// a desk change in between is put, still plain
	if out := r.send(t, app.BookingCreatedEvent, bookingEvent("aaaa0a1b3c4d5e6f708192a3b4c5d6e7", 11, 0,
		func(m map[string]any) { m["expires_at"] = "2026-01-14T23:00:00Z" })); out != `{"result":"accepted"}` {
		t.Fatalf("reply %s", out)
	}
	if p := queued(t, h); puts() != n+1 || p.Released != nil || len(p.Busy) != 1 {
		t.Fatalf("change while held back: %d puts, %+v", puts()-n, p)
	}
	// six hours after the refusal: one more try with the list
	n = puts()
	if p := tick(time.Hour); puts() != n+1 || len(p.Released) != 1 || p.Released[0] != onlineID {
		t.Fatalf("no retry after the hold: %d puts, released %v", puts()-n, p.Released)
	}
	// still refused: plain again, held back again
	cloud.refusal = "invalid_request"
	if p := tick(15 * time.Minute); puts() != n+2 || p.Released != nil {
		t.Fatalf("second refusal: %d puts, released %v", puts()-n, p.Released)
	}
	cloud.refusal = ""
	if p := tick(15 * time.Minute); puts() != n+2 || p.Released != nil {
		t.Fatalf("flapped after the second refusal: %d puts, released %v", puts()-n, p.Released)
	}
	// the cloud now knows the field: the retry after the hold is accepted
	// and the list stays
	if p := tick(6 * time.Hour); len(p.Released) != 1 {
		t.Fatalf("retry: released %v", p.Released)
	}
	n = puts()
	if p := tick(15 * time.Minute); len(p.Released) != 1 || puts() != n {
		t.Fatalf("an accepted list was withdrawn: released %v, %d puts", p.Released, puts()-n)
	}
}

// The real host channel answers the upload state through
// cloud_records_status; a feed with nothing released never asks.
func TestHostCloudReadsTheRefusalFromTheHost(t *testing.T) {
	r, h := onlineRig(t)
	r.send(t, app.TickEvent, map[string]any{})
	if h.Calls["cloud_records_status"] != 0 {
		t.Fatal("the upload state was read with nothing released")
	}
	if got := (app.HostCloud{}).LastRefusal(feed.Name); got != "" || h.Calls["cloud_records_status"] != 1 {
		t.Fatalf("refusal %q after %d status calls", got, h.Calls["cloud_records_status"])
	}
	var _ app.CloudRefusals = app.HostCloud{}
}

// Feature off and on again (ADR-0270 section 5, ut-docs#8637): when online
// booking is switched off the cloud deletes what it stored, so an unchanged
// feed must be put again as soon as the switch is back on, not after the
// six-hour freshness.
func TestSwitchedOffAndOnAgainPutsTheFeedAtOnce(t *testing.T) {
	r, h := onlineRigWith(t, app.HostCloud{})
	puts := func() int { return h.Calls["cloud_snapshot_put"] }
	tick := func() {
		t.Helper()
		r.now = r.now.Add(15 * time.Minute)
		r.send(t, app.TickEvent, map[string]any{})
	}
	tick()
	if puts() != 1 {
		t.Fatalf("%d puts on the first tick, want 1", puts())
	}
	tick()
	if puts() != 1 {
		t.Fatalf("an unchanged feed was put again: %d puts", puts())
	}
	h.Settings["online_booking_enabled"] = "false"
	tick()
	if puts() != 1 {
		t.Fatalf("a feed was put while off: %d puts", puts())
	}
	h.Settings["online_booking_enabled"] = "true"
	tick()
	if puts() != 2 {
		t.Fatalf("%d puts after switching on again, want 2 (the cloud deleted its copy)", puts())
	}
	tick()
	if puts() != 2 {
		t.Fatalf("flapping after switching on again: %d puts", puts())
	}
}

// A feed the cloud refused (its switch or the plan was off) is put again
// within the hour, not after six: the cloud deletes its copy while the
// feature is off, and the page stays closed until a feed is accepted again.
func TestARefusedFeedIsPutAgainWithinTheHour(t *testing.T) {
	cloud := &refusingCloud{}
	r, h := onlineRigWith(t, cloud)
	puts := func() int { return h.Calls["cloud_snapshot_put"] }
	tick := func(after time.Duration) {
		t.Helper()
		r.now = r.now.Add(after)
		r.send(t, app.TickEvent, map[string]any{})
	}
	tick(15 * time.Minute)
	if puts() != 1 {
		t.Fatalf("%d puts on the first tick, want 1", puts())
	}
	cloud.refusal = "feature_off"
	tick(15 * time.Minute)
	tick(15 * time.Minute)
	if puts() != 1 {
		t.Fatalf("a refused feed was retried within the hour: %d puts", puts())
	}
	tick(30 * time.Minute) // one hour after the put
	if puts() != 2 {
		t.Fatalf("%d puts an hour after a refused feed, want 2", puts())
	}
	// accepted now: back to the six-hour freshness, and the state is not
	// read before the hour
	cloud.refusal = ""
	asked := cloud.asked
	tick(15 * time.Minute)
	if cloud.asked != asked {
		t.Fatal("the upload state was read within the hour")
	}
	for i := 0; i < 4; i++ {
		tick(time.Hour)
	}
	if puts() != 2 {
		t.Fatalf("an accepted feed was put again before its freshness: %d puts", puts())
	}
	tick(2 * time.Hour)
	if puts() != 3 {
		t.Fatalf("%d puts after the freshness, want 3", puts())
	}
}

// A withdrawal the plugin did not cause (the permission revoked and granted
// again, the plugin disabled and enabled, the cloud's side off for a while):
// core drops the queued snapshot and the cloud deletes its copy, while the
// plugin's own setting stayed on. The upload state then has no row for the
// feed, and the unchanged feed is put again on the next trigger, not after
// the six-hour freshness. One put per trigger at most.
func TestAWithdrawnFeedIsPutAgainOnTheNextTrigger(t *testing.T) {
	r, h := onlineRigWith(t, app.HostCloud{})
	puts := func() int { return h.Calls["cloud_snapshot_put"] }
	tick := func() {
		t.Helper()
		r.now = r.now.Add(15 * time.Minute)
		r.send(t, app.TickEvent, map[string]any{})
	}
	tick()
	tick()
	if puts() != 1 {
		t.Fatalf("%d puts, want 1 (unchanged feed, still held by core)", puts())
	}
	delete(h.CloudQueue, "availability") // core dropped it
	tick()
	if puts() != 2 {
		t.Fatalf("%d puts after the feed was withdrawn, want 2", puts())
	}
	tick()
	tick()
	if puts() != 2 {
		t.Fatalf("flapping after the feed was put again: %d puts", puts())
	}
	// core refuses to queue (the gate is closed): one try per trigger, no more
	delete(h.CloudQueue, "availability")
	h.CloudBlocked = true
	tick()
	tick()
	if puts() != 4 {
		t.Fatalf("%d puts while core refuses to queue, want one per trigger (4)", puts())
	}
	h.CloudBlocked = false
	tick()
	tick()
	if puts() != 5 {
		t.Fatalf("%d puts once core queues again, want 5", puts())
	}
	// an upload state that cannot be read is not "withdrawn"
	if h.Deny == nil {
		h.Deny = map[string]bool{}
	}
	h.Deny["cloud_records_status"] = true
	delete(h.CloudQueue, "availability")
	tick()
	if puts() != 5 {
		t.Fatalf("an unreadable upload state caused a put: %d", puts())
	}
}

// ut-docs#8705: the cloud deleted its copy while its own switch or the plan
// was off and asks for it again. An unchanged feed is put at once, not after
// feedFreshness; a till that is off, or a replica, sends nothing.
func TestTheCloudCanAskForTheFeedAgain(t *testing.T) {
	r, h := onlineRig(t)
	puts := func() int { return h.Calls["cloud_snapshot_put"] }
	want := func() (string, error) {
		ev, _ := json.Marshal(map[string]any{"id": "e1", "type": app.AvailabilityWantedEvent, "timestamp": r.now.Format(time.RFC3339), "payload": json.RawMessage(`{"v":1}`)})
		out, err := plugin.Dispatch(r.h, ev, "")
		return string(out), err
	}
	r.send(t, app.TickEvent, map[string]any{})
	r.now = r.now.Add(time.Minute)
	if out, err := want(); err != nil || out != `{"result":"ok"}` || puts() != 2 || !queued(t, h).AsOf.Equal(r.now) {
		t.Fatalf("asked: %q %v, %d puts, want 2", out, err, puts())
	}
	h.Settings["online_booking_enabled"] = "false"
	if _, err := want(); err != nil || puts() != 2 {
		t.Fatalf("a shop that is off: %v, %d puts", err, puts())
	}
	h.Settings["online_booking_enabled"] = "true"
	h.Replica = true
	if _, err := want(); err == nil || puts() != 2 {
		t.Fatalf("a replica: %v, %d puts", err, puts())
	}
}

// The client's own cancel and move (ut-docs#8351): the visit changes, the
// answer goes back, and the cloud gets a fresh availability at once.
func TestClientChangesAreAppliedAndPublished(t *testing.T) {
	r, h := onlineRig(t)
	r.send(t, app.BookingCreatedEvent, bookingEvent(onlineID, 10, 0))
	busyAt := func() string { return queued(t, h).Busy[0].Start.UTC().Format("15:04") }
	if busyAt() != "10:00" {
		t.Fatalf("busy %+v", queued(t, h).Busy)
	}
	if out := r.send(t, app.BookingMoveEvent, map[string]any{"v": 1, "change_id": "c0c00a1b3c4d5e6f708192a3b4c5d6e7", "booking_id": onlineID,
		"from_starts_at": "2026-01-15T10:00:00Z", "starts_at": "2026-01-15T12:00:00Z", "ends_at": "2026-01-15T12:30:00Z",
		"resource_id": "st1", "expires_at": "2026-01-14T11:00:00Z"}); out != `{"result":"accepted"}` {
		t.Fatal(out)
	}
	if busyAt() != "12:00" {
		t.Fatalf("busy after the move %+v", queued(t, h).Busy)
	}
	if out := r.send(t, app.BookingCancelledEvent, map[string]any{"v": 1, "change_id": "c1c10a1b3c4d5e6f708192a3b4c5d6e7", "booking_id": onlineID,
		"starts_at": "2026-01-15T12:00:00Z"}); out != `{"result":"accepted"}` {
		t.Fatal(out)
	}
	if p := queued(t, h); len(p.Busy) != 0 {
		t.Fatalf("busy after the cancel %+v", p.Busy)
	}
}

// The clinic label pack marks the feed as special category (ut-docs#8351,
// #8286); the other packs do not.
func TestTheClinicPackMarksTheFeed(t *testing.T) {
	r, h := onlineRig(t)
	repo := store.New(r.db, nil, nil, "main")
	ctx := context.Background()
	set, err := repo.Settings(ctx)
	if err != nil {
		t.Fatal(err)
	}
	set.LabelPack = "barber"
	if err := repo.SaveSettings(ctx, set); err != nil {
		t.Fatal(err)
	}
	tellAccepts(t, r)
	r.send(t, app.TickEvent, map[string]any{})
	if queued(t, h).Policy.SpecialCategory {
		t.Fatal("a barber is marked")
	}
	set.LabelPack = "clinic"
	if err := repo.SaveSettings(ctx, set); err != nil {
		t.Fatal(err)
	}
	r.send(t, app.TickEvent, map[string]any{})
	if !queued(t, h).Policy.SpecialCategory {
		t.Fatal("a clinic is not marked")
	}
}

// tellAccepts is the cloud's online.page with the optional feed fields it
// decodes.
func tellAccepts(t *testing.T, r *rig, accepts ...string) {
	t.Helper()
	if accepts == nil {
		accepts = []string{"self_cutoff_min", "special_category"}
	}
	key := strings.Repeat("cd", 16)
	if out := r.send(t, app.OnlinePageEvent, map[string]any{"v": 1, "public_key": key, "url": "https://booking.universaltill.com/" + key, "accepts": accepts}); out != `{"result":"ok"}` {
		t.Fatalf("reply %s", out)
	}
}

// Review of 2026-12-24 (B-M2): an optional feed field goes to the cloud only
// after the cloud said it decodes it; an older cloud refuses the whole upload
// and the diary it offers from freezes.
func TestOptionalFieldsWaitUntilTheCloudTakesThem(t *testing.T) {
	r, h := onlineRig(t)
	repo := store.New(r.db, nil, nil, "main")
	ctx := context.Background()
	set, err := repo.Settings(ctx)
	if err != nil {
		t.Fatal(err)
	}
	cut := 60
	set.LabelPack, set.SelfCutoffMin = "clinic", &cut
	if err := repo.SaveSettings(ctx, set); err != nil {
		t.Fatal(err)
	}
	r.send(t, app.TickEvent, map[string]any{})
	if p := queued(t, h); p.Policy.SelfCutoffMin != nil || p.Policy.SpecialCategory {
		t.Fatalf("sent before the cloud took them: %+v", p.Policy)
	}
	tellAccepts(t, r, "special_category")
	r.send(t, app.TickEvent, map[string]any{})
	if p := queued(t, h); p.Policy.SelfCutoffMin != nil || !p.Policy.SpecialCategory {
		t.Fatalf("only special_category: %+v", p.Policy)
	}
	tellAccepts(t, r)
	r.send(t, app.TickEvent, map[string]any{})
	if p := queued(t, h); p.Policy.SelfCutoffMin == nil || *p.Policy.SelfCutoffMin != 60 {
		t.Fatalf("both: %+v", p.Policy)
	}
}

// The cut-off setting is shown only where the cloud takes it, and an upload
// the cloud refused is shown to the shop.
func TestTheSettingsPageFollowsTheCloud(t *testing.T) {
	cloud := &refusingCloud{}
	r, _ := onlineRigWith(t, cloud)
	settings := func() string {
		return r.send(t, "ui.view.ask", map[string]any{"view": "appointments.settings", "locale": "en",
			"operator": map[string]any{"user_id": "u1", "role": "manager"}})
	}
	if strings.Contains(settings(), "online_self_cutoff") {
		t.Fatal("the cut-off is offered before the cloud takes it")
	}
	tellAccepts(t, r)
	if !strings.Contains(settings(), "online_self_cutoff") {
		t.Fatal("the cut-off is missing")
	}
	if strings.Contains(settings(), "appointments.admin.settings.online_refused") {
		t.Fatal("a refusal shown without one")
	}
	cloud.refusal = "invalid_request"
	if !strings.Contains(settings(), "appointments.admin.settings.online_refused") {
		t.Fatalf("the refused upload is not shown: %s", settings())
	}
}
