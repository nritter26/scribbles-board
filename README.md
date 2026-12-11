# Moscovy

A small, self-hosted, single-user project board — kanban tasks and markdown docs
side by side, images pasted into either, and projects optionally linked to a
GitHub repo. One Go binary, one SQLite file, one container.

Ships dark-first with the **Midnight** palette (`#0D0B1A`) and seven curated
white / black / red themes plus a fully editable custom theme. The whole UI is
set in **JetBrains Mono Nerd Font** (bundled, no external font CDN) and uses the
Muscovy mark from `muscovy.png` in the sidebar, login card, favicon and PWA
manifest.

```
Browser (HTMX + Sortable + a little vanilla JS)
   |
   v
Go binary ── SQLite (WAL) ── Litestream ── Garage bucket `board-backups`
   |
   ├── Garage S3 bucket `board-uploads` (images, pdf)
   ├── GitHub REST API (read-only, 10 min cache)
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
- **Images**: paste or drop into any editor; uploads go to Garage (or local
  disk when S3 is not configured), are content-addressed by SHA-256, and are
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
- **Litestream** continuous backup to a second Garage bucket.
- **Health** (`GET /healthz`), **Prometheus metrics** (`GET /metrics`), PWA
  manifest, responsive layout.
- **Single-user auth**: bcrypt password from env, signed `HttpOnly` session
  cookie, CSRF tokens, constant-time bearer token for the JSON API.
- Optional **ntfy** due-date reminders.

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
- a valid Garage access key / secret,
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
3. Ensure `garage.toml` and `litestream.yml` are present in the stack
   directory; they are mounted read-only.
4. Deploy. Portainer builds the `board` image from the Dockerfile and starts
   `board`, `garage`, the one-shot `garage-init`, and `litestream`.
5. Put a TLS reverse proxy in front of port `8080` (Caddy, Traefik, nginx).
   The session cookie is marked `Secure` automatically when the request is
   HTTPS or `X-Forwarded-Proto: https`.

If your Portainer cannot build images, build and push `moscovy:latest`
yourself, then replace `build:` with the published `image:`.

---

## Garage (S3) details

Garage v2.6 is started with `server --single-node --default-bucket`, which:

- configures a single-node layout automatically,
- creates the default access key from `S3_ACCESS_KEY` / `S3_SECRET_KEY`,
- creates the `board-uploads` bucket and grants the key access.

A one-shot `garage-init` container then creates `board-backups` and grants the
same key read/write/owner on it. Nothing needs to be done manually. The
upstream Garage image is distroless, so the init container is built from the
`garage-init` target in the Dockerfile: Alpine plus the exact same Garage CLI
binary.

Inspect it:

```bash
docker compose exec garage /garage -c /etc/garage.toml status
docker compose exec garage /garage -c /etc/garage.toml bucket list
docker compose exec garage /garage -c /etc/garage.toml key list
```

The S3 API (3900) and admin API (3903) are **not published**; the board and
Litestream reach Garage over the internal compose network. To use the admin API
from your machine, temporarily publish `127.0.0.1:3903:3903` or use
`docker compose exec`.

The board uses path-style S3 requests with the region from `S3_REGION`
(`garage` by default) and a custom endpoint.

If you prefer not to use Garage, leave `S3_ENDPOINT` unset (or blank) and the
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
| `S3_ENDPOINT` | — | Garage endpoint, e.g. `http://garage:3900` |
| `S3_REGION` | `garage` | S3 region |
| `S3_BUCKET` | `board-uploads` | Uploads bucket |
| `S3_ACCESS_KEY` / `S3_SECRET_KEY` | — | Garage key pair |
| `GITHUB_TOKEN` | blank | Fine-grained, read-only repo metadata token |
| `BOARD_HUB_URL` | `http://192.168.1.121:9088/hub` | External “Mallard's Hub” sidebar link |
| `BOARD_SCRIBBLES_URL` | `http://192.168.1.121:8181/main` | External “Scribbles” sidebar link |
| `MAX_UPLOAD_MB` | `20` | Upload size limit |
| `NTFY_URL` / `NTFY_TOPIC` | blank | Optional due-date reminders |
| `GARAGE_RPC_SECRET` | compose only | Garage RPC secret |
| `GARAGE_ADMIN_TOKEN` | compose only | Garage admin token |
| `GARAGE_METRICS_TOKEN` | compose only | Garage metrics token |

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
Garage bucket every 10 seconds, with 24 hour snapshots and 7 day retention.
Garage itself is the durable copy of uploads; replicate Garage separately if
you want a second location.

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
- Garage credentials and `GITHUB_TOKEN` stay in the backend environment. The
  compose stack does not publish Garage’s ports.
- Run behind a TLS reverse proxy; do not expose port 8080 directly to the
  internet.
- Rotate the sample password, API token and Garage secrets before production.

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
  store/              all SQLite queries
  web/                routes, handlers, JSON API, export, themes, templates
    templates/        layout, partials, pages
    static/           app.css, app.js, embedded htmx + Sortable, icon,
                      muscovy.png and the bundled JetBrains Nerd Font files
migrations/           numbered .sql files, applied at startup
garage.toml           Garage single-node config
litestream.yml        SQLite → Garage replication
docker/garage-init.sh Garage backup-bucket bootstrap script
docker-compose.yml    board + garage + garage-init + litestream
Dockerfile            multi-stage static build + garage-init target
```

## Limitations / non-goals

Multi-user accounts, permissions, real-time collaboration, two-way GitHub sync,
webhooks, custom fields and sprints are intentionally out of scope. Notifications
are limited to optional ntfy due-date reminders. The GitHub integration is
read-only.
