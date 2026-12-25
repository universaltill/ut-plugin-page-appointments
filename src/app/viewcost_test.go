//go:build !wasip1

package app_test

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/universaltill/ut-plugin-page-appointments/src/app"
	"github.com/universaltill/ut-plugin-page-appointments/src/engine"
	"github.com/universaltill/ut-plugin-page-appointments/src/store"
)

// replayDB answers a query it has seen from memory, so that what is counted is
// the plugin's own work and not the test database's.
type replayDB struct {
	store.DB
	seen map[string][]byte
}

func (c *replayDB) Exec(context.Context, string, ...any) (int64, error) { return 1, nil }

func (c *replayDB) Query(ctx context.Context, q string, a ...any) ([]byte, error) {
	k := q + fmt.Sprint(a...)
	if b, ok := c.seen[k]; ok {
		return b, nil
	}
	b, err := c.DB.Query(ctx, q, a...)
	c.seen[k] = b
	return b, err
}

// An Android till runs the plugin in an interpreter, many times slower than
// the other tills, and the host stops a view after 2 s. What a view costs
// there follows the number of things it makes, which, unlike a time, is the
// same on every machine (ut-docs#8351; real times: scripts/realhost-speed.sh).
// A busy shop: 3 people with hours, 12 services, 30 visits a day.
func TestCalendarViews_Cost(t *testing.T) {
	c, _ := busyShop(t, 30)
	ctx := context.Background()
	repo := store.New(c.DB, fixedNow{time.Date(2026, 1, 12, 7, 0, 0, 0, time.UTC)}, func() string { return "x" }, "main")
	hours := map[time.Weekday][]engine.Window{}
	for d := time.Sunday; d <= time.Saturday; d++ {
		hours[d] = []engine.Window{{StartMin: 9 * 60, EndMin: 17 * 60}}
	}
	for _, id := range []string{"st1", "st2", "st3"} {
		if err := repo.SetWorkingHours(ctx, id, hours); err != nil {
			t.Fatal(err)
		}
	}
	for i := 0; i < 8; i++ {
		if err := repo.SaveService(ctx, engine.Service{SKU: fmt.Sprintf("s%d", i), DurationMin: 30 + 15*(i%5), All: true, Active: true}); err != nil {
			t.Fatal(err)
		}
	}
	d := monthDeps(&replayDB{DB: c.DB, seen: map[string][]byte{}})
	d.Now = time.Date(2026, 1, 12, 7, 0, 0, 0, time.UTC)
	h := app.Handlers(d)
	for _, v := range []struct {
		mode string
		most float64
	}{{"day", 3500}, {"week", 11500}, {"month", 2000}} { // were 8714, 51039, 2792
		n := testing.AllocsPerRun(5, func() {
			sendTo(t, h, "ui.view.ask", map[string]any{"view": "appointments.day", "locale": "en", "operator": mgr,
				"params": map[string]string{"view": v.mode, "date": "2026-01-14", "staff": "all"}})
		})
		t.Logf("%s: %.0f allocations", v.mode, n)
		if n > v.most {
			t.Errorf("the busy shop's %s makes %.0f things, want at most %.0f", v.mode, n, v.most)
		}
	}
}
