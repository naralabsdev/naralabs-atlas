#!/usr/bin/env bash
# Demonstrate SOW 2 Deliverable 1 (Soroban Event Indexer) against a running stack.
#
# Covers: continuous ingest (lag), paginated events API with decoded/raw labels,
# operator stats, and the backfill and replay CLIs over a defined ledger range.
#
# Usage:
#   BASE_URL=http://localhost:8080 ./scripts/indexer-demo.sh
#   DEMO_RANGE=30 ./scripts/indexer-demo.sh     # ledgers used for backfill/replay (default 30)
#
# Requires: curl, python3, ./bin/atlas (make build), and a .env with DB settings.

set -euo pipefail

BASE_URL="${BASE_URL:-http://localhost:8080}"
NETWORK="${NETWORK:-testnet}"
DEMO_RANGE="${DEMO_RANGE:-30}"
ATLAS_BIN="${ATLAS_BIN:-./bin/atlas}"

json() { python3 -c "import sys,json; d=json.load(sys.stdin); $1"; }
get() { curl -sS -m 30 "$1"; }

step() { printf '\n== %s ==\n' "$1"; }

step "1. Health"
get "${BASE_URL}/health"; echo

step "2. Operator stats (ingest lag, last indexed ledger)"
STATS="$(get "${BASE_URL}/v1/stats?network=${NETWORK}")"
echo "$STATS" | json "
print('total_events:        ', d['total_events'])
print('last_ingested_ledger:', d['last_ingested_ledger'])
print('chain_head_ledger:   ', d.get('chain_head_ledger'))
print('ingest_lag_ledgers:  ', d.get('ingest_lag_ledgers'))
print('last_indexed_at:     ', d.get('last_indexed_at'))
"
HEAD="$(echo "$STATS" | json "print(d.get('chain_head_ledger') or d['last_ingested_ledger'])")"

step "3. Paginated events API with decode status (decoded)"
get "${BASE_URL}/v1/events?network=${NETWORK}&decode_status=decoded&page=1&page_size=3" | json "
print('total decoded:', d['total'], 'page:', d['page'], 'page_size:', d['page_size'])
for i in d['items']:
    print(' ', i['ledger'], i['event_type'], i['decode_status'], '|', i['summary_preview'])
"

step "4. Paginated events API with decode status (raw)"
get "${BASE_URL}/v1/events?network=${NETWORK}&decode_status=raw&page=1&page_size=3" | json "
print('total raw:', d['total'], 'page:', d['page'], 'page_size:', d['page_size'])
for i in d['items']:
    print(' ', i['ledger'], i['event_type'], i['decode_status'], '|', i['summary_preview'])
"

step "5. Pagination: page 2 differs from page 1"
P1="$(get "${BASE_URL}/v1/events?network=${NETWORK}&page=1&page_size=2" | json "print(d['items'][0]['id'])")"
P2="$(get "${BASE_URL}/v1/events?network=${NETWORK}&page=2&page_size=2" | json "print(d['items'][0]['id'])")"
echo "page1 first id: ${P1}"
echo "page2 first id: ${P2}"
if [[ "$P1" == "$P2" ]]; then echo "FAIL: pagination returned the same item"; exit 1; fi
echo "OK: pages differ"

FROM=$(( HEAD - DEMO_RANGE ))
TO=$(( HEAD - 5 ))
step "6. Backfill CLI over defined range ${FROM}-${TO}"
(set -a; [ -f .env ] && . ./.env; set +a; "$ATLAS_BIN" backfill --from-ledger "$FROM" --to-ledger "$TO") 2>&1 | grep -E "backfill completed|Error|error" || true

step "7. Replay CLI over the same range (re-decode stored events)"
(set -a; [ -f .env ] && . ./.env; set +a; "$ATLAS_BIN" replay --from-ledger "$FROM" --to-ledger "$TO") 2>&1 | grep -E "replay completed|Error|error" || true

step "8. Events in the demo range after backfill and replay"
get "${BASE_URL}/v1/stats?network=${NETWORK}" | json "print('total_events:', d['total_events'], '| ingest_lag_ledgers:', d.get('ingest_lag_ledgers'))"

echo
echo "DONE: indexer demo finished."
