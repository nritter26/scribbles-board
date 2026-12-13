-- Dataset registry. Datasets stay separate from training outputs; the row
-- records provenance, checksum and retention for a versioned dataset.
CREATE TABLE datasets (
  id INTEGER PRIMARY KEY,
  name TEXT NOT NULL,
  description TEXT NOT NULL DEFAULT '',
  version TEXT NOT NULL DEFAULT 'v1',
  checksum TEXT NOT NULL DEFAULT '',
  size_bytes INTEGER NOT NULL DEFAULT 0,
  storage_uri TEXT NOT NULL DEFAULT '',
  schema_name TEXT NOT NULL DEFAULT '',
  profile TEXT NOT NULL DEFAULT '',
  metadata TEXT NOT NULL DEFAULT '{}',
  retention TEXT NOT NULL DEFAULT '',
  source_job_id INTEGER,
  mlflow_run_id TEXT NOT NULL DEFAULT '',
  created_at TEXT NOT NULL,
  updated_at TEXT NOT NULL,
  UNIQUE(name, version)
);
CREATE INDEX idx_datasets_name ON datasets(name);
