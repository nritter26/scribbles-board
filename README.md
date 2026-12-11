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
   ├── Scribbles API  ── GET /jobs + /workers, POST /jobs, cancel, metrics
   ├── :8181 webhook listener  ◀── optional external signed POST
   ├── MLflow, Loki, Prometheus and ntfy/Telegram integrations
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
- **AI mode (this deployment)**: the full Scribbles operations surface — job
  cards created by polling the real API, status-to-column mapping, a **Needs
  attention** column, job badges (type, accelerator, worker, attempt), Runs and
  Compare views, Fleet, Models, a **Cluster** dashboard, an **Operations**
  console that can fire every Scribbles API route, MLflow experiments with
  metrics/parameters/artifacts, a Loki log viewer, and cancel/retry/submit
  actions. Notifications are configured in-app: ntfy publish and subscribe plus
  an optional Telegram bot.
- **Customizable projects**: icon (emoji), accent color, banner image, links,
  rename/description, and drag-and-drop ordering on the dashboard.
- **Label editor**: rename, recolor and delete labels from settings.
- **Nightly-clean audit trail**: job cards are derived from the scheduler and
  never drift; manual cards stay editable.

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

### Optional training intelligence

The `intelligence` service is opt-in and separate from the board. It reads the
Scribbles API, MLflow, Prometheus and Loki over the Docker network, generates
the five report types, narrates them with llama-swap, and posts to Telegram.
It also serves a read-only training/worker dashboard on port `8090`.

```bash
docker compose --profile intelligence up -d --build
curl -fsS http://127.0.0.1:8090/healthz
open http://<host>:8090/dashboard
```

Its endpoints are `MLFLOW_URL=http://mlflow:5000`,
`PROMETHEUS_URL=http://prometheus:9090` and `LOKI_URL=http://loki:3100` by
default; PostgreSQL is internal and is not used by this service. See
[`scribbles-intelligence/README.md`](scribbles-intelligence/README.md).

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
| `SCRIBBLES_API_TOKEN` | blank | Dedicated service token; falls back to `WORKER_TOKEN` |
| `WORKER_TOKEN` | blank | Token the API uses for worker routes (fallback above) |
| `BOARD_PROMETHEUS_URL` | `http://192.168.1.121:9090` | Prometheus base URL for `/cluster` |
| `TELEGRAM_BOT_TOKEN` / `TELEGRAM_CHAT_ID` | blank | Defaults for the Telegram channel; the UI overrides them |
| `HOOK_LISTEN` | blank | Webhook listener address, e.g. `:8181` |
| `HOOK_SECRET` | blank | HMAC secret for `X-Scribbles-Signature` |
| `BOARD_LINK_MLFLOW` | blank | MLflow base URL (`http://host:5000`) or a UI template; the MLflow page reads the API from it |
| `BOARD_LINK_GRAFANA` | blank | URL template for the Grafana button |
| `BOARD_LINK_LOKI` | blank | Loki base URL (`http://host:3100`) or a query template; the Logs page uses it |
| `BOARD_LINK_WORKERS` | blank | URL template for the worker page |
| `ALERT_WORKER_OFFLINE_MINUTES` | `10` | Silent-worker alert threshold |
| `ALERT_QUEUED_MINUTES` | `15` | Stuck-queued alert threshold |
| `GITHUB_TOKEN` | blank | Fine-grained, read-only repo metadata token |
| `BOARD_HUB_URL` | `http://192.168.1.121:9088/hub` | External “Mallard's Hub” sidebar link |
| `BOARD_SCRIBBLES_URL` | `http://192.168.1.121:8181/main` | External “Scribbles” sidebar link |
| `MAX_UPLOAD_MB` | `20` | Upload size limit |
| `NTFY_URL` / `NTFY_TOPIC` | blank | First-run defaults for the in-app Notifications channel |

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
model versions. Every job card is keyed on `scribbles_job_id`, so applying the
same job twice is idempotent, and a lost SQLite file is rebuilt from the API.

The API contract this build targets is the one in the companion `scribs/`
folder (FastAPI jobs + workers routers). That folder is a reference copy: it is
ignored by git and Docker and is never compiled into the board.

### How jobs reach the board

Every 60 seconds the sync loop calls:

| Call | Purpose |
|---|---|
| `GET /jobs?limit=200` | Create/update job cards and their status |
| `GET /workers` | Refresh the Fleet view and worker alerts |
| `GET /jobs/{job_id}/metrics` | Attach metric history to running and finished jobs |

There is no `/events` outbox and no `/healthz` in the API. The sync cursor is
the highest job id seen and is stored in `sync_state`; an empty job table
triggers a full rebuild from `GET /jobs`. If the API is unreachable, the cards
already on the board stay visible and the error is shown on the Operations
page. The legacy signed webhook listener (`HOOK_LISTEN`) still exists for
external senders, but nothing in the Scribbles API posts to it.

Job responses use `job_id`, `job_status`, `config` (with the workload type in
`config.type`), `execution_target` (`worker` or `kubernetes`), `requirements`,
`error`, `mlflow_run_id` and the created/started/updated/finished timestamps.
The database also tracks attempt, worker and group, but the response model does
not expose them yet: the board keeps values it learned from a submission or a
webhook instead of clearing them, and leaves the badges empty otherwise. Workers use
`worker_id`, `platform`, `architecture`, `runtime`, `agent_version`,
`max_concurrent_jobs`, `available_memory_mb`, `capabilities`, `metadata`,
`status` and `last_seen_at`. Worker routes require `WORKER_TOKEN`;
`SCRIBBLES_API_TOKEN` falls back to it when no dedicated token is set.

### Job status to column

| Scribbles status | Column | Notes |
|---|---|---|
| `QUEUED` | Todo | Badge shows the accelerator |
| `SUBMITTING` | In Progress | Kubernetes path |
| `RUNNING` | In Progress | Worker, accelerator and attempt badges |
| `SUCCEEDED` | Done | Final metrics saved in `run_snapshots` |
| `FAILED` | **Needs attention** | Labeled `failed`; notification; Retry resubmits |
| `CANCELLED` | Done | Labeled `cancelled` |

The project (`ML` by default) is created with a **Needs attention** column on
first start. Job cards are scheduler-owned: drag and drop is disabled for them,
Complete is rejected and the move API returns `409`; Cancel and Retry call the
Scribbles API instead. Retry resubmits the stored `config` because the API has
no retry route.

### Operations console

`/operations` lists every route in the catalog with method, path, a summary
and a sample body. Firing a route opens an inline result with status, duration
and a pretty-printed JSON body. Path placeholders (`{job_id}`, `{worker_id}`)
get their own inputs. The catalog mirrors the API exactly:

| Group | Routes |
|---|---|
| Jobs | `GET /jobs`, `POST /jobs`, `GET /jobs/{job_id}`, `POST /jobs/{job_id}/cancel`, `GET /jobs/{job_id}/metrics` |
| Workers (`WORKER_TOKEN`) | `GET /workers`, `POST /workers/register`, `GET /workers/{worker_id}`, `POST /workers/{worker_id}/heartbeat`, `POST /workers/{worker_id}/claim`, `GET /workers/{worker_id}/jobs`, `GET /workers/{worker_id}/capacity`, `GET /workers/{worker_id}/jobs/{job_id}/status`, `POST /workers/{worker_id}/jobs/{job_id}/metrics`, `POST .../complete`, `POST .../fail` |
| Kubernetes | `GET /jobs?job_status=SUBMITTING`, `POST /jobs` with `execution_target: "kubernetes"`, `POST /jobs/{job_id}/cancel` |

The page also shows API reachability (a one-row `GET /jobs` probe), whether a
token is configured, the sync cursor and the worker/template counts. The
**Kubernetes controller** section explains the controller flow and submits a
Kubernetes-targeted job; it does not pretend to control a controller it cannot
reach.

### Submitting and sweeping

`/runs` submits the payload the API accepts:

```json
{
  "config": {"type": "mnist_mlp", "epochs": 2, "batch_size": 64,
             "learning_rate": 0.001, "hidden_size": 128},
  "requirements": {"platforms": ["linux"], "architectures": ["x86_64"],
                   "accelerator": "cpu", "min_memory_mb": 512, "min_vram_mb": 0},
  "execution_target": "worker"
}
```

The form exposes the workload type plus a JSON config, the requirement fields
above, and a target (`worker` or `kubernetes`). Templates store the same
payload. A sweep expands a parameter grid into one job per combination (capped
at 50) under a single `sweep-*` group and creates one collapsed group card. A
job card can be duplicated with an edited config from its item page.

### Views and actions

- **Board**: kanban plus the Needs attention column, job badges, scheduler-owned
  cards and one collapsed group card per sweep.
- **Runs** (`/runs`): job table with status, worker, duration, primary metric,
  filters and submit/sweep forms.
- **Compare** (`/compare`): up to six runs side by side, final metrics plus a
  reproducibility block (type, worker, hardware, duration, commit, seed).
- **Fleet** (`/fleet`): worker status, slots, free RAM/VRAM and last heartbeat,
  with active and queued jobs.
- **Models** (`/models`): registered model versions with source job, MLflow and
  artifact links.
- **Operations** (`/operations`): route catalog, API console and the Kubernetes
  controller section.
- **Cluster** (`/cluster`): Prometheus checks for the API, workers, MLflow,
  Loki, training activity and the board's own health; unreachable Prometheus
  shows `unknown` instead of failing the page.
- **MLflow** (`/mlflow`): recent runs with status, epochs, learning rate, train
  loss and validation accuracy; one run shows every metric, hyperparameter and
  downloadable artifact.
- **Logs** (`/logs`): LogQL against Loki with a time range. A job's **Loki
  logs** button opens this page filtered to that job id.
- **Item page**: scheduler fields, metric history, and buttons for MLflow,
  Grafana, Loki logs and the worker page, built from `BOARD_LINK_*` templates
  (`{job_id}`, `{run_id}`, `{worker_id}`, `{group_id}`). **Write-up** creates a
  doc pre-filled with config, metrics, reproducibility fields and links.

### Notifications

`/notifications` (labelled **Notifications** in the sidebar) configures both
channels inside the app; everything is stored in SQLite and nothing here has to
be set through env. Both channels default to **off**.

- **ntfy**: server URL, topic and event kinds. Publishing uses
  `POST {url}/{topic}`. **Subscribe** additionally polls
  `{url}/{topic}/json?poll=1&since=<timestamp>` every 30 seconds and stores
  incoming messages on the Notifications page, so the board can both send and
  receive. The server field starts with the hosted instance
  `http://192.168.1.121:8091/` and can point at any other ntfy.
- **Telegram bot**: paste a bot token and chat id, pick outcomes and enable it.
  The bot is a **training-report summarizer**, not a copy of the ntfy feed: when
  a job succeeds or fails it sends a report with the experiment, job, worker,
  duration, initial/final loss and accuracy, epochs, improvements, GPU/CPU/RAM
  peaks (when the worker reported them), a short analysis and a recommendation.
  Training completion is on by default; failures can be enabled too. Anything
  the API did not report is omitted rather than guessed. Tokens are masked in
  the UI and only cleared explicitly.
- ntfy keeps the short event alerts (failures, group completion, fleet,
  reminders); Telegram never receives those messages.

Send a test from the channel card before relying on it. Event kinds are
`job.succeeded`, `job.failed`, `job.group`, `worker.offline`, `job.queued` and
`reminder`.

### Customizing the board

- **Projects**: name, description, emoji icon, accent color, banner image and
  up to a handful of links (label + URL). Banners accept the same image
  uploads as the editor. Dashboard order is drag and drop and is stored per
  project.
- **Labels**: the settings label editor renames, recolors and deletes labels;
  items using a deleted label simply lose it.
- **Tasks, docs, states, themes**: everything that was editable in `pm` mode
  remains editable in `ai` mode. Job cards are the only deliberate exception.
- **Notifications and integrations**: ntfy/Telegram in `/notifications`,
  MLflow/Loki/Prometheus URLs through env (below) and in-app links.

### Metrics

`/metrics` exposes the board's own Prometheus counters on top of the cluster
checks:

```
scribbles_sync_cursor
scribbles_sync_lag_seconds
scribbles_events_applied
scribbles_events_errors
scribbles_jobs_failed_total
```

## Training Intelligence service

`scribbles-intelligence/` is a standalone Go module and container. It is the
LLM-assisted layer above the board's deterministic Telegram session report. It
never writes jobs, cancels work or touches PostgreSQL; it is safe to stop and
remove.

```
Scribbles API ─┐
MLflow ────────┤
Prometheus ────┼──> collectors → Go statistics → structured facts → llama-swap
Loki ──────────┘                                      │                  │
                                                      └──> Telegram <────┘
```

**Reports** (Telegram):

1. **Session summaries** — one run's experiment, worker, hardware, duration,
   loss/accuracy curve endpoints, epochs, stability, GPU/CPU/RAM peaks,
   artifacts and recommendation.
2. **Run comparisons** — completed groups/sweeps: differing hyperparameters,
   hardware, duration, final metrics and the best run; different datasets are
   never ranked.
3. **Improvement analysis** — newest group run versus the previous successful
   run of the same experiment, with accuracy points, loss percentage, effect
   size and an explicit verdict.
4. **Fleet summaries** — worker contribution, success rate, training time,
   utilisation estimate, free VRAM/RAM, GPU and cluster pressure.
5. **Daily/weekly reports** — platform-wide activity, experiments, top runs,
   worker participation and anomalies.

All numbers are computed in Go. The model receives only structured facts and
sanitized, untrusted logs; it writes 3–5 sentences. If llama-swap is down or
returns garbage, the deterministic analysis is sent instead. The first start
records existing jobs, so deploying it does not replay history. SQLite claims
prevent a restart from reposting the same report.

**Dashboard** (`:8090/dashboard`): latest MLflow loss/accuracy curves, recent
experiment runs and params, Scribbles worker capacity (slots, GPU, free
VRAM/RAM, heartbeat), Prometheus cluster CPU/memory/disk and recent jobs.
`/healthz` and `/metrics` are exposed too.

**Configuration** (compose profile passes these through):

| Variable | Default | Purpose |
|---|---|---|
| `MLFLOW_URL` | `http://mlflow:5000` | MLflow tracking server |
| `PROMETHEUS_URL` | `http://prometheus:9090` | Cluster metrics |
| `LOKI_URL` | `http://loki:3100` | Log tail context |
| `LLAMA_SWAP_URL` | `http://192.168.1.121:11435` | llama-swap endpoint |
| `LLM_MODEL` | `qwen2.5-0.5b` | Model id served by llama-swap |
| `LLM_ENABLED` | `1` | `0` = deterministic reports only |
| `TELEGRAM_BOT_TOKEN` / `TELEGRAM_CHAT_ID` | blank | Report delivery |
| `TELEGRAM_COMMANDS` | `0` | Optional `/status`, `/session`, `/compare`, `/fleet`, `/daily` |
| `INTELLIGENCE_DB_PATH` | `./data/intelligence.db` (container `/data`) | Dedupe state |
| `POLL_INTERVAL` | `60s` | Job detection |
| `FLEET_INTERVAL` | `6h` | Fleet cadence |
| `DAILY_AT` / `WEEKLY_AT` | `08:00` / `Mon 08:00` | Local report times |
| `TIMEZONE` | `UTC` | Report day boundary |
| `HTTP_ADDR` | `:8090` | Dashboard listener |

To avoid duplicate Telegram messages, give the service a separate report
chat/topic or turn off the board's Telegram report in **Settings →
Notifications**. The board's ntfy pub/sub feed is unchanged.

### What is not implemented yet

The Scribbles API has no checkpoint browser, dataset registry, energy per run,
worker benchmark history, calendar or dead-letter endpoint, so the board does
not invent them. The Kubernetes controller is observed through job status only
(`SUBMITTING` → `RUNNING`); it is not driven directly. ntfy subscriptions are
poll-based, not a streaming connection. Alerts about a missing compatible
worker are limited to what the worker heartbeat reports (online workers and
free VRAM).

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
| `GET/POST` | `/api/v1/labels` |
| `PATCH/DELETE` | `/api/v1/labels/{id}` |
| `POST` | `/api/v1/projects/reorder` |
| `PATCH` | `/api/v1/projects/{id}/branding` |
| `GET` | `/api/v1/operations/routes` |
| `POST` | `/api/v1/operations/request` |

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
scribbles-intelligence/  optional training intelligence service (separate Go module)
  cmd/intelligence/      service entrypoint
  internal/collector/    Scribbles, MLflow, Prometheus and Loki readers
  internal/analyzer/     deterministic session/comparison/trend/fleet statistics
  internal/reporter/     five structured reports + Telegram rendering
  internal/llm/          llama-swap narration with fallback and circuit breaker
  internal/telegram/     report delivery
  internal/scheduler/    job transitions and daily/weekly/fleet reports
  internal/dashboard/    training + worker dashboard
  internal/state/        SQLite report claims
internal/
  auth/               sessions, CSRF, bcrypt, bearer token
  config/             environment loading
  db/                 SQLite open (single writer + read pool), migrations
  fuzzy/              subsequence matcher
  github/             repo list + activity client, memory/SQLite caches
  markdown/           goldmark + bluemonday, wiki/item links, checklist counts
  storage/            Silo S3 + local-filesystem fallback
  scribbles/          Scribbles API client, route catalog, polling sync and
                      job-card processor
  mlflow/             tracking-server client (runs, metrics, params, artifacts)
  loki/               LogQL range-query client for the logs page
  prometheus/         instant-query client for the cluster page
  notify/             ntfy publish/subscribe and Telegram, stored settings
  store/              all SQLite queries (items, docs, jobs, runs, workers,
                      projects, notifications, settings)
  web/                routes, handlers, JSON API, export, themes, templates
    templates/        layout, partials, pages
    static/           app.css, app.js, embedded htmx + Sortable, icon,
                      muscovy.png and the bundled JetBrains Nerd Font files
migrations/           numbered .sql files, applied at startup (002_ai.sql adds
                      job links, groups, snapshots, models, workers, sync state;
                      003_ai_groups.sql adds group cards and job configs;
                      004_notifications.sql adds the message inbox;
                      005_project_branding.sql adds project presentation)
litestream.yml        SQLite → Silo replication
docker-compose.yml    board + minio + minio-init + litestream
Dockerfile            multi-stage static build
                      (compose also joins the external `monitoring` network for
                      Prometheus scraping; remove it when that stack is absent)
```

## Limitations / non-goals

Multi-user accounts, permissions, real-time collaboration, two-way GitHub sync,
custom fields and sprints are intentionally out of scope. Notifications are
ntfy and Telegram. The GitHub integration is read-only, and the board never
writes scheduler job state on its own: job cards change only from API polling
or an explicit API action. Checkpoints, datasets, energy monitoring and the
dead-letter view have no API to read from, so they are not built.
