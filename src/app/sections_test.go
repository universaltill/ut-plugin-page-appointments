//go:build !wasip1

package app_test

import (
	"context"
	"encoding/json"
	"os"
	"strings"
	"testing"

	"github.com/universaltill/ut-plugin-page-appointments/src/engine"
	"github.com/universaltill/ut-plugin-page-appointments/src/store"
)

// One tile (owner 2026-12-16: "move all these booking related to a single
// tile, when we go to that tile we see the rest"): the plugin has ONE menu
// page, Appointments, and its sections are a slim navigation inside it.
func TestOneTile_ManifestHasOnePageAndThePopup(t *testing.T) {
	b, err := os.ReadFile("../../manifest.json")
	if err != nil {
		t.Fatal(err)
	}
	var m struct {
		Entries []struct {
			Type, Key, Label, Route, View, OpensView string
			IconName                                 string `json:"icon_name"`
			OpensView2                               string `json:"opens_view"`
			Config                                   map[string]any
		} `json:"entries"`
	}
	if err := json.Unmarshal(b, &m); err != nil {
		t.Fatal(err)
	}
	var menu, overlay, buttons []string
	for _, e := range m.Entries {
		switch {
		case e.Type == "page" && e.Config["overlay_only"] == true:
			overlay = append(overlay, e.Key)
		case e.Type == "page":
			menu = append(menu, e.Key)
			if e.Route != "/plugin/appointments" || e.View != "appointments.day" || e.IconName != "calendar" {
				t.Errorf("menu page %+v", e)
			}
		case e.Type == "button":
			buttons = append(buttons, e.Key)
		}
	}
	if strings.Join(menu, ",") != "calendar" || strings.Join(overlay, ",") != "till" || strings.Join(buttons, ",") != "open-today" {
		t.Fatalf("menu %v overlay %v buttons %v", menu, overlay, buttons)
	}
}

func seedShop(t *testing.T, r *rigT) {
	repo := store.New(r.db, nil, nil, "main")
	ctx := context.Background()
	_ = repo.SaveResource(ctx, store.ResourceRecord{Resource: engine.Resource{ID: "st1", Kind: "practitioner", Active: true}, DisplayName: "Ana"})
	_ = repo.SaveService(ctx, engine.Service{SKU: "cut", DurationMin: 30, All: true, Active: true})
}

type rigT = rig

var mgr = map[string]any{"user_id": "u1", "role": "manager"}
var cash = map[string]any{"user_id": "u2", "role": "cashier"}

func TestOneTile_SectionsByRole(t *testing.T) {
	r := newRig(t)
	seedShop(t, r)
	cal := r.send(t, "ui.view.ask", map[string]any{"view": "appointments.day", "locale": "en", "operator": mgr})
	for _, want := range []string{`"tab":"waitlist"`, `"tab":"board"`, `"tab":"services"`, `"tab":"team"`, `"tab":"settings"`, "time_grid"} {
		if !strings.Contains(cal, want) {
			t.Fatalf("manager calendar lacks %s: %s", want, cal)
		}
	}
	c := r.send(t, "ui.view.ask", map[string]any{"view": "appointments.day", "locale": "en", "operator": cash})
	if !strings.Contains(c, `"tab":"waitlist"`) || strings.Contains(c, `"tab":"services"`) || strings.Contains(c, `"tab":"settings"`) {
		t.Fatalf("cashier sections: %s", c)
	}
	// a cashier asking for a manager section is refused plainly
	if out := r.send(t, "ui.view.ask", map[string]any{"view": "appointments.day", "locale": "en", "operator": cash, "params": map[string]string{"tab": "settings"}}); !strings.Contains(out, "forbidden") {
		t.Fatalf("cashier reached settings: %s", out)
	}
}

// Operator sign-in off on the till: the ask carries no operator, and the
// handler serves the manager sections (no role limits). The tab bar offers
// them too, so they are reachable without typing a URL; a signed-in
// cashier still gets the stricter bar (debug till 2026-12-23).
func TestOneTile_SignInOffShowsEverySection(t *testing.T) {
	r := newRig(t)
	seedShop(t, r)
	cal := r.send(t, "ui.view.ask", map[string]any{"view": "appointments.day", "locale": "en"})
	for _, want := range []string{`"tab":"waitlist"`, `"tab":"board"`, `"tab":"services"`, `"tab":"team"`, `"tab":"settings"`, "time_grid"} {
		if !strings.Contains(cal, want) {
			t.Fatalf("calendar with sign-in off lacks %s: %s", want, cal)
		}
	}
	st := r.send(t, "ui.view.ask", map[string]any{"view": "appointments.day", "locale": "en", "params": map[string]string{"tab": "settings"}})
	if strings.Contains(st, "forbidden") || !strings.Contains(st, `"current":true,"label":{"key":"appointments.nav.tab.settings"}`) {
		t.Fatalf("settings with sign-in off: %s", st)
	}
	c := r.send(t, "ui.view.ask", map[string]any{"view": "appointments.day", "locale": "en", "operator": cash})
	if strings.Contains(c, `"tab":"services"`) || strings.Contains(c, `"tab":"team"`) || strings.Contains(c, `"tab":"settings"`) {
		t.Fatalf("a signed-in cashier sees manager sections: %s", c)
	}
}

func TestOneTile_SectionPagesAndTheirActions(t *testing.T) {
	r := newRig(t)
	seedShop(t, r)
	sv := r.send(t, "ui.view.ask", map[string]any{"view": "appointments.day", "locale": "en", "operator": mgr, "params": map[string]string{"tab": "services"}})
	if !strings.Contains(sv, `"row_action":{"action":"zsv_edit_service"`) || !strings.Contains(sv, `"current":true,"label":{"key":"appointments.nav.tab.services"}`) {
		t.Fatalf("services section: %s", sv)
	}
	ed := r.send(t, "ui.action.ask", map[string]any{"view": "appointments.day", "action": "zsv_edit_service", "row": "scut", "locale": "en", "operator": mgr})
	if !strings.Contains(ed, "Cut · 30 min") || !strings.Contains(ed, `"action":"zsv_save_service"`) {
		t.Fatalf("edit inside the section: %s", ed)
	}
	// the walk-in queue inside the page
	q := r.send(t, "ui.action.ask", map[string]any{"view": "appointments.day", "action": "zw_queue_add", "locale": "en", "operator": cash,
		"form": map[string]any{"first_name": "Sam", "service": "cut", "staff": "any"}})
	if !strings.Contains(q, "Sam added to the queue") || !strings.Contains(q, `"action":"zw_`) {
		t.Fatalf("queue inside the section: %s", q)
	}
	// Team: who does what, then people, hours, time off and sign-in links
	tm := r.send(t, "ui.view.ask", map[string]any{"view": "appointments.day", "locale": "en", "operator": mgr, "params": map[string]string{"tab": "team"}})
	for _, want := range []string{`"sub":"people"`, `"sub":"hours"`, `"sub":"timeoff"`, `"action":"links"`, "appointments.admin.whodoes.title"} {
		if !strings.Contains(tm, want) {
			t.Fatalf("team lacks %s: %s", want, tm)
		}
	}
	// an unknown section is the calendar
	if out := r.send(t, "ui.view.ask", map[string]any{"view": "appointments.day", "locale": "en", "operator": mgr, "params": map[string]string{"tab": "nope"}}); !strings.Contains(out, "time_grid") {
		t.Fatalf("unknown tab: %s", out)
	}
}

// A sign-in linked to one person has the calendar only: no sections.
func TestOneTile_LinkedStaffSeeCalendarOnly(t *testing.T) {
	r := newRig(t)
	seedShop(t, r)
	repo := store.New(r.db, nil, nil, "main")
	if err := repo.LinkStaff(context.Background(), store.StaffLink{ResourceID: "st1", UserID: "u2"}); err != nil {
		t.Fatal(err)
	}
	out := r.send(t, "ui.view.ask", map[string]any{"view": "appointments.day", "locale": "en", "operator": cash})
	if strings.Contains(out, `"tab":`) || !strings.Contains(out, "time_grid") {
		t.Fatalf("linked staff: %s", out)
	}
}
