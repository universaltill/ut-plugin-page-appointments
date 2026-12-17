//go:build !wasip1

package app_test

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/universaltill/ut-plugin-page-appointments/src/app"
	"github.com/universaltill/ut-plugin-page-appointments/src/calendar"
	"github.com/universaltill/ut-plugin-page-appointments/src/engine"
	"github.com/universaltill/ut-plugin-page-appointments/src/store"
)

// The board view routes to the calendar with the shop name from the host, and
// call_next on the day view reaches the store (ut-docs#8344).
func TestBoardRoutesWithShopName(t *testing.T) {
	r := newRig(t)
	d := app.Deps{DB: r.db, Catalogue: cat{}, Receipts: rec{}, Pub: &pub{},
		ShopCurrency: func() (string, error) { return "GBP", nil },
		ShopName:     func() (string, error) { return "Corner Shop", nil },
		IDs:          func() string { r.n++; return fmt.Sprintf("id-%d", r.n) }}
	r.h = app.Handlers(d)
	repo := store.New(r.db, nil, nil, "main")
	ctx := context.Background()
	_ = repo.SaveResource(ctx, store.ResourceRecord{Resource: engine.Resource{ID: "st1", Kind: "staff", Active: true}, DisplayName: "Ana"})
	_ = repo.SaveService(ctx, engine.Service{SKU: "cut", DurationMin: 30, All: true, Active: true})
	r.send(t, "ui.action.ask", map[string]any{"view": "appointments.day", "action": "queue_add", "locale": "en",
		"form": map[string]any{"first_name": "Sam", "service": "cut", "staff": "any"}})
	r.send(t, "ui.action.ask", map[string]any{"view": "appointments.day", "action": "call_next", "locale": "en"})
	out := r.send(t, "ui.view.ask", map[string]any{"view": calendar.ViewBoard, "locale": "en"})
	if !strings.Contains(out, "Corner Shop") || !strings.Contains(out, `"1 S."`) || strings.Contains(out, "Sam") {
		t.Fatalf("board: %s", out)
	}
	// a host that cannot answer the shop name still draws the board
	d.ShopName = func() (string, error) { return "", fmt.Errorf("refused") }
	r.h = app.Handlers(d)
	if out := r.send(t, "ui.view.ask", map[string]any{"view": calendar.ViewBoard, "locale": "en"}); !strings.Contains(out, `"title":{"key":"appointments.nav.board"}`) {
		t.Fatalf("board without shop name: %s", out)
	}
}

// The board is the Queue board section of the one Appointments page
// (owner 2026-12-16): a customer screen opens /plugin/appointments?tab=board.
func TestBoardIsASectionOfThePage(t *testing.T) {
	r := newRig(t)
	out := r.send(t, "ui.view.ask", map[string]any{"view": calendar.ViewDay, "locale": "en", "params": map[string]string{"tab": "board"}})
	if !strings.Contains(out, `"title":{"key":"appointments.nav.board"}`) || !strings.Contains(out, `"current":true,"label":{"key":"appointments.nav.tab.board"}`) {
		t.Fatalf("board section: %s", out)
	}
}
