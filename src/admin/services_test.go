package admin_test

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/universaltill/ut-plugin-page-appointments/src/admin"
	"github.com/universaltill/ut-plugin-page-appointments/src/engine"
	"github.com/universaltill/ut-plugin-page-appointments/src/store"
)

// Part C (owner 2026-12-16): one service's length screen with steppers, and
// who does which service. Changing either never moves a booking.

func asJSON(d admin.Document) string { b, _ := json.Marshal(d); return string(b) }

func TestServices_ChangeOneServiceLength(t *testing.T) {
	h, repo := newHandler(t)
	h.Names = func(sku string) (string, bool) { return map[string]string{"cut": "Haircut"}[sku], sku == "cut" }
	_ = repo.SaveResource(ctx, store.ResourceRecord{Resource: engine.Resource{ID: "r1", Kind: "practitioner", Active: true}, DisplayName: "Sam"})
	_ = repo.SaveService(ctx, engine.Service{SKU: "cut", DurationMin: 45, BufferMin: 5, All: true, Active: true})
	start := time.Date(2026, 1, 20, 10, 0, 0, 0, time.UTC)
	bk := store.Booking{FirstName: "Mia", Appointment: engine.Appointment{ID: "a1", ResourceID: "r1", Source: "own", State: engine.Booked,
		Start: start, End: start.Add(45 * time.Minute), BufferMin: 5, CreatedAt: start,
		Lines: []engine.Line{{SKU: "cut", Name: "Haircut", Qty: 1, DurationMin: 45, BufferMin: 5}}}}
	if err := repo.Insert(ctx, bk, nil); err != nil {
		t.Fatal(err)
	}
	list := asJSON(view(t, h, admin.ViewServices, ""))
	for _, want := range []string{`["Haircut",45,5,0,"Everyone"`, `"row_action":{"action":"edit_service"`, `"row_keys":["scut"]`} {
		if !strings.Contains(list, want) {
			t.Fatalf("list lacks %s: %s", want, list)
		}
	}
	r, err := h.HandleAction(ctx, admin.ActionRequest{View: admin.ViewServices, Action: admin.ActEditService, Row: "scut"})
	if err != nil {
		t.Fatal(err)
	}
	checkDocument(t, *r.Document)
	ed := asJSON(*r.Document)
	for _, want := range []string{`{"literal":"Haircut · 45 min"}`, `appointments.admin.services.length_note`,
		`"name":"duration_min","label":{"key":"appointments.admin.services.field.duration"},"kind":"number","required":true,"value":"45","step":5,"min":5`,
		`"presets":[15,30,45,60,90,120]`, `"name":"sku","label":{"key":"appointments.admin.services.field.sku"},"kind":"text","required":true,"value":"cut"`,
		`"name":"buffer_min"`, `"value":"5","step":5,"min":0`} {
		if !strings.Contains(ed, want) {
			t.Fatalf("edit screen lacks %s: %s", want, ed)
		}
	}
	// 60 min from now on; Mia's booking keeps its 45
	d := act(t, h, admin.ViewServices, admin.ActSaveService, map[string]any{"sku": "cut", "duration_min": "60", "buffer_min": "5", "active": true, "all_resources": true})
	if !strings.Contains(asJSON(d), `{"literal":"Haircut · 60 min"}`) {
		t.Fatalf("after save: %s", asJSON(d))
	}
	svcs, _ := repo.Services(ctx)
	if svcs[0].DurationMin != 60 {
		t.Fatalf("service %+v", svcs[0])
	}
	got, err := repo.Get(ctx, "a1")
	if err != nil || !got.End.Equal(start.Add(45*time.Minute)) || got.Lines[0].DurationMin != 45 {
		t.Fatalf("existing booking changed: %+v %v", got.Appointment, err)
	}
	// a forged or unknown key is refused plainly
	r, _ = h.HandleAction(ctx, admin.ActionRequest{View: admin.ViewServices, Action: admin.ActEditService, Row: "x!"})
	wantNotice(t, *r.Document, "error", "appointments.admin.error.invalid_input")
}

func TestWhoDoesWhat_TickPerPersonAndWarn(t *testing.T) {
	h, repo := newHandler(t)
	_ = repo.SaveResource(ctx, store.ResourceRecord{Resource: engine.Resource{ID: "r1", Kind: "practitioner", Active: true}, DisplayName: "Sam"})
	_ = repo.SaveResource(ctx, store.ResourceRecord{Resource: engine.Resource{ID: "r2", Kind: "practitioner", Active: true}, DisplayName: "Kim"})
	_ = repo.SaveResource(ctx, store.ResourceRecord{Resource: engine.Resource{ID: "c1", Kind: "chair", Active: true}, DisplayName: "Chair"})
	_ = repo.SaveService(ctx, engine.Service{SKU: "colour", DurationMin: 60, ResourceIDs: []string{"r1"}, Active: true})
	_ = repo.SaveService(ctx, engine.Service{SKU: "cut", DurationMin: 30, All: true, Active: true})
	d := asJSON(view(t, h, admin.ViewWhoDoes, ""))
	// people only (never the chair); a tick where the person does it
	for _, want := range []string{`["Sam","✓","✓"]`, `["Kim","—","✓"]`, `{"literal":"Sam does"}`, `"action":"does_7231"`, `"action":"does_7232"`} {
		if !strings.Contains(d, want) {
			t.Fatalf("page lacks %s: %s", want, d)
		}
	}
	if strings.Contains(d, `"Chair"`) {
		t.Fatal("a chair is listed as a person")
	}
	// Kim: colour yes, cut no -> cut becomes "Sam only", colour "Sam, Kim"
	act(t, h, admin.ViewWhoDoes, "does_7232", map[string]any{"svc_0": true, "svc_1": false})
	svcs, _ := repo.Services(ctx)
	by := map[string]engine.Service{}
	for _, s := range svcs {
		by[s.SKU] = s
	}
	if by["cut"].All || strings.Join(by["cut"].ResourceIDs, ",") != "r1" || strings.Join(by["colour"].ResourceIDs, ",") != "r1,r2" {
		t.Fatalf("cut %+v colour %+v", by["cut"], by["colour"])
	}
	// Sam stops doing cut too: no one does it, said plainly
	d = asJSON(act(t, h, admin.ViewWhoDoes, "does_7231", map[string]any{"svc_0": true, "svc_1": false}))
	if !strings.Contains(d, "No one does cut yet") {
		t.Fatalf("no warning: %s", d)
	}
	// a cashier cannot change it
	r, _ := h.HandleAction(ctx, admin.ActionRequest{View: admin.ViewWhoDoes, Action: "does_7231", Form: map[string]any{"svc_1": true},
		Operator: &admin.Operator{UserID: "u", Role: "cashier"}})
	wantNotice(t, *r.Document, "error", "appointments.admin.error.forbidden")
	svcs, _ = repo.Services(ctx)
	for _, s := range svcs {
		if s.SKU == "cut" && len(s.ResourceIDs) != 0 {
			t.Fatal("a cashier changed who does what")
		}
	}
}

// An engine-v2 service (a wait, a room) is limited through its person
// requirement, which is what the engine reads.
func TestWhoDoesWhat_V2ServiceLimitsThePersonNeed(t *testing.T) {
	h, repo := newHandler(t)
	_ = repo.SaveResource(ctx, store.ResourceRecord{Resource: engine.Resource{ID: "r1", Kind: "practitioner", Active: true}, DisplayName: "Sam"})
	_ = repo.SaveResource(ctx, store.ResourceRecord{Resource: engine.Resource{ID: "r2", Kind: "practitioner", Active: true}, DisplayName: "Kim"})
	_ = repo.SaveService(ctx, engine.Service{SKU: "tint", DurationMin: 75, Active: true, All: true,
		Segments: []engine.Segment{{Kind: engine.SegmentActive, Min: 30}, {Kind: engine.SegmentProcessing, Min: 30}, {Kind: engine.SegmentActive, Min: 15}},
		Requires: []engine.Requirement{{Kind: engine.ResourcePractitioner}, {Kind: engine.ResourceRoom}}})
	act(t, h, admin.ViewWhoDoes, "does_7232", map[string]any{"svc_0": false})
	svcs, _ := repo.Services(ctx)
	if s := svcs[0]; engine.DoneBy(s, "r2") || !engine.DoneBy(s, "r1") || strings.Join(s.Requires[0].ResourceIDs, ",") != "r1" {
		t.Fatalf("tint %+v", s)
	}
	if d := asJSON(view(t, h, admin.ViewServices, "")); !strings.Contains(d, `"tint",75,0,30,"Sam"`) {
		t.Fatalf("list: %s", d)
	}
}

// Tester round 2 (2026-12-17): the service form offered "Done by Backwash
// chair" and "Done by Colour room". Only people serve; a room or a chair is
// what a service needs ("Needs"), never who does it. A chair serves only in
// a shop with no person at all (the 0.4 chair-only shop, calendar isWho).
func TestServices_DoneByListsPeopleOnly(t *testing.T) {
	h, repo := newHandler(t)
	_ = repo.SaveResource(ctx, store.ResourceRecord{Resource: engine.Resource{ID: "p1", Kind: "practitioner", Active: true}, DisplayName: "Sam"})
	_ = repo.SaveResource(ctx, store.ResourceRecord{Resource: engine.Resource{ID: "c1", Kind: engine.ResourceChair, Active: true}, DisplayName: "Backwash chair"})
	_ = repo.SaveResource(ctx, store.ResourceRecord{Resource: engine.Resource{ID: "r1", Kind: engine.ResourceRoom, Active: true}, DisplayName: "Colour room"})
	_ = repo.SaveService(ctx, engine.Service{SKU: "cut", DurationMin: 30, All: true, Active: true})
	r, err := h.HandleAction(ctx, admin.ActionRequest{View: admin.ViewServices, Action: admin.ActEditService, Row: "scut"})
	if err != nil {
		t.Fatal(err)
	}
	ed := asJSON(*r.Document)
	if !strings.Contains(ed, "Done by Sam") || strings.Contains(ed, "Backwash chair") || strings.Contains(ed, "Colour room") {
		t.Fatalf("Done by is not people only: %s", ed)
	}
	// a forged toggle for the room is ignored on save
	act(t, h, admin.ViewServices, admin.ActSaveService, map[string]any{"sku": "cut", "duration_min": "30", "buffer_min": "0", "active": true,
		"all_resources": false, "res_p1": true, "res_r1": true, "res_c1": true})
	svcs, _ := repo.Services(ctx)
	if got := strings.Join(svcs[0].ResourceIDs, ","); got != "p1" {
		t.Fatalf("saved done-by %q", got)
	}
}

func TestServices_DoneByChairsInAChairOnlyShop(t *testing.T) {
	h, repo := newHandler(t)
	_ = repo.SaveResource(ctx, store.ResourceRecord{Resource: engine.Resource{ID: "c1", Kind: engine.ResourceChair, Active: true}, DisplayName: "Chair 1"})
	_ = repo.SaveResource(ctx, store.ResourceRecord{Resource: engine.Resource{ID: "r1", Kind: engine.ResourceRoom, Active: true}, DisplayName: "Colour room"})
	_ = repo.SaveService(ctx, engine.Service{SKU: "cut", DurationMin: 30, All: true, Active: true})
	r, _ := h.HandleAction(ctx, admin.ActionRequest{View: admin.ViewServices, Action: admin.ActEditService, Row: "scut"})
	if ed := asJSON(*r.Document); !strings.Contains(ed, "Done by Chair 1") || strings.Contains(ed, "Colour room") {
		t.Fatalf("chair-only shop: %s", ed)
	}
}
