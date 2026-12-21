//go:build !wasip1

package app_test

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/universaltill/ut-plugin-page-appointments/src/app"
	"github.com/universaltill/ut-plugin-page-appointments/src/engine"
	"github.com/universaltill/ut-plugin-page-appointments/src/money"
	"github.com/universaltill/ut-plugin-page-appointments/src/store"
	"github.com/universaltill/ut-plugin-page-appointments/src/store/memdb"
)

// Final review 2026-12-21 S3: a replica answered from the main till's
// snapshot before the linked rule was read (the links live on the main
// till), so a non-manager linked to one person saw every person's bookings
// on a joined till. The rule is "everywhere in the calendar": the snapshot
// carries the links and the replica applies them.
func TestReplica_LinkedStaffSeeOnlyTheirOwn(t *testing.T) {
	r, h := snapRig(t, false)
	ctx := context.Background()
	repo := store.New(r.db, fixedNow{r.now}, func() string { r.n++; return fmt.Sprintf("seed-%d", r.n) }, "main")
	for _, p := range []struct{ id, name string }{{"st1", "Ana"}, {"st2", "Ben"}} {
		if err := repo.SaveResource(ctx, store.ResourceRecord{Resource: engine.Resource{ID: p.id, Kind: "practitioner", Active: true}, DisplayName: p.name}); err != nil {
			t.Fatal(err)
		}
	}
	_ = repo.SaveService(ctx, engine.Service{SKU: "cut", DurationMin: 30, All: true, Active: true})
	for _, b := range []struct{ who, name string }{{"st1", "Zoe"}, {"st2", "Kim"}} {
		start := time.Date(2026, 1, 14, 11, 0, 0, 0, time.UTC)
		if _, err := repo.Create(ctx, store.NewBooking{FirstName: b.name, ActorUserID: "u1", Appointment: engine.Appointment{
			ResourceID: b.who, Start: start, End: start.Add(30 * time.Minute),
			Lines: []engine.Line{{SKU: "cut", Name: "Cut", Qty: 1, Amount: money.FromMinor(2500), DurationMin: 30}}}}); err != nil {
			t.Fatal(err)
		}
	}
	if err := repo.LinkStaff(ctx, store.StaffLink{ResourceID: "st1", UserID: "u2"}); err != nil {
		t.Fatal(err)
	}
	r.send(t, app.TickEvent, map[string]any{}) // the main till publishes
	raw, ok := h.Snapshots["calendar"]
	if !ok {
		t.Fatal("no snapshot published")
	}
	// the link crosses as the core user id and the person id, nothing else
	var top map[string]any
	_ = json.Unmarshal(raw, &top)
	if ls, _ := top["links"].([]any); len(ls) != 1 || fmt.Sprint(ls[0]) != "map[r:st1 u:u2]" {
		t.Fatalf("links in the snapshot: %v", top["links"])
	}

	// a joined till: its own empty database, the main till's snapshot
	h.Replica = true
	rep := &rig{db: memdb.New(), now: r.now}
	rep.h = app.Handlers(app.Deps{DB: rep.db, Catalogue: cat{}, Receipts: rec{}, Pub: &pub{}, Records: app.HostRecords{},
		IDs: func() string { rep.n++; return fmt.Sprintf("r-%d", rep.n) }})
	ask := func(op map[string]any) string {
		return rep.send(t, "ui.view.ask", map[string]any{"view": "appointments.day", "locale": "en", "operator": op})
	}
	linked := map[string]any{"user_id": "u2", "role": "cashier"}
	if out := ask(linked); !strings.Contains(out, "Zoe") || strings.Contains(out, "Kim") || strings.Contains(out, "Ben") {
		t.Errorf("linked staff on a replica: %s", out)
	}
	for _, op := range []map[string]any{mgr, {"user_id": "u3", "role": "cashier"}} {
		if out := ask(op); !strings.Contains(out, "Zoe") || !strings.Contains(out, "Kim") {
			t.Errorf("%v on a replica lost a booking: %s", op, out)
		}
	}
}

// A snapshot from an older main till carries no links: the replica cannot
// tell a linked sign-in from another, so a non-manager sees no booking until
// the main till publishes again (at the latest on its hourly refresh); a
// manager still sees the day.
func TestReplica_SnapshotWithoutLinks_NonManagerSeesNone(t *testing.T) {
	r, h := snapRig(t, true)
	asOf := r.now.Add(-5 * time.Minute).Format(time.RFC3339)
	h.Snapshots["calendar"] = []byte(`{"v":1,"as_of":"` + asOf + `","zone":"Europe/London","from_utc":"2026-01-14T00:00:00Z","to_utc":"2026-01-17T00:00:00Z","truncated":false,
	"resources":[{"id":"r1","kind":"staff","name":"Sam","colour":""}],
	"appointments":[{"id":"a1","r":"r1","s":"2026-01-14T10:30:00Z","e":"2026-01-14T11:00:00Z","b":0,"st":"booked","w":false,"n":"Ann","svc":["Cut"]}]}`)
	if out := r.send(t, "ui.view.ask", map[string]any{"view": "appointments.day", "locale": "en", "operator": cash}); strings.Contains(out, "Ann") {
		t.Errorf("non-manager on an old snapshot: %s", out)
	}
	if out := r.send(t, "ui.view.ask", map[string]any{"view": "appointments.day", "locale": "en", "operator": mgr}); !strings.Contains(out, "Ann") {
		t.Errorf("manager on an old snapshot: %s", out)
	}
}
