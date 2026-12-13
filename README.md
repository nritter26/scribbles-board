# Scribbles Board

The operational interface for the Scribbles Cloud AI stack. Built on the same Go + HTMX codebase as [Moscovy](../muscovy), Scribbles Board runs with `BOARD_MODE=ai`, extending the personal project board into an experiment management and AI infrastructure operations platform.

It brings scheduler jobs, training runs, workers, models, cluster metrics, logs and experiment analysis into one interface.

Two modes share one codebase:

- **`BOARD_MODE=pm`** — personal project management: manually managed cards, documentation and GitHub repository activity.
- **`BOARD_MODE=ai`** — everything in `pm`, plus automatic job synchronization, Runs, Compare, Fleet, Models, Cluster, Operations, MLflow, Loki and training notifications.

This deployment uses `BOARD_MODE=ai`. The design follows `Scribbles Board spec for the AI platform version(1).md` in the parent folder.

Ships dark-first with the **Midnight** palette (`#0D0B1A`), seven curated white / black / red themes and a fully editable custom theme.

The interface uses **Söhne** where it is available and falls back to **Inter**, system sans-serif faces and the bundled **JetBrains Mono Nerd Font**. Söhne is a licensed Klim typeface and is not redistributed with the Board: install it locally or add licensed `soehne-*.woff2` files and the corresponding `@font-face` sources in `internal/web/static/app.css`. Code, keys and logs always use the bundled JetBrains Mono Nerd Font, without an external font CDN. The Muscovy mark is used in the sidebar, login card, favicon and PWA manifest.

## Architecture

```text
Browser
  HTMX + Sortable + vanilla JavaScript
       |
       v
Go Board
  |
  +── SQLite (WAL)
  |      |
  |      +── Litestream ── Silo bucket: board-backups
  |
  +── Silo S3 bucket: board-uploads
  |      Images, PDFs and attachments
  |
  +── GitHub REST API
  |      Read-only repository metadata
  |
  +── Scribbles API
  |      Jobs, workers, submissions, cancellation and metrics
  |
  +── Webhook listener (:8181)
  |      Optional external signed POST
  |
  +── MLflow
  |      Experiments, runs, metric histories and artifacts
  |
  +── Loki
  |      Training and infrastructure logs
  |
  +── Prometheus
  |      Cluster and service monitoring
  |
  +── ntfy / Telegram
  |      Operational notifications and training reports
  |
  +── Embedded templates and static assets


Optional Training Intelligence
  |
  +── Scribbles API
  +── MLflow
  +── Prometheus
  +── Loki
  +── llama-swap
  |
  +── Go statistics and analysis
  +── Structured reports
  +── Telegram delivery
  +── Read-only dashboard (:8090)
```

## Features

### Project management

- **Projects** with keys (`BOARD-42`), default Backlog / Todo / In Progress / Done states, descriptions, archive and restore.
- **Kanban board** per project with drag-and-drop ordering within and across columns.
- **List view** with state, label, priority and due-date filters.
- **Tasks** with Markdown bodies, priority, due dates, labels, parent/child tasks, comments, soft delete and restore.
- **Markdown checklists** (`- [ ]`) with progress indicators.
- **Docs** with nesting, project or global scope, pinning, revision history, wiki links and backlinks.
- **Wiki links** using `[[Doc title]]` and automatic item links using `BOARD-42`.
- **Image uploads** through Silo MinIO or local storage, content-addressed using SHA-256.
- **Ctrl+K command palette** with fuzzy search across projects, tasks and docs.
- **FTS5 trigram full-text search** with snippets and highlighting.
- **GitHub repository linking** with cached repository metadata and activity.
- **Inbox / quick capture** through the UI, JSON API and CLI.
- **Export** to Markdown archives with YAML front matter and attachments.

### GitHub integration

Read-only GitHub integration provides:

- Repository descriptions, stars, forks and open issue counts.
- Programming language and default branch.
- Last-push information.
- Ten most recent commits.
- Open issues and pull requests.
- Quick links to Code, Issues, Pull requests, Actions and Releases.

Repository data is cached in memory and SQLite for ten minutes. Individual API failures do not prevent other sections from rendering.

### AI operations

AI mode turns the board into an operational interface for Scribbles Cloud.

- Automatic job cards synchronized from the Scribbles API.
- Scheduler-owned job states and status-to-column mapping.
- Needs attention column for failed jobs.
- Job badges for workload, accelerator, worker and attempt.
- Runs table with submission and parameter sweep support.
- Compare view for experiment reproducibility.
- Fleet dashboard for worker capacity and availability.
- Models registry with promotion, rollback and archival.
- Versioned dataset registry with checksums, retention and job references.
- Saved job templates with queue priority and execution hints.
- Operations console for Scribbles API routes.
- Cluster dashboard powered by Prometheus with collapsible per-node gauges.
- GPU dashboard with capability profiles, live telemetry and one-hour history.
- Resource efficiency page for per-node utilisation and per-run throughput.
- Storage and network pages built from the Vector host metrics.
- Infrastructure power controls for the ESP32-C bridge with safeguards.
- Developer workspace with presets, configurations and a Jupyter link.
- MLflow experiment and run browser with metric-history charts and artifact browsing.
- Job-to-MLflow-run navigation.
- Loki log viewer with per-job filtering.
- Cancel, retry and submit actions.
- In-app ntfy publishing and subscriptions.
- Event-driven alerts for GPU temperature, node readiness, edge battery and artifact failures.
- Optional Telegram training reports.

### Customization

- Project icons, accent colors, banners and external links.
- Drag-and-drop project ordering.
- Label editing, recoloring and deletion.
- Seven built-in themes and a custom palette editor.
- External sidebar shortcuts for Mallard's Hub and Scribbles.

### Monitoring and reliability

- Prometheus metrics at `GET /metrics`.
- Health endpoint at `GET /healthz`.
- Litestream continuous SQLite replication.
- Silo object storage for attachments and database backups.
- Single-user authentication with bcrypt and signed sessions.
- CSRF protection and bearer-token JSON API authentication.
- Responsive layout and PWA support.

---

## Quick start (Docker Compose)

Requirements: Docker Engine with Compose v2.

```bash
cp .env.example .env
# Edit credentials and integration settings.

docker compose up -d --build
```

The current Compose deployment uses:

| Service | Container port | Host port |
|---|---:|---:|
| Board HTTP | 8080 | 8182 |
| Webhook listener | 8181 | 8183 |
| Silo S3 API | 9000 | Internal only |
| Silo console | 9001 | Internal only |
| Training Intelligence dashboard | 8090 | 8090 |

The Training Intelligence service is optional and must be started with the `intelligence` Compose profile.

The board uses SQLite. PostgreSQL is not involved in board persistence.

Check the deployment:

```bash
docker compose ps

curl -fsS http://127.0.0.1:8182/healthz

docker compose logs -f board
```

Open:

```text
http://<host>:8182
```

Change the sample credentials before exposing the application.

## Portainer deployment

The production deployment is designed to run as a Portainer stack.

1. Open **Stacks → Add stack → Repository**.
2. Point Portainer to the repository.
3. Set the Compose path to `docker-compose.yml`.
4. Configure environment variables.
5. Ensure `litestream.yml` is available at the configured host path.
6. Deploy the stack.

The board image is built from the Dockerfile.

The deployment includes:

- `board`
- `minio`
- `minio-init`
- `litestream`

The optional `intelligence` service is enabled through the `intelligence` Compose profile.

The board joins the application network and the external `monitoring` network.

The monitoring network provides access to Prometheus and Loki without publishing those services' internal ports specifically for the board.

Put a TLS reverse proxy in front of the Board's host port (`8182` in the current Compose configuration). Traefik, Caddy and nginx are suitable options.

---

## Storage architecture

### Silo MinIO

The deployment uses [Silo](https://silo.pgsty.com/), the community-maintained MinIO fork published as `pgsty/minio`.

Silo provides S3-compatible object storage for the board.

Two buckets are created automatically:

| Bucket | Purpose |
|---|---|
| `board-uploads` | Images, PDFs and attachments |
| `board-backups` | Litestream SQLite replication |

The `minio-init` container uses Silo's bundled `mcli` client to create both buckets idempotently.

The board and Litestream connect to Silo through the internal Docker network.

Neither the S3 API (`9000`) nor the console (`9001`) is published to the host by default.

The board uses path-style S3 requests and supports a configurable endpoint and region.

If S3 is not configured, uploads fall back to local storage under `$BOARD_DATA_DIR/uploads`.

### Litestream

Litestream continuously replicates the SQLite database to the `board-backups` bucket.

The deployment uses:

- SQLite WAL mode.
- Continuous replication.
- Ten-second replication intervals.
- Twenty-four-hour snapshots.
- Seven-day retention.

The Litestream configuration is mounted read-only into the container.

Silo provides durable object storage for attachments. The `minio-data` volume should also be backed up separately if an additional storage location is required.

---

## Monitoring and observability

Scribbles Board integrates with the existing Mallard Cloud monitoring stack.

### Prometheus

The board exposes its own metrics at:

```text
GET /metrics
```

It also queries Prometheus for cluster information.

The Cluster page displays:

- Collapsible per-node dashboards with CPU, RAM, filesystem, network and load bar gauges.
- Status lights per node: green available, yellow busy, red offline.
- Per-node GPU gauges for utilisation, VRAM, temperature and power.
- Scribbles API availability.
- Worker availability.
- MLflow availability.
- Loki availability.
- Training activity.
- Board health.
- Cluster resource metrics.

If Prometheus is unreachable, the dashboard displays `unknown` instead of failing.

### Loki

The board uses Loki for querying training and infrastructure logs.

The backend accesses Loki over the internal Docker network:

```env
LOKI_URL=http://loki:3100
```

The browser-facing Grafana Explore link is configured separately:

```env
BOARD_LINK_LOKI=http://192.168.1.121:3000/explore
```

These settings serve different purposes:

- `LOKI_URL` is used by the Go backend to execute LogQL queries.
- `BOARD_LINK_LOKI` is used for browser navigation to Grafana Explore.

The Logs page supports LogQL queries and time-range selection.

Individual job pages include a Loki logs shortcut that opens the Logs page filtered by job ID.

### Grafana

Grafana is accessed through configurable links.

```env
BOARD_LINK_GRAFANA=http://192.168.1.121:3000
```

The board does not replace Grafana. It provides an operational interface with direct access to the existing monitoring environment.

---

## Configuration

All settings are environment variables. See `.env.example`.

| Variable | Default | Purpose |
|---|---|---|
| `BOARD_ADDR` | `:8080` | HTTP listen address inside the container |
| `BOARD_DB_PATH` | `./data/board.db` | SQLite database |
| `BOARD_DATA_DIR` | `./data` | Local upload storage |
| `BOARD_PASSWORD_HASH` | — | bcrypt login password hash |
| `BOARD_API_TOKEN` | — | JSON API bearer token |
| `BOARD_MODE` | `pm` | `pm` or `ai` |
| `BOARD_PROJECT_KEY` | `ML` | Automatic job project |
| `BOARD_PROJECT_NAME` | `Scribbles AI` | Automatic project name |
| `S3_ENDPOINT` | — | Silo S3 endpoint |
| `S3_REGION` | `us-east-1` | S3 region |
| `S3_BUCKET` | `board-uploads` | Upload bucket |
| `S3_ACCESS_KEY` | `MINIO_ROOT_USER` | S3 access key |
| `S3_SECRET_KEY` | `MINIO_ROOT_PASSWORD` | S3 secret |
| `MINIO_IMAGE` | `pgsty/minio:RELEASE.2026-08-04T00-00-00Z` | Silo image |
| `MINIO_ROOT_USER` | — | Silo root user |
| `MINIO_ROOT_PASSWORD` | — | Silo root password |
| `SCRIBBLES_API_URL` | `http://127.0.0.1:8181` | Scribbles API |
| `SCRIBBLES_API_TOKEN` | blank | Dedicated API token |
| `WORKER_TOKEN` | blank | Worker API token fallback |
| `BOARD_PROMETHEUS_URL` | `http://192.168.1.121:9090` | Prometheus endpoint |
| `BOARD_POWER_URL` | blank | ESP32-C power bridge endpoint |
| `BOARD_POWER_TOKEN` | blank | Power bridge bearer token |
| `BOARD_POWER_NODES` | four mallard hosts | Hosts shown on the Power page |
| `BOARD_POWER_PROTECTED` | `mallardhub` | Hosts that cannot be powered off |
| `BOARD_JUPYTER_URL` | blank | External Jupyter link in Workspace |
| `LOKI_URL` | `http://loki:3100` | Loki backend endpoint |
| `BOARD_LINK_MLFLOW` | blank | MLflow browser link |
| `BOARD_LINK_GRAFANA` | blank | Grafana browser link |
| `BOARD_LINK_LOKI` | blank | Grafana Explore browser link |
| `BOARD_LINK_WORKERS` | blank | Worker page link |
| `BOARD_HUB_URL` | `http://192.168.1.121:9088/hub` | Mallard Hub shortcut |
| `BOARD_SCRIBBLES_URL` | `http://192.168.1.121:8181/main` | Scribbles shortcut |
| `HOOK_LISTEN` | `:8181` in Compose | Webhook listener inside the container |
| `HOOK_SECRET` | blank | Webhook HMAC secret |
| `GITHUB_TOKEN` | blank | Read-only GitHub token |
| `TELEGRAM_BOT_TOKEN` | blank | Telegram bot token |
| `TELEGRAM_CHAT_ID` | blank | Telegram destination |
| `NTFY_URL` | blank | ntfy server |
| `NTFY_TOPIC` | blank | ntfy topic |
| `MAX_UPLOAD_MB` | `20` | Upload size limit |
| `ALERT_WORKER_OFFLINE_MINUTES` | `10` | Offline worker threshold |
| `ALERT_QUEUED_MINUTES` | `15` | Stuck queued-job threshold |
| `BOARD_GPU_TEMP_ALERT_C` | `85` | GPU temperature alert threshold |
| `BOARD_BATTERY_ALERT_PERCENT` | `20` | Edge battery alert threshold |

### Internal and external URLs

When deploying through Docker Compose, distinguish between container-to-container communication and browser navigation.

For example:

| Service | Internal URL | Browser URL |
|---|---|---|
| Loki | `http://loki:3100` | Grafana Explore |
| Prometheus | `http://prometheus:9090` | Grafana |
| MLflow | Configured tracking endpoint | Configured MLflow UI |
| Silo | `http://minio:9000` | Not published by default |
| Scribbles | Configured API endpoint | Configured application URL |

Docker service names are resolved inside the Docker network. They are not automatically accessible from a user's browser.

---

## Scribbles AI mode

`BOARD_MODE=ai` turns the board into the AI job board.

The board is a mirror of Scribbles Cloud, not another scheduler.

Scribbles remains the source of truth for job state, while MLflow remains the source of truth for experiment tracking and model artifacts.

Every job card is keyed by `scribbles_job_id`, making synchronization idempotent. If the board's SQLite database is lost, its job cards can be rebuilt from the Scribbles API.

### Job synchronization

Every 60 seconds, the synchronization loop calls:

| API | Purpose |
|---|---|
| `GET /jobs?limit=200` | Synchronize job cards |
| `GET /workers` | Refresh Fleet |
| `GET /jobs/{job_id}/metrics` | Retrieve job metric history |

The highest job ID seen is stored in `sync_state`.

If the API becomes unreachable, existing cards remain visible and the error appears on the Operations page.

The signed webhook listener remains available for external senders, but the normal Scribbles synchronization path uses API polling.

### Job status mapping

| Scribbles status | Board column |
|---|---|
| `QUEUED` | Todo |
| `SUBMITTING` | In Progress |
| `RUNNING` | In Progress |
| `SUCCEEDED` | Done |
| `FAILED` | Needs attention |
| `CANCELLED` | Done |

Scheduler-owned job cards cannot be manually moved or completed.

Cancel and Retry actions call the Scribbles API.

Retry resubmits the stored job configuration because the API does not expose a dedicated retry endpoint.

### Main AI views

| View | Purpose |
|---|---|
| Board | Kanban with automatic job cards and status badges |
| Runs | Training history, submission and parameter sweeps |
| Compare | Side-by-side experiment comparison |
| Fleet | Worker capacity, hardware, allocations and heartbeat information |
| Datasets | Versioned dataset registry with checksums and retention |
| Models | Registered model versions, lifecycle status and artifacts |
| Templates | Saved job configurations with priority and execution hints |
| Workspace | Projects, inspectable configs, presets and the Jupyter link |
| Operations | API route catalog and execution console |
| Cluster | Prometheus-backed infrastructure dashboard with per-node gauges |
| GPUs | Per-card utilisation, VRAM, temperature, power, history and capability profiles |
| Storage | Filesystem pressure, disk throughput and the artifact backend |
| Network | Per-host throughput and error rates |
| Power | ESP32-C host power controls with an audit log |
| Efficiency | Per-node utilisation and per-run throughput and resource efficiency |
| MLflow | Experiments, runs, hyperparameters, metric histories, charts and artifacts |
| Logs | Loki LogQL interface |

### Runs and sweeps

The Runs page supports direct job submission.

Example:

```json
{
  "config": {
    "type": "mnist_mlp",
    "epochs": 2,
    "batch_size": 64,
    "learning_rate": 0.001,
    "hidden_size": 128
  },
  "requirements": {
    "platforms": ["linux"],
    "architectures": ["x86_64"],
    "accelerator": "cpu",
    "min_memory_mb": 512,
    "min_vram_mb": 0
  },
  "execution_target": "worker"
}
```

The submission interface supports:

- Workload configuration.
- Platform and architecture requirements.
- Accelerator requirements.
- Minimum RAM and VRAM.
- Worker or Kubernetes execution targets.
- Board-side queue priority (the Scribbles API has no priority field).
- Saving the configuration as a reusable template.

Parameter sweeps expand a parameter grid into individual jobs, capped at 50 combinations, under a shared group.

### Compare

Compare supports up to six runs side by side.

The reproducibility information includes:

- Workload type.
- Worker.
- Hardware.
- Duration.
- Commit.
- Seed.
- Final metrics.

### Fleet

Fleet displays:

- Worker status.
- Available execution slots.
- Free RAM and VRAM.
- Hardware information.
- Last heartbeat.
- Active jobs.
- Queued jobs.

### Job templates

The Templates page stores reusable configurations: workload type, config JSON,
execution path, scheduling requirements and a Board-side queue priority. A saved
template can be run directly, and the same fields can be saved from the Runs
submit form. Priority is recorded on the job card and orders the Runs table; the
Scribbles API itself does not accept a priority field.

### Power management

The Power page talks to the ESP32-C bridge over HTTP and never touches GPIO
directly. Configure it with `BOARD_POWER_URL` and, when the bridge authenticates,
`BOARD_POWER_TOKEN`:

```http
GET  {BOARD_POWER_URL}/status
POST {BOARD_POWER_URL}/nodes/{name}/{on|off|restart}
```

`BOARD_POWER_NODES` lists the hosts shown on the page. Power-off and restart
require an explicit confirmation, active jobs on the node produce a warning that
must be forced, and `BOARD_POWER_PROTECTED` hosts (the control plane by default)
can never be switched off from the Board. Every attempt, successful or refused,
is written to the operation log.

### Storage and network

Storage combines filesystem pressure and disk throughput per host with the
artifact backend and registry counts. Network shows receive/transmit rates and
error counters. Both read the Vector host metrics used by the cluster dashboard.

### Workspace

The Workspace page collects project links, recent job configurations, model
artifacts, preset benchmarks and the external Jupyter environment configured
through `BOARD_JUPYTER_URL`. It deliberately links to Jupyter instead of
embedding another IDE.

### Models

The Models page displays registered model versions, their source jobs, MLflow
links and artifact links. Each version has a lifecycle status: promote one
version per model to production (which archives the previous production version,
so promoting an older version is the rollback path), or archive it without
deleting its provenance.

### MLflow

The MLflow page provides an integrated interface for experiment tracking.

The board reads from the MLflow Tracking REST API. MLflow remains the source of truth for experiment runs, metrics, parameters and artifacts.

Features include:

- Experiment discovery and selection.
- Automatic selection of the active `Scribbles` experiment when available.
- Recent runs table.
- Run status and lifecycle information.
- Run ID and experiment details.
- Start and end timestamps.
- Artifact URI.
- Hyperparameters and tags.
- Latest recorded metric values and steps.
- Metric-history retrieval by run and metric key.
- Training history charts rendered as SVG, with per-point hover tooltips.
- Multi-run comparison by overlaying up to three runs on one chart.
- Model artifact browsing and download links.
- Direct links to the corresponding MLflow UI run.

#### Training history charts

The run detail page renders metric history as server-generated SVG.

No external JavaScript charting library is required.

Two chart groups are supported:

| Chart | Metrics |
|---|---|
| Loss | `loss`, `loss_test` |
| Accuracy | `accuracy`, `accuracy_test` |

Metric values are retrieved from MLflow's metric-history API and plotted against their training steps.

Each plotted point carries a tooltip with the metric name, step and formatted value, implemented with the SVG `<title>` element so the charts stay dependency-free. Markers are omitted above 120 points per series, and tooltips with them, to keep dense histories readable.

#### Comparing runs

The run detail page can overlay other runs on the same charts for side-by-side comparison, using the `overlay` query parameter:

```text
/mlflow?run=<base_run_id>&overlay=<run_id>,<run_id>
```

Up to three comparison runs are accepted; duplicate IDs and the base run are ignored. Each run gets its own series in the legend, with base-run series using plain metric names and comparison series prefixed by their run label. The two chart groups above are rendered in both the single-run and comparison views.

#### Job-to-run navigation

Scribbles job records contain the associated MLflow run ID.

The board supports opening a run through either:

```text
/mlflow?run=<run_id>
```

or:

```text
/mlflow?job=<job_id>
```

When a job ID is supplied, the board resolves its associated MLflow run ID and opens the corresponding run detail page.

The run detail page also provides a link to open that run directly in the MLflow interface.

### Operations

The Operations console provides access to the Scribbles API route catalog.

It displays:

- HTTP method and endpoint.
- Route descriptions.
- Sample request bodies.
- Path parameter inputs.
- Request duration.
- HTTP response status.
- Formatted JSON responses.

The Kubernetes controller section documents the controller flow and allows Kubernetes-targeted job submission. It observes controller progress through job status rather than controlling the controller directly.

---

## Notifications

Notifications are configured inside the board.

Both channels are disabled by default.

### ntfy

ntfy handles short operational notifications:

- Job failures.
- Group completion.
- Worker offline alerts.
- Queued-job alerts.
- GPU temperature over threshold.
- Kubernetes node NotReady.
- Edge battery below threshold.
- Artifact upload failures.
- Due-date reminders.

The board supports both publishing and subscribing.

Publishing uses:

```text
POST {url}/{topic}
```

Subscription uses:

```text
GET {url}/{topic}/json?poll=1&since=<timestamp>
```

The board polls for incoming messages every 30 seconds and stores them in its Notifications page.

The default hosted ntfy instance is:

```text
http://192.168.1.121:8091/
```

This can be changed to another ntfy server.

### Telegram

Telegram is used as a training-report summarizer, not as a duplicate of the ntfy notification feed.

When a training job succeeds or fails, the board can generate a report containing:

- Experiment and job information.
- Worker and hardware.
- Training duration.
- Initial and final loss.
- Accuracy.
- Epochs.
- Improvements.
- GPU, CPU and RAM peaks when available.
- Short analysis and recommendation.

Training completion notifications are enabled by default. Failure notifications can also be enabled.

Information not reported by the API is omitted rather than guessed.

Tokens are masked in the UI and only cleared explicitly.

**The distinction is intentional:**

- ntfy = operational alerts.
- Telegram = training summaries and experiment results.

---

## Training Intelligence service

`scribbles-intelligence/` is a standalone Go module and container.

It provides an additional analysis layer above the board's deterministic Telegram training reports.

It is read-only. It does not create jobs, cancel work, retry jobs or connect directly to PostgreSQL.

### Architecture

```text
Scribbles API ─┐
MLflow ────────┤
Prometheus ────┼──> Collectors
Loki ──────────┘        |
                        v
                 Go Statistics
                        |
                        v
                Structured Facts
                        |
                        v
                    llama-swap
                        |
                        v
                    Telegram
```

All numerical analysis is computed in Go.

The LLM receives structured facts and sanitized, untrusted logs. Its role is to narrate the results in a short explanation, not calculate the metrics.

If llama-swap is unavailable or produces an unusable response, the service falls back to deterministic analysis.

### Reports

Five report types are supported:

1. **Session summaries** — experiment information, worker, hardware, duration, loss and accuracy curves, resource peaks, artifacts and recommendations.
2. **Run comparisons** — completed groups and sweeps, differing parameters, hardware, duration and final metrics.
3. **Improvement analysis** — newest group run versus the previous successful run of the same experiment.
4. **Fleet summaries** — worker contribution, success rate, training time, utilization estimates, free VRAM/RAM and cluster pressure.
5. **Daily and weekly reports** — platform-wide activity, experiments, top runs, worker participation and anomalies.

Different datasets are never ranked against each other.

SQLite report claims prevent duplicate Telegram messages after restarts.

The first start records existing jobs to avoid replaying historical reports.

### Intelligence dashboard

The optional dashboard listens on port `8090`.

```text
/dashboard
```

It displays:

- Latest MLflow loss and accuracy curves.
- Recent experiment runs and parameters.
- Scribbles worker capacity.
- Available slots.
- GPU information.
- Free VRAM and RAM.
- Worker heartbeats.
- Prometheus cluster CPU, memory and disk metrics.
- Recent jobs.

Health and metrics endpoints are also exposed.

### Deployment

The service is optional and can be started using the Compose profile:

```bash
docker compose --profile intelligence up -d --build
```

Check health:

```bash
curl -fsS http://127.0.0.1:8090/healthz
```

Open:

```text
http://<host>:8090/dashboard
```

### Configuration

| Variable | Default | Purpose |
|---|---|---|
| `MLFLOW_URL` | `http://mlflow:5000` | MLflow tracking server |
| `PROMETHEUS_URL` | `http://prometheus:9090` | Prometheus |
| `LOKI_URL` | `http://loki:3100` | Loki |
| `LLAMA_SWAP_URL` | `http://192.168.1.121:11435` | Local LLM endpoint |
| `LLM_MODEL` | `qwen2.5-0.5b` | Model ID |
| `LLM_ENABLED` | `1` | Enable or disable LLM narration |
| `TELEGRAM_BOT_TOKEN` | blank | Telegram bot |
| `TELEGRAM_CHAT_ID` | blank | Report destination |
| `TELEGRAM_COMMANDS` | `0` | Optional Telegram commands |
| `INTELLIGENCE_DB_PATH` | `./data/intelligence.db` | Report deduplication database |
| `POLL_INTERVAL` | `60s` | Job detection interval |
| `FLEET_INTERVAL` | `6h` | Fleet report interval |
| `DAILY_AT` | `08:00` | Daily report |
| `WEEKLY_AT` | `Mon 08:00` | Weekly report |
| `TIMEZONE` | `UTC` | Report timezone |
| `HTTP_ADDR` | `:8090` | Dashboard listener |

The Intelligence service accesses Loki and other infrastructure services over the internal Docker network.

To avoid duplicate Telegram reports, use a separate report destination or disable the board's Telegram reporting in Settings → Notifications.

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

Open:

```text
http://127.0.0.1:8080
```

Without `S3_ENDPOINT`, uploads are stored locally.

Useful checks:

```bash
go build ./...
go vet ./...
go test ./...
```

---

## CLI

The same binary supports quick capture.

```bash
export BOARD_URL=http://127.0.0.1:8080
export BOARD_API_TOKEN=...

board add "fix nginx config"

board add --project BOARD \
  --body "Screenshots attached" \
  "Polish empty states"

board add --url https://board.example.com \
  "From the road"

go run ./cmd/board add "Quick capture without building"
```

The result is printed as:

```text
BOARD-42 the title
```

---

## JSON API

All routes require:

```http
Authorization: Bearer <BOARD_API_TOKEN>
```

| Method | Route |
|---|---|
| GET/POST | `/api/v1/projects` |
| GET/PATCH | `/api/v1/projects/{id}` |
| PUT/DELETE | `/api/v1/projects/{id}/repo` |
| GET/POST | `/api/v1/projects/{id}/items` |
| GET/PATCH/DELETE | `/api/v1/items/{id}` |
| POST | `/api/v1/items/{id}/move` |
| GET/POST | `/api/v1/docs` |
| GET/PATCH/DELETE | `/api/v1/docs/{id}` |
| GET | `/api/v1/github/repos` |
| GET | `/api/v1/github/repos/{owner}/{repo}` |
| GET | `/api/v1/projects/{id}/github` |
| POST | `/api/v1/capture` |
| GET | `/api/v1/export` |
| GET | `/api/v1/jobs` |
| GET | `/api/v1/runs` |
| GET | `/api/v1/workers` |
| GET | `/api/v1/models` |
| GET | `/api/v1/sync` |
| GET/POST | `/api/v1/labels` |
| PATCH/DELETE | `/api/v1/labels/{id}` |
| POST | `/api/v1/projects/reorder` |
| PATCH | `/api/v1/projects/{id}/branding` |
| GET | `/api/v1/operations/routes` |
| POST | `/api/v1/operations/request` |

---

## Export and backups

### Markdown export

The export endpoint streams a ZIP archive containing Markdown documents and attachments.

```text
GET /export
```

For API access:

```text
GET /api/v1/export
```

The archive contains:

```text
items/BOARD-1-fix-nginx-config.md
items/INBOX-1-captured.md
docs/1-design.md
attachments/<id>-<filename>
```

Each Markdown file includes YAML front matter with its metadata.

### Database recovery

Stop the writers before restoring:

```bash
docker compose stop board litestream
```

Restore using Litestream:

```bash
docker compose run --rm --no-deps litestream restore \
  -config /etc/litestream.yml \
  -o /data/board.db \
  /data/board.db
```

Restart:

```bash
docker compose start board litestream
```

The exact Docker volume name depends on the Compose project name.

---

## Security

- Single-user authentication.
- Bcrypt password hashing.
- Signed HTTP-only session cookies.
- SameSite=Lax cookie policy.
- Secure cookies on HTTPS.
- CSRF protection on non-GET UI requests.
- Constant-time bearer-token comparison.
- Markdown sanitization through bluemonday.
- Upload size and content-type validation.
- SHA-256 content-addressed storage.
- SVG and PDF downloads served with sandbox CSP.
- Silo credentials remain in the backend environment.
- GitHub tokens are never sent to the browser.
- Webhook signatures use HMAC-SHA256.
- Silo ports are not published by default.

Run behind a TLS reverse proxy.

Do not expose the Board directly to the public internet.

In AI mode, restrict the webhook listener to trusted network sources.

Rotate all sample credentials before production.

---

## Performance

The board keeps page rendering local and isolates every external system behind a client with its own timeout, so a slow integration degrades one view instead of the whole app.

- **MLflow pages load their data concurrently.** The independent requests for a run's metric histories, its artifacts and each comparison run are issued together, and the experiment lookup overlaps the run fetch. A run page costs two round trips to the tracking server instead of one per metric, and an overlay costs one more per set of comparison runs.
- **Static assets are cacheable.** Fonts and images are served with a one-day `Cache-Control`, CSS and JS with five minutes. Filenames are not content-hashed, so the short lifetime for code means a deploy is picked up promptly while repeated navigation still reuses the files.
- **The brand mark is shipped at display size** (128 px rather than 1254 px) because it renders at 54 px in the sidebar.
- **Repository metadata** is cached in memory and SQLite for ten minutes.

Charts are generated on the server as plain SVG with no charting library, and point markers are dropped above 120 points per series to keep large histories cheap to render.

Known limits: the bundled JetBrains Mono fonts are full TTFs of roughly 2.4 MB each and text responses are not compressed, so first-load page weight is dominated by fonts unless a reverse proxy in front of the board enables gzip or brotli.

---

## Repository layout

```text
cmd/board/
    Server entrypoint and add/hash CLI

internal/
    auth/               Sessions, CSRF, bcrypt and bearer tokens
    config/             Environment configuration
    db/                 SQLite initialization and migrations
    fuzzy/              Subsequence matcher
    github/              GitHub API client and caching
    markdown/            Markdown rendering and linking
    storage/             Silo S3 and local storage
    scribbles/            Scribbles API client and synchronization
    mlflow/               MLflow tracking client
    loki/                 Loki LogQL client
    prometheus/           Prometheus query client
    notify/               ntfy and Telegram integrations
    store/                SQLite queries
    web/                  HTTP handlers and application UI

scribbles-intelligence/
    cmd/intelligence/
    internal/
        collector/        Infrastructure data collection
        analyzer/         Deterministic statistics
        reporter/         Structured reports
        llm/              llama-swap narration
        telegram/         Report delivery
        scheduler/        Reporting schedules
        dashboard/        Training dashboard
        state/            SQLite report claims

migrations/
    Numbered SQLite migrations

litestream.yml
docker-compose.yml
Dockerfile
```

---

## Limitations and non-goals

The project deliberately avoids implementing features without reliable source data or API support.

Currently not implemented:

- Multi-user accounts and permissions.
- Real-time collaborative editing.
- Two-way GitHub synchronization.
- Custom fields and sprints.
- Checkpoint browser.
- Dataset registry.
- Energy consumption per training run.
- Worker benchmark history.
- Calendar integration.
- Dead-letter queue interface.

The Kubernetes controller is observed through job status rather than driven directly by the board.

ntfy subscriptions use polling rather than a persistent streaming connection.

The board does not independently modify scheduler-owned job state. Job updates come from Scribbles synchronization or explicit API actions.

---

## License

Released under the [Apache License 2.0](LICENSE).

You may use, modify and distribute the board, including commercially, provided you keep the copyright and license notices and state any changes you make. The license also grants a patent license from contributors and includes the standard warranty and liability disclaimers.

Söhne is a licensed Klim typeface and is not covered by this license; the board neither redistributes nor requires it.

**Scribbles Board — Part of Scribble Cloud.**

An operational interface for managing experiments, observing workers and understanding the infrastructure behind AI training.
