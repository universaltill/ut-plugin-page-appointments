package store

// The complete set of statements the repository issues. They are exported so
// the statement-level test double (store/memdb) dispatches on the exact text.
const (
	SQLUpsertResource = `INSERT INTO resources (id, kind, display_name, colour, status, logbook_staff_ref) VALUES (?1, ?2, ?3, ?4, ?5, ?6) ON CONFLICT(id) DO UPDATE SET kind = ?2, display_name = ?3, colour = ?4, status = ?5, logbook_staff_ref = ?6`
	SQLListResources  = `SELECT id, kind, display_name, colour, status, logbook_staff_ref FROM resources ORDER BY id`

	// Engine-v2 timing of a resource (migration 0005): breaks and rota as
	// JSON ('' = none), each written in one statement. SQLUpsertResource never
	// touches them, so saving the name keeps the breaks.
	SQLListResourceTiming = `SELECT id, breaks, rota FROM resources ORDER BY id`
	SQLSetResourceBreaks  = `UPDATE resources SET breaks = ?2 WHERE id = ?1`
	SQLSetResourceRota    = `UPDATE resources SET rota = ?2 WHERE id = ?1`

	SQLDeleteWorkingHours = `DELETE FROM working_hours WHERE resource_id = ?1`
	SQLInsertWorkingHour  = `INSERT INTO working_hours (resource_id, weekday, start_min, end_min) VALUES (?1, ?2, ?3, ?4)`
	SQLListWorkingHours   = `SELECT resource_id, weekday, start_min, end_min FROM working_hours ORDER BY resource_id, weekday, start_min`

	SQLInsertTimeOff = `INSERT INTO time_off (id, resource_id, from_utc, to_utc, reason) VALUES (?1, ?2, ?3, ?4, ?5)`
	SQLDeleteTimeOff = `DELETE FROM time_off WHERE id = ?1`
	SQLListTimeOff   = `SELECT id, resource_id, from_utc, to_utc, reason FROM time_off ORDER BY resource_id, from_utc, id`

	// SQLUpsertService writes the engine-v2 timing (segments, requires: JSON,
	// '' = none) in the same statement as the row, so a crash never leaves a
	// service half v2.
	SQLUpsertService         = `INSERT INTO services (sku, duration_min, buffer_min, all_resources, active, segments, requires) VALUES (?1, ?2, ?3, ?4, ?5, ?6, ?7) ON CONFLICT(sku) DO UPDATE SET duration_min = ?2, buffer_min = ?3, all_resources = ?4, active = ?5, segments = ?6, requires = ?7`
	SQLDeleteServiceResource = `DELETE FROM service_resources WHERE sku = ?1`
	SQLInsertServiceResource = `INSERT INTO service_resources (sku, resource_id) VALUES (?1, ?2)`
	SQLListServices          = `SELECT sku, duration_min, buffer_min, all_resources, active, segments, requires FROM services ORDER BY sku`
	SQLListServiceResources  = `SELECT sku, resource_id FROM service_resources ORDER BY sku, resource_id`

	SQLUpsertSetting = `INSERT INTO settings (key, value) VALUES (?1, ?2) ON CONFLICT(key) DO UPDATE SET value = ?2`
	SQLListSettings  = `SELECT key, value FROM settings ORDER BY key`

	apptCols = `id, origin_till_id, source, resource_id, start_utc, end_utc, buffer_min, walk_in, state, client_first_name, currency, sale_ref, late_cancel, supersedes_id, created_at, appt_type`

	SQLInsertAppointment = `INSERT INTO appointments (` + apptCols + `) VALUES (?1, ?2, ?3, ?4, ?5, ?6, ?7, ?8, ?9, ?10, ?11, ?12, ?13, ?14, ?15, ?16)`
	// SQLInsertAppointmentFree is SQLInsertAppointment guarded, in the same
	// statement, against an overlapping row that holds time (booked,
	// confirmed, checked_in, in_service; never superseded; neither the row
	// itself nor the row it supersedes ?14). The host runs several events of
	// one plugin at once and has no transaction, so the calendar's conflict
	// check and the write are otherwise two calls: 0 rows affected means
	// another event took the slot in between.
	//
	// What a row occupies (engine.HoldsOf): its appointment_holds rows
	// (engine v2, written before the row), or, for a row without any (0.4),
	// its resource over [start, end + buffer). The candidate's own holds are
	// the rows already written under ?1, else [?5, ?6 + ?7 min) on ?4. Two
	// rows clash when they share a resource at an instant; the four cases
	// (v2/0.4 on each side) are spelled out, since SQLite has no LATERAL
	// join. The outer window is a pre-filter only (every hold lies inside
	// [start, end + buffer)).
	SQLInsertAppointmentFree = `INSERT INTO appointments (` + apptCols + `) SELECT ?1, ?2, ?3, ?4, ?5, ?6, ?7, ?8, ?9, ?10, ?11, ?12, ?13, ?14, ?15, ?16 WHERE NOT EXISTS (SELECT 1 FROM appointments e WHERE e.id <> ?1 AND e.id <> ?14 AND e.state IN ('booked', 'confirmed', 'checked_in', 'in_service') AND e.start_utc < ?6 + ?7 * 60 AND e.end_utc + e.buffer_min * 60 > ?5 AND NOT EXISTS (SELECT 1 FROM appointments s WHERE s.supersedes_id = e.id) AND (` +
		`EXISTS (SELECT 1 FROM appointment_holds h JOIN appointment_holds c ON c.resource_id = h.resource_id WHERE h.appointment_id = e.id AND c.appointment_id = ?1 AND h.start_utc < c.end_utc AND c.start_utc < h.end_utc)` +
		` OR (NOT EXISTS (SELECT 1 FROM appointment_holds c WHERE c.appointment_id = ?1) AND EXISTS (SELECT 1 FROM appointment_holds h WHERE h.appointment_id = e.id AND h.resource_id = ?4 AND h.start_utc < ?6 + ?7 * 60 AND ?5 < h.end_utc))` +
		` OR (NOT EXISTS (SELECT 1 FROM appointment_holds h WHERE h.appointment_id = e.id) AND EXISTS (SELECT 1 FROM appointment_holds c WHERE c.appointment_id = ?1 AND c.resource_id = e.resource_id AND c.start_utc < e.end_utc + e.buffer_min * 60 AND e.start_utc < c.end_utc))` +
		` OR (NOT EXISTS (SELECT 1 FROM appointment_holds h WHERE h.appointment_id = e.id) AND NOT EXISTS (SELECT 1 FROM appointment_holds c WHERE c.appointment_id = ?1) AND e.resource_id = ?4)))`
	SQLInsertLine = `INSERT OR IGNORE INTO appointment_lines (appointment_id, line_no, sku, name_snapshot, qty, amount_minor, duration_min, buffer_min, segments) VALUES (?1, ?2, ?3, ?4, ?5, ?6, ?7, ?8, ?9)`
	// Holds of an engine-v2 row (migration 0005), written before the row like
	// its lines: unreferenced until the row exists, immutable after.
	SQLInsertHold = `INSERT OR IGNORE INTO appointment_holds (appointment_id, hold_no, resource_id, kind, segment, start_utc, end_utc) VALUES (?1, ?2, ?3, ?4, ?5, ?6, ?7)`
	SQLListHolds  = `SELECT appointment_id, hold_no, resource_id, kind, segment, start_utc, end_utc FROM appointment_holds WHERE appointment_id = ?1 ORDER BY hold_no`
	// SQLListHoldsWindow lists the holds of the rows SQLListCurrent returns
	// for the same arguments.
	SQLListHoldsWindow = `SELECT h.appointment_id AS appointment_id, h.hold_no AS hold_no, h.resource_id AS resource_id, h.kind AS kind, h.segment AS segment, h.start_utc AS start_utc, h.end_utc AS end_utc FROM appointment_holds h JOIN appointments a ON a.id = h.appointment_id WHERE a.end_utc + a.buffer_min * 60 > ?1 AND a.start_utc < ?2 AND (?3 = '' OR a.resource_id = ?3 OR EXISTS (SELECT 1 FROM appointment_holds x WHERE x.appointment_id = a.id AND x.resource_id = ?3)) AND NOT EXISTS (SELECT 1 FROM appointments s WHERE s.supersedes_id = a.id) ORDER BY h.appointment_id, h.hold_no`
	SQLGetAppointment  = `SELECT ` + apptCols + ` FROM appointments WHERE id = ?1`
	// SQLListCurrent returns the non-superseded rows whose hold interval
	// [start, end + buffer) meets [?1, ?2); ?3 is a resource id or '' (a
	// resource matches as the lead or through any hold, so a room lists the
	// visits that use it).
	SQLListCurrent   = `SELECT ` + apptCols + ` FROM appointments a WHERE a.end_utc + a.buffer_min * 60 > ?1 AND a.start_utc < ?2 AND (?3 = '' OR a.resource_id = ?3 OR EXISTS (SELECT 1 FROM appointment_holds x WHERE x.appointment_id = a.id AND x.resource_id = ?3)) AND NOT EXISTS (SELECT 1 FROM appointments s WHERE s.supersedes_id = a.id) ORDER BY a.start_utc, a.id`
	SQLHasSuperseder = `SELECT id FROM appointments WHERE supersedes_id = ?1 LIMIT 1`
	SQLListLines     = `SELECT appointment_id, line_no, sku, name_snapshot, qty, amount_minor, duration_min, buffer_min, segments FROM appointment_lines WHERE appointment_id = ?1 ORDER BY line_no`
	// SQLListLinesWindow lists the lines of the rows SQLListCurrent returns
	// for the same arguments: one host call for a screen's lines (final
	// review 2026-12-21 B1: one call per booking passed the host deadline).
	SQLListLinesWindow = `SELECT l.appointment_id AS appointment_id, l.line_no AS line_no, l.sku AS sku, l.name_snapshot AS name_snapshot, l.qty AS qty, l.amount_minor AS amount_minor, l.duration_min AS duration_min, l.buffer_min AS buffer_min, l.segments AS segments FROM appointment_lines l JOIN appointments a ON a.id = l.appointment_id WHERE a.end_utc + a.buffer_min * 60 > ?1 AND a.start_utc < ?2 AND (?3 = '' OR a.resource_id = ?3 OR EXISTS (SELECT 1 FROM appointment_holds x WHERE x.appointment_id = a.id AND x.resource_id = ?3)) AND NOT EXISTS (SELECT 1 FROM appointments s WHERE s.supersedes_id = a.id) ORDER BY l.appointment_id, l.line_no`
	// SQLSetProjection moves the state projection; ?5 is the expected old state
	// (an optimistic check: 0 rows affected means someone else moved it).
	SQLSetProjection = `UPDATE appointments SET state = ?2, late_cancel = ?3, sale_ref = ?4 WHERE id = ?1 AND state = ?5`
	SQLInsertEvent   = `INSERT INTO appointment_events (id, appointment_id, at, actor_user_id, kind, from_state, to_state, reason, conflicting_ids) VALUES (?1, ?2, ?3, ?4, ?5, ?6, ?7, ?8, ?9)`
	SQLListEvents    = `SELECT id, appointment_id, at, actor_user_id, kind, from_state, to_state, reason, conflicting_ids FROM appointment_events WHERE appointment_id = ?1 ORDER BY rowid`

	// SQLListOverridesFor lists the conflict overrides of the rows named in
	// ?1 (a JSON array of ids), oldest first: one host call for a view's
	// double bookings (ut-docs#8351, review round 5 H1).
	SQLListOverridesFor = `SELECT appointment_id, reason, conflicting_ids FROM appointment_events WHERE kind = 'conflict_override' AND appointment_id IN (SELECT value FROM json_each(?1)) ORDER BY rowid`

	// The month view (ut-docs#8351): counts and the few visits it names, not
	// every visit. ?1 is a JSON array of the days' starts and the end of the
	// last one (civil days of the shop's zone, so 23 or 25 hours at a clock
	// change); ?2 and ?3 are its first and last value. CROSS JOIN keeps the
	// appointments in the outer loop: one pass over the table, not one a day.
	SQLMonthCounts = `WITH d AS (SELECT key AS day, value AS from_utc, LEAD(value) OVER (ORDER BY key) AS to_utc FROM json_each(?1)) SELECT d.day AS day, a.resource_id AS resource_id, COUNT(*) AS n FROM appointments a CROSS JOIN d WHERE a.start_utc >= ?2 AND a.start_utc < ?3 AND a.state IN ('booked', 'confirmed', 'checked_in', 'in_service', 'completed') AND a.start_utc >= d.from_utc AND a.start_utc < d.to_utc AND NOT EXISTS (SELECT 1 FROM appointments s WHERE s.supersedes_id = a.id) GROUP BY d.day, a.resource_id ORDER BY d.day, a.resource_id`
	// SQLMonthFirst: the first ?5 of each day led by a resource in ?4 (JSON).
	SQLMonthFirst = `WITH d AS (SELECT key AS day, value AS from_utc, LEAD(value) OVER (ORDER BY key) AS to_utc FROM json_each(?1)), f AS (SELECT a.id AS id, a.resource_id AS resource_id, a.start_utc AS start_utc, a.state AS state, a.client_first_name AS client_first_name, ROW_NUMBER() OVER (PARTITION BY d.day ORDER BY a.start_utc, a.id) AS n FROM appointments a CROSS JOIN d WHERE a.start_utc >= ?2 AND a.start_utc < ?3 AND a.state IN ('booked', 'confirmed', 'checked_in', 'in_service', 'completed') AND a.resource_id IN (SELECT value FROM json_each(?4)) AND a.start_utc >= d.from_utc AND a.start_utc < d.to_utc AND NOT EXISTS (SELECT 1 FROM appointments s WHERE s.supersedes_id = a.id)) SELECT id, resource_id, start_utc, state, client_first_name FROM f WHERE n <= ?5 ORDER BY start_utc, id`
	// SQLResourcesInUse: who leads or is held by a shown visit whose hold
	// interval meets [?1, ?2), as SQLListCurrent bounds it.
	SQLResourcesInUse = `SELECT resource_id, MAX(leads) AS leads FROM (SELECT a.resource_id AS resource_id, 1 AS leads FROM appointments a WHERE a.end_utc + a.buffer_min * 60 > ?1 AND a.start_utc < ?2 AND a.state IN ('booked', 'confirmed', 'checked_in', 'in_service', 'completed') AND NOT EXISTS (SELECT 1 FROM appointments s WHERE s.supersedes_id = a.id) UNION SELECT h.resource_id AS resource_id, 0 AS leads FROM appointment_holds h JOIN appointments a ON a.id = h.appointment_id WHERE a.end_utc + a.buffer_min * 60 > ?1 AND a.start_utc < ?2 AND a.state IN ('booked', 'confirmed', 'checked_in', 'in_service', 'completed') AND NOT EXISTS (SELECT 1 FROM appointments s WHERE s.supersedes_id = a.id)) GROUP BY resource_id ORDER BY resource_id`

	// The purge, erasure and reconcile statements never read the table in one
	// result: the host caps a result at 1 MiB (plugindb MaxResultBytes). They
	// page by keyset (id > ?1 LIMIT ?2) and select only what they need.
	//
	// SQLNamedPage lists the ids of rows that still carry a first name.
	SQLNamedPage = `SELECT id FROM appointments WHERE client_first_name <> '' AND id > ?1 ORDER BY id LIMIT ?2`
	// SQLChainRow reads what the purge needs of one row.
	SQLChainRow  = `SELECT id, supersedes_id, state, end_utc, client_first_name <> '' AS named FROM appointments WHERE id = ?1`
	SQLBlankName = `UPDATE appointments SET client_first_name = '' WHERE id = ?1 AND client_first_name <> ''`
	// SQLStaleProjection lists, a page at a time, rows whose state projection
	// differs from the to_state of their last event (or that have no event).
	// "Last" is insert order (rowid), never the wall clock, which can step back.
	SQLStaleProjection = `SELECT a.id AS id, a.state AS state, COALESCE((SELECT e.to_state FROM appointment_events e WHERE e.appointment_id = a.id ORDER BY e.rowid DESC LIMIT 1), '') AS last_state FROM appointments a WHERE a.id > ?1 AND a.state <> COALESCE((SELECT e.to_state FROM appointment_events e WHERE e.appointment_id = a.id ORDER BY e.rowid DESC LIMIT 1), '') ORDER BY a.id LIMIT ?2`

	// The walk-in queue. A queue entry that has become an appointment (same
	// id, see calendar queueSeat) is never listed, so a crash between the
	// insert and the dequeue cannot leave a walk-in both seated and queued.
	SQLInsertQueue = `INSERT INTO walkin_queue (id, seq, arrived_utc, first_name, service_sku, duration_min, buffer_min, resource_ids) VALUES (?1, ?2, ?3, ?4, ?5, ?6, ?7, ?8)`
	SQLListQueue   = `SELECT id, seq, arrived_utc, first_name, service_sku, duration_min, buffer_min, resource_ids FROM walkin_queue q WHERE q.arrived_utc >= ?1 AND NOT EXISTS (SELECT 1 FROM appointments a WHERE a.id = q.id) ORDER BY q.seq, q.id LIMIT 500`
	SQLDeleteQueue = `DELETE FROM walkin_queue WHERE id = ?1`
	// SQLPurgeQueue removes every entry that arrived before ?1 (the start of
	// the shop's business day) and every entry already seated: a queue name has
	// no retention beyond the day (N9).
	SQLPurgeQueue = `DELETE FROM walkin_queue WHERE arrived_utc < ?1 OR id IN (SELECT id FROM appointments)`

	// Queue calls (ut-docs#8344): one row per called or skipped queue entry,
	// keyed by the queue id (a seated walk-in keeps it). No name column: the
	// board looks the first name up from the queue or the seated row. A call
	// counts up, moves at_utc and clears a skip; a skip keeps the count.
	SQLUpsertCall = `INSERT INTO queue_calls (queue_id, seq, resource_id, at_utc, call_count, skipped) VALUES (?1, ?2, ?3, ?4, 1, 0) ON CONFLICT(queue_id) DO UPDATE SET resource_id = ?3, at_utc = ?4, call_count = call_count + 1, skipped = 0`
	SQLSkipCall   = `INSERT INTO queue_calls (queue_id, seq, resource_id, at_utc, call_count, skipped) VALUES (?1, ?2, '', ?3, 0, 1) ON CONFLICT(queue_id) DO UPDATE SET at_utc = ?3, skipped = 1`
	SQLListCalls  = `SELECT queue_id, seq, resource_id, at_utc, call_count, skipped FROM queue_calls WHERE at_utc >= ?1 ORDER BY at_utc DESC, queue_id LIMIT 500`
	// SQLPurgeCalls removes the calls made before ?1 (the start of the shop's
	// business day), with the queue they belong to.
	SQLPurgeCalls = `DELETE FROM queue_calls WHERE at_utc < ?1`

	// The completion outbox: the frozen appointment.completed payload, written
	// after the state moved to completed (the host has no transaction), and
	// marked once event_publish accepted it. A completed row without an outbox
	// row (a crash in between) is found by SQLUnoutboxed and rebuilt.
	SQLInsertOutbox  = `INSERT OR IGNORE INTO completion_outbox (appointment_id, sale_ref, payload, published) VALUES (?1, ?2, ?3, 0)`
	SQLPendingOutbox = `SELECT appointment_id, sale_ref, payload FROM completion_outbox WHERE published = 0 ORDER BY appointment_id LIMIT 20`
	SQLMarkPublished = `UPDATE completion_outbox SET published = 1 WHERE appointment_id = ?1`
	SQLUnoutboxed    = `SELECT a.id AS id FROM appointments a WHERE a.state = 'completed' AND a.sale_ref <> '' AND NOT EXISTS (SELECT 1 FROM completion_outbox o WHERE o.appointment_id = a.id) AND NOT EXISTS (SELECT 1 FROM appointments s WHERE s.supersedes_id = a.id) ORDER BY a.id LIMIT 20`

	// ---- staff links (migration 0007, booking calendar 2026-12-17) --------
	// A till sign-in (the host's opaque user id) linked to one bookable
	// person, by a manager. Both sides are unique; an unlink deletes the row
	// only (the till user is never touched).
	SQLInsertStaffLink = `INSERT INTO staff_links (resource_id, user_id, linked_by, linked_at) VALUES (?1, ?2, ?3, ?4)`
	SQLDeleteStaffLink = `DELETE FROM staff_links WHERE resource_id = ?1`
	SQLListStaffLinks  = `SELECT resource_id, user_id, linked_by, linked_at FROM staff_links ORDER BY resource_id LIMIT 500`

	// ---- customer links (migration 0008, owner 2026-12-16) ---------------
	// A booking row linked to a core customer id (never a name or contact).
	// A move copies the link to the new row; erasure and retention delete it.
	SQLUpsertCustomerLink    = `INSERT INTO appointment_customer (appointment_id, customer_ref, source, linked_by, linked_at, until_utc) VALUES (?1, ?2, ?3, ?4, ?5, ?6) ON CONFLICT (appointment_id) DO UPDATE SET customer_ref = excluded.customer_ref, source = excluded.source, linked_by = excluded.linked_by, linked_at = excluded.linked_at, until_utc = excluded.until_utc`
	SQLCustomerLinksFor      = `SELECT appointment_id, customer_ref, source FROM appointment_customer WHERE appointment_id IN (SELECT value FROM json_each(?1)) ORDER BY appointment_id`
	SQLDeleteCustomerLink    = `DELETE FROM appointment_customer WHERE appointment_id = ?1`
	SQLDeleteCustomerLinksOf = `DELETE FROM appointment_customer WHERE customer_ref = ?1`
	// customer.erased (review S13): the linked bookings, a page at a time,
	// and that customer's waiting-list rows lose the first name and the ref.
	SQLCustomerLinkIDsOf  = `SELECT appointment_id FROM appointment_customer WHERE customer_ref = ?1 AND appointment_id > ?2 ORDER BY appointment_id LIMIT ?3`
	SQLForgetWaitPerson   = `UPDATE waitlist SET first_name = '', person_ref = '' WHERE person_ref = ?1`
	SQLPurgeCustomerLinks = `DELETE FROM appointment_customer WHERE until_utc < ?1`

	// ---- engine v2 slot rules and waitlist (migration 0005) --------------

	SQLUpsertType = `INSERT INTO appointment_types (code, name, duration_min, online, active) VALUES (?1, ?2, ?3, ?4, ?5) ON CONFLICT(code) DO UPDATE SET name = ?2, duration_min = ?3, online = ?4, active = ?5`
	SQLListTypes  = `SELECT code, name, duration_min, online, active FROM appointment_types ORDER BY code`

	SQLInsertBlock = `INSERT INTO protected_blocks (id, resource_id, type, start_utc, end_utc, unlock_before_min) VALUES (?1, ?2, ?3, ?4, ?5, ?6)`
	SQLDeleteBlock = `DELETE FROM protected_blocks WHERE id = ?1`
	// SQLListBlocks lists the blocks meeting [?1, ?2).
	SQLListBlocks = `SELECT id, resource_id, type, start_utc, end_utc, unlock_before_min FROM protected_blocks WHERE end_utc > ?1 AND start_utc < ?2 ORDER BY start_utc, id LIMIT 500`

	// The waitlist holds a first name and an opaque person ref only (no
	// contact on the till, ADR-0221 section 7). An entry leaves with its
	// window (SQLPurgeWait on the tick), its offers with it.
	// SQLInsertWait numbers the entry in the same statement (one after the
	// highest), so two writers never share a number (review 2026-12-16).
	SQLInsertWait  = `INSERT INTO waitlist (id, seq, first_name, person_ref, skus, duration_min, resource_ids, from_utc, to_utc, active, created_at) SELECT ?1, COALESCE(MAX(seq), 0) + 1, ?2, ?3, ?4, ?5, ?6, ?7, ?8, 1, ?9 FROM waitlist`
	SQLListWait    = `SELECT id, seq, first_name, person_ref, skus, duration_min, resource_ids, from_utc, to_utc, active, created_at FROM waitlist WHERE to_utc > ?1 ORDER BY seq, id LIMIT 500`
	SQLWaitSeq     = `SELECT seq FROM waitlist WHERE id = ?1`
	SQLSetWaitDone = `UPDATE waitlist SET active = 0 WHERE id = ?1 AND active = 1`
	SQLDeleteWait  = `DELETE FROM waitlist WHERE id = ?1`
	SQLPurgeWait   = `DELETE FROM waitlist WHERE to_utc <= ?1`
	SQLInsertOffer = `INSERT INTO waitlist_offers (id, entry_id, slot_id, at_utc, expires_utc, state) VALUES (?1, ?2, ?3, ?4, ?5, ?6)`
	SQLListOffers  = `SELECT id, entry_id, slot_id, at_utc, expires_utc, state FROM waitlist_offers ORDER BY at_utc, id LIMIT 1000`
	// SQLSetOfferState moves an offer from state ?3 to ?2 (0 rows: someone
	// else moved it; the unique index refuses a second accepted offer).
	SQLSetOfferState = `UPDATE waitlist_offers SET state = ?2 WHERE id = ?1 AND state = ?3`
	SQLPurgeOffers   = `DELETE FROM waitlist_offers WHERE entry_id NOT IN (SELECT id FROM waitlist)`
	// SQLListFreed lists the current cancelled rows starting in [?1, ?2): the
	// time they freed is what the waitlist offers.
	SQLListFreed = `SELECT ` + apptCols + ` FROM appointments a WHERE a.state IN ('cancelled_by_client', 'cancelled_by_shop') AND a.start_utc >= ?1 AND a.start_utc < ?2 AND NOT EXISTS (SELECT 1 FROM appointments s WHERE s.supersedes_id = a.id) ORDER BY a.start_utc, a.id LIMIT 200`

	// Extension field declarations (appointment-v2): never a core column.
	// The CHECK refuses health / special data a second time.
	SQLUpsertField = `INSERT INTO extension_fields (key, entity, type, label_key, sensitivity, choices, declared_by) VALUES (?1, ?2, ?3, ?4, ?5, ?6, ?7) ON CONFLICT(key) DO UPDATE SET entity = ?2, type = ?3, label_key = ?4, sensitivity = ?5, choices = ?6, declared_by = ?7`
	SQLListFields  = `SELECT key, entity, type, label_key, sensitivity, choices, declared_by FROM extension_fields ORDER BY key`

	// Online bookings (migration 0009): the first answer to a cloud booking
	// id is kept (INSERT OR IGNORE) and read back for a replayed event.
	SQLInsertOnlineBooking = `INSERT OR IGNORE INTO online_bookings (booking_id, appointment_id, cloud_seq, status, confirmed_by, reply, received_at) VALUES (?1, ?2, ?3, ?4, ?5, ?6, ?7)`
	SQLGetOnlineBooking    = `SELECT booking_id, appointment_id, cloud_seq, status, confirmed_by, reply, received_at FROM online_bookings WHERE booking_id = ?1`
	// SQLOnlineOfAppointment finds the online booking an appointment came
	// from (the calendar marks it as booked online).
	SQLOnlineOfAppointment = `SELECT booking_id, appointment_id, cloud_seq, status, confirmed_by, reply, received_at FROM online_bookings WHERE appointment_id = ?1 LIMIT 1`
	// SQLListOnlineWindow lists the online origin of the rows SQLListCurrent
	// returns for the same arguments: one host call marks a screen's
	// bookings made online (the calendar panel reads the day's list).
	SQLListOnlineWindow = `SELECT o.appointment_id AS appointment_id, o.confirmed_by AS confirmed_by FROM online_bookings o JOIN appointments a ON a.id = o.appointment_id WHERE a.end_utc + a.buffer_min * 60 > ?1 AND a.start_utc < ?2 AND (?3 = '' OR a.resource_id = ?3 OR EXISTS (SELECT 1 FROM appointment_holds x WHERE x.appointment_id = a.id AND x.resource_id = ?3)) AND NOT EXISTS (SELECT 1 FROM appointments s WHERE s.supersedes_id = a.id) ORDER BY o.appointment_id`
	// SQLListReleasedOnline lists the cloud booking ids whose visit stopped
	// holding its time (ut-docs#8692). It starts from the live rows (never
	// superseded) that are cancelled or a no-show and start in [?1, ?2), so
	// the work is bounded by that window, not by every online booking ever
	// stored; each is walked BACK along its supersede chain (a move writes a
	// new row) to the row the cloud's booking became, which is the one
	// online_bookings names. A desk booking's chain matches no row there.
	// start_utc is where the visit stood when it ended, booked_start_utc
	// where the cloud's booking put it: they differ after a move.
	// UNION, not UNION ALL, so a broken chain cannot loop. Order: visits
	// from ?3 (now) on, soonest first, then past ones, most recent first, so
	// LIMIT ?4 drops the oldest history, never an upcoming time.
	SQLListReleasedOnline = `WITH RECURSIVE back(start_utc, id, prev, own_start) AS (SELECT a.start_utc, a.id, a.supersedes_id, a.start_utc FROM appointments a WHERE a.state IN ('cancelled_by_client', 'cancelled_by_shop', 'no_show') AND a.start_utc >= ?1 AND a.start_utc < ?2 AND NOT EXISTS (SELECT 1 FROM appointments s WHERE s.supersedes_id = a.id) UNION SELECT b.start_utc, p.id, p.supersedes_id, p.start_utc FROM back b JOIN appointments p ON p.id = b.prev WHERE b.prev <> '') SELECT o.booking_id AS booking_id, b.start_utc AS start_utc, b.own_start AS booked_start_utc FROM back b JOIN online_bookings o ON o.appointment_id = b.id ORDER BY b.start_utc < ?3, CASE WHEN b.start_utc >= ?3 THEN b.start_utc ELSE -b.start_utc END, o.booking_id LIMIT ?4`
)
