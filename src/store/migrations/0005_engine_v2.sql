CREATE TABLE resources_v5 (
  id TEXT PRIMARY KEY,
  kind TEXT NOT NULL CHECK (kind IN ('staff', 'chair', 'practitioner', 'room', 'equipment', 'other')),
  display_name TEXT NOT NULL CHECK (length(display_name) BETWEEN 1 AND 80),
  colour TEXT NOT NULL DEFAULT '',
  status TEXT NOT NULL CHECK (status IN ('active', 'inactive')),
  logbook_staff_ref TEXT NOT NULL DEFAULT '',
  breaks TEXT NOT NULL DEFAULT '',
  rota TEXT NOT NULL DEFAULT ''
);

INSERT INTO resources_v5 (id, kind, display_name, colour, status, logbook_staff_ref)
  SELECT id, kind, display_name, colour, status, logbook_staff_ref FROM resources;

DROP TABLE resources;

ALTER TABLE resources_v5 RENAME TO resources;

ALTER TABLE services ADD COLUMN segments TEXT NOT NULL DEFAULT '';

ALTER TABLE services ADD COLUMN requires TEXT NOT NULL DEFAULT '';

ALTER TABLE appointment_lines ADD COLUMN segments TEXT NOT NULL DEFAULT '';

ALTER TABLE appointments ADD COLUMN appt_type TEXT NOT NULL DEFAULT '' CHECK (length(appt_type) <= 40);

DROP TRIGGER appointments_booking_data_immutable;

CREATE TRIGGER appointments_booking_data_immutable
BEFORE UPDATE ON appointments
WHEN NEW.id IS NOT OLD.id
  OR NEW.origin_till_id IS NOT OLD.origin_till_id
  OR NEW.source IS NOT OLD.source
  OR NEW.resource_id IS NOT OLD.resource_id
  OR NEW.start_utc IS NOT OLD.start_utc
  OR NEW.end_utc IS NOT OLD.end_utc
  OR NEW.buffer_min IS NOT OLD.buffer_min
  OR NEW.walk_in IS NOT OLD.walk_in
  OR NEW.currency IS NOT OLD.currency
  OR NEW.supersedes_id IS NOT OLD.supersedes_id
  OR NEW.created_at IS NOT OLD.created_at
  OR NEW.appt_type IS NOT OLD.appt_type
  OR (NEW.client_first_name <> OLD.client_first_name AND NEW.client_first_name <> '')
BEGIN
  SELECT RAISE(ABORT, 'appointment booking data is immutable');
END;

CREATE TABLE appointment_holds (
  appointment_id TEXT NOT NULL,
  hold_no INTEGER NOT NULL CHECK (hold_no >= 0),
  resource_id TEXT NOT NULL CHECK (resource_id <> ''),
  kind TEXT NOT NULL DEFAULT '',
  segment TEXT NOT NULL CHECK (segment IN ('active', 'processing', 'buffer')),
  start_utc INTEGER NOT NULL,
  end_utc INTEGER NOT NULL,
  PRIMARY KEY (appointment_id, hold_no),
  CHECK (end_utc > start_utc)
);

CREATE INDEX appointment_holds_resource_start ON appointment_holds (resource_id, start_utc);

CREATE TRIGGER appointment_holds_immutable
BEFORE UPDATE ON appointment_holds
BEGIN
  SELECT RAISE(ABORT, 'appointment holds are immutable');
END;

CREATE TRIGGER appointment_holds_never_deleted
BEFORE DELETE ON appointment_holds
BEGIN
  SELECT RAISE(ABORT, 'appointment holds are never deleted');
END;

CREATE TABLE appointment_types (
  code TEXT PRIMARY KEY CHECK (length(code) BETWEEN 1 AND 40),
  name TEXT NOT NULL DEFAULT '' CHECK (length(name) <= 60),
  duration_min INTEGER NOT NULL DEFAULT 0 CHECK (duration_min >= 0 AND duration_min <= 1440),
  online INTEGER NOT NULL DEFAULT 0 CHECK (online IN (0, 1)),
  active INTEGER NOT NULL DEFAULT 1 CHECK (active IN (0, 1))
);

CREATE TABLE protected_blocks (
  id TEXT PRIMARY KEY,
  resource_id TEXT NOT NULL,
  type TEXT NOT NULL CHECK (length(type) BETWEEN 1 AND 40),
  start_utc INTEGER NOT NULL,
  end_utc INTEGER NOT NULL,
  unlock_before_min INTEGER NOT NULL DEFAULT 0 CHECK (unlock_before_min >= 0 AND unlock_before_min <= 43200),
  CHECK (end_utc > start_utc)
);

CREATE INDEX protected_blocks_start ON protected_blocks (start_utc);

CREATE TABLE waitlist (
  id TEXT PRIMARY KEY,
  seq INTEGER NOT NULL,
  first_name TEXT NOT NULL DEFAULT '' CHECK (length(first_name) <= 40),
  person_ref TEXT NOT NULL DEFAULT '' CHECK (length(person_ref) <= 64),
  skus TEXT NOT NULL DEFAULT '[]',
  duration_min INTEGER NOT NULL CHECK (duration_min > 0 AND duration_min <= 1440),
  resource_ids TEXT NOT NULL DEFAULT '[]',
  from_utc INTEGER NOT NULL,
  to_utc INTEGER NOT NULL,
  active INTEGER NOT NULL DEFAULT 1 CHECK (active IN (0, 1)),
  created_at INTEGER NOT NULL,
  CHECK (to_utc > from_utc)
);

CREATE INDEX waitlist_to ON waitlist (to_utc);

CREATE TABLE waitlist_offers (
  id TEXT PRIMARY KEY,
  entry_id TEXT NOT NULL,
  slot_id TEXT NOT NULL,
  at_utc INTEGER NOT NULL,
  expires_utc INTEGER NOT NULL,
  state TEXT NOT NULL CHECK (state IN ('open', 'accepted', 'expired', 'declined')),
  CHECK (expires_utc > at_utc)
);

CREATE UNIQUE INDEX waitlist_offers_one_open ON waitlist_offers (slot_id) WHERE state = 'open';

CREATE UNIQUE INDEX waitlist_offers_one_accepted ON waitlist_offers (slot_id) WHERE state = 'accepted';

CREATE UNIQUE INDEX waitlist_offers_once ON waitlist_offers (slot_id, entry_id);

CREATE TABLE extension_fields (
  key TEXT PRIMARY KEY CHECK (length(key) BETWEEN 3 AND 80),
  entity TEXT NOT NULL CHECK (entity IN ('service', 'appointment', 'person')),
  type TEXT NOT NULL CHECK (type IN ('text', 'number', 'bool', 'date', 'choice')),
  label_key TEXT NOT NULL CHECK (length(label_key) BETWEEN 1 AND 120),
  sensitivity TEXT NOT NULL CHECK (sensitivity IN ('none', 'personal')),
  choices TEXT NOT NULL DEFAULT '[]',
  declared_by TEXT NOT NULL DEFAULT ''
);
