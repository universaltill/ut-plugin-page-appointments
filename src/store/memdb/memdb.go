// Package memdb is a statement-level, SQLite-free test double of store.DB. It
// understands exactly the statements in store/sql.go (matched by their exact
// text) and keeps the tables in memory. It enforces primary keys and the
// "append-only / booking data immutable" rules the real migrations enforce
// with triggers only as far as the statements allow (there is no statement
// that edits booking data). store's contract tests run the same suite against
// this double and against real SQLite when the sqlite3 command is installed,
// so the two cannot drift silently.
package memdb

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"sync"

	"github.com/universaltill/ut-plugin-page-appointments/src/store"
)

type rec = map[string]any

// DB is the in-memory database. The zero value is not usable; use New.
type DB struct {
	mu     sync.Mutex
	tables map[string][]rec
	// FailExec, when set, is called before every Exec; a non-nil error is
	// returned instead of running the statement (crash injection in tests).
	FailExec func(q string, args []any) error
}

// New returns an empty database.
func New() *DB { return &DB{tables: map[string][]rec{}} }

func asInt(v any) int64 {
	switch x := v.(type) {
	case int:
		return int64(x)
	case int64:
		return x
	case bool:
		if x {
			return 1
		}
		return 0
	}
	panic(fmt.Sprintf("memdb: not an integer: %T", v))
}

func asStr(v any) string {
	s, ok := v.(string)
	if !ok {
		panic(fmt.Sprintf("memdb: not a string: %T", v))
	}
	return s
}

func (d *DB) find(table string, match func(rec) bool) int {
	for i, r := range d.tables[table] {
		if match(r) {
			return i
		}
	}
	return -1
}

func (d *DB) del(table string, match func(rec) bool) int64 {
	var keep []rec
	var n int64
	for _, r := range d.tables[table] {
		if match(r) {
			n++
		} else {
			keep = append(keep, r)
		}
	}
	d.tables[table] = keep
	return n
}

func (d *DB) insert(table string, r rec, key ...string) error {
	if len(key) > 0 {
		if d.find(table, func(o rec) bool {
			for _, k := range key {
				if o[k] != r[k] {
					return false
				}
			}
			return true
		}) >= 0 {
			return fmt.Errorf("memdb: UNIQUE constraint failed: %s", table)
		}
	}
	d.tables[table] = append(d.tables[table], r)
	return nil
}

// Exec implements store.DB.
func (d *DB) Exec(_ context.Context, q string, a ...any) (int64, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.FailExec != nil {
		if err := d.FailExec(q, a); err != nil {
			return 0, err
		}
	}
	switch q {
	case store.SQLUpsertResource:
		r := rec{"id": a[0], "kind": a[1], "display_name": a[2], "colour": a[3], "status": a[4], "logbook_staff_ref": a[5], "breaks": "", "rota": ""}
		switch a[1] {
		case "staff", "chair", "practitioner", "room", "equipment", "other":
		default:
			return 0, fmt.Errorf("memdb: CHECK constraint failed: resources.kind")
		}
		if i := d.find("resources", func(o rec) bool { return o["id"] == a[0] }); i >= 0 {
			r["breaks"], r["rota"] = d.tables["resources"][i]["breaks"], d.tables["resources"][i]["rota"]
			d.tables["resources"][i] = r
		} else {
			d.tables["resources"] = append(d.tables["resources"], r)
		}
		return 1, nil
	case store.SQLSetResourceBreaks, store.SQLSetResourceRota:
		col := "breaks"
		if q == store.SQLSetResourceRota {
			col = "rota"
		}
		i := d.find("resources", func(o rec) bool { return o["id"] == a[0] })
		if i < 0 {
			return 0, nil
		}
		d.tables["resources"][i][col] = asStr(a[1])
		return 1, nil
	case store.SQLDeleteWorkingHours:
		return d.del("working_hours", func(o rec) bool { return o["resource_id"] == a[0] }), nil
	case store.SQLInsertWorkingHour:
		return 1, d.insert("working_hours", rec{"resource_id": a[0], "weekday": asInt(a[1]), "start_min": asInt(a[2]), "end_min": asInt(a[3])}, "resource_id", "weekday", "start_min")
	case store.SQLInsertTimeOff:
		return 1, d.insert("time_off", rec{"id": a[0], "resource_id": a[1], "from_utc": asInt(a[2]), "to_utc": asInt(a[3]), "reason": a[4]}, "id")
	case store.SQLDeleteTimeOff:
		return d.del("time_off", func(o rec) bool { return o["id"] == a[0] }), nil
	case store.SQLUpsertService:
		r := rec{"sku": a[0], "duration_min": asInt(a[1]), "buffer_min": asInt(a[2]), "all_resources": asInt(a[3]), "active": asInt(a[4]),
			"segments": asStr(a[5]), "requires": asStr(a[6])}
		if i := d.find("services", func(o rec) bool { return o["sku"] == a[0] }); i >= 0 {
			d.tables["services"][i] = r
		} else {
			d.tables["services"] = append(d.tables["services"], r)
		}
		return 1, nil
	case store.SQLDeleteServiceResource:
		return d.del("service_resources", func(o rec) bool { return o["sku"] == a[0] }), nil
	case store.SQLInsertServiceResource:
		return 1, d.insert("service_resources", rec{"sku": a[0], "resource_id": a[1]}, "sku", "resource_id")
	case store.SQLUpsertSetting:
		r := rec{"key": a[0], "value": a[1]}
		if i := d.find("settings", func(o rec) bool { return o["key"] == a[0] }); i >= 0 {
			d.tables["settings"][i] = r
		} else {
			d.tables["settings"] = append(d.tables["settings"], r)
		}
		return 1, nil
	case store.SQLInsertLine: // INSERT OR IGNORE
		r := rec{"appointment_id": a[0], "line_no": asInt(a[1]), "sku": a[2], "name_snapshot": a[3], "qty": asInt(a[4]),
			"amount_minor": asInt(a[5]), "duration_min": asInt(a[6]), "buffer_min": asInt(a[7]), "segments": asStr(a[8])}
		if d.find("appointment_lines", func(o rec) bool { return o["appointment_id"] == a[0] && o["line_no"] == r["line_no"] }) >= 0 {
			return 0, nil
		}
		d.tables["appointment_lines"] = append(d.tables["appointment_lines"], r)
		return 1, nil
	case store.SQLInsertAppointment, store.SQLInsertAppointmentFree:
		if q == store.SQLInsertAppointmentFree && d.overlapsHolding(a) {
			return 0, nil
		}
		if a[13] != "" && d.find("appointments", func(o rec) bool { return o["supersedes_id"] == a[13] }) >= 0 {
			return 0, fmt.Errorf("memdb: UNIQUE constraint failed: appointments.supersedes_id")
		}
		return 1, d.insert("appointments", rec{"id": a[0], "origin_till_id": a[1], "source": a[2], "resource_id": a[3],
			"start_utc": asInt(a[4]), "end_utc": asInt(a[5]), "buffer_min": asInt(a[6]), "walk_in": asInt(a[7]), "state": a[8],
			"client_first_name": a[9], "currency": a[10], "sale_ref": a[11], "late_cancel": asInt(a[12]),
			"supersedes_id": a[13], "created_at": asInt(a[14]), "appt_type": asStr(a[15])}, "id")
	case store.SQLInsertHold: // INSERT OR IGNORE
		switch a[4] {
		case "active", "processing", "buffer":
		default:
			return 0, fmt.Errorf("memdb: CHECK constraint failed: appointment_holds.segment")
		}
		if asStr(a[2]) == "" || asInt(a[6]) <= asInt(a[5]) {
			return 0, fmt.Errorf("memdb: CHECK constraint failed: appointment_holds")
		}
		if d.find("appointment_holds", func(o rec) bool { return o["appointment_id"] == a[0] && o["hold_no"] == asInt(a[1]) }) >= 0 {
			return 0, nil
		}
		d.tables["appointment_holds"] = append(d.tables["appointment_holds"], rec{"appointment_id": a[0], "hold_no": asInt(a[1]),
			"resource_id": a[2], "kind": a[3], "segment": a[4], "start_utc": asInt(a[5]), "end_utc": asInt(a[6])})
		return 1, nil
	case store.SQLUpsertType:
		r := rec{"code": a[0], "name": a[1], "duration_min": asInt(a[2]), "online": asInt(a[3]), "active": asInt(a[4])}
		if i := d.find("appointment_types", func(o rec) bool { return o["code"] == a[0] }); i >= 0 {
			d.tables["appointment_types"][i] = r
		} else {
			d.tables["appointment_types"] = append(d.tables["appointment_types"], r)
		}
		return 1, nil
	case store.SQLInsertBlock:
		return 1, d.insert("protected_blocks", rec{"id": a[0], "resource_id": a[1], "type": a[2], "start_utc": asInt(a[3]),
			"end_utc": asInt(a[4]), "unlock_before_min": asInt(a[5])}, "id")
	case store.SQLDeleteBlock:
		return d.del("protected_blocks", func(o rec) bool { return o["id"] == a[0] }), nil
	case store.SQLInsertWait:
		seq := int64(0)
		for _, w := range d.tables["waitlist"] {
			seq = max(seq, w["seq"].(int64))
		}
		return 1, d.insert("waitlist", rec{"id": a[0], "seq": seq + 1, "first_name": a[1], "person_ref": a[2], "skus": a[3],
			"duration_min": asInt(a[4]), "resource_ids": a[5], "from_utc": asInt(a[6]), "to_utc": asInt(a[7]), "active": int64(1),
			"created_at": asInt(a[8])}, "id")
	case store.SQLSetWaitDone:
		i := d.find("waitlist", func(o rec) bool { return o["id"] == a[0] && o["active"] == int64(1) })
		if i < 0 {
			return 0, nil
		}
		d.tables["waitlist"][i]["active"] = int64(0)
		return 1, nil
	case store.SQLDeleteWait:
		return d.del("waitlist", func(o rec) bool { return o["id"] == a[0] }), nil
	case store.SQLPurgeWait:
		return d.del("waitlist", func(o rec) bool { return o["to_utc"].(int64) <= asInt(a[0]) }), nil
	case store.SQLPurgeOffers:
		return d.del("waitlist_offers", func(o rec) bool {
			return d.find("waitlist", func(w rec) bool { return w["id"] == o["entry_id"] }) < 0
		}), nil
	case store.SQLInsertOffer:
		r := rec{"id": a[0], "entry_id": a[1], "slot_id": a[2], "at_utc": asInt(a[3]), "expires_utc": asInt(a[4]), "state": a[5]}
		if err := d.offerUnique(r, ""); err != nil {
			return 0, err
		}
		return 1, d.insert("waitlist_offers", r, "id")
	case store.SQLSetOfferState:
		i := d.find("waitlist_offers", func(o rec) bool { return o["id"] == a[0] && o["state"] == a[2] })
		if i < 0 {
			return 0, nil
		}
		next := rec{}
		for k, v := range d.tables["waitlist_offers"][i] {
			next[k] = v
		}
		next["state"] = a[1]
		if err := d.offerUnique(next, asStr(a[0])); err != nil {
			return 0, err
		}
		d.tables["waitlist_offers"][i] = next
		return 1, nil
	case store.SQLUpsertField:
		if a[4] != "none" && a[4] != "personal" {
			return 0, fmt.Errorf("memdb: CHECK constraint failed: extension_fields.sensitivity")
		}
		r := rec{"key": a[0], "entity": a[1], "type": a[2], "label_key": a[3], "sensitivity": a[4], "choices": a[5], "declared_by": a[6]}
		if i := d.find("extension_fields", func(o rec) bool { return o["key"] == a[0] }); i >= 0 {
			d.tables["extension_fields"][i] = r
		} else {
			d.tables["extension_fields"] = append(d.tables["extension_fields"], r)
		}
		return 1, nil
	case store.SQLSetProjection:
		i := d.find("appointments", func(o rec) bool { return o["id"] == a[0] && o["state"] == a[4] })
		if i < 0 {
			return 0, nil
		}
		d.tables["appointments"][i]["state"] = a[1]
		d.tables["appointments"][i]["late_cancel"] = asInt(a[2])
		d.tables["appointments"][i]["sale_ref"] = a[3]
		return 1, nil
	case store.SQLInsertEvent:
		return 1, d.insert("appointment_events", rec{"id": a[0], "appointment_id": a[1], "at": asInt(a[2]), "actor_user_id": a[3],
			"kind": a[4], "from_state": a[5], "to_state": a[6], "reason": a[7], "conflicting_ids": a[8]}, "id")
	case store.SQLInsertQueue:
		return 1, d.insert("walkin_queue", rec{"id": a[0], "seq": asInt(a[1]), "arrived_utc": asInt(a[2]), "first_name": a[3],
			"service_sku": a[4], "duration_min": asInt(a[5]), "buffer_min": asInt(a[6]), "resource_ids": a[7]}, "id")
	case store.SQLDeleteQueue:
		return d.del("walkin_queue", func(o rec) bool { return o["id"] == a[0] }), nil
	case store.SQLPurgeQueue:
		return d.del("walkin_queue", func(o rec) bool {
			return o["arrived_utc"].(int64) < asInt(a[0]) || d.find("appointments", func(x rec) bool { return x["id"] == o["id"] }) >= 0
		}), nil
	case store.SQLUpsertCall, store.SQLSkipCall:
		call := q == store.SQLUpsertCall
		if i := d.find("queue_calls", func(o rec) bool { return o["queue_id"] == a[0] }); i >= 0 {
			o := d.tables["queue_calls"][i]
			if call {
				o["resource_id"], o["at_utc"], o["call_count"], o["skipped"] = a[2], asInt(a[3]), o["call_count"].(int64)+1, int64(0)
			} else {
				o["at_utc"], o["skipped"] = asInt(a[2]), int64(1)
			}
			return 1, nil
		}
		if call {
			return 1, d.insert("queue_calls", rec{"queue_id": a[0], "seq": asInt(a[1]), "resource_id": a[2], "at_utc": asInt(a[3]), "call_count": int64(1), "skipped": int64(0)}, "queue_id")
		}
		return 1, d.insert("queue_calls", rec{"queue_id": a[0], "seq": asInt(a[1]), "resource_id": "", "at_utc": asInt(a[2]), "call_count": int64(0), "skipped": int64(1)}, "queue_id")
	case store.SQLInsertStaffLink:
		if d.find("staff_links", func(o rec) bool { return o["user_id"] == a[1] }) >= 0 {
			return 0, fmt.Errorf("memdb: UNIQUE constraint failed: staff_links.user_id")
		}
		return 1, d.insert("staff_links", rec{"resource_id": asStr(a[0]), "user_id": asStr(a[1]), "linked_by": asStr(a[2]), "linked_at": asInt(a[3])}, "resource_id")
	case store.SQLUpsertCustomerLink:
		d.del("appointment_customer", func(o rec) bool { return o["appointment_id"] == a[0] })
		return 1, d.insert("appointment_customer", rec{"appointment_id": asStr(a[0]), "customer_ref": asStr(a[1]), "source": asStr(a[2]),
			"linked_by": asStr(a[3]), "linked_at": asInt(a[4]), "until_utc": asInt(a[5])}, "appointment_id")
	case store.SQLDeleteCustomerLink:
		return d.del("appointment_customer", func(o rec) bool { return o["appointment_id"] == a[0] }), nil
	case store.SQLForgetWaitPerson:
		n := int64(0)
		for _, w := range d.tables["waitlist"] {
			if w["person_ref"] == a[0] {
				w["first_name"], w["person_ref"] = "", ""
				n++
			}
		}
		return n, nil
	case store.SQLDeleteCustomerLinksOf:
		return d.del("appointment_customer", func(o rec) bool { return o["customer_ref"] == a[0] }), nil
	case store.SQLPurgeCustomerLinks:
		return d.del("appointment_customer", func(o rec) bool { return o["until_utc"].(int64) < asInt(a[0]) }), nil
	case store.SQLDeleteStaffLink:
		return d.del("staff_links", func(o rec) bool { return o["resource_id"] == a[0] }), nil
	case store.SQLPurgeCalls:
		return d.del("queue_calls", func(o rec) bool { return o["at_utc"].(int64) < asInt(a[0]) }), nil
	case store.SQLInsertOnlineBooking: // INSERT OR IGNORE
		if d.find("online_bookings", func(o rec) bool { return o["booking_id"] == a[0] }) >= 0 {
			return 0, nil
		}
		return 1, d.insert("online_bookings", rec{"booking_id": asStr(a[0]), "appointment_id": asStr(a[1]), "cloud_seq": asInt(a[2]),
			"status": asStr(a[3]), "confirmed_by": asStr(a[4]), "reply": asStr(a[5]), "received_at": asInt(a[6])}, "booking_id")
	case store.SQLInsertOutbox:
		if d.find("completion_outbox", func(o rec) bool { return o["appointment_id"] == a[0] }) >= 0 {
			return 0, nil
		}
		return 1, d.insert("completion_outbox", rec{"appointment_id": a[0], "sale_ref": a[1], "payload": a[2], "published": int64(0)})
	case store.SQLMarkPublished:
		var n int64
		for _, o := range d.tables["completion_outbox"] {
			if o["appointment_id"] == a[0] && o["published"] != int64(1) {
				o["published"] = int64(1)
				n++
			}
		}
		return n, nil
	case store.SQLBlankName:
		i := d.find("appointments", func(o rec) bool { return o["id"] == a[0] && o["client_first_name"] != "" })
		if i < 0 {
			return 0, nil
		}
		d.tables["appointments"][i]["client_first_name"] = ""
		return 1, nil
	}
	return 0, fmt.Errorf("memdb: unknown statement %q", q)
}

func sorted(rows []rec, less func(a, b rec) bool) []rec {
	out := append([]rec(nil), rows...)
	sort.SliceStable(out, func(i, j int) bool { return less(out[i], out[j]) })
	return out
}

func sortKeys(keys ...string) func(a, b rec) bool {
	return func(a, b rec) bool {
		for _, k := range keys {
			switch x := a[k].(type) {
			case string:
				if y := b[k].(string); x != y {
					return x < y
				}
			case int64:
				if y := b[k].(int64); x != y {
					return x < y
				}
			}
		}
		return false
	}
}

func project(rows []rec, cols ...string) []rec {
	out := make([]rec, len(rows))
	for i, r := range rows {
		o := rec{}
		for _, c := range cols {
			o[c] = r[c]
		}
		out[i] = o
	}
	return out
}

var apptCols = []string{"id", "origin_till_id", "source", "resource_id", "start_utc", "end_utc", "buffer_min", "walk_in", "state",
	"client_first_name", "currency", "sale_ref", "late_cancel", "supersedes_id", "created_at", "appt_type"}

var holdCols = []string{"appointment_id", "hold_no", "resource_id", "kind", "segment", "start_utc", "end_utc"}

// offerUnique is the three unique indexes of waitlist_offers (one open and
// one accepted offer per slot, one offer per slot and entry).
func (d *DB) offerUnique(r rec, self string) error {
	for _, o := range d.tables["waitlist_offers"] {
		if o["id"] == self || o["slot_id"] != r["slot_id"] {
			continue
		}
		if o["entry_id"] == r["entry_id"] || (o["state"] == r["state"] && (r["state"] == "open" || r["state"] == "accepted")) {
			return fmt.Errorf("memdb: UNIQUE constraint failed: waitlist_offers")
		}
	}
	return nil
}

func (d *DB) holdsOf(id any) []rec {
	var out []rec
	for _, h := range d.tables["appointment_holds"] {
		if h["appointment_id"] == id {
			out = append(out, h)
		}
	}
	return sorted(out, sortKeys("hold_no"))
}

// listCurrent is SQLListCurrent's predicate.
func (d *DB) listCurrent(a []any) []rec {
	from, to, res := asInt(a[0]), asInt(a[1]), asStr(a[2])
	var m []rec
	for _, r := range d.tables["appointments"] {
		if r["end_utc"].(int64)+r["buffer_min"].(int64)*60 > from && r["start_utc"].(int64) < to && !d.superseded(r["id"].(string)) {
			if res == "" || r["resource_id"] == res || d.holdsResource(r["id"], res) {
				m = append(m, r)
			}
		}
	}
	return sorted(m, sortKeys("start_utc", "id"))
}

// shown is the state list of the month statements.
func shown(r rec) bool {
	switch r["state"] {
	case "booked", "confirmed", "checked_in", "in_service", "completed":
		return true
	}
	return false
}

func (d *DB) holdsResource(id any, res string) bool {
	for _, h := range d.holdsOf(id) {
		if h["resource_id"] == res {
			return true
		}
	}
	return false
}

func (d *DB) superseded(id string) bool {
	return d.find("appointments", func(o rec) bool { return o["supersedes_id"] == id }) >= 0
}

// Query implements store.DB.
func (d *DB) Query(_ context.Context, q string, a ...any) ([]byte, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	var rows []rec
	switch q {
	case store.SQLListResources:
		rows = project(sorted(d.tables["resources"], sortKeys("id")), "id", "kind", "display_name", "colour", "status", "logbook_staff_ref")
	case store.SQLListWorkingHours:
		rows = project(sorted(d.tables["working_hours"], sortKeys("resource_id", "weekday", "start_min")), "resource_id", "weekday", "start_min", "end_min")
	case store.SQLListTimeOff:
		rows = project(sorted(d.tables["time_off"], sortKeys("resource_id", "from_utc", "id")), "id", "resource_id", "from_utc", "to_utc", "reason")
	case store.SQLListServices:
		rows = project(sorted(d.tables["services"], sortKeys("sku")), "sku", "duration_min", "buffer_min", "all_resources", "active", "segments", "requires")
	case store.SQLListServiceResources:
		rows = project(sorted(d.tables["service_resources"], sortKeys("sku", "resource_id")), "sku", "resource_id")
	case store.SQLListSettings:
		rows = project(sorted(d.tables["settings"], sortKeys("key")), "key", "value")
	case store.SQLGetAppointment:
		for _, r := range d.tables["appointments"] {
			if r["id"] == a[0] {
				rows = project([]rec{r}, apptCols...)
			}
		}
	case store.SQLListCurrent:
		rows = project(d.listCurrent(a), apptCols...)
	case store.SQLListHoldsWindow:
		var m []rec
		for _, r := range sorted(d.listCurrent(a), sortKeys("id")) {
			m = append(m, d.holdsOf(r["id"])...)
		}
		rows = project(m, holdCols...)
	case store.SQLListHolds:
		rows = project(d.holdsOf(a[0]), holdCols...)
	case store.SQLListResourceTiming:
		rows = project(sorted(d.tables["resources"], sortKeys("id")), "id", "breaks", "rota")
	case store.SQLListTypes:
		rows = project(sorted(d.tables["appointment_types"], sortKeys("code")), "code", "name", "duration_min", "online", "active")
	case store.SQLListBlocks:
		var m []rec
		for _, b := range d.tables["protected_blocks"] {
			if b["end_utc"].(int64) > asInt(a[0]) && b["start_utc"].(int64) < asInt(a[1]) {
				m = append(m, b)
			}
		}
		m = sorted(m, sortKeys("start_utc", "id"))
		if len(m) > store.MaxBlocksRead { // the statement's LIMIT
			m = m[:store.MaxBlocksRead]
		}
		rows = project(m, "id", "resource_id", "type", "start_utc", "end_utc", "unlock_before_min")
	case store.SQLListWait:
		var m []rec
		for _, w := range d.tables["waitlist"] {
			if w["to_utc"].(int64) > asInt(a[0]) {
				m = append(m, w)
			}
		}
		rows = project(sorted(m, sortKeys("seq", "id")), "id", "seq", "first_name", "person_ref", "skus", "duration_min", "resource_ids", "from_utc", "to_utc", "active", "created_at")
	case store.SQLWaitSeq:
		if i := d.find("waitlist", func(o rec) bool { return o["id"] == a[0] }); i >= 0 {
			rows = []rec{{"seq": d.tables["waitlist"][i]["seq"]}}
		}
	case store.SQLListOffers:
		rows = project(sorted(d.tables["waitlist_offers"], sortKeys("at_utc", "id")), "id", "entry_id", "slot_id", "at_utc", "expires_utc", "state")
	case store.SQLListFreed:
		var m []rec
		for _, r := range d.tables["appointments"] {
			st := r["state"]
			if (st == "cancelled_by_client" || st == "cancelled_by_shop") && r["start_utc"].(int64) >= asInt(a[0]) &&
				r["start_utc"].(int64) < asInt(a[1]) && !d.superseded(r["id"].(string)) {
				m = append(m, r)
			}
		}
		rows = project(sorted(m, sortKeys("start_utc", "id")), apptCols...)
	case store.SQLListFields:
		rows = project(sorted(d.tables["extension_fields"], sortKeys("key")), "key", "entity", "type", "label_key", "sensitivity", "choices", "declared_by")
	case store.SQLHasSuperseder:
		for _, r := range d.tables["appointments"] {
			if r["supersedes_id"] == a[0] {
				rows = []rec{{"id": r["id"]}}
				break
			}
		}
	case store.SQLListLines:
		var m []rec
		for _, r := range d.tables["appointment_lines"] {
			if r["appointment_id"] == a[0] {
				m = append(m, r)
			}
		}
		rows = project(sorted(m, sortKeys("line_no")), "appointment_id", "line_no", "sku", "name_snapshot", "qty", "amount_minor", "duration_min", "buffer_min", "segments")
	case store.SQLListLinesWindow:
		var m []rec
		for _, r := range sorted(d.listCurrent(a), sortKeys("id")) {
			var ls []rec
			for _, l := range d.tables["appointment_lines"] {
				if l["appointment_id"] == r["id"] {
					ls = append(ls, l)
				}
			}
			m = append(m, sorted(ls, sortKeys("line_no"))...)
		}
		rows = project(m, "appointment_id", "line_no", "sku", "name_snapshot", "qty", "amount_minor", "duration_min", "buffer_min", "segments")
	case store.SQLPendingOutbox:
		var m []rec
		for _, o := range d.tables["completion_outbox"] {
			if o["published"] == int64(0) {
				m = append(m, o)
			}
		}
		rows = project(sorted(m, sortKeys("appointment_id")), "appointment_id", "sale_ref", "payload")
	case store.SQLUnoutboxed:
		var m []rec
		for _, r := range d.tables["appointments"] {
			if r["state"] == "completed" && r["sale_ref"] != "" && !d.superseded(r["id"].(string)) &&
				d.find("completion_outbox", func(o rec) bool { return o["appointment_id"] == r["id"] }) < 0 {
				m = append(m, r)
			}
		}
		rows = project(sorted(m, sortKeys("id")), "id")
	case store.SQLListQueue:
		since := asInt(a[0])
		var m []rec
		for _, r := range d.tables["walkin_queue"] {
			if r["arrived_utc"].(int64) >= since && d.find("appointments", func(x rec) bool { return x["id"] == r["id"] }) < 0 {
				m = append(m, r)
			}
		}
		rows = project(sorted(m, sortKeys("seq", "id")), "id", "seq", "arrived_utc", "first_name", "service_sku", "duration_min", "buffer_min", "resource_ids")
	case store.SQLCustomerLinkIDsOf:
		var m []rec
		for _, r := range d.tables["appointment_customer"] {
			if r["customer_ref"] == a[0] && r["appointment_id"].(string) > asStr(a[1]) {
				m = append(m, r)
			}
		}
		m = project(sorted(m, sortKeys("appointment_id")), "appointment_id")
		if lim := int(asInt(a[2])); len(m) > lim {
			m = m[:lim]
		}
		rows = m
	case store.SQLCustomerLinksFor:
		var ids []string
		if err := json.Unmarshal([]byte(asStr(a[0])), &ids); err != nil {
			return nil, err
		}
		want := map[string]bool{}
		for _, id := range ids {
			want[id] = true
		}
		var m []rec
		for _, r := range d.tables["appointment_customer"] {
			if want[r["appointment_id"].(string)] {
				m = append(m, r)
			}
		}
		rows = project(sorted(m, sortKeys("appointment_id")), "appointment_id", "customer_ref", "source")
	case store.SQLListOnlineWindow:
		cur := map[string]bool{}
		for _, r := range d.listCurrent(a) {
			cur[r["id"].(string)] = true
		}
		var m []rec
		for _, o := range d.tables["online_bookings"] {
			if cur[asStr(o["appointment_id"])] {
				m = append(m, o)
			}
		}
		rows = project(sorted(m, sortKeys("appointment_id")), "appointment_id", "confirmed_by")
	case store.SQLListReleasedOnline:
		from, to, now, limit := asInt(a[0]), asInt(a[1]), asInt(a[2]), int(asInt(a[3]))
		var m []rec
		for _, o := range d.tables["online_bookings"] {
			id := asStr(o["appointment_id"])
			if id == "" {
				continue
			}
			first := d.find("appointments", func(x rec) bool { return x["id"] == id })
			for hop := 0; hop < 1000; hop++ { // follow a move to the live row
				i := d.find("appointments", func(x rec) bool { return x["supersedes_id"] == id })
				if i < 0 {
					break
				}
				id = asStr(d.tables["appointments"][i]["id"])
			}
			i := d.find("appointments", func(x rec) bool { return x["id"] == id })
			if i < 0 || first < 0 {
				continue
			}
			ap := d.tables["appointments"][i]
			st, start := asStr(ap["state"]), asInt(ap["start_utc"])
			if (st == "cancelled_by_client" || st == "cancelled_by_shop" || st == "no_show") && start >= from && start < to {
				m = append(m, rec{"booking_id": o["booking_id"], "start_utc": start, "booked_start_utc": d.tables["appointments"][first]["start_utc"]})
			}
		}
		sort.SliceStable(m, func(i, j int) bool {
			si, sj := m[i]["start_utc"].(int64), m[j]["start_utc"].(int64)
			if pi, pj := si < now, sj < now; pi != pj {
				return pj // upcoming before past
			} else if si != sj {
				return (si < sj) != pi // upcoming: soonest first; past: most recent first
			}
			return asStr(m[i]["booking_id"]) < asStr(m[j]["booking_id"])
		})
		if len(m) > limit {
			m = m[:limit]
		}
		rows = project(m, "booking_id", "start_utc", "booked_start_utc")
	case store.SQLGetOnlineBooking, store.SQLOnlineOfAppointment:
		col := "booking_id"
		if q == store.SQLOnlineOfAppointment {
			col = "appointment_id"
		}
		for _, r := range d.tables["online_bookings"] {
			if r[col] == a[0] {
				rows = project([]rec{r}, "booking_id", "appointment_id", "cloud_seq", "status", "confirmed_by", "reply", "received_at")
				break
			}
		}
	case store.SQLListStaffLinks:
		rows = project(sorted(d.tables["staff_links"], sortKeys("resource_id")), "resource_id", "user_id", "linked_by", "linked_at")
	case store.SQLListCalls:
		since := asInt(a[0])
		var m []rec
		for _, r := range d.tables["queue_calls"] {
			if r["at_utc"].(int64) >= since {
				m = append(m, r)
			}
		}
		rows = project(sorted(m, func(x, y rec) bool {
			if x["at_utc"].(int64) != y["at_utc"].(int64) {
				return x["at_utc"].(int64) > y["at_utc"].(int64)
			}
			return x["queue_id"].(string) < y["queue_id"].(string)
		}), "queue_id", "seq", "resource_id", "at_utc", "call_count", "skipped")
	case store.SQLListEvents:
		var m []rec
		for _, r := range d.tables["appointment_events"] {
			if r["appointment_id"] == a[0] {
				m = append(m, r)
			}
		}
		rows = project(m, "id", "appointment_id", "at", "actor_user_id", "kind", "from_state", "to_state", "reason", "conflicting_ids")
	case store.SQLMonthCounts, store.SQLMonthFirst:
		var days []int64
		if err := json.Unmarshal([]byte(asStr(a[0])), &days); err != nil {
			return nil, err
		}
		who := map[string]bool{}
		if q == store.SQLMonthFirst {
			var ids []string
			if err := json.Unmarshal([]byte(asStr(a[3])), &ids); err != nil {
				return nil, err
			}
			for _, id := range ids {
				who[id] = true
			}
		}
		for i := 0; i+1 < len(days); i++ {
			var m []rec
			count := map[string]int64{}
			for _, r := range sorted(d.tables["appointments"], sortKeys("start_utc", "id")) {
				at, res := r["start_utc"].(int64), asStr(r["resource_id"])
				if at < days[i] || at >= days[i+1] || !shown(r) || d.superseded(asStr(r["id"])) {
					continue
				}
				if who[res] && int64(len(m)) < asInt(a[4]) {
					m = append(m, r)
				}
				count[res]++
			}
			if q == store.SQLMonthFirst {
				rows = append(rows, project(m, "id", "resource_id", "start_utc", "state", "client_first_name")...)
				continue
			}
			for res, n := range count {
				m = append(m, rec{"day": int64(i), "resource_id": res, "n": n})
			}
			rows = append(rows, sorted(m, sortKeys("resource_id"))...)
		}
	case store.SQLResourcesInUse:
		leads := map[string]int64{}
		for _, r := range d.listCurrent([]any{a[0], a[1], ""}) {
			if !shown(r) {
				continue
			}
			for _, h := range d.holdsOf(r["id"]) {
				leads[asStr(h["resource_id"])] += 0
			}
			leads[asStr(r["resource_id"])] = 1
		}
		for res, l := range leads {
			rows = append(rows, rec{"resource_id": res, "leads": l})
		}
		rows = sorted(rows, sortKeys("resource_id"))
	case store.SQLListOverridesFor:
		var ids []string
		if err := json.Unmarshal([]byte(asStr(a[0])), &ids); err != nil {
			return nil, err
		}
		want := map[string]bool{}
		for _, id := range ids {
			want[id] = true
		}
		var m []rec
		for _, r := range d.tables["appointment_events"] {
			if r["kind"] == "conflict_override" && want[asStr(r["appointment_id"])] {
				m = append(m, r)
			}
		}
		rows = project(m, "appointment_id", "reason", "conflicting_ids")
	case store.SQLNamedPage:
		after, limit := asStr(a[0]), int(asInt(a[1]))
		for _, r := range sorted(d.tables["appointments"], sortKeys("id")) {
			if len(rows) >= limit {
				break
			}
			if r["client_first_name"] != "" && r["id"].(string) > after {
				rows = append(rows, rec{"id": r["id"]})
			}
		}
	case store.SQLChainRow:
		for _, r := range d.tables["appointments"] {
			if r["id"] == a[0] {
				rows = []rec{{"id": r["id"], "supersedes_id": r["supersedes_id"], "state": r["state"], "end_utc": r["end_utc"],
					"named": asInt(r["client_first_name"] != "")}}
			}
		}
	case store.SQLStaleProjection:
		after, limit := asStr(a[0]), int(asInt(a[1]))
		for _, r := range sorted(d.tables["appointments"], sortKeys("id")) {
			if len(rows) >= limit {
				break
			}
			if r["id"].(string) <= after {
				continue
			}
			last := ""
			for _, e := range d.tables["appointment_events"] { // insertion order = rowid
				if e["appointment_id"] == r["id"] {
					last = e["to_state"].(string)
				}
			}
			if r["state"] != last {
				rows = append(rows, rec{"id": r["id"], "state": r["state"], "last_state": last})
			}
		}
	default:
		return nil, fmt.Errorf("memdb: unknown statement %q", q)
	}
	if rows == nil {
		rows = []rec{}
	}
	return json.Marshal(rows)
}

// Dump returns every table as one JSON document (tables and keys sorted), for
// the PII test: it contains every stored byte of application data.
func (d *DB) Dump() string {
	d.mu.Lock()
	defer d.mu.Unlock()
	b, _ := json.Marshal(d.tables)
	return string(b)
}

// overlapsHolding is the NOT EXISTS of SQLInsertAppointmentFree: what each
// row occupies is its holds, or for a row without any (0.4) its resource over
// [start, end + buffer); the candidate's holds are those already written
// under its id.
func (d *DB) overlapsHolding(a []any) bool {
	type span struct {
		res        any
		start, end int64
	}
	spans := func(id, res any, start, end int64) []span {
		hs := d.holdsOf(id)
		if len(hs) == 0 {
			return []span{{res, start, end}}
		}
		out := make([]span, len(hs))
		for i, h := range hs {
			out[i] = span{h["resource_id"], h["start_utc"].(int64), h["end_utc"].(int64)}
		}
		return out
	}
	start, end := asInt(a[4]), asInt(a[5])+asInt(a[6])*60
	mine := spans(a[0], a[3], start, end)
	return d.find("appointments", func(e rec) bool {
		if e["id"] == a[0] || e["id"] == a[13] {
			return false
		}
		switch e["state"] {
		case "booked", "confirmed", "checked_in", "in_service":
		default:
			return false
		}
		if d.find("appointments", func(s rec) bool { return s["supersedes_id"] == e["id"] }) >= 0 {
			return false
		}
		es, ee := e["start_utc"].(int64), e["end_utc"].(int64)+e["buffer_min"].(int64)*60
		if !(es < end && ee > start) {
			return false
		}
		for _, x := range spans(e["id"], e["resource_id"], es, ee) {
			for _, y := range mine {
				if x.res == y.res && x.start < y.end && y.start < x.end {
					return true
				}
			}
		}
		return false
	}) >= 0
}
