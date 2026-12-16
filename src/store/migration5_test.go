package store_test

import (
	"context"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/universaltill/ut-plugin-page-appointments/src/engine"
	"github.com/universaltill/ut-plugin-page-appointments/src/store"
)

// Migration 0005 (engine v2 storage, ut-docs#8341, #8342, #8354) on a
// database that already holds 0.4 / 0.5 data: every old row survives
// unchanged, the immutability rules still hold (and cover the new column),
// and the repository reads the old rows exactly as 0.5 did.

// oldRows is 0.4/0.5 data written with literal SQL of that schema (not the
// current statements, which know the new columns).
const oldRows = `
INSERT INTO resources (id, kind, display_name, colour, status, logbook_staff_ref) VALUES ('s1', 'staff', 'Sam', '#fa0', 'active', 'lb-1');
INSERT INTO resources (id, kind, display_name, colour, status, logbook_staff_ref) VALUES ('c1', 'chair', 'Chair 1', '', 'inactive', '');
INSERT INTO working_hours (resource_id, weekday, start_min, end_min) VALUES ('s1', 3, 540, 1020);
INSERT INTO time_off (id, resource_id, from_utc, to_utc, reason) VALUES ('to1', 's1', 1768550400, 1768554000, 'holiday');
INSERT INTO services (sku, duration_min, buffer_min, all_resources, active) VALUES ('cut', 30, 10, 0, 1);
INSERT INTO service_resources (sku, resource_id) VALUES ('cut', 's1');
INSERT INTO settings (key, value) VALUES ('slot_step_min', '15');
INSERT INTO appointment_lines (appointment_id, line_no, sku, name_snapshot, qty, amount_minor, duration_min, buffer_min) VALUES ('a1', 0, 'cut', 'Cut', 1, 2500, 30, 10);
INSERT INTO appointments (id, origin_till_id, source, resource_id, start_utc, end_utc, buffer_min, walk_in, state, client_first_name, currency, sale_ref, late_cancel, supersedes_id, created_at) VALUES ('a1', 't1', 'own', 's1', 1768381200, 1768383000, 10, 0, 'booked', 'Ann', 'GBP', '', 0, '', 1768370000);
INSERT INTO appointment_events (id, appointment_id, at, actor_user_id, kind, from_state, to_state, reason, conflicting_ids) VALUES ('e1', 'a1', 1768370000, 'u1', 'state_change', '', 'booked', '', '[]');
INSERT INTO appointment_lines (appointment_id, line_no, sku, name_snapshot, qty, amount_minor, duration_min, buffer_min) VALUES ('a2', 0, 'cut', 'Cut', 1, 2500, 30, 10);
INSERT INTO appointments (id, origin_till_id, source, resource_id, start_utc, end_utc, buffer_min, walk_in, state, client_first_name, currency, sale_ref, late_cancel, supersedes_id, created_at) VALUES ('a2', 't1', 'own', 'c1', 1768384800, 1768386600, 10, 1, 'checked_in', '', 'GBP', '', 0, '', 1768384800);
INSERT INTO walkin_queue (id, seq, arrived_utc, first_name, service_sku, duration_min, buffer_min, resource_ids) VALUES ('q1', 1, 1768384000, 'Bo', 'cut', 30, 10, '["s1"]');
INSERT INTO completion_outbox (appointment_id, sale_ref, payload, published) VALUES ('a0', 'sale-1', '{}', 1);
INSERT INTO queue_calls (queue_id, seq, resource_id, at_utc, call_count, skipped) VALUES ('q1', 1, 's1', 1768384100, 1, 0);
`

// oldColumns reads every table of 0.5 with its 0.5 columns only, so the
// before/after comparison ignores the columns 0005 adds.
var oldColumns = []string{
	`SELECT id, kind, display_name, colour, status, logbook_staff_ref FROM resources ORDER BY id`,
	`SELECT * FROM working_hours ORDER BY resource_id`,
	`SELECT * FROM time_off ORDER BY id`,
	`SELECT sku, duration_min, buffer_min, all_resources, active FROM services ORDER BY sku`,
	`SELECT * FROM service_resources ORDER BY sku`,
	`SELECT * FROM settings ORDER BY key`,
	`SELECT appointment_id, line_no, sku, name_snapshot, qty, amount_minor, duration_min, buffer_min FROM appointment_lines ORDER BY appointment_id, line_no`,
	`SELECT id, origin_till_id, source, resource_id, start_utc, end_utc, buffer_min, walk_in, state, client_first_name, currency, sale_ref, late_cancel, supersedes_id, created_at FROM appointments ORDER BY id`,
	`SELECT * FROM appointment_events ORDER BY id`,
	`SELECT * FROM walkin_queue ORDER BY id`,
	`SELECT * FROM completion_outbox ORDER BY appointment_id`,
	`SELECT * FROM queue_calls ORDER BY queue_id`,
}

func readOld(t *testing.T, c *cliDB) []string {
	t.Helper()
	var out []string
	for _, q := range oldColumns {
		b, err := c.Query(ctx, q)
		if err != nil {
			t.Fatalf("%s: %v", q, err)
		}
		out = append(out, string(b))
	}
	return out
}

func migratedOldDB(t *testing.T) *cliDB {
	t.Helper()
	c := newCLIDB(t)
	ms, err := store.Migrations()
	if err != nil {
		t.Fatal(err)
	}
	for _, m := range ms[:4] {
		if err := c.script(m.SQL); err != nil {
			t.Fatalf("migration %d: %v", m.Version, err)
		}
	}
	if err := c.script(oldRows); err != nil {
		t.Fatal(err)
	}
	before := readOld(t, c)
	if err := c.script(ms[4].SQL); err != nil {
		t.Fatalf("0005: %v", err)
	}
	if after := readOld(t, c); !reflect.DeepEqual(before, after) {
		t.Fatalf("0005 changed old rows\nbefore %v\nafter  %v", before, after)
	}
	return c
}

func TestMigration5_KeepsOldRowsAndRules_SQLite(t *testing.T) {
	c := migratedOldDB(t)
	refused := []string{
		`UPDATE appointments SET start_utc = 5 WHERE id = 'a1'`,
		`UPDATE appointments SET appt_type = 'emergency' WHERE id = 'a1'`, // the new column is booking data too
		`UPDATE appointments SET client_first_name = 'Bob' WHERE id = 'a1'`,
		`DELETE FROM appointments WHERE id = 'a1'`,
		`UPDATE appointment_lines SET segments = '[]' WHERE appointment_id = 'a1'`,
		`DELETE FROM appointment_events WHERE id = 'e1'`,
		`INSERT INTO resources (id, kind, display_name, status) VALUES ('x', 'desk', 'Desk', 'active')`,
		`INSERT INTO extension_fields (key, entity, type, label_key, sensitivity) VALUES ('com.x.allergy', 'person', 'text', 'k', 'health')`,
		`INSERT INTO extension_fields (key, entity, type, label_key, sensitivity) VALUES ('com.x.allergy', 'person', 'text', 'k', 'special')`,
		`INSERT INTO waitlist (id, seq, first_name, duration_min, from_utc, to_utc, created_at) VALUES ('w9', 1, '` + strings.Repeat("a", 41) + `', 30, 1, 2, 1)`,
	}
	for _, q := range refused {
		if err := c.script(q + ";"); err == nil {
			t.Errorf("schema accepted: %s", q)
		}
	}
	for _, q := range []string{
		`UPDATE appointments SET state = 'confirmed' WHERE id = 'a1'`,
		`UPDATE appointments SET client_first_name = '' WHERE id = 'a1'`,
		`INSERT INTO resources (id, kind, display_name, status) VALUES ('rm1', 'room', 'Room 1', 'active')`,
		`INSERT INTO resources (id, kind, display_name, status) VALUES ('p1', 'practitioner', 'Pat', 'active')`,
	} {
		if err := c.script(q + ";"); err != nil {
			t.Errorf("%s: %v", q, err)
		}
	}
}

func TestMigration5_HoldsAndOffersRules_SQLite(t *testing.T) {
	c := migratedOldDB(t)
	for _, q := range []string{
		`INSERT INTO appointment_holds (appointment_id, hold_no, resource_id, kind, segment, start_utc, end_utc) VALUES ('a3', 0, 's1', 'staff', 'active', 10, 20)`,
		`INSERT INTO waitlist_offers (id, entry_id, slot_id, at_utc, expires_utc, state) VALUES ('o1', 'w1', 'a1', 1, 2, 'open')`,
		`INSERT INTO waitlist_offers (id, entry_id, slot_id, at_utc, expires_utc, state) VALUES ('o2', 'w2', 'a1', 1, 2, 'expired')`,
		`UPDATE waitlist_offers SET state = 'accepted' WHERE id = 'o1'`,
	} {
		if err := c.script(q + ";"); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	for _, q := range []string{
		`UPDATE appointment_holds SET end_utc = 30 WHERE appointment_id = 'a3'`,
		`DELETE FROM appointment_holds WHERE appointment_id = 'a3'`,
		`INSERT INTO appointment_holds (appointment_id, hold_no, resource_id, kind, segment, start_utc, end_utc) VALUES ('a3', 1, 's1', 'staff', 'nap', 10, 20)`,
		// one accepted offer per freed slot: the second accept loses in the DB too
		`UPDATE waitlist_offers SET state = 'accepted' WHERE id = 'o2'`,
		// one entry is offered a slot once
		`INSERT INTO waitlist_offers (id, entry_id, slot_id, at_utc, expires_utc, state) VALUES ('o3', 'w2', 'a1', 1, 2, 'open')`,
	} {
		if err := c.script(q + ";"); err == nil {
			t.Errorf("schema accepted: %s", q)
		}
	}
}

// The repository reads the migrated 0.4 rows as 0.5 did: no holds, no type,
// no line segments, the 0.4 kinds; the engine therefore treats them as 0.4.
func TestMigration5_RepositoryReadsOldRowsAsBefore_SQLite(t *testing.T) {
	c := migratedOldDB(t)
	clk := &clock{t: at(14, 8, 0)}
	repo := store.New(c, clk, counter("n"), "t1")
	bs, err := repo.Current(context.Background(), at(14, 0, 0), at(15, 0, 0), "")
	if err != nil || len(bs) != 2 {
		t.Fatalf("%v %+v", err, bs)
	}
	a1 := bs[0]
	want := engine.Appointment{ID: "a1", OriginTillID: "t1", Source: "own", ResourceID: "s1",
		Start: time.Unix(1768381200, 0).UTC(), End: time.Unix(1768383000, 0).UTC(), BufferMin: 10, State: engine.Booked,
		CreatedAt: time.Unix(1768370000, 0).UTC(), Lines: []engine.Line{line("cut", 30, 10)}}
	if !reflect.DeepEqual(a1.Appointment, want) || a1.FirstName != "Ann" || a1.Currency != "GBP" || a1.Type != "" {
		t.Fatalf("a1\n got %+v\nwant %+v", a1, want)
	}
	if hs := engine.HoldsOf(a1.Appointment); len(hs) != 2 || hs[1].End != time.Unix(1768383600, 0).UTC() {
		t.Fatalf("0.4 hold [start, end+buffer): %+v", hs)
	}
	rs, err := repo.Resources(context.Background())
	if err != nil || len(rs) != 2 || rs[0].Kind != "chair" || rs[1].Kind != "staff" || rs[1].Breaks != nil || rs[1].Rota != nil ||
		!reflect.DeepEqual(rs[1].WorkingHours, map[time.Weekday][]engine.Window{time.Wednesday: {{StartMin: 540, EndMin: 1020}}}) {
		t.Fatalf("%v %+v", err, rs)
	}
	svcs, err := repo.Services(context.Background())
	if err != nil || len(svcs) != 1 || svcs[0].Segments != nil || svcs[0].Requires != nil || svcs[0].DurationMin != 30 ||
		!reflect.DeepEqual(svcs[0].ResourceIDs, []string{"s1"}) {
		t.Fatalf("%v %+v", err, svcs)
	}
	// A new 0.4-shaped booking over the old row is still refused by the
	// guarded insert (the old row holds [09:00, 09:40) on s1).
	_, err = repo.Create(context.Background(), store.NewBooking{Appointment: draft("s1", time.Unix(1768383000, 0).UTC(), 30, 0), FirstName: "Cy"})
	if err != engine.ErrConflict {
		t.Fatalf("booking in the old row's buffer: %v", err)
	}
	if _, err := repo.Create(context.Background(), store.NewBooking{Appointment: draft("s1", time.Unix(1768383600, 0).UTC(), 30, 0), FirstName: "Cy"}); err != nil {
		t.Fatalf("booking after the old row's buffer: %v", err)
	}
}
