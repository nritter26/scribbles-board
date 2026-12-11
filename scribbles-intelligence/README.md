# Scribbles Intelligence

A separate, opt-in Go service that reads the Scribbles stack, computes training
statistics, writes a structured report, narrates it with a local llama-swap
model, and delivers it to Telegram. It is read-only: it never creates, cancels
or retries jobs, and it does not touch PostgreSQL.

```
Scribbles API ─┐
MLflow ────────┤
Prometheus ────┼──> collectors ──> analyzer (Go) ──> reporter ──> llama-swap
Loki ──────────┘                                      │              │
                                                      └──> Telegram <┘
                                                         (facts + narration)
```

All numbers in a report are computed in Go. The model only writes the analysis
paragraph; if llama-swap is down, slow or returns unusable text, the
deterministic analysis is sent instead.

## Reports

1. **Session summary** — one finished run: experiment, job, worker, hardware,
   duration, loss/accuracy endpoints, epochs, stability, resource peaks,
   artifacts, analysis and recommendation.
2. **Run comparison** — a completed sweep/group: per-run outcomes, differing
   hyperparameters, hardware, best run. Runs with different datasets are not
   ranked.
3. **Improvement analysis** — the newest group run versus the previous
   successful run of the same experiment: accuracy points, loss percentage,
   effect size when history exists, and an explicit verdict
   (`improved` / `regressed` / `mixed` / `inconclusive`).
4. **Fleet summary** — every six hours: worker contribution, jobs per worker,
   success rate, training time, utilisation estimate, free VRAM/RAM, GPU, plus
   cluster CPU/memory/disk.
5. **Daily and weekly reports** — platform activity: job counts, outcomes,
   experiments, top runs, worker participation and anomalies.

The first start records existing jobs without replaying history. Report claims
are stored in SQLite before delivery, so a restart cannot repost a report.

## Dashboard

`http://<host>:8090/dashboard` is a read-only page with:

- loss and accuracy curves with a shared scale, axis labels and one line per
  logged key, plus up to four other scalar training metrics (learning rate,
  gradient norm, …); `?run=<mlflow-run-id>` charts a specific run,
- recent MLflow experiment runs with params, loss and accuracy, each linking to
  its own chart,
- per-worker CPU, memory, pod count and GPU allocation from the same Prometheus
  queries as the cluster dashboard, plus NVIDIA exporter utilisation, VRAM and
  temperature when the exporter is present,
- workers from Scribbles with slots, GPU, free VRAM/RAM and last heartbeat,
- cluster CPU, memory and disk pressure from Prometheus,
- recent jobs and their status.

`/healthz` returns JSON and `/metrics` exposes Prometheus counters. The
dashboard has no login of its own; bind it to the LAN and firewall port 8090
like the board, or put it behind the same reverse proxy.

## Configuration

| Variable | Default | Purpose |
|---|---|---|
| `SCRIBBLES_API_URL` | `http://192.168.1.121:8181` | Scheduler API |
| `SCRIBBLES_API_TOKEN` / `WORKER_TOKEN` | empty | API auth |
| `MLFLOW_URL` | `http://mlflow:5000` | Tracking server |
| `PROMETHEUS_URL` | `http://prometheus:9090` | Hardware metrics |
| `LOKI_URL` | `http://loki:3100` | Log tail context |
| `LLAMA_SWAP_URL` | `http://192.168.1.121:11435` | llama-swap base URL |
| `LLM_MODEL` | `qwen2.5-0.5b` | Model id served by llama-swap |
| `LLM_ENABLED` | `1` | `0` forces deterministic reports |
| `TELEGRAM_BOT_TOKEN` | empty | Bot token |
| `TELEGRAM_CHAT_ID` | empty | Reports chat/topic |
| `TELEGRAM_COMMANDS` | `0` | Enable `/status`, `/session`, `/compare`, `/fleet`, `/daily` |
| `INTELLIGENCE_DB_PATH` | `./data/intelligence.db` (container `/data`) | Dedupe state |
| `POLL_INTERVAL` | `60s` | Job detection interval |
| `DAILY_AT` | `08:00` | Local daily report time |
| `WEEKLY_AT` | `Mon 08:00` | Local weekly report time |
| `FLEET_INTERVAL` | `6h` | Fleet report cadence |
| `TIMEZONE` | `UTC` | Report day boundary |
| `HTTP_ADDR` | `:8090` | Dashboard/health listener |
| `REQUEST_TIMEOUT` | `15s` | Collector timeout |
| `LOG_TAIL_LINES` | `80` | Loki lines passed to the LLM |

Telegram is optional. Without `TELEGRAM_BOT_TOKEN` and `TELEGRAM_CHAT_ID` the
service still serves the dashboard and logs that delivery is skipped.

With `TELEGRAM_COMMANDS=1` the bot accepts commands only from
`TELEGRAM_CHAT_ID`:

```
/status              service, LLM and delivery state
/session 142         regenerate one run's summary
/compare 140 142     compare two runs
/fleet               current fleet summary
/daily               today's platform report
```

On-demand command replies are sent to the chat and are not claimed in the
report dedupe table; scheduled reports still cannot duplicate.

### Deduplication with the board

The board's Telegram channel sends its own deterministic session report. To
avoid two messages per run, either:

- point this service at a separate reports chat/topic, or
- disable the board's Telegram training report in Settings → Notifications.

The service does not change board settings.

## Run locally

```bash
cd scribbles-intelligence
MLFLOW_URL=http://mlflow:5000 \
PROMETHEUS_URL=http://prometheus:9090 \
LOKI_URL=http://loki:3100 \
TELEGRAM_BOT_TOKEN=... TELEGRAM_CHAT_ID=... \
go run ./cmd/intelligence
```

Without credentials the dashboard still runs at `http://localhost:8090`.

## Run with Docker Compose

The root compose file has an opt-in `intelligence` profile:

```bash
docker compose --profile intelligence up -d --build
```

It joins the private `monitoring` network so `mlflow`, `prometheus` and `loki`
resolve by name, and exposes only the dashboard on port 8090. State lives in
the `intelligence-data` volume. PostgreSQL is internal and is not used by this
service.

## Testing

```bash
gofmt -l .
go vet ./...
go test ./... -race
go build ./...
```

Coverage includes API decoding, MLflow/Prometheus/Loki handling, report
renderers for all five types, improvement verdicts, scheduler triggers and
deduplication, Telegram splitting/retry/commands, LLM fallback/circuit breaker
and the dashboard.
