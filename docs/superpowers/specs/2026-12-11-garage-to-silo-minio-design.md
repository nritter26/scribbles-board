# Garage to Silo MinIO Migration Design

## Intent

Replace the single-node Garage deployment with the community-maintained
MinIO fork published as `pgsty/minio` (Silo). The board and Litestream must
keep using the same S3-compatible interface, but the service, credentials,
bucket bootstrap, configuration files, and documentation all become Silo
MinIO.

The deployment should still start with one `docker compose up -d --build`:
`board`, `minio`, a one-shot `minio-init`, and `litestream`.

## Goals

- Run Silo as the only object-storage service and remove Garage completely.
- Keep the app backend S3-generic and path-style; point it at
  `http://minio:9000`, region `us-east-1`.
- Create both `board-uploads` and `board-backups` automatically on first boot.
- Reuse one root credential pair for MinIO and the board/Litestream S3 clients.
- Keep the local-filesystem storage fallback when S3 is not configured.
- Update `.env`, `.env.example`, `docker-compose.yml`, `Dockerfile`,
  `litestream.yml`, README, and the task spec.
- Commit the work as 20 atomic commits.

## Non-Goals

- No TLS, reverse proxy, HA, or multi-node Silo deployment.
- No dedicated IAM/service account or per-bucket policy. Root credentials
  are acceptable for this single-tenant LAN deployment.
- No migration of existing Garage objects. The stack starts with fresh
  `board-uploads` and `board-backups` buckets; existing uploads would need a
  separate copy job.
- No publishing of the Silo API (`9000`) or console (`9001`) ports.

## Anti-Goals

- Do not make the app require object storage. Without `S3_ENDPOINT`, uploads
  continue to go to `$BOARD_DATA_DIR/uploads`.
- Do not keep dead Garage configuration, scripts, volumes, or environment
  variables around "just in case".
- Do not leak credentials to the browser or publish them in compose logs.

## Constraints

- Silo image: `pgsty/minio:RELEASE.2026-08-04T00-00-00Z` (latest published
  `pgsty/minio` tag at the time of migration), overridable with
  `MINIO_IMAGE`.
- The Silo image bundles the compatible `mcli` client and a shell; the
  one-shot init container runs `mcli` directly against `http://minio:9000`.
- MinIO root credentials must be at least 3 and 8 characters respectively.
  The existing S3 key pair is reused, so no secret rotation is required by
  this migration.
- Compose interpolation cannot recursively expand variables from `.env`.
  Therefore the `.env` file holds `MINIO_ROOT_USER` /
  `MINIO_ROOT_PASSWORD`, and compose maps them to `S3_ACCESS_KEY` /
  `S3_SECRET_KEY` for the board and `AWS_ACCESS_KEY_ID` /
  `AWS_SECRET_ACCESS_KEY` for Litestream.
- The Go config keeps accepting `S3_ACCESS_KEY` / `S3_SECRET_KEY` and falls
  back to `MINIO_ROOT_USER` / `MINIO_ROOT_PASSWORD` for local runs.

## Approaches Considered

1. **Silo server plus its bundled `mcli` in a one-shot init container
   (chosen).** One image, no custom bucket-init build target, one `mcli mb`
   call creates both buckets. The init container uses the same pinned image
   and the same root credentials.
2. **Silo server plus a separate `pgsty/mc` image.** Also works, but adds a
   second image and tag to pin for no functional gain.
3. **Keep a custom Alpine init target in our Dockerfile.** Needed for Garage
   because its image was distroless. Silo already ships a client, so this
   would be unnecessary complexity.

## Design Decisions

### Service

```yaml
minio:
  image: ${MINIO_IMAGE:-pgsty/minio:RELEASE.2026-08-04T00-00-00Z}
  command: ["server", "/data", "--console-address", ":9001"]
  environment:
    MINIO_ROOT_USER: ${MINIO_ROOT_USER}
    MINIO_ROOT_PASSWORD: ${MINIO_ROOT_PASSWORD}
    MINIO_REGION: ${S3_REGION:-us-east-1}
  volumes:
    - minio-data:/data
```

The pinned August 2026 release predates the `silo healthcheck` subcommand, so
the health check uses the bundled client:
`["CMD", "/usr/bin/mcli", "ready", "local"]`, with `MC_HOST_local` pointing at
`http://127.0.0.1:9000` inside the container.

### Bucket bootstrap

```yaml
minio-init:
  image: ${MINIO_IMAGE:-pgsty/minio:RELEASE.2026-08-04T00-00-00Z}
  entrypoint: ["/usr/bin/mcli"]
  command: ["mb", "--ignore-existing", "local/board-uploads", "local/board-backups"]
  environment:
    MC_HOST_local: http://${MINIO_ROOT_USER}:${MINIO_ROOT_PASSWORD}@minio:9000
```

`board` and `litestream` depend on `minio-init` completing successfully.
`mcli mb --ignore-existing` is idempotent, so restarts are safe.

### Application configuration

- `S3_REGION` default changes from `garage` to `us-east-1`.
- S3 credentials fall back to `MINIO_ROOT_USER` / `MINIO_ROOT_PASSWORD`.
- The storage backend label becomes `silo-s3`.
- S3 code stays generic (AWS SDK v2, path-style); no MinIO-specific SDK.

### Litestream

`litestream.yml` points at `http://minio:9000`, region `us-east-1`,
path-style, and drops Garage's `sign-accept-encoding: false` workaround.

### Removals

- `garage.toml`
- `docker/garage-init.sh`
- the `garage-init` stage in the Dockerfile
- Garage services/volumes/env from compose
- Garage references in README and `task.md`

## What Is Left to the Builder

- Exact README wording, provided the architecture, quick start, environment
  table, backup, security, and repository-layout sections are updated.
- Commit boundaries, provided each commit is atomic and the final history has
  20 commits.
