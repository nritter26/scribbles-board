-- Scribbles Board (AI mode) schema.
-- Job state stays in Scribbles Cloud; these tables hold only what the board
-- needs to render cards, runs, groups, models and the fleet, plus the event
-- cursor used to catch up after downtime.

ALTER TABLE items ADD COLUMN kind TEXT NOT NULL DEFAULT 'manual';
ALTER TABLE items ADD COLUMN group_key TEXT NOT NULL DEFAULT '';

CREATE INDEX idx_items_kind ON items(kind);

-- One row per Scribbles job, keyed on the scheduler id so syncing is
-- idempotent. The linked item is the card.
CREATE TABLE job_links (
  item_id INTEGER PRIMARY KEY REFERENCES items(id) ON DELETE CASCADE,
  scribbles_job_id INTEGER NOT NULL UNIQUE,
  group_id TEXT,
  job_type TEXT NOT NULL DEFAULT '',
  worker_id TEXT,
  accelerator TEXT,
  attempts INTEGER NOT NULL DEFAULT 1,
  last_status TEXT NOT NULL DEFAULT '',
  retry_scheduled INTEGER NOT NULL DEFAULT 0,
  mlflow_run_id TEXT,
  git_commit TEXT,
  seed TEXT,
  started_at TEXT,
  finished_at TEXT,
  last_seq INTEGER NOT NULL DEFAULT 0,
  updated_at TEXT NOT NULL
);
CREATE INDEX idx_job_links_group ON job_links(group_id);
CREATE INDEX idx_job_links_status ON job_links(last_status);
CREATE INDEX idx_job_links_worker ON job_links(worker_id);

-- A sweep group; child job cards carry group_key.
CREATE TABLE groups (
  group_id TEXT PRIMARY KEY,
  name TEXT NOT NULL DEFAULT '',
  config_summary TEXT NOT NULL DEFAULT '',
  created_at TEXT NOT NULL,
  updated_at TEXT NOT NULL
);

-- Final metrics for a finished job. The card links here; the full curves
-- stay in MLflow.
CREATE TABLE run_snapshots (
  job_id INTEGER PRIMARY KEY,
  metrics TEXT NOT NULL DEFAULT '{}',
  duration_seconds REAL NOT NULL DEFAULT 0,
  hardware TEXT NOT NULL DEFAULT '',
  git_commit TEXT NOT NULL DEFAULT '',
  seed TEXT NOT NULL DEFAULT '',
  created_at TEXT NOT NULL
);

CREATE TABLE models (
  id INTEGER PRIMARY KEY,
  name TEXT NOT NULL,
  version TEXT NOT NULL DEFAULT '',
  mlflow_url TEXT NOT NULL DEFAULT '',
  artifact_uri TEXT NOT NULL DEFAULT '',
  source_job_id INTEGER,
  notes_doc_id INTEGER,
  created_at TEXT NOT NULL,
  updated_at TEXT NOT NULL,
  UNIQUE(name, version)
);

CREATE TABLE workers (
  id TEXT PRIMARY KEY,
  online INTEGER NOT NULL DEFAULT 0,
  job_slots INTEGER NOT NULL DEFAULT 1,
  free_ram_mb INTEGER NOT NULL DEFAULT 0,
  free_vram_mb INTEGER NOT NULL DEFAULT 0,
  last_heartbeat TEXT,
  updated_at TEXT NOT NULL
);

-- Delivery deduplication: an event id is applied at most once.
CREATE TABLE scribbles_events (
  event_id TEXT PRIMARY KEY,
  seq INTEGER NOT NULL DEFAULT 0,
  job_id INTEGER,
  type TEXT NOT NULL DEFAULT '',
  received_at TEXT NOT NULL
);
CREATE INDEX idx_scribbles_events_job ON scribbles_events(job_id, seq);

-- Single-row cursor for GET /events?after=.
CREATE TABLE sync_state (
  id INTEGER PRIMARY KEY CHECK (id = 1),
  cursor INTEGER NOT NULL DEFAULT 0,
  last_success TEXT,
  last_error TEXT,
  events_applied INTEGER NOT NULL DEFAULT 0,
  updated_at TEXT NOT NULL
);
INSERT INTO sync_state(id, updated_at) VALUES (1, strftime('%Y-%m-%dT%H:%M:%SZ', 'now'));

-- Stored job configs for submit-from-template.
CREATE TABLE job_templates (
  name TEXT PRIMARY KEY,
  config TEXT NOT NULL DEFAULT '{}',
  updated_at TEXT NOT NULL
);
