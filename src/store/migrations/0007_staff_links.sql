CREATE TABLE staff_links (
  resource_id TEXT PRIMARY KEY CHECK (length(resource_id) BETWEEN 1 AND 128),
  user_id TEXT NOT NULL UNIQUE CHECK (length(user_id) BETWEEN 1 AND 128),
  linked_by TEXT NOT NULL DEFAULT '',
  linked_at INTEGER NOT NULL
);
