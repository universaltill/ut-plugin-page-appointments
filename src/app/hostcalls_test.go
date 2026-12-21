//go:build !wasip1

package app_test

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/universaltill/universal-till/sdk/plugin"

	"github.com/universaltill/ut-plugin-page-appointments/src/adapter"
	"github.com/universaltill/ut-plugin-page-appointments/src/app"
	"github.com/universaltill/ut-plugin-page-appointments/src/engine"
	"github.com/universaltill/ut-plugin-page-appointments/src/money"
	"github.com/universaltill/ut-plugin-page-appointments/src/store"
	"github.com/universaltill/ut-plugin-page-appointments/src/store/memdb"
)

// callDB counts every host call (db_exec and db_query) the plugin makes.
type callDB struct {
	store.DB
	calls int
}

func (c *callDB) Query(ctx context.Context, q string, a ...any) ([]byte, error) {
	c.calls++
	return c.DB.Query(ctx, q, a...)
}

func (c *callDB) Exec(ctx context.Context, q string, a ...any) (int64, error) {
	c.calls++
	return c.DB.Exec(ctx, q, a...)
}

// catAll prices every SKU it is asked for (a till catalogue with all the
// shop's services).
type catAll struct{}

func (catAll) Items(skus []string) (map[string]adapter.Item, error) {
	out := map[string]adapter.Item{}
	for _, s := range skus {
		out[s] = adapter.Item{Name: s, Price: money.FromMinor(2500), Active: true}
	}
	return out, nil
}

// busyShop is 3 people, 4 services and perDay bookings on every day of the
// week of 2026-01-14 (Monday 12th to Sunday 18th), 30 minutes each, spread
// over the people from 09:00.
func busyShop(t *testing.T, perDay int) (*callDB, plugin.Handlers) {
	t.Helper()
	db := memdb.New()
	ctx := context.Background()
	n := 0
	repo := store.New(db, fixedNow{time.Date(2026, 1, 12, 7, 0, 0, 0, time.UTC)}, func() string { n++; return fmt.Sprintf("seed-%d", n) }, "main")
	for i, name := range []string{"Ana", "Ben", "Cai"} {
		if err := repo.SaveResource(ctx, store.ResourceRecord{Resource: engine.Resource{ID: fmt.Sprintf("st%d", i+1), Kind: "practitioner", Active: true}, DisplayName: name}); err != nil {
			t.Fatal(err)
		}
	}
	for i, sku := range []string{"cut", "beard", "wash", "colour"} {
		if err := repo.SaveService(ctx, engine.Service{SKU: sku, DurationMin: 15 + 15*(i%3), All: true, Active: true}); err != nil {
			t.Fatal(err)
		}
	}
	for d := 12; d <= 18; d++ {
		for k := 0; k < perDay; k++ {
			start := time.Date(2026, 1, d, 9, 0, 0, 0, time.UTC).Add(time.Duration(k/3) * 30 * time.Minute)
			if _, err := repo.Create(ctx, store.NewBooking{FirstName: "Cl" + string(rune('a'+k%26)), ActorUserID: "u1", Appointment: engine.Appointment{
				ResourceID: fmt.Sprintf("st%d", k%3+1), Start: start, End: start.Add(30 * time.Minute),
				Lines: []engine.Line{{SKU: "cut", Name: "Cut", Qty: 1, Amount: money.FromMinor(2500), DurationMin: 30}}}}); err != nil {
				t.Fatalf("seed booking %d on the %dth: %v", k, d, err)
			}
		}
	}
	c := &callDB{DB: db}
	m := 0
	h := app.Handlers(app.Deps{DB: c, Catalogue: catAll{}, Receipts: rec{}, Pub: &pub{},
		ShopCurrency: func() (string, error) { return "GBP", nil },
		IDs:          func() string { m++; return fmt.Sprintf("id-%d", m) },
		Now:          time.Date(2026, 1, 12, 7, 0, 0, 0, time.UTC)})
	// first open seeds the settings; not counted
	sendTo(t, h, "ui.view.ask", map[string]any{"view": "appointments.day", "locale": "en", "operator": mgr, "params": map[string]string{"view": "day", "date": "2026-01-14"}})
	return c, h
}

func sendTo(t *testing.T, h plugin.Handlers, typ string, payload any) string {
	t.Helper()
	pl, _ := json.Marshal(payload)
	ev, _ := json.Marshal(map[string]any{"id": "e1", "type": typ, "timestamp": "2026-01-12T07:00:00Z", "payload": json.RawMessage(pl)})
	out, err := plugin.Dispatch(h, ev, "")
	if err != nil {
		t.Fatalf("%s: %v", typ, err)
	}
	return string(out)
}

// Final review 2026-12-21 B1: the week view read every day again and every
// booking's lines with a host call of its own, so a normal salon week made
// 200 to 500 host calls (the day view failed the host deadline at 135). The
// calls for a screen must not grow with the bookings or with the days shown.
func TestCalendarViews_HostCallsDoNotGrowWithBookings(t *testing.T) {
	const limit = 40
	for _, mode := range []string{"day", "week", "month"} {
		calls := func(perDay int) int {
			c, h := busyShop(t, perDay)
			c.calls = 0
			out := sendTo(t, h, "ui.view.ask", map[string]any{"view": "appointments.day", "locale": "en", "operator": mgr,
				"params": map[string]string{"view": mode, "date": "2026-01-14", "staff": "all"}})
			if !strings.Contains(out, "Cla") {
				t.Fatalf("%s view with %d a day draws no booking: %.400s", mode, perDay, out)
			}
			return c.calls
		}
		few, many := calls(2), calls(30)
		if many != few || many > limit {
			t.Errorf("%s view: %d host calls with 2 bookings a day, %d with 30: want the same number, at most %d", mode, few, many, limit)
		}
	}
}
