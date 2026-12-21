-- A booking linked to one of the till's customers (owner 2026-12-16): the
-- customer's opaque id only. Everything else about the customer stays in
-- core's customer list; the calendar asks core for the first name
-- (customers:pick).
-- until_utc is the visit's end, for the retention purge. Erasing the
-- customer in core deletes the link (customer.erased); the booking stays,
-- anonymous.
CREATE TABLE appointment_customer (
  appointment_id TEXT PRIMARY KEY CHECK (length(appointment_id) BETWEEN 1 AND 128),
  customer_ref TEXT NOT NULL CHECK (length(customer_ref) BETWEEN 1 AND 64),
  source TEXT NOT NULL CHECK (source IN ('desk', 'my', 'online')),
  linked_by TEXT NOT NULL DEFAULT '',
  linked_at INTEGER NOT NULL,
  until_utc INTEGER NOT NULL
);
CREATE INDEX appointment_customer_ref ON appointment_customer (customer_ref);
