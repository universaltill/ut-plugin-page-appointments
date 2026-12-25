package admin_test

import (
	"encoding/json"
	"reflect"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/universaltill/ut-plugin-page-appointments/src/admin"
	"github.com/universaltill/ut-plugin-page-appointments/src/engine"
	"github.com/universaltill/ut-plugin-page-appointments/src/store"
)

// Engine v2 setup screens (ut-docs#8341, #8342): rooms and equipment as
// resource kinds, a service's processing gap and finish and what else it
// needs, appointment types and protected times, the online rules, the board
// refresh and the waiting-list offer time.

func TestV2Admin_ResourceKinds(t *testing.T) {
	h, repo := newHandler(t)
	b, _ := json.Marshal(view(t, h, admin.ViewResources, ""))
	for _, k := range []string{"practitioner", "room", "equipment", "chair", "other"} {
		if !strings.Contains(string(b), `"value":"`+k+`"`) {
			t.Fatalf("kind %s not offered: %s", k, b)
		}
	}
	// a person who serves is named in the label pack's words (round 3)
	if !strings.Contains(string(b), "appointments.label.generic.practitioner") {
		t.Fatalf("practitioner not named by the pack: %s", b)
	}
	wantNotice(t, act(t, h, admin.ViewResources, admin.ActSaveResource, map[string]any{"resource": "_new", "name": "Room 2", "kind": "room"}), "info", "appointments.admin.saved")
	rs, _ := repo.Resources(ctx)
	if len(rs) != 1 || rs[0].Kind != engine.ResourceRoom {
		t.Fatalf("%+v", rs)
	}
	wantNotice(t, act(t, h, admin.ViewResources, admin.ActSaveResource, map[string]any{"resource": "_new", "name": "Desk", "kind": "desk"}), "error", "appointments.admin.error.invalid_input")
}

func TestV2Admin_ServiceWithProcessingGapAndRoom(t *testing.T) {
	h, repo := newHandler(t)
	b, _ := json.Marshal(view(t, h, admin.ViewServices, ""))
	for _, f := range []string{`"name":"processing_min"`, `"name":"finish_min"`, `"name":"needs"`} {
		if !strings.Contains(string(b), f) {
			t.Fatalf("services form lacks %s", f)
		}
	}
	form := map[string]any{"sku": "tint", "duration_min": "30", "buffer_min": "5", "processing_min": "30", "finish_min": "15",
		"needs": "room", "active": true, "all_resources": true}
	wantNotice(t, act(t, h, admin.ViewServices, admin.ActSaveService, form), "info", "appointments.admin.saved")
	svcs, _ := repo.Services(ctx)
	want := []engine.Segment{{Kind: engine.SegmentActive, Min: 30}, {Kind: engine.SegmentProcessing, Min: 30}, {Kind: engine.SegmentActive, Min: 15}, {Kind: engine.SegmentBuffer, Min: 5}}
	if len(svcs) != 1 || !reflect.DeepEqual(svcs[0].Segments, want) || svcs[0].DurationMin != 75 || svcs[0].BufferMin != 5 ||
		!reflect.DeepEqual(svcs[0].Requires, []engine.Requirement{{Kind: engine.ResourcePractitioner}, {Kind: engine.ResourceRoom}}) {
		t.Fatalf("%+v", svcs)
	}
	// the list shows the gap and the need
	b, _ = json.Marshal(view(t, h, admin.ViewServices, ""))
	if !strings.Contains(string(b), `"tint",75,5,30,"Everyone","Room"`) {
		t.Fatalf("list: %s", b)
	}
	// a plain 0.4 service stays 0.4 (no segments, no requirements)
	plain := map[string]any{"sku": "cut", "duration_min": "30", "buffer_min": "5", "processing_min": "0", "finish_min": "0", "needs": "", "active": true, "all_resources": true}
	wantNotice(t, act(t, h, admin.ViewServices, admin.ActSaveService, plain), "info", "appointments.admin.saved")
	// an older form without the new fields too
	old := map[string]any{"sku": "trim", "duration_min": "20", "buffer_min": "0", "active": true, "all_resources": true}
	wantNotice(t, act(t, h, admin.ViewServices, admin.ActSaveService, old), "info", "appointments.admin.saved")
	svcs, _ = repo.Services(ctx)
	for _, s := range svcs {
		if s.SKU != "tint" && (s.Segments != nil || s.Requires != nil) {
			t.Fatalf("legacy service got v2 timing: %+v", s)
		}
	}
	for _, bad := range []map[string]any{{"processing_min": "-5"}, {"needs": "person"}, {"finish_min": "x"}} {
		f := map[string]any{}
		for k, v := range form {
			f[k] = v
		}
		for k, v := range bad {
			f[k] = v
		}
		wantNotice(t, act(t, h, admin.ViewServices, admin.ActSaveService, f), "error", "appointments.admin.error.invalid_input")
	}
}

func TestV2Admin_TypesAndProtectedTimes(t *testing.T) {
	h, repo := newHandler(t)
	_ = repo.SaveResource(ctx, store.ResourceRecord{Resource: engine.Resource{ID: "r1", Kind: "practitioner", Active: true}, DisplayName: "Sam"})
	d := view(t, h, admin.ViewTypes, "")
	b, _ := json.Marshal(d)
	if !strings.Contains(string(b), "appointments.admin.types.empty") {
		t.Fatalf("%s", b)
	}
	wantNotice(t, act(t, h, admin.ViewTypes, admin.ActSaveType, map[string]any{"code": "emergency", "name": "Emergency", "duration_min": "20", "online": false, "active": true}), "info", "appointments.admin.saved")
	wantNotice(t, act(t, h, admin.ViewTypes, admin.ActSaveType, map[string]any{"code": "Bad Code", "name": "x", "duration_min": "0", "active": true}), "error", "appointments.admin.error.invalid_input")
	ts, _ := repo.Types(ctx)
	if len(ts) != 1 || ts[0].Code != "emergency" || ts[0].DurationMin != 20 || !ts[0].Active {
		t.Fatalf("%+v", ts)
	}
	// a protected time, in shop time (Europe/London: GMT in January)
	wantNotice(t, act(t, h, admin.ViewTypes, admin.ActAddBlock, map[string]any{"resource": "r1", "type": "emergency",
		"from": "2026-01-20 15:00", "to": "2026-01-20 16:00", "unlock_hours": "4"}), "info", "appointments.admin.saved")
	bs, _ := repo.Blocks(ctx, time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC), time.Date(2026, 3, 1, 0, 0, 0, 0, time.UTC))
	if len(bs) != 1 || !bs[0].Start.Equal(time.Date(2026, 1, 20, 15, 0, 0, 0, time.UTC)) || bs[0].UnlockBeforeMin != 240 || bs[0].Type != "emergency" {
		t.Fatalf("%+v", bs)
	}
	b, _ = json.Marshal(view(t, h, admin.ViewTypes, ""))
	if !strings.Contains(string(b), "2026-01-20 15:00") || !strings.Contains(string(b), "Emergency") {
		t.Fatalf("%s", b)
	}
	// unknown type, unknown resource, longer than a day: refused
	for _, f := range []map[string]any{
		{"resource": "r1", "type": "nope", "from": "2026-01-21 15:00", "to": "2026-01-21 16:00", "unlock_hours": "24"},
		{"resource": "zz", "type": "emergency", "from": "2026-01-21 15:00", "to": "2026-01-21 16:00", "unlock_hours": "24"},
		{"resource": "r1", "type": "emergency", "from": "2026-01-21 15:00", "to": "2026-01-23 16:00", "unlock_hours": "24"},
	} {
		n, _ := firstNotice(act(t, h, admin.ViewTypes, admin.ActAddBlock, f))
		if n.Level != "error" {
			t.Fatalf("%v accepted", f)
		}
	}
	wantNotice(t, act(t, h, admin.ViewTypes, admin.ActRemoveBlock, map[string]any{"entry": bs[0].ID}), "info", "appointments.admin.saved")
	if bs, _ := repo.Blocks(ctx, time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC), time.Date(2026, 3, 1, 0, 0, 0, 0, time.UTC)); len(bs) != 0 {
		t.Fatalf("%+v", bs)
	}
}

// Online booking (0.6.0, ut-docs#8637): the lead time and the horizon feed the
// public page, so they are on the form. Auto-confirm, "new persons online"
// and a type's "Bookable online" are still not read by anything: they are
// not shown and a save never touches the stored values (review 2026-12-20
// S12). The board refresh and the offer time stay.
func TestV2Admin_BoardAndOfferSettings_OnlineHidden(t *testing.T) {
	h, repo := newHandler(t)
	stored, _ := repo.Settings(ctx)
	stored.Online = engine.OnlineRules{LeadMin: 120, HorizonDays: 30, AutoConfirm: true, NewPersonsOnline: true}
	if err := repo.SaveSettings(ctx, stored); err != nil {
		t.Fatal(err)
	}
	b, _ := json.Marshal(view(t, h, admin.ViewSettings, ""))
	for _, f := range []string{"board_refresh_s", "offer_ttl_min", "online_lead_min", "online_horizon_days"} {
		if !strings.Contains(string(b), `"name":"`+f+`"`) {
			t.Fatalf("settings form lacks %s", f)
		}
	}
	for _, f := range []string{"online_auto_confirm", "online_new_persons", "settings.v2_help"} {
		if strings.Contains(string(b), f) {
			t.Errorf("settings page shows the unwired online setting %s: %s", f, b)
		}
	}
	form := map[string]any{"slot_step_min": "15", "no_show_grace_min": "15", "late_cancel_hours": "24", "overrun_min": "10",
		"retention_days": "90", "shop_zone": "Europe/London", "currency": "GBP", "board_refresh_s": "10", "offer_ttl_min": "30"}
	wantNotice(t, act(t, h, admin.ViewSettings, admin.ActSaveSettings, form), "info", "appointments.admin.saved")
	s, _ := repo.Settings(ctx)
	if s.Online != stored.Online || s.BoardRefreshS != 10 || s.OfferTTLMin != 30 {
		t.Fatalf("save without the online fields: %+v", s)
	}
	for _, bad := range []map[string]any{{"board_refresh_s": "2"}, {"board_refresh_s": "61"}, {"offer_ttl_min": "0"}} {
		f := map[string]any{}
		for k, v := range form {
			f[k] = v
		}
		for k, v := range bad {
			f[k] = v
		}
		n, _ := firstNotice(act(t, h, admin.ViewSettings, admin.ActSaveSettings, f))
		if n.Level != "error" {
			t.Fatalf("%v accepted", bad)
		}
	}
	// the two shown fields are saved; a forged post of the hidden ones changes nothing
	forged := map[string]any{"online_lead_min": "5", "online_horizon_days": "1", "online_auto_confirm": false, "online_new_persons": false}
	for k, v := range form {
		forged[k] = v
	}
	wantNotice(t, act(t, h, admin.ViewSettings, admin.ActSaveSettings, forged), "info", "appointments.admin.saved")
	want := engine.OnlineRules{LeadMin: 5, HorizonDays: 1, AutoConfirm: true, NewPersonsOnline: true}
	if s2, _ := repo.Settings(ctx); s2.Online != want {
		t.Fatalf("online settings after the save: %+v, want %+v", s2.Online, want)
	}
	// out of range is refused, as every other number on the form
	for _, bad := range []map[string]any{{"online_lead_min": "-1"}, {"online_horizon_days": "999"}} {
		f := map[string]any{}
		for k, v := range form {
			f[k] = v
		}
		for k, v := range bad {
			f[k] = v
		}
		if n, _ := firstNotice(act(t, h, admin.ViewSettings, admin.ActSaveSettings, f)); n.Level != "error" {
			t.Fatalf("%v accepted", bad)
		}
	}
	// an older form without the board/offer and online fields keeps them
	delete(form, "board_refresh_s")
	delete(form, "offer_ttl_min")
	s, _ = repo.Settings(ctx)
	wantNotice(t, act(t, h, admin.ViewSettings, admin.ActSaveSettings, form), "info", "appointments.admin.saved")
	if s2, _ := repo.Settings(ctx); s2 != s || s2.Online.LeadMin != 5 || s2.BoardRefreshS != 10 {
		t.Fatalf("an older form reset the v2 settings: %+v", s2)
	}

	// appointment types: no "Bookable online" field or column; a save keeps
	// the stored flag
	if err := repo.SaveType(ctx, store.TypeRecord{AppointmentType: engine.AppointmentType{Code: "new", Name: "New", Online: true}, Active: true}); err != nil {
		t.Fatal(err)
	}
	tb, _ := json.Marshal(view(t, h, admin.ViewTypes, ""))
	for _, f := range []string{`"name":"online"`, "types.col.online", "types.field.online"} {
		if strings.Contains(string(tb), f) {
			t.Errorf("types page shows %s: %s", f, tb)
		}
	}
	wantNotice(t, act(t, h, admin.ViewTypes, admin.ActSaveType, map[string]any{"code": "new", "name": "New client", "duration_min": "20", "active": true}), "info", "appointments.admin.saved")
	wantNotice(t, act(t, h, admin.ViewTypes, admin.ActSaveType, map[string]any{"code": "walk", "name": "Walk", "duration_min": "10", "online": true, "active": true}), "info", "appointments.admin.saved")
	ts, _ := repo.Types(ctx)
	got := map[string]bool{}
	for _, t := range ts {
		got[t.Code] = t.Online
	}
	if !got["new"] || got["walk"] || len(ts) != 2 {
		t.Fatalf("types after save: %+v (stored online flag must stay; a forged one is not taken)", ts)
	}
}

// Review finding 8: the protected-times list and its remove select stay
// within 100 rows (a host refuses a select with more options).
func TestV2Admin_BlocksListBounded(t *testing.T) {
	h, repo := newHandler(t)
	_ = repo.SaveResource(ctx, store.ResourceRecord{Resource: engine.Resource{ID: "r1", Kind: "practitioner", Active: true}, DisplayName: "Sam"})
	_ = repo.SaveType(ctx, store.TypeRecord{AppointmentType: engine.AppointmentType{Code: "new", Name: "New"}, Active: true})
	for i := 0; i < 120; i++ {
		s := time.Date(2026, 1, 15, 9, 0, 0, 0, time.UTC).Add(time.Duration(i) * time.Hour)
		if _, err := repo.AddBlock(ctx, engine.ProtectedBlock{ResourceID: "r1", Type: "new", Start: s, End: s.Add(30 * time.Minute)}); err != nil {
			t.Fatal(err)
		}
	}
	b, _ := json.Marshal(view(t, h, admin.ViewTypes, ""))
	if n := strings.Count(string(b), `"label":{"literal":"Sam 2026-`); n != 100 {
		t.Fatalf("remove options %d", n)
	}
	if !strings.Contains(string(b), "appointments.admin.blocks.too_many") {
		t.Fatal("no notice that the list is cut")
	}
}

// The shop's booking page link (ut-docs#8637) is drawn as text under its own
// line, only when there is one.
func TestSettings_OnlinePageLink(t *testing.T) {
	h, _ := newHandler(t)
	b, _ := json.Marshal(view(t, h, admin.ViewSettings, ""))
	if strings.Contains(string(b), "settings.online_page") || !strings.Contains(string(b), "settings.online_help") {
		t.Fatalf("no link yet: %s", b)
	}
	h.OnlinePage = func() string { return "https://booking.example/abc" }
	b, _ = json.Marshal(view(t, h, admin.ViewSettings, ""))
	if !strings.Contains(string(b), `{"key":"appointments.admin.settings.online_page"}`) ||
		!strings.Contains(string(b), `{"type":"text","text":{"literal":"https://booking.example/abc"}}`) {
		t.Fatalf("link not drawn as text: %s", b)
	}
}

// How late a client may still change an online booking (ut-docs#8351): not
// stored until a manager changes it, so nothing new goes to the cloud.
func TestSelfCutoffSetting(t *testing.T) {
	h, repo := newHandler(t)
	h.CloudTakes = func(f string) bool { return f == "self_cutoff_min" } // the cloud takes it
	b, _ := json.Marshal(view(t, h, admin.ViewSettings, ""))
	if !strings.Contains(string(b), `"name":"online_self_cutoff"`) {
		t.Fatal("the form lacks online_self_cutoff")
	}
	form := map[string]any{"slot_step_min": "15", "no_show_grace_min": "15", "late_cancel_hours": "24", "overrun_min": "10",
		"retention_days": "90", "shop_zone": "Europe/London", "currency": "GBP", "online_self_cutoff": "1440"}
	save := func(v string) *int {
		t.Helper()
		form["online_self_cutoff"] = v
		wantNotice(t, act(t, h, admin.ViewSettings, admin.ActSaveSettings, form), "info", "appointments.admin.saved")
		s, err := repo.Settings(ctx)
		if err != nil {
			t.Fatal(err)
		}
		return s.SelfCutoffMin
	}
	if got := save("1440"); got != nil {
		t.Fatalf("the default was stored: %d", *got)
	}
	for _, v := range []string{"-1", "0", "1440"} {
		if got := save(v); got == nil || strconv.Itoa(*got) != v {
			t.Fatalf("%s: %v", v, got)
		}
	}
	form["online_self_cutoff"] = "-5"
	if n, _ := firstNotice(act(t, h, admin.ViewSettings, admin.ActSaveSettings, form)); n.Level != "error" {
		t.Fatal("-5 accepted")
	}
}
