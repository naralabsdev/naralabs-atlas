#!/usr/bin/env bash
# Start scripts/ingest-sampler.sh only if no sampler is running.
# Meant for cron (@reboot and every 10 minutes) so the evidence log survives reboots and crashes.
# Does nothing if a sampler is already running, so it never creates duplicate rows.

set -uo pipefail

REPO_DIR="$(cd "$(dirname "$0")/.." && pwd)"
cd "$REPO_DIR" || exit 1

mkdir -p docs/evidence
# Bring the stack back if the worker or server is down (a stopped stack left
# the D1 evidence with a 6-hour gap on 2026-12-15). Containers keep their
# restart policy; this covers stacks stopped by hand or by a host event.
for c in naralabs-atlas-worker naralabs-atlas-server; do
  if [[ "$(docker inspect -f '{{.State.Running}}' "$c" 2>/dev/null)" != "true" ]]; then
    echo "$(date -u +%FT%TZ) $c not running; docker compose up -d" >>"$REPO_DIR/docs/evidence/sampler-supervisor.log"
    docker compose up -d >>"$REPO_DIR/docs/evidence/sampler-supervisor.log" 2>&1
    break
  fi
done

if pgrep -f "[i]ngest-sampler.sh" >/dev/null 2>&1; then
  exit 0
fi

mkdir -p docs/evidence
OUT_FILE="${OUT_FILE:-$REPO_DIR/docs/evidence/ingest-samples.csv}" \
  nohup "$REPO_DIR/scripts/ingest-sampler.sh" >>"$REPO_DIR/docs/evidence/sampler-supervisor.log" 2>&1 &
echo "$(date -u +%FT%TZ) started ingest-sampler" >>"$REPO_DIR/docs/evidence/sampler-supervisor.log"
