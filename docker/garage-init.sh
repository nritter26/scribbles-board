#!/bin/sh
# One-shot Garage bootstrap for Moscovy.
#
# Garage v2.6's `server --single-node --default-bucket` creates the layout,
# the uploads bucket and the access key. This script adds the Litestream
# backup bucket and grants the same key read/write/owner on it.
#
# Runs in a container sharing Garage's network namespace, with the garage
# metadata volume mounted read-only so the CLI can find the local node id.
set -eu

CONFIG="${GARAGE_CONFIG_FILE:-/etc/garage.toml}"
BUCKET="${BACKUP_BUCKET:-board-backups}"
KEY="${S3_ACCESS_KEY:-}"

if [ -z "$KEY" ]; then
  echo "garage-init: S3_ACCESS_KEY is not set" >&2
  exit 1
fi

echo "garage-init: waiting for Garage RPC…"
ready=0
for _ in $(seq 1 30); do
  if /usr/local/bin/garage -c "$CONFIG" status >/dev/null 2>&1; then
    ready=1
    break
  fi
  sleep 2
done
if [ "$ready" != "1" ]; then
  echo "garage-init: Garage did not become ready" >&2
  exit 1
fi

echo "garage-init: ensuring bucket $BUCKET"
# Idempotent: create fails harmlessly when the bucket already exists.
/usr/local/bin/garage -c "$CONFIG" bucket create "$BUCKET" || true
# These must succeed, otherwise Litestream would silently have nowhere to write.
/usr/local/bin/garage -c "$CONFIG" bucket allow --read --write --owner "$BUCKET" --key "$KEY"
/usr/local/bin/garage -c "$CONFIG" bucket info "$BUCKET" >/dev/null

echo "garage-init: done"
