CREATE TABLE queue_calls (
  queue_id TEXT PRIMARY KEY,
  seq INTEGER NOT NULL CHECK (seq >= 0),
  resource_id TEXT NOT NULL DEFAULT '',
  at_utc INTEGER NOT NULL,
  call_count INTEGER NOT NULL DEFAULT 0 CHECK (call_count >= 0),
  skipped INTEGER NOT NULL DEFAULT 0 CHECK (skipped IN (0, 1))
);

CREATE INDEX queue_calls_at ON queue_calls (at_utc);
