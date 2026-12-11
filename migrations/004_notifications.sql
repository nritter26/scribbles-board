-- Messages received from an ntfy topic when subscription is enabled in the
-- app. The id is the ntfy message id, so overlapping polls are idempotent.
CREATE TABLE notifications (
  id TEXT PRIMARY KEY,
  source TEXT NOT NULL DEFAULT 'ntfy',
  topic TEXT NOT NULL DEFAULT '',
  title TEXT NOT NULL DEFAULT '',
  message TEXT NOT NULL DEFAULT '',
  tags TEXT NOT NULL DEFAULT '',
  priority INTEGER NOT NULL DEFAULT 0,
  received_at TEXT NOT NULL,
  created_at TEXT NOT NULL
);
CREATE INDEX idx_notifications_received ON notifications(received_at DESC);
