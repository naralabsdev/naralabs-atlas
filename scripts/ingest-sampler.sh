#!/usr/bin/env bash
# Sample indexer health over time for SOW 2 D1 evidence ("ingest runs for the sprint").
# Appends one CSV row per interval to OUT_FILE. Safe to stop and restart: it appends.
# health column: ok = stats answered; stats_down = process up but stats failed; down = process not answering.
#
# Usage:
#   nohup ./scripts/ingest-sampler.sh > /dev/null 2>&1 &
#   BASE_URL=http://localhost:8080 INTERVAL=300 OUT_FILE=docs/evidence/ingest-samples.csv ./scripts/ingest-sampler.sh

set -uo pipefail

BASE_URL="${BASE_URL:-http://localhost:8080}"
NETWORK="${NETWORK:-testnet}"
INTERVAL="${INTERVAL:-300}"
OUT_FILE="${OUT_FILE:-docs/evidence/ingest-samples.csv}"

mkdir -p "$(dirname "$OUT_FILE")"
if [[ ! -s "$OUT_FILE" ]]; then
  echo "sampled_at_utc,health,last_ingested_ledger,chain_head_ledger,ingest_lag_ledgers,total_events,decoded_events" > "$OUT_FILE"
fi

while true; do
  NOW="$(date -u +%Y-%m-%dT%H:%M:%SZ)"
  HEALTH="$(curl -s -m 10 "${BASE_URL}/health" | python3 -c 'import sys,json
try: print(json.load(sys.stdin)["status"])
except Exception: print("down")' 2>/dev/null)"
  STATS="$(curl -s -m 20 "${BASE_URL}/v1/stats?network=${NETWORK}" 2>/dev/null)"
  DECODED="$(curl -s -m 30 "${BASE_URL}/v1/events?network=${NETWORK}&decode_status=decoded&page_size=1" 2>/dev/null | python3 -c 'import sys,json
try: print(json.load(sys.stdin)["total"])
except Exception: print("")' 2>/dev/null)"
  ROW="$(printf '%s' "$STATS" | python3 -c 'import sys,json
try:
    d=json.load(sys.stdin)
    print(",".join(str(x) for x in [d["last_ingested_ledger"], d.get("chain_head_ledger",""), d.get("ingest_lag_ledgers",""), d["total_events"]]))
except Exception:
    print(",,,")' 2>/dev/null)"
  # A sample is "ok" only when the stats call returned usable numbers. If the
  # process answers /health but the stats call fails (for example ClickHouse is
  # down), record "stats_down" so the gap is visible, not an empty "ok" row.
  if [[ "$HEALTH" == "ok" && ( "$ROW" == ",,," || -z "$ROW" ) ]]; then
    HEALTH="stats_down"
  fi
  echo "${NOW},${HEALTH:-down},${ROW},${DECODED}" >> "$OUT_FILE"
  sleep "$INTERVAL"
done
