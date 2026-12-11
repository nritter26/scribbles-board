I want you to build a kanban style board just like plane but using golang the name is Moscovy

# Board: Spec

A small, self-hosted, single-user project board. Tasks and markdown docs live side by side, images can be pasted into either, and projects can be linked to a GitHub repo.

Status: draft v0.1

---

## 1. Goals and non-goals

### Goals
- Kanban board for tasks, with markdown bodies and pasted images.
- Markdown docs with nesting, wiki links and backlinks.
- Fast keyboard-first UI (Ctrl+K palette, vim-style navigation).
- Fuzzy search across tasks and docs.
- Link a project to a GitHub repo chosen from your own repo list.
- Ship as one Go binary in one container; easy to back up and easy to leave (full `.md` export).

### Non-goals (for now)
- Multi-user accounts, permissions, real-time collaboration.
- Two-way GitHub sync, webhooks, custom fields, sprints/cycles.
- Notifications beyond optional ntfy reminders.

---

## 2. Stack

| Concern | Choice |
|---|---|
| Language | Go |
| HTTP | `net/http` (Go 1.22+ routing) or `chi` |
| UI | `html/template` (or `templ`) + HTMX + Sortable.js, assets via `embed.FS` |
| Database | SQLite, WAL mode, `modernc.org/sqlite` (pure Go, no CGO) |
| Files | Silo MinIO (`pgsty/minio`, S3-compatible), accessed with `aws-sdk-go-v2` using path-style addressing |
| Markdown | `goldmark` render, `bluemonday` sanitize |
| Search | SQLite FTS5 (`trigram` tokenizer) for bodies, in-memory fuzzy matcher for titles and palette |
| Backup | Litestream replicating the SQLite file to a Silo bucket |

---

## 3. Architecture

```
Browser (HTMX)
   |
   v
Go binary  ── SQLite file (WAL)  ── Litestream ──┐
   |                                              v
   ├── Silo S3: bucket `board-uploads` (images, files)
   |             bucket `board-backups` (Litestream)
   └── GitHub REST API (read-only, cached)
```

- UI routes return full pages or HTML fragments (HTMX swaps).
- A small JSON API under `/api/v1` exists for the CLI and quick capture.
- Single writer connection for SQLite; a small pool of read connections.

### Repo layout (vertical slices)

```
cmd/board/main.go
internal/
  projects/    handlers, queries, templates
  items/
  docs/
  attachments/
  search/
  github/
  storage/     S3 client wrapper
  auth/
  web/         layout, shared templates, static assets
migrations/    numbered .sql files, applied at startup
```

---

## 4. Data model (SQLite)

```sql
CREATE TABLE projects (
  id INTEGER PRIMARY KEY,
  key TEXT NOT NULL UNIQUE,            -- short code, e.g. BOARD
  name TEXT NOT NULL,
  description TEXT NOT NULL DEFAULT '',
  github_repo_id INTEGER,              -- stable id, survives renames
  github_full_name TEXT,               -- cached, e.g. owner/repo
  github_html_url TEXT,                -- cached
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

CREATE TABLE items (
  id INTEGER PRIMARY KEY,
  project_id INTEGER NOT NULL REFERENCES projects(id) ON DELETE CASCADE,
  number INTEGER NOT NULL,             -- human id: KEY-number
  title TEXT NOT NULL,
  body TEXT NOT NULL DEFAULT '',       -- markdown
  state_id INTEGER NOT NULL REFERENCES states(id),
  priority INTEGER NOT NULL DEFAULT 0, -- 0 none, 1 low .. 4 urgent
  due_date TEXT,                       -- YYYY-MM-DD
  position REAL NOT NULL,
  parent_id INTEGER REFERENCES items(id),
  created_at TEXT NOT NULL,
  updated_at TEXT NOT NULL,
  completed_at TEXT,
  deleted_at TEXT,
  UNIQUE (project_id, number)
);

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

CREATE TABLE docs (
  id INTEGER PRIMARY KEY,
  project_id INTEGER REFERENCES projects(id) ON DELETE SET NULL, -- NULL = global doc
  parent_id INTEGER REFERENCES docs(id),
  title TEXT NOT NULL,
  body TEXT NOT NULL DEFAULT '',       -- markdown
  position REAL NOT NULL,
  pinned INTEGER NOT NULL DEFAULT 0,
  created_at TEXT NOT NULL,
  updated_at TEXT NOT NULL,
  deleted_at TEXT
);

CREATE TABLE doc_revisions (
  id INTEGER PRIMARY KEY,
  doc_id INTEGER NOT NULL REFERENCES docs(id) ON DELETE CASCADE,
  title TEXT NOT NULL,
  body TEXT NOT NULL,
  created_at TEXT NOT NULL
);

CREATE TABLE attachments (
  id TEXT PRIMARY KEY,                 -- uuid
  filename TEXT NOT NULL,
  mime TEXT NOT NULL,
  size INTEGER NOT NULL,
  sha256 TEXT NOT NULL,
  s3_key TEXT NOT NULL,
  created_at TEXT NOT NULL
);

-- backlinks, rebuilt from markdown on every save
CREATE TABLE links (
  source_type TEXT NOT NULL,           -- 'item' | 'doc'
  source_id INTEGER NOT NULL,
  target_type TEXT NOT NULL,
  target_id INTEGER NOT NULL,
  PRIMARY KEY (source_type, source_id, target_type, target_id)
);

-- search
CREATE VIRTUAL TABLE search USING fts5(
  kind UNINDEXED, ref_id UNINDEXED, title, body,
  tokenize = 'trigram'
);
```

Notes:
- Timestamps are ISO-8601 UTC strings.
- `position` is a float; when gaps get too small, renumber the column in one transaction.
- Keep `search` in sync with triggers or in the save handlers.
- Soft delete via `deleted_at`; a Trash view lists and restores.

---

## 5. Features

### 5.1 Projects
- Create, rename, archive. Each has a key (`BOARD`) used for item numbers (`BOARD-42`).
- Default states on creation: Backlog (todo), Todo (todo), In Progress (in_progress), Done (done).
- Optional GitHub repo link (see 5.7).

### 5.2 Items (tasks)
- Title, markdown body, state, priority, due date, labels, optional parent item.
- Markdown checklists (`- [ ]`) show a progress count on the card.
- Kanban board per project, plus a list view with filters (state, label, priority, due).
- Drag and drop between and within columns; one request updates `state_id` and `position`.
- Comments (markdown) on items.

### 5.3 Docs
- Markdown docs with nesting via `parent_id`.
- Docs can belong to a project or be global (`project_id` is NULL).
- Revision history: a row is added to `doc_revisions` on save (throttled, e.g. at most one per minute).
- Pinned docs appear in the sidebar.

### 5.4 Markdown and images
- Editor: textarea with live preview first; CodeMirror 6 later if wanted.
- Paste or drop an image: the browser uploads to `POST /attachments`, receives an id, and inserts `![](/files/{id})`.
- Images are served through the app from `GET /files/{id}`, which streams from Silo (the bucket stays private).
- Allowed types: png, jpeg, gif, webp, svg (sanitized or served as an attachment download), pdf. Max size configurable (default 20 MB).
- Content-addressed by sha256 to avoid duplicates.

### 5.5 Links and backlinks
- `[[Doc title]]` links to a doc; `BOARD-42` autolinks to an item.
- On save, parse the markdown and rebuild that source's rows in `links`.
- Every doc and item shows a "Linked from" panel.

### 5.6 Search and command palette
- `Ctrl+K` opens the palette: fuzzy match on titles of projects, items and docs, plus actions (New task, New doc, Go to project).
- Full search page uses FTS5 trigram over title and body, with snippets and highlighting.
- Titles are held in memory and refreshed on writes; the data set is small.

### 5.7 GitHub integration (read-only)
- A fine-grained token with read access to repository metadata, set via env var.
- `GET /user/repos` (paginated, `per_page=100`, `sort=pushed`), cached in memory and the DB for about 10 minutes, with a manual refresh button.
- Link a project to a repo from a dropdown; store `github_repo_id`, `full_name`, `html_url`.
- Later (optional): show open issues and PRs for the linked repo, read-only and cached.

### 5.8 Keyboard shortcuts
- `j` / `k` move between cards or list rows, `Enter` opens, `e` edits, `x` completes.
- `g p` projects, `g d` docs, `g i` inbox, `/` focuses search, `?` shows help.
- Shortcuts are disabled while typing in inputs.

### 5.9 Quick capture
- Inbox: items without a project, shown as a special project.
- `POST /api/v1/capture` with a bearer token creates an inbox item from `{title, body?}`.
- Small Go CLI: `board add "fix nginx config"`.

### 5.10 Export and backup
- Export: a zip of `.md` files (one per doc and item) with YAML front matter, plus an `attachments/` folder.
- Backup: Litestream streams the SQLite file to the `board-backups` bucket; `board-uploads` is already durable in Silo (replicate the `minio-data` volume if you want a second copy).

---

## 6. HTTP surface

### UI routes (HTML and HTMX fragments)
| Route | Purpose |
|---|---|
| `GET /` | Dashboard: today, due soon, pinned docs |
| `GET /projects/{key}` | Board view |
| `GET /projects/{key}/list` | List view with filters |
| `POST /items`, `PATCH /items/{id}`, `DELETE /items/{id}` | Item CRUD |
| `POST /items/{id}/move` | `{state_id, position}` |
| `GET /docs`, `GET /docs/{id}`, `POST/PATCH/DELETE /docs/{id}` | Docs |
| `POST /attachments`, `GET /files/{id}` | Upload and serve |
| `GET /search?q=` | Full search |
| `GET /palette?q=` | Palette results fragment |
| `GET /trash`, `POST /trash/{kind}/{id}/restore` | Trash |

### JSON API (`/api/v1`, bearer token)
- `GET/POST /projects`, `GET/PATCH /projects/{id}`
- `PUT/DELETE /projects/{id}/repo`
- `GET /projects/{id}/items`, `POST /projects/{id}/items`
- `GET/PATCH/DELETE /items/{id}`, `POST /items/{id}/move`
- `GET/POST /docs`, `GET/PATCH/DELETE /docs/{id}`
- `GET /github/repos`
- `POST /capture`
- `GET /export` (zip)

---

## 7. Auth and security

- Single user. Web login: password (bcrypt/argon2 hash from env), session cookie (`HttpOnly`, `Secure`, `SameSite=Lax`).
- CSRF: `SameSite=Lax` plus a per-session token sent as an `X-CSRF-Token` header by HTMX on non-GET requests.
- API: static bearer token from env, compared in constant time.
- Always sanitize rendered markdown with `bluemonday`.
- Uploads: sniff the real content type, enforce size and type allowlist, serve with `X-Content-Type-Options: nosniff`.
- The GitHub token lives only in the backend environment.
- Run behind a reverse proxy with TLS; do not expose the app directly.

---

## 8. Configuration (environment)

| Variable | Description |
|---|---|
| `BOARD_ADDR` | Listen address, e.g. `:8080` |
| `BOARD_DB_PATH` | SQLite file path |
| `BOARD_PASSWORD_HASH` | Login password hash |
| `BOARD_API_TOKEN` | Bearer token for `/api/v1` |
| `S3_ENDPOINT` | Silo S3 endpoint, e.g. `http://minio:9000` |
| `S3_REGION` | S3 region, e.g. `us-east-1` |
| `S3_BUCKET` | Uploads bucket, e.g. `board-uploads` |
| `S3_ACCESS_KEY` / `S3_SECRET_KEY` | S3 key pair (compose maps the Silo root credentials) |
| `MINIO_IMAGE` | Silo server image, e.g. `pgsty/minio:RELEASE.2026-08-04T00-00-00Z` |
| `MINIO_ROOT_USER` / `MINIO_ROOT_PASSWORD` | Silo root credentials |
| `GITHUB_TOKEN` | Fine-grained, read-only |
| `MAX_UPLOAD_MB` | Default 20 |
| `NTFY_URL` / `NTFY_TOPIC` | Optional reminders |

### Silo MinIO setup notes
- The stack runs `pgsty/minio:RELEASE.2026-08-04T00-00-00Z` (Silo), the community-maintained MinIO fork.
- A one-shot `minio-init` container creates both buckets with `mcli mb --ignore-existing`; the credentials are the `MINIO_ROOT_USER` / `MINIO_ROOT_PASSWORD` pair.
- Use path-style requests (`UsePathStyle = true`) with `http://minio:9000` and region `us-east-1`.
- Silo's S3 API listens on 9000 and the console on 9001; keep both on the internal network.

---

## 9. Deployment

- One Docker image (multi-stage build, static Go binary, templates and assets embedded).
- Compose stack: `board`, `minio`, the one-shot `minio-init`, and `litestream` (or Litestream run as a sidecar/in-process via `litestream replicate -exec`).
- Volumes: SQLite data directory and the Silo `minio-data` volume.
- Health: `GET /healthz`. Optional `GET /metrics` (Prometheus).
- Deploy as a Portainer stack.

---

## 10. Milestones

1. **Core board:** projects, states, items, kanban with drag and drop, SQLite migrations, login.
2. **Markdown and images:** editor with preview, paste-to-upload to Silo, `/files/{id}`.
3. **Docs:** nesting, pinned docs, revisions, wiki links and backlinks.
4. **Search:** Ctrl+K palette with fuzzy titles, FTS5 body search.
5. **GitHub:** repo list, link a project to a repo.
6. **Safety:** Litestream backup, `.md` export, trash and restore.
7. **Polish:** keyboard shortcuts, quick capture CLI, labels, due dates and Today view, dark mode, PWA manifest, optional ntfy reminders.

---

also add dark theme and use this as BG #0D0B1A and prioritize White Black and red blend it all in together make at least 7 theme to choose from or customizable one where user can edit the app's color setup

be sure that what is .env goes into env and for github fine grain token just leave the slot on the .env blank for that I will fill it later 

Complete all the tasks here make a full audit and be sure to commit and make the docker file and docker compose too this will be deployed on portainer
