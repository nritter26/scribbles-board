# Garage to Silo MinIO Migration Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Replace Garage with `pgsty/minio` (Silo) everywhere: runtime, bucket bootstrap, configuration, code labels, and documentation, delivered as 20 atomic commits.

**Architecture:** Silo runs as a single-node MinIO-compatible service on the internal compose network. A one-shot `minio-init` container uses Silo's bundled `mcli` to create `board-uploads` and `board-backups`. The board and Litestream keep using the generic S3 interface with path-style requests.

**Tech Stack:** Go 1.26, AWS SDK for Go v2, Docker Compose v2, pgsty/minio (Silo), Litestream 0.3, SQLite.

**Spec:** `docs/superpowers/specs/2026-12-11-garage-to-silo-minio-design.md`

## Global Constraints

- Image pin: `pgsty/minio:RELEASE.2026-08-04T00-00-00Z`, overridable with `MINIO_IMAGE`.
- Endpoint: `http://minio:9000`; region: `us-east-1`; path-style: true.
- Buckets: `board-uploads` (app) and `board-backups` (Litestream).
- Root credentials: `MINIO_ROOT_USER` / `MINIO_ROOT_PASSWORD`, at least 3 / 8 characters.
- Never publish ports `9000` or `9001`.
- Keep the local-filesystem fallback when `S3_ENDPOINT` is empty.
- Exactly 20 commits, one per task below.

## Review Focus

- An `.env` with only `MINIO_ROOT_USER` / `MINIO_ROOT_PASSWORD` must still configure the board and Litestream through compose mapping.
- Running the Go binary directly with `MINIO_ROOT_USER` / `MINIO_ROOT_PASSWORD` and `S3_ENDPOINT` must use Silo without requiring `S3_ACCESS_KEY`.
- A restart must not fail because initialize tries to create existing buckets (`--ignore-existing`).
- Litestream must not inherit Garage-only signing workarounds.
- No tracked file or code path may still reference Garage after the final commit.

---

### Task 1: Design document

**Files:**
- Create: `docs/superpowers/specs/2026-12-11-garage-to-silo-minio-design.md`

- [x] **Step 1: Write the design doc** with intent, goals, non-goals, constraints, approaches, and decisions.
- [x] **Step 2: Verify it names the chosen image, endpoint, region, buckets, and root-credential model.**
- [x] **Step 3: Commit**

```bash
git add docs/superpowers/specs/2026-12-11-garage-to-silo-minio-design.md
git commit -m "docs: design the Garage to Silo MinIO migration"
```

### Task 2: Implementation plan

**Files:**
- Create: `docs/superpowers/plans/2026-12-11-garage-to-silo-minio.md`

- [x] **Step 1: Write the commit-by-commit plan.**
- [x] **Step 2: Self-review against the design doc.**
- [x] **Step 3: Commit**

```bash
git add docs/superpowers/plans/2026-12-11-garage-to-silo-minio.md
git commit -m "docs: plan the Garage to Silo MinIO migration"
```

### Task 3: Default S3 region

**Files:**
- Modify: `internal/config/config.go`

- [ ] **Step 1: Change the region default** from `garage` to `us-east-1`.
- [ ] **Step 2: Run `go test ./internal/config`.** Expected: PASS.
- [ ] **Step 3: Commit**

```bash
git add internal/config/config.go
git commit -m "feat(config): default S3 region to us-east-1"
```

### Task 4: Silo credential fallback

**Files:**
- Modify: `internal/config/config.go`

- [ ] **Step 1: Read `S3_ACCESS_KEY` / `S3_SECRET_KEY` first and fall back to `MINIO_ROOT_USER` / `MINIO_ROOT_PASSWORD`.**
- [ ] **Step 2: Run `go test ./internal/config`.** Expected: PASS.
- [ ] **Step 3: Commit**

```bash
git add internal/config/config.go
git commit -m "feat(config): accept Silo root credentials as S3 credentials"
```

### Task 5: Configuration tests

**Files:**
- Modify: `internal/config/config_test.go`

- [ ] **Step 1: Add a test asserting the `us-east-1` and `board-uploads` defaults.**
- [ ] **Step 2: Add a test asserting the MinIO fallback and that `S3_*` wins when both are set.**
- [ ] **Step 3: Run `go test ./internal/config`.** Expected: PASS.
- [ ] **Step 4: Commit**

```bash
git add internal/config/config_test.go
git commit -m "test(config): cover Silo S3 defaults and credential fallback"
```

### Task 6: Storage backend kind

**Files:**
- Modify: `internal/storage/storage.go`

- [ ] **Step 1: Rename `Kind()` from `garage-s3` to `silo-s3`.**
- [ ] **Step 2: Run `go test ./...`.** Expected: PASS.
- [ ] **Step 3: Commit**

```bash
git add internal/storage/storage.go
git commit -m "refactor(storage): rename the S3 backend kind to silo-s3"
```

### Task 7: Storage documentation comments

**Files:**
- Modify: `internal/storage/storage.go`

- [ ] **Step 1: Replace Garage wording in the package and S3 section comments with Silo MinIO wording.**
- [ ] **Step 2: Run `go test ./...`.** Expected: PASS.
- [ ] **Step 3: Commit**

```bash
git add internal/storage/storage.go
git commit -m "docs(storage): describe uploads as Silo MinIO instead of Garage"
```

### Task 8: Startup label

**Files:**
- Modify: `cmd/board/main.go`

- [ ] **Step 1: Return `silo-s3` from `storageLabel`.**
- [ ] **Step 2: Run `go build ./...`.** Expected: PASS.
- [ ] **Step 3: Commit**

```bash
git add cmd/board/main.go
git commit -m "refactor(main): report the Silo uploads backend in startup logs"
```

### Task 9: Environment example

**Files:**
- Modify: `.env.example`

- [ ] **Step 1: Replace the Garage/S3 and Garage-secrets sections** with `MINIO_IMAGE`, `MINIO_ROOT_USER`, `MINIO_ROOT_PASSWORD`, and the `us-east-1`/`minio:9000` S3 settings.
- [ ] **Step 2: Confirm no `GARAGE_` or `garage` strings remain.**
- [ ] **Step 3: Commit**

```bash
git add .env.example
git commit -m "chore(env): replace Garage settings with Silo MinIO settings"
```

### Task 10: Deployment environment

**Files:**
- Modify: `.env`

- [ ] **Step 1: Reuse the current S3 key pair as `MINIO_ROOT_USER` / `MINIO_ROOT_PASSWORD`.**
- [ ] **Step 2: Point `S3_ENDPOINT` at `http://minio:9000`, set `S3_REGION=us-east-1`, and pin `MINIO_IMAGE`.**
- [ ] **Step 3: Remove all `GARAGE_*` variables.**
- [ ] **Step 4: Commit**

```bash
git add .env
git commit -m "chore(env): rotate .env to Silo MinIO root credentials"
```

### Task 11: Compose stack

**Files:**
- Modify: `docker-compose.yml`

- [ ] **Step 1: Replace the `garage` service with `minio`** using the pinned image, `/data`, region, health probe, and `minio-data` volume.
- [ ] **Step 2: Replace `garage-init` with `minio-init`** using `mcli mb --ignore-existing local/board-uploads local/board-backups`.
- [ ] **Step 3: Map `MINIO_ROOT_*` to the board's S3 and Litestream's AWS credentials; update dependencies and volumes.**
- [ ] **Step 4: Run `docker compose config`.** Expected: valid YAML, no warnings about missing required variables.
- [ ] **Step 5: Commit**

```bash
git add docker-compose.yml
git commit -m "build(compose): replace Garage with the pgsty/minio Silo service"
```

### Task 12: Litestream

**Files:**
- Modify: `litestream.yml`

- [ ] **Step 1: Point endpoint at `http://minio:9000`, region at `us-east-1`, and remove `sign-accept-encoding: false`.**
- [ ] **Step 2: Update comments to Silo MinIO.**
- [ ] **Step 3: Commit**

```bash
git add litestream.yml
git commit -m "build(litestream): replicate SQLite to the Silo MinIO bucket"
```

### Task 13: Dockerfile

**Files:**
- Modify: `Dockerfile`

- [ ] **Step 1: Remove the `garage-bin` / `garage-init` stages and their comments.**
- [ ] **Step 2: Run `docker build --target build .` or `go build ./...`.** Expected: PASS.
- [ ] **Step 3: Commit**

```bash
git add Dockerfile
git commit -m "build(docker): drop the Garage init image stage"
```

### Task 14: Remove Garage config

**Files:**
- Delete: `garage.toml`

- [ ] **Step 1: Delete the file.**
- [ ] **Step 2: Confirm no compose/Dockerfile reference remains.**
- [ ] **Step 3: Commit**

```bash
git add -A garage.toml
git commit -m "chore: remove the Garage single-node configuration"
```

### Task 15: Remove Garage bootstrap script

**Files:**
- Delete: `docker/garage-init.sh`

- [ ] **Step 1: Delete the file.**
- [ ] **Step 2: Confirm the directory is empty or removed.**
- [ ] **Step 3: Commit**

```bash
git add -A docker/garage-init.sh
git commit -m "chore: remove the Garage bootstrap script"
```

### Task 16: Build context ignore list

**Files:**
- Modify: `.dockerignore`

- [ ] **Step 1: Remove the `garage.toml` entry.**
- [ ] **Step 2: Commit**

```bash
git add .dockerignore
git commit -m "chore(dockerignore): drop the Garage config from the build context"
```

### Task 17: README stack, quick start, Silo details, configuration

**Files:**
- Modify: `README.md`

- [ ] **Step 1: Update the architecture diagram, features, quick start, Portainer, and replace the Garage section with Silo MinIO operations.**
- [ ] **Step 2: Update the environment table: endpoint, region, bucket, credentials, image, and root secrets.**
- [ ] **Step 3: Commit**

```bash
git add README.md
git commit -m "docs(readme): document the stack with Silo MinIO"
```

### Task 18: README backups, security, local development

**Files:**
- Modify: `README.md`

- [ ] **Step 1: Update the Litestream section, security notes, local development, and any remaining Garage references in the prose.**
- [ ] **Step 2: Commit**

```bash
git add README.md
git commit -m "docs(readme): update backup and security notes for Silo"
```

### Task 19: README repository layout

**Files:**
- Modify: `README.md`

- [ ] **Step 1: Update the repository layout block and remove Garage files.**
- [ ] **Step 2: Run `grep -ri garage README.md`.** Expected: no matches.
- [ ] **Step 3: Commit**

```bash
git add README.md
git commit -m "docs(readme): update the repository layout for Silo"
```

### Task 20: Task specification

**Files:**
- Modify: `task.md`

- [ ] **Step 1: Replace every Garage reference with Silo MinIO.**
- [ ] **Step 2: Run `grep -ri garage . --exclude-dir=.git --exclude-dir=docs`.** Expected: no runtime or doc matches.
- [ ] **Step 3: Commit**

```bash
git add task.md
git commit -m "docs(task): refresh the deployment spec for Silo MinIO"
```

## Final Verification

- [ ] `go build ./...`
- [ ] `go vet ./...`
- [ ] `go test ./...`
- [ ] `docker compose config` with the tracked `.env`
- [ ] `git log --oneline` shows exactly 20 new commits
- [ ] `grep -ri garage . --exclude-dir=.git` returns only this plan/design history (none in runtime/docs)
