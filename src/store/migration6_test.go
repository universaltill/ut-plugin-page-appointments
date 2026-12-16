package store_test

import (
	"context"
	"strings"
	"testing"

	"github.com/universaltill/ut-plugin-page-appointments/src/engine"
	"github.com/universaltill/ut-plugin-page-appointments/src/store"
)

// Migration 0006 (hand test round 3): a DB-level guard against the place-only
// service shape (requires a room, chair or equipment but no person), which
// the store already refuses (ErrServiceNoPerson) but a raw seed or import
// could still write. It only adds two triggers: no row is rewritten, so a
// row stored in that shape before 0006 survives (the Services page warns
// about it) and can be fixed by saving it with a person.
func TestMigration6_RefusesPlaceOnlyServices_SQLite(t *testing.T) {
	c := newCLIDB(t)
	ms, err := store.Migrations()
	if err != nil {
		t.Fatal(err)
	}
	for _, m := range ms[:5] {
		if err := c.script(m.SQL); err != nil {
			t.Fatalf("migration %d: %v", m.Version, err)
		}
	}
	// stored in the old shape before 0006
	const old = `INSERT INTO services (sku, duration_min, buffer_min, all_resources, active, segments, requires) VALUES ('roomonly', 30, 0, 1, 1, '', '[{"kind":"room"}]');`
	if err := c.script(old); err != nil {
		t.Fatal(err)
	}
	if err := c.script(ms[5].SQL); err != nil {
		t.Fatalf("0006: %v", err)
	}
	if b, err := c.Query(ctx, `SELECT requires FROM services WHERE sku = 'roomonly'`); err != nil || !strings.Contains(string(b), "room") {
		t.Fatalf("0006 touched the old row: %s %v", b, err)
	}
	refused := []string{
		`INSERT INTO services (sku, duration_min, buffer_min, all_resources, active, segments, requires) VALUES ('r2', 30, 0, 1, 1, '', '[{"kind":"room"}]')`,
		`INSERT INTO services (sku, duration_min, buffer_min, all_resources, active, segments, requires) VALUES ('r3', 30, 0, 1, 1, '', '[{"kind":"chair"},{"kind":"equipment","resource_ids":["e1"]}]')`,
		`INSERT INTO services (sku, duration_min, buffer_min, all_resources, active, segments, requires) VALUES ('r4', 30, 0, 1, 1, '', 'not json')`,
		`UPDATE services SET requires = '[{"kind":"room"}]' WHERE sku = 'cut'`,
	}
	allowed := []string{
		`INSERT INTO services (sku, duration_min, buffer_min, all_resources, active, segments, requires) VALUES ('cut', 30, 0, 1, 1, '', '')`,
		`INSERT INTO services (sku, duration_min, buffer_min, all_resources, active, segments, requires) VALUES ('tint', 75, 0, 1, 1, '', '[{"kind":"practitioner"},{"kind":"room"}]')`,
		`INSERT INTO services (sku, duration_min, buffer_min, all_resources, active, segments, requires) VALUES ('old', 30, 0, 1, 1, '', '[{"kind":"staff"},{"kind":"chair"}]')`,
		`INSERT INTO services (sku, duration_min, buffer_min, all_resources, active, segments, requires) VALUES ('empty', 30, 0, 1, 1, '', '[]')`,
		// the old row is fixed by saving it with a person; other columns of it can change
		`UPDATE services SET active = 0 WHERE sku = 'roomonly'`,
		`UPDATE services SET requires = '[{"kind":"practitioner"},{"kind":"room"}]' WHERE sku = 'roomonly'`,
	}
	for _, q := range allowed[:4] {
		if err := c.script(q + ";"); err != nil {
			t.Errorf("%s: %v", q, err)
		}
	}
	for _, q := range refused {
		if err := c.script(q + ";"); err == nil {
			t.Errorf("schema accepted: %s", q)
		}
	}
	for _, q := range allowed[4:] {
		if err := c.script(q + ";"); err != nil {
			t.Errorf("%s: %v", q, err)
		}
	}
	// the repository still writes and reads every valid shape through 0006
	repo := store.New(c, nil, nil, "till1")
	svc := engine.Service{SKU: "colour", DurationMin: 75, All: true, Active: true,
		Requires: []engine.Requirement{{Kind: engine.ResourcePractitioner}, {Kind: engine.ResourceRoom}}}
	if err := repo.SaveService(context.Background(), svc); err != nil {
		t.Fatal(err)
	}
	svcs, err := repo.Services(context.Background())
	if err != nil || len(svcs) != 6 {
		t.Fatalf("%v %+v", err, svcs)
	}
}
