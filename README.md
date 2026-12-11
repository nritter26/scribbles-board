# Scribbles Board

Experiment and job board for the Scribbles Cloud AI stack. It is the same Go +
HTMX board as [Moscovy](../muscovy), run with `BOARD_MODE=ai` so the scheduler's
jobs, runs, workers and models become cards, columns and linked notes.

Two modes share one codebase:

- **`BOARD_MODE=pm`** — the personal project board: hand-made cards, docs,
  GitHub repo activity.
- **`BOARD_MODE=ai`** — everything in `pm` plus automatic job cards from
  Scribbles events, a Runs table, a Compare view, the worker Fleet, Models and
  per-job links out to MLflow, Grafana and Loki.

This deployment uses `BOARD_MODE=ai`. The design follows
`Scribbles Board spec for the AI platform version(1).md` in the parent folder.

Ships dark-first with the **Midnight** palette (`#0D0B1A`) and seven curated
white / black / red themes plus a fully editable custom theme. The whole UI is
set in **JetBrains Mono Nerd Font** (bundled, no external font CDN) and uses the
Muscovy mark from `muscovy.png` in the sidebar, login card, favicon and PWA
manifest.

```
Browser (HTMX + Sortable + a little vanilla JS)
   |
   v
Go binary ── SQLite (WAL) ── Litestream ── Silo bucket `board-backups`
   |
   ├── Silo S3 bucket `board-uploads` (images, pdf)
   ├── GitHub REST API (read-only, 10 min cache)
   ├── Scribbles API  ── GET /events, POST /jobs/{id}/cancel|retry, POST /jobs
   ├── :8181 webhook listener  ◀── signed POST /hooks/scribbles
   ├── MLflow / Grafana / Loki links (URL templates)
   └── embedded templates + static assets
```

---

## Features

- **Projects** with keys (`BOARD-42`), default Backlog / Todo / In Progress /
  Done states, descriptions, archive, archive restore.
- **Kanban board** per project, drag and drop within and across columns; float
  positions with automatic renumbering when gaps get small.
- **List view** with state, label, priority and due-date filters.
- **Tasks** with markdown bodies, priority, due date, labels, parent/child
  tasks, comments, soft delete and restore.
- **Markdown checklists** (`- [ ]`) show progress on cards and on the item page.
- **Docs** with nesting, project or global scope, pinning, revision history
  (throttled to one revision per minute), wiki links and backlinks.
- **`[[Doc title]]` wiki links** and **`BOARD-42` item autolinks**, with a
  rebuilt `links` table and a “Linked from” panel everywhere.
- **Images**: paste or drop into any editor; uploads go to Silo MinIO (or
  local disk when S3 is not configured), are content-addressed by SHA-256, and are
  served through `GET /files/{id}` so the bucket stays private.
- **Ctrl+K command palette** over in-memory titles (projects, tasks, docs) plus
  actions, with a subsequence fuzzy matcher.
- **FTS5 trigram full-text search** across titles and bodies with snippets and
  `<mark>` highlighting.
- **GitHub repo linking** from a dropdown backed by `GET /user/repos`
  (paginated, `per_page=100&sort=pushed`, cached in memory + SQLite for 10 min,
  manual refresh).
- **GitHub activity panel** on the board and project settings: repository
  description, stars, forks, open-issue count, language, default branch and
  last-push time, the 10 most recent commits, and open issues and pull requests
  split apart, each linking back to GitHub. Quick links to Code, Issues, Pull
  requests, Actions and Releases are included. The snapshot is cached for 10
  minutes and can be refreshed from the panel or with `?refresh=1` on the API.
  Everything is read-only and a failure on one section (for example commits)
  still shows the rest.
- **External sidebar shortcuts** configured with `BOARD_HUB_URL` and
  `BOARD_SCRIBBLES_URL` (Mallard's Hub and Scribbles by default), so moving a
  companion service to a new host or port only needs an env change.
- **Inbox / quick capture**, including `POST /api/v1/capture` and a CLI.
- **Theme system**: Midnight, Crimson, Obsidian, Ember, Ash, Paper, Noir, plus
  a custom palette editor saved in SQLite.
- **Keyboard-first**: `Ctrl+K`, `j`/`k`, `Enter`, `e`, `x`, `g p`, `g d`, `g i`,
  `/`, `?`.
- **Export** to a zip of markdown files with YAML front matter + attachments.
- **Litestream** continuous backup to a second Silo bucket.
- **Health** (`GET /healthz`), **Prometheus metrics** (`GET /metrics`), PWA
  manifest, responsive layout.
- **Single-user auth**: bcrypt password from env, signed `HttpOnly` session
  cookie, CSRF tokens, constant-time bearer token for the JSON API.
- Optional **ntfy** due-date reminders.
- **AI mode (this deployment)**: automatic job cards from Scribbles events,
  status-to-column mapping, a **Needs attention** column, job badges (type,
  accelerator, worker, attempt), a signed webhook listener on port 8181 with an
  `?after=` catch-up cursor, a Runs table with filters, a Compare view (metrics
  plus git commit/seed/hardware), a worker Fleet page, a Models registry, and
  cancel/retry/submit actions that go through the Scribbles API. Notifications
  fire on terminal failures and worker offline events.

### Keyboard shortcuts

| Keys | Action |
|---|---|
| `Ctrl` / `Cmd` + `K` | Command palette |
| `j` / `k` | Move between cards or list rows |
| `Enter` | Open focused card/row |
| `e` | Edit focused task |
| `x` | Complete focused task |
| `g` `p` | Go to projects |
| `g` `d` | Go to docs |
| `g` `i` | Go to inbox |
| `/` | Focus search |
| `?` | Shortcut help |

Shortcuts are ignored while typing in an input, textarea, select or content
editable element.

---

## Quick start (Docker Compose)

Requirements: Docker Engine with Compose v2.

```bash
cp .env.example .env      # then edit secrets — or use the provided .env
docker compose up -d --build
```

The default `.env` in this repository is pre-filled so the stack boots, with:

- login password **`moscovy`** (change this before exposing the app),
- an API token,
- a valid Silo (pgsty/minio) root user and password,
- `GITHUB_TOKEN` intentionally blank.

Open `http://<host>:8080` and sign in. PostgreSQL is not involved; all state is
in the `board-data` volume.

Check the stack:

```bash
docker compose ps
curl -fsS http://127.0.0.1:8080/healthz
docker compose logs -f board
```

### Change credentials

```bash
# On the host with Go installed:
go run ./cmd/board hash "my new password"

# Or through the container:
docker compose run --rm board hash "my new password"
```

Put the output in `BOARD_PASSWORD_HASH` (single-quoted, `$` is fine), and set a
new random `BOARD_API_TOKEN` (`openssl rand -hex 24`). Recreate the stack:

```bash
docker compose up -d
```

---

## Portainer

1. **Stacks → Add stack → Repository** and point at this repository, compose
   path `docker-compose.yml`.
2. If your Portainer setup does not read `.env` automatically, paste the
   variables from `.env` into the stack’s **Environment variables** editor
   (they are referenced by `${...}` in the compose file).
3. Ensure `litestream.yml` is present in the stack directory; it is mounted
   read-only.
4. Deploy. Portainer builds the `board` image from the Dockerfile and starts
   `board`, `minio`, the one-shot `minio-init`, and `litestream`.
5. Put a TLS reverse proxy in front of port `8080` (Caddy, Traefik, nginx).
   The session cookie is marked `Secure` automatically when the request is
   HTTPS or `X-Forwarded-Proto: https`.

If your Portainer cannot build images, build and push `moscovy:latest`
yourself, then replace `build:` with the published `image:`.

---

## Silo MinIO (S3) details

The stack runs [Silo](https://silo.pgsty.com/), the community-maintained
MinIO fork published as `pgsty/minio`. The server image is pinned with
`MINIO_IMAGE` (`RELEASE.2026-08-04T00-00-00Z` by default).

`minio` starts Silo with `server /data --console-address ":9001"` and reads
`MINIO_ROOT_USER` / `MINIO_ROOT_PASSWORD` from `.env`. The S3 API listens on
`9000` and the web console on `9001`; neither port is published.

A one-shot `minio-init` container runs Silo's bundled `mcli`:

```bash
mcli mb --ignore-existing local/board-uploads local/board-backups
```

It creates both buckets idempotently and exits; the board and Litestream wait
for it before starting. Nothing needs to be done manually.

Inspect it (the container carries the root credentials):

```bash
docker compose exec minio sh -c \
  'mcli alias set local http://127.0.0.1:9000 "$MINIO_ROOT_USER" "$MINIO_ROOT_PASSWORD" &&
   mcli ls local && mcli du local'
```

The S3 API (9000) and console (9001) are **not published**; the board and
Litestream reach Silo over the internal compose network. To open the console
from your machine, temporarily publish `127.0.0.1:9001:9001` or use
`docker compose exec`.

The board uses path-style S3 requests with the region from `S3_REGION`
(`us-east-1` by default) and a custom endpoint.

If you prefer not to use Silo, leave `S3_ENDPOINT` unset (or blank) and the
app stores uploads under `$BOARD_DATA_DIR/uploads` on the local volume. All
upload/download routes behave identically.

---

## Configuration

All settings are environment variables (see `.env.example`).

| Variable | Default | Purpose |
|---|---|---|
| `BOARD_ADDR` | `:8080` | Listen address |
| `BOARD_DB_PATH` | `./data/board.db` | SQLite file (WAL) |
| `BOARD_DATA_DIR` | `./data` | Local upload storage when S3 is not configured |
| `BOARD_PASSWORD_HASH` | — | bcrypt hash for web login (`board hash "pw"`) |
| `BOARD_API_TOKEN` | — | Bearer token for `/api/v1` |
| `S3_ENDPOINT` | — | Silo S3 endpoint, e.g. `http://minio:9000` |
| `S3_REGION` | `us-east-1` | S3 region |
| `S3_BUCKET` | `board-uploads` | Uploads bucket |
| `S3_ACCESS_KEY` / `S3_SECRET_KEY` | `MINIO_ROOT_*` | S3 key pair; compose maps the Silo root credentials |
| `MINIO_IMAGE` | `pgsty/minio:RELEASE.2026-08-04T00-00-00Z` | Silo server image |
| `MINIO_ROOT_USER` / `MINIO_ROOT_PASSWORD` | — | Silo root credentials used by the board, init and Litestream |
| `BOARD_MODE` | `pm` | `pm` or `ai`; `ai` enables all integration modules |
| `BOARD_PROJECT_KEY` | `ML` | Project that receives automatic job cards |
| `BOARD_PROJECT_NAME` | `Scribbles AI` | Display name of that project |
| `SCRIBBLES_API_URL` | `http://127.0.0.1:8181` | Scribbles API base URL |
| `SCRIBBLES_API_TOKEN` | blank | Dedicated service token (read + job actions) |
| `HOOK_LISTEN` | blank | Webhook listener address, e.g. `:8181` |
| `HOOK_SECRET` | blank | HMAC secret for `X-Scribbles-Signature` |
| `BOARD_LINK_MLFLOW` | blank | URL template for the MLflow button |
| `BOARD_LINK_GRAFANA` | blank | URL template for the Grafana dashboard |
| `BOARD_LINK_LOKI` | blank | URL template for the Loki log query |
| `BOARD_LINK_WORKERS` | blank | URL template for the worker page |
| `ALERT_WORKER_OFFLINE_MINUTES` | `10` | Silent-worker alert threshold |
| `ALERT_QUEUED_MINUTES` | `15` | Stuck-queued alert threshold |
| `GITHUB_TOKEN` | blank | Fine-grained, read-only repo metadata token |
| `BOARD_HUB_URL` | `http://192.168.1.121:9088/hub` | External “Mallard's Hub” sidebar link |
| `BOARD_SCRIBBLES_URL` | `http://192.168.1.121:8181/main` | External “Scribbles” sidebar link |
| `MAX_UPLOAD_MB` | `20` | Upload size limit |
| `NTFY_URL` / `NTFY_TOPIC` | blank | Optional due-date reminders |

Auth is enabled when `BOARD_PASSWORD_HASH` is set. If it is empty, the UI is
open and `/login` redirects to the dashboard — only use that for local
development. The JSON API is enabled only when `BOARD_API_TOKEN` is set.

### GitHub token

Create a **fine-grained personal access token** with read-only access to
repository metadata (and access to the repos you want to see). For the full
activity panel grant **Metadata: read**, **Contents: read** (recent commits),
**Issues: read** and **Pull requests: read**. Leave `GITHUB_TOKEN=` blank in
`.env` until then; the app still works, the project settings page explains that
the repo picker is disabled, and the board simply omits the GitHub panel. The
token is only read by the Go backend and is never sent to the browser.

Linking a repo and opening the project loads a snapshot of that repo. The
snapshot is cached in memory and SQLite for 10 minutes, so navigating between
the board and settings does not re-hit GitHub. Use the **Refresh** button in
the panel (or settings) to force a new fetch. If GitHub is unreachable, the last
cached snapshot is shown with the error attached; if only one part fails (for
example the commits call), the rest of the panel still renders.

---

## Scribbles AI mode

`BOARD_MODE=ai` turns the board into the AI job board. The board is a mirror:
Scribbles Cloud stays the source of truth for job state, MLflow for curves and
model versions. If the SQLite file is lost, job cards are recreated by
backfilling `GET /events`; only manual cards and docs need the backup.

### Job status to column

| Scribbles status | Column | Notes |
|---|---|---|
| `QUEUED` | Todo | Badge shows the accelerator |
| `SUBMITTING` | In Progress | Kubernetes path |
| `RUNNING` | In Progress | Worker, accelerator and attempt badges |
| `SUCCEEDED` | Done | Final metrics saved in `run_snapshots` |
| `FAILED` with `retry_scheduled` | In Progress | Badge: `retry scheduled` |
| `FAILED` terminal | **Needs attention** | Labeled `failed`; ntfy notification |
| `CANCELLED` | Done | Labeled `cancelled` |

Cards are keyed on `scribbles_job_id`, so applying the same event twice is
idempotent. The board never moves a job card against the scheduler: job cards are
excluded from drag and drop, Complete is rejected, and the move API returns
`409` for them; Cancel / Retry call the Scribbles API instead. The project (`ML`
by default) is created with a **Needs attention** column on first start.

### Webhook receiver on 8181

The webhook listener starts only when `BOARD_MODE=ai` and `HOOK_LISTEN` is set.
It is a separate HTTP server from the UI, so it can be firewalled to the
Scribbles API host. Never publish 8181 to the internet.

```
POST /hooks/scribbles
X-Scribbles-Event-Id: evt_000142
X-Scribbles-Signature: sha256=<hmac of raw body with HOOK_SECRET>
Content-Type: application/json
```

The board verifies the HMAC, answers `204` immediately and applies the event
asynchronously. Bad signatures get `401`. Duplicate `X-Scribbles-Event-Id`
values are ignored, and an event whose `seq` is not newer than the last applied
event for that job is ignored. A batch in `{"events":[...]}` form is also
accepted. The expected event payload is the one in the spec:

```json
{
  "id": "evt_000142",
  "seq": 142,
  "type": "job.running",
  "at": "2026-12-11T14:03:22Z",
  "job": {
    "id": 21, "type": "mnist_mlp", "status": "RUNNING",
    "attempt": 1, "worker_id": "mallard-server2",
    "accelerator": "cuda", "group_id": null, "title": "mnist 1650 test"
  }
}
```

Event types used: `job.created`, `job.running`, `job.metrics`, `job.succeeded`,
`job.failed`, `job.cancelled`, `worker.online`, `worker.offline`. `job.metrics`
can carry a `metrics` object; terminal events can also carry `duration_seconds`,
`hardware`, `git_commit`, `seed`, `mlflow_run_id` and `group_name`.

Send the matching environment to the Scribbles API:

| Side | Settings |
|---|---|
| Scribbles API | `BOARD_WEBHOOK_URL=http://<board-host>:8181/hooks/scribbles`, `BOARD_WEBHOOK_SECRET=<HOOK_SECRET>` |
| Board | `HOOK_LISTEN=:8181`, `HOOK_SECRET=<same secret>` |

### Catch-up cursor

On startup and every 60 seconds the board calls `GET {SCRIBBLES_API_URL}/events?after=<cursor>`
and applies anything the webhook missed. The cursor is the highest event `seq`
and is stored in the `sync_state` table, so a restart resumes where it stopped.
If the SQLite file is lost, an empty card table triggers a rebuild from
`GET /jobs` (the `GET /jobs?updated_after=` form is also supported by the
client); replayed rows do not send notifications. If the Scribbles API is
unreachable, the card data already on the board stays visible and the error is
recorded on the next successful sync.

### Views and actions

- **Board**: normal kanban plus the Needs attention column, job badges,
  scheduler-owned cards and one collapsed **group card** per sweep with its
  job cards as sub-tasks.
- **Runs** (`/runs`): job table with group, worker, status and sort controls,
  duration and the primary final metric.
- **Compare** (`/compare`): pick up to six runs, compare final metrics side by
  side plus a reproducibility block (job type, worker, hardware, duration,
  commit, seed).
- **Fleet** (`/fleet`): worker online status, job slots, free RAM/VRAM and last
  heartbeat, plus active and queued jobs.
- **Models** (`/models`): registered model versions with source job, MLflow
  link and artifact URI.
- **Item page**: a job panel with the scheduler fields and buttons for MLflow
  run, Grafana dashboard, Loki logs and the worker page, built from
  `BOARD_LINK_*` templates (`{job_id}`, `{run_id}`, `{worker_id}`,
  `{group_id}`). Empty templates hide the button. **Write-up** creates a doc
  pre-filled with the config, metrics, reproducibility fields and links.
- **Submit**: `/runs` has a submit-from-template form that posts the type, JSON
  config, tags and optional group to the Scribbles API; it can save the config
  back as a template. A job card can be **duplicated with edited config** from
  the item page.
- **Sweeps**: `/runs` expands a parameter-grid JSON object into one job per
  combination (capped at 50) under a single `sweep-*` group, which gets one
  board card with the child jobs collapsed under it.

All actions call the Scribbles API with `SCRIBBLES_API_TOKEN`. The board does
not keep job state it cannot re-derive.

### Notifications and metrics

ntfy messages are sent for terminal job failures and when every job in a group
has finished. Worker and queued-job alerts are threshold based: a worker is
reported after `ALERT_WORKER_OFFLINE_MINUTES` without a heartbeat (and an
automatic fleet card is created once per episode), and a `QUEUED` job after
`ALERT_QUEUED_MINUTES` when no compatible online worker exists. `/metrics` adds:

```
scribbles_sync_cursor
scribbles_sync_lag_seconds
scribbles_events_applied
scribbles_events_errors
scribbles_jobs_failed_total
```

Alert on sync lag through the existing Alertmanager.

### What is not implemented yet

The webhook listener and event cursor are implemented, but the Scribbles side
(events outbox, dispatcher, `GET /events`, the extra job columns) still has to
ship for live events. The board does not implement the checkpoint browser,
dataset registry, energy per run, worker benchmark history, calendar view or
the dead-letter view; the Spec marks those as later work. The "no compatible
worker" explanation is limited to what the worker heartbeat reports (online
workers and free VRAM).

---

## Local development

Go 1.26+ is recommended.

```bash
export BOARD_DB_PATH="$PWD/data/board.db"
export BOARD_DATA_DIR="$PWD/data"
export BOARD_PASSWORD_HASH="$(go run ./cmd/board hash moscovy)"
export BOARD_API_TOKEN=dev-token
go run ./cmd/board
```

Open http://127.0.0.1:8080. Without `S3_ENDPOINT`, uploads go to
`./data/uploads`. The database is created and migrations are applied on first
start.

Useful checks:

```bash
go build ./...
go vet ./...
go test ./...
```

---

## CLI (quick capture)

The same binary is the capture CLI. Point it at the server and use the API
token:

```bash
export BOARD_URL=http://127.0.0.1:8080
export BOARD_API_TOKEN=...

board add "fix nginx config"
board add --project BOARD --body "Screenshots attached" "Polish empty states"
board add --url https://board.example.com "From the road"
go run ./cmd/board add "works without building a binary too"
```

Flags may appear before or after the title. The result is printed as
`BOARD-42 the title`.

---

## JSON API

All routes require `Authorization: Bearer <BOARD_API_TOKEN>`.

| Method | Route |
|---|---|
| `GET/POST` | `/api/v1/projects` |
| `GET/PATCH` | `/api/v1/projects/{id}` |
| `PUT/DELETE` | `/api/v1/projects/{id}/repo` |
| `GET/POST` | `/api/v1/projects/{id}/items` |
| `GET/PATCH/DELETE` | `/api/v1/items/{id}` |
| `POST` | `/api/v1/items/{id}/move` |
| `GET/POST` | `/api/v1/docs` |
| `GET/PATCH/DELETE` | `/api/v1/docs/{id}` |
| `GET` | `/api/v1/github/repos` |
| `GET` | `/api/v1/github/repos/{owner}/{repo}` |
| `GET` | `/api/v1/projects/{id}/github` |
| `POST` | `/api/v1/capture` |
| `GET` | `/api/v1/export` |
| `GET` | `/api/v1/jobs` |
| `GET` | `/api/v1/runs` |
| `GET` | `/api/v1/workers` |
| `GET` | `/api/v1/models` |
| `GET` | `/api/v1/sync` |

Examples:

```bash
curl -X POST http://127.0.0.1:8080/api/v1/projects \
  -H "Authorization: Bearer $BOARD_API_TOKEN" -H 'Content-Type: application/json' \
  -d '{"key":"BOARD","name":"My board","description":"Everything"}'

curl -X POST http://127.0.0.1:8080/api/v1/projects/1/items \
  -H "Authorization: Bearer $BOARD_API_TOKEN" -H 'Content-Type: application/json' \
  -d '{"title":"Fix nginx config","body":"See [[Runbook]]","priority":3,"due_date":"2026-12-20"}'

curl -X POST http://127.0.0.1:8080/api/v1/capture \
  -H "Authorization: Bearer $BOARD_API_TOKEN" -H 'Content-Type: application/json' \
  -d '{"title":"From the CLI or a shortcut"}'
```

The GitHub activity endpoints return the same snapshot as the UI and accept
`?refresh=1` to bypass the 10 minute cache:

```bash
curl -H "Authorization: Bearer $BOARD_API_TOKEN" \
  "http://127.0.0.1:8080/api/v1/projects/1/github?refresh=1"

curl -H "Authorization: Bearer $BOARD_API_TOKEN" \
  "http://127.0.0.1:8080/api/v1/github/repos/acme/rocket"
```

Errors are JSON: `{"error":"..."}`.

---

## Markdown, links and images

- `[[Doc title]]` links to the first live doc with that title (case-insensitive).
  Unknown titles stay literal.
- `BOARD-42` and `INBOX-3` autolink to the item. References inside fenced code
  blocks, indented code and inline code spans are not linked.
- Every save rebuilds the source’s rows in `links`; items and docs show a
  “Linked from” panel.
- Paste or drag an image into the editor. The browser posts it to
  `/attachments` with the CSRF token, receives `{id,url,filename,markdown}` and
  inserts `![filename](/files/{id})` at the cursor.
- Allowed uploads: png, jpeg, gif, webp, svg, pdf. The real content type is
  sniffed and must match the extension. SVG and PDF are served as downloads
  with a sandbox CSP; other images are inline. Files are content-addressed by
  SHA-256, so re-uploading the same bytes deduplicates.
- Rendered markdown is sanitized with bluemonday; raw HTML in markdown is not
  trusted.

---

## Export and backups

### Markdown export

`GET /export` (web session) or `GET /api/v1/export` (bearer token) streams a zip:

```
items/BOARD-1-fix-nginx-config.md
items/INBOX-1-captured.md
docs/1-design.md
attachments/<id>-<filename>
```

Each `.md` file has YAML front matter (title, key, project, state, priority,
due date, labels, timestamps) followed by the markdown body.

### Litestream

The `litestream` container replicates `/data/board.db` to the `board-backups`
Silo bucket every 10 seconds, with 24 hour snapshots and 7 day retention.
Silo itself is the durable copy of uploads; replicate the `minio-data` volume
separately if you want a second storage location.

Restore (stop the writers first):

```bash
docker compose stop board litestream

# Move the current database aside (volume name is moscovy_board-data by default)
docker run --rm -v moscovy_board-data:/data alpine \
  sh -c 'mv /data/board.db /data/board.db.bak 2>/dev/null || true; rm -f /data/board.db-wal /data/board.db-shm'

docker compose run --rm --no-deps litestream restore \
  -config /etc/litestream.yml -o /data/board.db /data/board.db

docker compose start board litestream
```

---

## Security notes

- Single user; no accounts or permissions.
- Web auth: bcrypt password hash from env, signed session cookie
  (`HttpOnly`, `SameSite=Lax`, `Secure` on HTTPS), CSRF token required on every
  non-GET UI request (HTMX/forms send `X-CSRF-Token` / `csrf_token`).
- API auth: static bearer token compared in constant time.
- Markdown is sanitized; uploads are size/type checked and served with
  `X-Content-Type-Options: nosniff`; SVG/PDF downloads carry a sandbox CSP.
- Silo root credentials and `GITHUB_TOKEN` stay in the backend environment.
  The compose stack does not publish Silo’s ports.
- Run behind a TLS reverse proxy; do not expose port 8080 directly to the
  internet. In AI mode, keep port 8181 on the LAN and let only the Scribbles API
  host reach it.
- Webhook bodies are authenticated with an HMAC-SHA256 signature and compared in
  constant time; the secret never reaches the browser.
- Rotate the sample password, API token and Silo root credentials before
  production.

---

## Repository layout

```
cmd/board/            server entrypoint + `add` / `hash` CLI
internal/
  auth/               sessions, CSRF, bcrypt, bearer token
  config/             environment loading
  db/                 SQLite open (single writer + read pool), migrations
  fuzzy/              subsequence matcher
  github/             repo list + activity client, memory/SQLite caches
  markdown/           goldmark + bluemonday, wiki/item links, checklist counts
  storage/            Garage S3 + local-filesystem fallback
  scribbles/          Scribbles API client, HMAC verification, event mapping,
                      catch-up loop and job-card processor
  store/              all SQLite queries (items, docs, jobs, runs, workers)
  web/                routes, handlers, JSON API, export, themes, templates
    templates/        layout, partials, pages
    static/           app.css, app.js, embedded htmx + Sortable, icon,
                      muscovy.png and the bundled JetBrains Nerd Font files
migrations/           numbered .sql files, applied at startup (002_ai.sql adds
                      job links, groups, snapshots, models, workers, sync state;
                      003_ai_groups.sql adds group cards and job configs)
garage.toml           Garage single-node config
                      (compose also joins the external `monitoring` network for
                      Prometheus scraping; remove it when that stack is absent)
litestream.yml        SQLite → Garage replication
docker/garage-init.sh Garage backup-bucket bootstrap script
docker-compose.yml    board + garage + garage-init + litestream
Dockerfile            multi-stage static build + garage-init target
```

## Limitations / non-goals

Multi-user accounts, permissions, real-time collaboration, two-way GitHub sync,
custom fields and sprints are intentionally out of scope. Notifications are ntfy
only. The GitHub integration is read-only, and the board never writes job state
on its own: every change comes from a Scribbles event or an API action. The
checkpoint browser, dataset registry, energy monitoring and dead-letter view
described in "later" in the spec are not built yet.
