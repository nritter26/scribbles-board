-- Every power operation the Board sends is recorded, including refusals, so
-- an accidental shutdown can always be traced.
CREATE TABLE power_events (
  id INTEGER PRIMARY KEY,
  node TEXT NOT NULL,
  action TEXT NOT NULL,
  outcome TEXT NOT NULL DEFAULT '',
  detail TEXT NOT NULL DEFAULT '',
  actor TEXT NOT NULL DEFAULT '',
  created_at TEXT NOT NULL
);
CREATE INDEX idx_power_events_created ON power_events(created_at DESC);
