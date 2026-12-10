-- Moscovy initial schema.
-- Timestamps are ISO-8601 UTC strings. Positions are floats.
-- project_id / state_id on items are nullable so the Inbox (items without a
-- project) is representable, as required by the quick-capture feature.

CREATE TABLE projects (
  id INTEGER PRIMARY KEY,
  key TEXT NOT NULL UNIQUE,
  name TEXT NOT NULL,
  description TEXT NOT NULL DEFAULT '',
  github_repo_id INTEGER,
  github_full_name TEXT,
  github_html_url TEXT,
  next_item_number INTEGER NOT NULL DEFAULT 1,
  archived INTEGER NOT NULL DEFAULT 0,
  created_at TEXT NOT NULL,
  updated_at TEXT NOT NULL
);

CREATE TABLE states (
  id INTEGER PRIMARY KEY,
  project_id INTEGER NOT NULL REFERENCES projects(id) ON DELETE CASCADE,
  name TEXT NOT NULL,
  grp TEXT NOT NULL CHECK (grp IN ('todo','in_progress','done')),
  position REAL NOT NULL
);
CREATE INDEX idx_states_project ON states(project_id, position);

CREATE TABLE items (
  id INTEGER PRIMARY KEY,
  project_id INTEGER REFERENCES projects(id) ON DELETE CASCADE,
  number INTEGER NOT NULL,
  title TEXT NOT NULL,
  body TEXT NOT NULL DEFAULT '',
  state_id INTEGER REFERENCES states(id),
  priority INTEGER NOT NULL DEFAULT 0,
  due_date TEXT,
  position REAL NOT NULL,
  parent_id INTEGER REFERENCES items(id) ON DELETE SET NULL,
  created_at TEXT NOT NULL,
  updated_at TEXT NOT NULL,
  completed_at TEXT,
  deleted_at TEXT
);
CREATE UNIQUE INDEX idx_items_project_number ON items(project_id, number);
CREATE INDEX idx_items_state ON items(state_id, position);
CREATE INDEX idx_items_due ON items(due_date);
CREATE INDEX idx_items_deleted ON items(deleted_at);

CREATE TABLE labels (
  id INTEGER PRIMARY KEY,
  name TEXT NOT NULL UNIQUE,
  color TEXT NOT NULL DEFAULT '#888888'
);

CREATE TABLE item_labels (
  item_id INTEGER NOT NULL REFERENCES items(id) ON DELETE CASCADE,
  label_id INTEGER NOT NULL REFERENCES labels(id) ON DELETE CASCADE,
  PRIMARY KEY (item_id, label_id)
);

CREATE TABLE comments (
  id INTEGER PRIMARY KEY,
  item_id INTEGER NOT NULL REFERENCES items(id) ON DELETE CASCADE,
  body TEXT NOT NULL,
  created_at TEXT NOT NULL
);
CREATE INDEX idx_comments_item ON comments(item_id);

CREATE TABLE docs (
  id INTEGER PRIMARY KEY,
  project_id INTEGER REFERENCES projects(id) ON DELETE SET NULL,
  parent_id INTEGER REFERENCES docs(id) ON DELETE SET NULL,
  title TEXT NOT NULL,
  body TEXT NOT NULL DEFAULT '',
  position REAL NOT NULL,
  pinned INTEGER NOT NULL DEFAULT 0,
  created_at TEXT NOT NULL,
  updated_at TEXT NOT NULL,
  deleted_at TEXT
);
CREATE INDEX idx_docs_project ON docs(project_id, position);
CREATE INDEX idx_docs_parent ON docs(parent_id);
CREATE INDEX idx_docs_deleted ON docs(deleted_at);

CREATE TABLE doc_revisions (
  id INTEGER PRIMARY KEY,
  doc_id INTEGER NOT NULL REFERENCES docs(id) ON DELETE CASCADE,
  title TEXT NOT NULL,
  body TEXT NOT NULL,
  created_at TEXT NOT NULL
);
CREATE INDEX idx_doc_revisions_doc ON doc_revisions(doc_id, created_at);

CREATE TABLE attachments (
  id TEXT PRIMARY KEY,
  filename TEXT NOT NULL,
  mime TEXT NOT NULL,
  size INTEGER NOT NULL,
  sha256 TEXT NOT NULL,
  s3_key TEXT NOT NULL,
  created_at TEXT NOT NULL
);
CREATE UNIQUE INDEX idx_attachments_sha ON attachments(sha256);

-- Backlinks, rebuilt from markdown on every save.
CREATE TABLE links (
  source_type TEXT NOT NULL,
  source_id INTEGER NOT NULL,
  target_type TEXT NOT NULL,
  target_id INTEGER NOT NULL,
  PRIMARY KEY (source_type, source_id, target_type, target_id)
);
CREATE INDEX idx_links_target ON links(target_type, target_id);

-- FTS5 trigram search over items and docs.
CREATE VIRTUAL TABLE search USING fts5(
  kind UNINDEXED,
  ref_id UNINDEXED,
  title,
  body,
  tokenize = 'trigram'
);

CREATE TRIGGER items_search_ai AFTER INSERT ON items BEGIN
  INSERT INTO search(kind, ref_id, title, body)
  VALUES ('item', CAST(new.id AS TEXT), new.title, new.body);
END;

CREATE TRIGGER items_search_au AFTER UPDATE OF title, body ON items BEGIN
  DELETE FROM search WHERE kind = 'item' AND ref_id = CAST(new.id AS TEXT);
  INSERT INTO search(kind, ref_id, title, body)
  VALUES ('item', CAST(new.id AS TEXT), new.title, new.body);
END;

CREATE TRIGGER items_search_ad AFTER DELETE ON items BEGIN
  DELETE FROM search WHERE kind = 'item' AND ref_id = CAST(old.id AS TEXT);
END;

CREATE TRIGGER docs_search_ai AFTER INSERT ON docs BEGIN
  INSERT INTO search(kind, ref_id, title, body)
  VALUES ('doc', CAST(new.id AS TEXT), new.title, new.body);
END;

CREATE TRIGGER docs_search_au AFTER UPDATE OF title, body ON docs BEGIN
  DELETE FROM search WHERE kind = 'doc' AND ref_id = CAST(new.id AS TEXT);
  INSERT INTO search(kind, ref_id, title, body)
  VALUES ('doc', CAST(new.id AS TEXT), new.title, new.body);
END;

CREATE TRIGGER docs_search_ad AFTER DELETE ON docs BEGIN
  DELETE FROM search WHERE kind = 'doc' AND ref_id = CAST(old.id AS TEXT);
END;

-- Small key/value store: themes, inbox counter, cached GitHub payloads.
CREATE TABLE settings (
  key TEXT PRIMARY KEY,
  value TEXT NOT NULL
);
