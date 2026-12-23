-- Online bookings (ut-docs#8637, ADR-0267 sections 5 and 6): one row per
-- booking id the cloud sent, with the answer the till gave the first time.
-- A replayed event is answered from this row and writes nothing else.
-- appointment_id is the appointment the booking became ('' when the request
-- was declined: nothing was booked). No name, no contact: the first name
-- lives on the appointment row only and is purged with it.
CREATE TABLE online_bookings (
  booking_id TEXT PRIMARY KEY CHECK (length(booking_id) BETWEEN 1 AND 64),
  appointment_id TEXT NOT NULL DEFAULT '' CHECK (length(appointment_id) <= 128),
  cloud_seq INTEGER NOT NULL DEFAULT 0,
  status TEXT NOT NULL CHECK (status IN ('requested', 'confirmed')),
  confirmed_by TEXT NOT NULL DEFAULT '' CHECK (confirmed_by IN ('', 'main_till', 'cloud')),
  reply TEXT NOT NULL CHECK (length(reply) BETWEEN 2 AND 300),
  received_at INTEGER NOT NULL
);

CREATE INDEX online_bookings_appointment ON online_bookings (appointment_id);
