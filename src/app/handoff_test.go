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
	"github.com/universaltill/ut-plugin-page-appointments/src/checkout"
	"github.com/universaltill/ut-plugin-page-appointments/src/engine"
	"github.com/universaltill/ut-plugin-page-appointments/src/money"
	"github.com/universaltill/ut-plugin-page-appointments/src/store"
)

// ut-docs#7115: the sale.completed route, the dark switch and the till view.

type namedPub struct {
	names   []string
	payload [][]byte
}

func (p *namedPub) Publish(n string, b []byte) int {
	p.names = append(p.names, n)
	p.payload = append(p.payload, b)
	return 0
}

type fixedNow struct{ t time.Time }

func (f fixedNow) Now() time.Time { return f.t }

type hrig struct {
	*rig
	repo *store.Repository
	pub  *namedPub
}

// handoffRig has one checked-in two-service visit "a1" and the switch as asked.
func handoffRig(t *testing.T, on bool, replica bool) *hrig {
	t.Helper()
	fh := plugin.NewFakeHost()
	fh.SnapshotCollections = []string{"calendar"}
	fh.Replica = replica
	plugin.UseFakeHost(t, fh)
	r := &rig{db: newRig(t).db, now: time.Date(2026, 1, 14, 9, 50, 0, 0, time.UTC)}
	hp := &namedPub{}
	r.h = app.Handlers(app.Deps{DB: r.db, Catalogue: cat{}, Receipts: rec{}, Pub: hp, Records: app.HostRecords{},
		IDs: func() string { r.n++; return fmt.Sprintf("id-%d", r.n) }})
	repo := store.New(r.db, fixedNow{r.now}, func() string { r.n++; return fmt.Sprintf("seed-%d", r.n) }, "main")
	ctx := context.Background()
	_ = repo.SaveResource(ctx, store.ResourceRecord{Resource: engine.Resource{ID: "st1", Kind: "staff", Active: true}, DisplayName: "Ana"})
	s, _ := repo.Settings(ctx)
	s.CheckoutHandoff = on
	if err := repo.SaveSettings(ctx, s); err != nil {
		t.Fatal(err)
	}
	start := time.Date(2026, 1, 14, 10, 30, 0, 0, time.UTC)
	if _, err := repo.Create(ctx, store.NewBooking{FirstName: "Zoe", ActorUserID: "u1", Appointment: engine.Appointment{
		ID: "a1", ResourceID: "st1", WalkIn: true, Start: start, End: start.Add(90 * time.Minute),
		Lines: []engine.Line{
			{SKU: "cut", Name: "Cut", Qty: 1, Amount: money.FromMinor(2500), DurationMin: 30},
			{SKU: "colour", Name: "Colour", Qty: 1, Amount: money.FromMinor(6000), DurationMin: 60},
		}}}); err != nil {
		t.Fatal(err)
	}
	return &hrig{rig: r, repo: repo, pub: hp}
}

func (h *hrig) state(t *testing.T) engine.State {
	t.Helper()
	b, err := h.repo.Get(context.Background(), "a1")
	if err != nil {
		t.Fatal(err)
	}
	return b.State
}

func saleEvent(id, saleType, refPlugin string, refs ...string) map[string]any {
	var lines []map[string]any
	for _, r := range refs {
		l := map[string]any{"sku": "x", "quantity": 1, "ref": r}
		if refPlugin != "" {
			l["ref_plugin"] = refPlugin
		}
		lines = append(lines, l)
	}
	return map[string]any{"sale_id": id, "sale_type": saleType, "cashier_id": "u-cash", "line_items": lines}
}

func TestSaleCompleted_CompletesOnceAndPublishesOnce(t *testing.T) {
	h := handoffRig(t, true, false)
	if h.state(t) != engine.CheckedIn {
		t.Fatal(h.state(t))
	}
	ev := saleEvent("sale-9", "sale", app.PluginID, "appt:a1:0", "appt:a1:1")
	h.send(t, "sale.completed", ev)
	b, _ := h.repo.Get(context.Background(), "a1")
	if b.State != engine.Completed || b.SaleRef != "sale-9" {
		t.Fatalf("%+v", b.Appointment)
	}
	if len(h.pub.names) != 1 || h.pub.names[0] != checkout.EventName {
		t.Fatalf("published %v", h.pub.names)
	}
	// delivered twice (and a third time): nothing changes, nothing republished
	h.send(t, "sale.completed", ev)
	h.send(t, "sale.completed", ev)
	evs, _ := h.repo.Events(context.Background(), "a1")
	if len(h.pub.names) != 1 || len(evs) != 3 { // created, in_service, completed
		t.Fatalf("published %d events %d", len(h.pub.names), len(evs))
	}
	if !strings.Contains(string(h.pub.payload[0]), `"sale_ref":"sale-9"`) || strings.Contains(string(h.pub.payload[0]), "Zoe") {
		t.Fatalf("payload %s", h.pub.payload[0])
	}
}

func TestSaleCompleted_FlagOffTouchesNothing(t *testing.T) {
	h := handoffRig(t, false, false)
	before := len(h.db.Dump())
	h.send(t, "sale.completed", saleEvent("sale-9", "sale", app.PluginID, "appt:a1:0", "appt:a1:1"))
	if h.state(t) != engine.CheckedIn || len(h.pub.names) != 0 || len(h.db.Dump()) != before {
		t.Fatalf("flag off changed data: %s", h.state(t))
	}
}

func TestSaleCompleted_IgnoredCases(t *testing.T) {
	for name, ev := range map[string]map[string]any{
		"another plugin":   saleEvent("s1", "sale", "com.evil.plugin", "appt:a1:0", "appt:a1:1"),
		"no ref_plugin":    saleEvent("s1", "sale", "", "appt:a1:0", "appt:a1:1"),
		"return sale":      saleEvent("s1", "return", app.PluginID, "appt:a1:0", "appt:a1:1"),
		"one of two lines": saleEvent("s1", "sale", app.PluginID, "appt:a1:0"),
		"no lines":         {"sale_id": "s1", "sale_type": "sale"},
		"empty payload":    {},
	} {
		h := handoffRig(t, true, false)
		h.send(t, "sale.completed", ev)
		if h.state(t) != engine.CheckedIn || len(h.pub.names) != 0 {
			t.Errorf("%s: state %s published %d", name, h.state(t), len(h.pub.names))
		}
	}
}

// A replica never completes: the appointment data lives on the main till.
func TestSaleCompleted_ReplicaIgnores(t *testing.T) {
	h := handoffRig(t, true, true)
	h.send(t, "sale.completed", saleEvent("sale-9", "sale", app.PluginID, "appt:a1:0", "appt:a1:1"))
	if h.state(t) != engine.CheckedIn || len(h.pub.names) != 0 {
		t.Fatalf("a replica completed: %s", h.state(t))
	}
}

// Owner 2026-12-16: Complete on the calendar goes to the sale. Through the
// router: Go to sale puts the visit in the chair and redirects to the till
// page; the till popup opens on it with one basket line per service; the
// paid sale with those refs completes it; a voided sale (never sent) or a
// return does not.
func TestGoToSale_ThroughTheRouterThenTheSaleCompletes(t *testing.T) {
	h := handoffRig(t, true, false)
	out := h.send(t, "ui.action.ask", map[string]any{"view": "appointments.day", "action": "paygo_a1", "locale": "en",
		"operator": map[string]any{"user_id": "u-cash", "role": "cashier"}})
	if !strings.Contains(out, `"redirect":"/plugin/appointments/till"`) || h.state(t) != engine.InService {
		t.Fatalf("go to sale: %s state %s", out, h.state(t))
	}
	pop := h.send(t, "ui.view.ask", map[string]any{"view": "appointments.till", "locale": "en",
		"operator": map[string]any{"user_id": "u-cash", "role": "cashier"}})
	if !strings.Contains(pop, `"ref":"appt:a1:0"`) || !strings.Contains(pop, `"ref":"appt:a1:1"`) || !strings.Contains(pop, "Add to basket · 30 min") {
		t.Fatalf("popup: %s", pop)
	}
	h.send(t, "sale.completed", saleEvent("ret-1", "return", app.PluginID, "appt:a1:0", "appt:a1:1"))
	if h.state(t) != engine.InService {
		t.Fatal("a return completed the visit")
	}
	h.send(t, "sale.completed", saleEvent("sale-9", "sale", app.PluginID, "appt:a1:0", "appt:a1:1"))
	if h.state(t) != engine.Completed {
		t.Fatalf("paid sale did not complete: %s", h.state(t))
	}
}

// The till view: suggestions only while the switch is on, never on the nav page.
func TestTillViewThroughTheRouter(t *testing.T) {
	on := handoffRig(t, true, false)
	out := on.send(t, "ui.view.ask", map[string]any{"view": "appointments.till", "locale": "en"})
	if !strings.Contains(out, `"type":"suggestions"`) || !strings.Contains(out, `"ref":"appt:a1:1"`) {
		t.Fatalf("till view with the switch on: %s", out)
	}
	nav := on.send(t, "ui.view.ask", map[string]any{"view": "appointments.today", "locale": "en"})
	if strings.Contains(nav, "suggestions") {
		t.Fatalf("the nav page emitted suggestions: %s", nav)
	}
	off := handoffRig(t, false, false)
	if out := off.send(t, "ui.view.ask", map[string]any{"view": "appointments.till", "locale": "en"}); strings.Contains(out, "suggestions") {
		t.Fatalf("suggestions with the switch off: %s", out)
	}
	// replica: the read-only snapshot, no section
	rep := handoffRig(t, true, true)
	if out := rep.send(t, "ui.view.ask", map[string]any{"view": "appointments.till", "locale": "en"}); strings.Contains(out, "suggestions") {
		t.Fatalf("a replica offered Take to till: %s", out)
	}
}

// Manifest pins (arch.md section 4): the hook, the version, the page entry
// behind the overlay button, and no new permission.
func TestManifestCarriesTheHandoffSeam(t *testing.T) {
	b, err := os.ReadFile("../../manifest.json")
	if err != nil {
		t.Fatal(err)
	}
	var m struct {
		Version     string   `json:"version"`
		Permissions []string `json:"permissions"`
		Hooks       []struct{ Event, Action string }
		Entries     []struct {
			Type      string
			Key       string
			Label     string
			Route     string
			View      string
			OpensView string `json:"opens_view"`
		}
		RecordsForward struct {
			Collections []string
			Snapshots   []string
		} `json:"records_forward"`
	}
	if err := json.Unmarshal(b, &m); err != nil {
		t.Fatal(err)
	}
	if m.Version != "0.7.0" { // 0.7.0: the client's own link (ut-docs#8351); 0.6.0 online booking (ut-docs#8637)
		t.Errorf("version %s", m.Version)
	}
	want := map[string]string{"ui.view.ask": "view", "ui.action.ask": "view", "sale.completed": "sale.completed", "customer.erased": "customer.erased",
		app.BookingCreatedEvent: "booking.created", app.OnlinePageEvent: "online.page", app.AvailabilityWantedEvent: "availability.wanted",
		app.BookingCancelledEvent: "booking.cancelled", app.BookingMoveEvent: "booking.move", app.MoveUndoneEvent: "booking.move_undone"}
	if len(m.Hooks) != len(want) {
		t.Errorf("hooks %+v", m.Hooks)
	}
	for _, h := range m.Hooks {
		if want[h.Event] != h.Action {
			t.Errorf("hook %+v", h)
		}
	}
	if len(m.Permissions) != 12 { // 12: cloud:records and cloud:directive for online booking (0.6.0)
		t.Errorf("permissions changed: %v", m.Permissions)
	}
	pageViews := map[string]bool{}
	for _, e := range m.Entries {
		if e.Type == "page" {
			pageViews[e.View] = true
			if e.View == "appointments.till" && e.Route != "/plugin/appointments/till" {
				t.Errorf("till page route %q", e.Route)
			}
		}
	}
	for _, e := range m.Entries {
		if e.Type == "button" && !pageViews[e.OpensView] {
			t.Errorf("button %s opens %q, which is not a page entry", e.Key, e.OpensView)
		}
		if e.Key == "open-today" && e.OpensView != "appointments.till" {
			t.Errorf("the overlay button opens %q, want appointments.till", e.OpensView)
		}
		if e.Key == "today" && e.View != "appointments.today" {
			t.Errorf("nav page view %q", e.View)
		}
	}
	if app.PluginID != checkout.PluginID {
		t.Error("PluginID drift")
	}
}

// Tester (7115): the cashier on the sale is the actor on the recorded events.
func TestSaleCompleted_CashierIsTheActor(t *testing.T) {
	h := handoffRig(t, true, false)
	h.send(t, "sale.completed", saleEvent("sale-9", "sale", app.PluginID, "appt:a1:0", "appt:a1:1"))
	evs, _ := h.repo.Events(context.Background(), "a1")
	last := evs[len(evs)-1]
	if last.ToState != engine.Completed || last.ActorUserID != "u-cash" {
		t.Fatalf("last event %+v", last)
	}
}

// min_pos_version is the first till release with every host part this
// plugin uses. Review 2026-12-20 S14 put it at v0.43.0 (time_grid,
// month_grid, resize_action, customers_names). Online booking (0.6.0,
// ut-docs#8637) also needs core to upload the queued snapshot and to dispatch
// the plugin event directive: v0.45.1 has neither (universal-till#3120 was
// merged after it), so a shop there would install the plugin and get no
// online booking. v0.46.0 is the first release with both. Tills from v0.45.1
// refuse a version that asks for a newer till
// (internal/plugins/min_till_version.go); older ones do not look.
func TestManifestMinPOSVersion(t *testing.T) {
	b, err := os.ReadFile("../../manifest.json")
	if err != nil {
		t.Fatal(err)
	}
	var m struct {
		MinPOS string `json:"min_pos_version"`
	}
	if err := json.Unmarshal(b, &m); err != nil {
		t.Fatal(err)
	}
	if m.MinPOS != "0.46.0" {
		t.Fatalf("min_pos_version %q, want 0.46.0 (the first till release that carries the snapshot upload, its delete and the plugin event directive)", m.MinPOS)
	}
}

// Final review 2026-12-21 S5: the basket holds refs to the row that was
// current at Add to basket (appt:a1:<i>); a checked-in visit can still be
// moved or resized (a new row each time). The paid sale must complete the
// live row of that chain, not complete nothing.
func TestSaleCompleted_FollowsAMovedOrResizedVisit(t *testing.T) {
	h := handoffRig(t, true, false)
	ctx := context.Background()
	if h.state(t) != engine.CheckedIn {
		t.Fatal(h.state(t))
	}
	m1, err := h.repo.Reschedule(ctx, "a1", time.Date(2026, 1, 14, 10, 45, 0, 0, time.UTC), "st1", "u1", nil)
	if err != nil {
		t.Fatal(err)
	}
	m2, err := h.repo.Reschedule(ctx, m1.ID, time.Date(2026, 1, 14, 11, 0, 0, 0, time.UTC), "st1", "u1", nil)
	if err != nil {
		t.Fatal(err)
	}
	h.send(t, "sale.completed", saleEvent("sale-9", "sale", app.PluginID, "appt:a1:0", "appt:a1:1"))
	b, _ := h.repo.Get(ctx, m2.ID)
	if b.State != engine.Completed || b.SaleRef != "sale-9" {
		t.Fatalf("the live row after two moves: %s %q", b.State, b.SaleRef)
	}
	if len(h.pub.names) != 1 {
		t.Fatalf("published %v", h.pub.names)
	}
	// the old rows stay as they were (append-only) and a redelivery is a no-op
	if old, _ := h.repo.Get(ctx, "a1"); old.State != engine.CheckedIn {
		t.Fatalf("old row moved to %s", old.State)
	}
	h.send(t, "sale.completed", saleEvent("sale-9", "sale", app.PluginID, "appt:a1:0", "appt:a1:1"))
	if len(h.pub.names) != 1 {
		t.Fatalf("redelivery published again: %v", h.pub.names)
	}
}
