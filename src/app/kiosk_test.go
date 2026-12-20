//go:build !wasip1

package app_test

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/universaltill/ut-plugin-page-appointments/src/engine"
	"github.com/universaltill/ut-plugin-page-appointments/src/money"
	"github.com/universaltill/ut-plugin-page-appointments/src/store"
)

// Review 2026-12-20 P5: the self-order kiosk / customer-screen sign-in sees
// the queue board only. Core's ui.* ask carries the signed-in session as
// "operator" {user_id, role, permissions} (universal-till
// internal/pages/plugin_view.go pluginOperator); the kiosk sign-in is the
// seeded user id "kiosk" with role "cashier" (migration 001_init.sql,
// internal/pages/auth_page.go kioskUserID). Any other tab, view or posted
// calendar action is refused and changes nothing.
var kiosk = map[string]any{"user_id": "kiosk", "role": "cashier", "permissions": []string{"sales"}}

func kioskRig(t *testing.T) (*rig, *store.Repository) {
	t.Helper()
	r := newRig(t)
	seedShop(t, r)
	repo := store.New(r.db, fixedNow{r.now}, func() string { return "seed-1" }, "main")
	start := time.Date(2026, 1, 14, 10, 30, 0, 0, time.UTC)
	if _, err := repo.Create(context.Background(), store.NewBooking{FirstName: "Zoe", ActorUserID: "u1", Appointment: engine.Appointment{
		ID: "a1", ResourceID: "st1", Start: start, End: start.Add(30 * time.Minute),
		Lines: []engine.Line{{SKU: "cut", Name: "Cut", Qty: 1, Amount: money.FromMinor(2500), DurationMin: 30}}}}); err != nil {
		t.Fatal(err)
	}
	return r, repo
}

func refusedForKiosk(out string) bool {
	return (strings.Contains(out, notAllowed) || strings.Contains(out, "forbidden")) &&
		!strings.Contains(out, "time_grid") && !strings.Contains(out, "Zoe") && !strings.Contains(out, `"tab":"calendar"`)
}

func TestKioskSignIn_SeesTheBoardOnly(t *testing.T) {
	r, repo := kioskRig(t)
	// the board works, with no way to the calendar or another section
	board := r.send(t, "ui.view.ask", map[string]any{"view": "appointments.day", "locale": "en", "operator": kiosk, "params": map[string]string{"tab": "board"}})
	if !strings.Contains(board, "appointments.nav.board") || strings.Contains(board, notAllowed) {
		t.Fatalf("kiosk board: %s", board)
	}
	for _, leak := range []string{`"tab":"calendar"`, `"tab":"waitlist"`, "time_grid", "Zoe"} {
		if strings.Contains(board, leak) {
			t.Errorf("kiosk board shows %q: %s", leak, board)
		}
	}
	if out := r.send(t, "ui.action.ask", map[string]any{"view": "appointments.day", "action": "zq_refresh", "locale": "en", "operator": kiosk}); !strings.Contains(out, "appointments.nav.board") {
		t.Fatalf("kiosk board refresh: %s", out)
	}
	// every other page, by tab or by view name, is refused
	for _, tab := range []string{"", "calendar", "waitlist", "services", "team", "settings"} {
		p := map[string]string{}
		if tab != "" {
			p["tab"] = tab
		}
		if out := r.send(t, "ui.view.ask", map[string]any{"view": "appointments.day", "locale": "en", "operator": kiosk, "params": p}); !refusedForKiosk(out) {
			t.Errorf("kiosk opened ?tab=%s: %s", tab, out)
		}
	}
	for _, v := range []string{"appointments.today", "appointments.till", "appointments.waitlist", "appointments.settings", "appointments.services"} {
		if out := r.send(t, "ui.view.ask", map[string]any{"view": v, "locale": "en", "operator": kiosk}); !refusedForKiosk(out) {
			t.Errorf("kiosk opened view %s: %s", v, out)
		}
	}
	// posted calendar actions (open, cancel, move, check in, paid, ...) are refused
	day := "20260114"
	for _, a := range []struct{ view, action, row string }{
		{"appointments.day", "calopen_d_" + day + "_all", "ba1"},
		{"appointments.day", "cal_d_" + day + "_all", ""},
		{"appointments.day", "open_a1", ""},
		{"appointments.day", "ask_cancelc_a1", ""},
		{"appointments.day", "do_cancelc_a1", ""},
		{"appointments.day", "k_do_cancelc_a1", ""},
		{"appointments.day", "move_a1", ""},
		{"appointments.day", "domove_a1", ""},
		{"appointments.day", "markpaid_a1", ""},
		{"appointments.day", "begin_a1", ""},
		{"appointments.day", "ci_a1", ""},
		{"appointments.day", "today", ""},
		{"appointments.day", "create", ""},
		{"appointments.day", "zw_queue_add", ""},
		{"appointments.day", "queue_add", ""},
		{"appointments.today", "ci_a1", ""},
		{"appointments.till", "start_a1", ""},
		{"appointments.till", "sel_a1", ""},
		{"appointments.waitlist", "wladd", ""},
	} {
		out := r.send(t, "ui.action.ask", map[string]any{"view": a.view, "action": a.action, "row": a.row, "locale": "en", "operator": kiosk,
			"form": map[string]any{"first_name": "Kim", "service": "cut", "staff": "st1", "date": "2026-01-14", "time": "2026-01-14T11:00:00Z"}})
		if !refusedForKiosk(out) {
			t.Errorf("kiosk posted %s on %s: %s", a.action, a.view, out)
		}
	}
	b, err := repo.Get(context.Background(), "a1")
	if err != nil || b.State != engine.Booked {
		t.Fatalf("the booking changed under kiosk posts: %v %v", b.State, err)
	}
	if n := queueLen(t, r); n != 0 {
		t.Fatalf("kiosk posts queued %d walk-ins", n)
	}
	// a cashier on the same till keeps the calendar
	if out := r.send(t, "ui.view.ask", map[string]any{"view": "appointments.day", "locale": "en", "operator": cash}); !strings.Contains(out, "time_grid") {
		t.Fatalf("cashier lost the calendar: %s", out)
	}
}
