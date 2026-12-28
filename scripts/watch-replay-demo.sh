#!/usr/bin/env bash
# Demonstrate SOW 2 Deliverable 2 (Event monitoring and indexer operations) against a running local stack.
#
# Covers:
#   1. Watch configuration: one contract ID and one event name (WATCHED_CONTRACTS, WATCHED_EVENTS),
#      applied by recreating the worker. New events must all carry the watched event name.
#   2. Replay after a schema change: publish a new version of the watched event whose one data field
#      is renamed, replay a fixed ledger range, and check that the decoded output changed. Then
#      restore the previous schema versions and replay again.
#
# Usage:
#   ./scripts/watch-replay-demo.sh
#   NETWORK=mainnet WATCH_CONTRACT=C... WATCH_EVENT=transfer ./scripts/watch-replay-demo.sh
#
# Requires: docker compose stack running (worker, server, postgres), curl, python3.
# The watched event must have exactly one data field in its published schema version 1.
# Changes the local worker's watch scope and the local registry. Both are restored at the end.

set -euo pipefail

BASE_URL="${BASE_URL:-http://localhost:8080}"
NETWORK="${NETWORK:-testnet}"
WATCH_CONTRACT="${WATCH_CONTRACT:-CDLZFC3SYJYDZT7K67VZ75HPJVIEUVNIXF47ZG2FB2RMQQVU2HHGCYSC}"
WATCH_EVENT="${WATCH_EVENT:-fee}"
WORKER="${WORKER:-naralabs-atlas-worker}"
POSTGRES="${POSTGRES:-naralabs-postgres}"
PG_USER="${PG_USER:-atlas}"
PG_DB="${PG_DB:-atlas}"
SETTLE_SECONDS="${SETTLE_SECONDS:-90}"

get() { curl -sS -m 30 "$1"; }
json() { python3 -c "import sys,json; d=json.load(sys.stdin); $1"; }
step() { printf '\n== %s ==\n' "$1"; }
fail() { echo "FAIL: $1"; exit 1; }
psql_q() { docker exec -i "$POSTGRES" psql -U "$PG_USER" -d "$PG_DB" -v ON_ERROR_STOP=1 -tA -c "$1"; }

restore_scope() {
  step "Restore worker to all contracts and all events"
  WATCHED_CONTRACTS= WATCHED_EVENTS= docker compose up -d atlas >/dev/null
  echo "worker restored to default scope"
}

# Ids of the schema rows this script changes. The new version is removed and every
# version that was published before is published again, so the registry is as it was.
SCHEMA_V1_ID=""
ARCHIVED_IDS=""
NEW_VERSION=""
cleanup() {
  if [[ -n "$NEW_VERSION" ]]; then
    psql_q "DELETE FROM event_schemas WHERE contract_id = '${WATCH_CONTRACT}' AND network = '${NETWORK}' AND event_name = '${WATCH_EVENT}' AND version = ${NEW_VERSION} AND status = 'published';" >/dev/null || true
  fi
  if [[ -n "$ARCHIVED_IDS" ]]; then
    local list
    list="$(printf "'%s'," $ARCHIVED_IDS)"
    list="${list%,}"
    psql_q "UPDATE event_schemas SET status = 'published' WHERE id IN (${list}) AND status = 'archived';" >/dev/null || true
  fi
}
trap 'cleanup; restore_scope' EXIT

step "1. Watch configuration"
echo "watch contract: ${WATCH_CONTRACT}"
echo "watch event:    ${WATCH_EVENT}"
APPLIED_AT="$(date -u +%Y-%m-%dT%H:%M:%SZ)"
WATCHED_CONTRACTS="$WATCH_CONTRACT" WATCHED_EVENTS="$WATCH_EVENT" docker compose up -d --build atlas >/dev/null
echo "worker recreated with the watch config at ${APPLIED_AT}; waiting ${SETTLE_SECONDS}s for new ledgers"
sleep "$SETTLE_SECONDS"

python3 - "$BASE_URL" "$NETWORK" "$WATCH_CONTRACT" "$APPLIED_AT" "$WATCH_EVENT" <<'PY' || { echo "worker log (last 20 lines):"; docker logs --tail 20 "$WORKER" 2>&1; fail "watch scope check"; }
import json, sys, urllib.request
base, network, contract, applied_at, want = sys.argv[1:6]
url = f"{base}/v1/contracts/{contract}/events?network={network}&page=1&page_size=100"
items = json.load(urllib.request.urlopen(url, timeout=30))["items"]
new = [i for i in items if i["ingested_at"] >= applied_at]
kinds = sorted({i["event_type"] for i in new})
print(f"events ingested since watch applied: {len(new)}")
print(f"event types among them: {kinds}")
if not new:
    print("no new events yet; increase SETTLE_SECONDS and rerun")
    sys.exit(1)
if kinds != [want]:
    print(f"expected only {want!r}")
    sys.exit(1)
print(f"OK: only {want!r} events are stored for the watched contract")
PY

step "2. Pick a fixed ledger range from a stored ${WATCH_EVENT} event"
EVENT_JSON="$(get "${BASE_URL}/v1/contracts/${WATCH_CONTRACT}/events?network=${NETWORK}&event_type=${WATCH_EVENT}&page=1&page_size=1")"
EVENT_ID="$(echo "$EVENT_JSON" | json "print(d['items'][0]['id'])")"
LEDGER="$(echo "$EVENT_JSON" | json "print(d['items'][0]['ledger'])")"
echo "event: ${EVENT_ID}"
echo "ledger range: ${LEDGER}-${LEDGER}"

step "3. Decoded output before the schema change (v1)"
BEFORE="$(get "${BASE_URL}/v1/events/${EVENT_ID}?network=${NETWORK}")"
echo "$BEFORE" | json "
print('decoded_event_name:', d.get('decoded_event_name'))
print('schema_version:    ', d.get('schema_version'))
print('decoded_fields:    ', json.dumps(d.get('decoded_fields')))
"
echo "$BEFORE" | json "assert d.get('schema_version') == 1, 'expected schema v1 before the change'" || fail "event not on schema v1 before the change"

step "4. Publish a new version (the single data field renamed to fee_amount)"
# The new body is a copy of the published v1 body with its one data field renamed, so the
# topics stay the same.
DATA_PARAMS="$(psql_q "
SELECT count(*) FROM event_schemas, jsonb_array_elements(schema_body->'params') p
WHERE contract_id = '${WATCH_CONTRACT}' AND network = '${NETWORK}' AND event_name = '${WATCH_EVENT}' AND version = 1 AND status = 'published'
  AND p->>'location' = 'data';")"
[[ "$DATA_PARAMS" == "1" ]] || fail "schema v1 must have exactly one data field (found ${DATA_PARAMS:-none})"
SCHEMA_V1_ID="$(psql_q "
SELECT id FROM event_schemas
WHERE contract_id = '${WATCH_CONTRACT}' AND network = '${NETWORK}' AND event_name = '${WATCH_EVENT}' AND version = 1 AND status = 'published';" | head -1)"
[[ -n "$SCHEMA_V1_ID" ]] || fail "could not find published schema v1"
# Every published version of this event is archived first, because only one published version
# may be decoded as the current one. Their ids are kept so cleanup can publish them again.
ARCHIVED_IDS="$(psql_q "
UPDATE event_schemas SET status = 'archived'
WHERE contract_id = '${WATCH_CONTRACT}' AND network = '${NETWORK}' AND event_name = '${WATCH_EVENT}' AND status = 'published'
RETURNING id;" | { grep -E '^[0-9a-f-]{36}$' || true; } | tr '\n' ' ')"
[[ -n "$ARCHIVED_IDS" ]] || fail "could not archive the published versions"
echo "archived published versions: ${ARCHIVED_IDS}"
NEW_ID="$(psql_q "
INSERT INTO event_schemas (contract_id, network, event_name, version, schema_body, author, publisher_user_id, trust_tier, status)
SELECT contract_id, network, event_name,
       (SELECT COALESCE(MAX(version), 0) + 1 FROM event_schemas
          WHERE contract_id = '${WATCH_CONTRACT}' AND network = '${NETWORK}' AND event_name = '${WATCH_EVENT}'),
       jsonb_set(schema_body, ARRAY['params', (
           SELECT (ord - 1)::text FROM jsonb_array_elements(schema_body->'params') WITH ORDINALITY AS p(value, ord)
           WHERE value->>'location' = 'data' LIMIT 1), 'name'], to_jsonb('fee_amount'::text)),
       'SOW 2 D2 schema-change demo', publisher_user_id, trust_tier, 'published'
FROM event_schemas
WHERE id = '${SCHEMA_V1_ID}'
RETURNING id;" | { grep -E '^[0-9a-f-]{36}$' || true; } | head -1)"
[[ -n "$NEW_ID" ]] || fail "could not insert the new version"
NEW_VERSION="$(psql_q "SELECT version FROM event_schemas WHERE id = '${NEW_ID}';")"
echo "new version published: v${NEW_VERSION} (${NEW_ID})"

step "5. Replay the fixed ledger range"
docker exec "$WORKER" /app/atlas replay --from-ledger "$LEDGER" --to-ledger "$LEDGER" 2>&1 | grep -E "replay completed|Error|error" || fail "replay failed"

step "6. Decoded output after the schema change (v${NEW_VERSION})"
AFTER="$(get "${BASE_URL}/v1/events/${EVENT_ID}?network=${NETWORK}")"
echo "$AFTER" | json "
print('decoded_event_name:', d.get('decoded_event_name'))
print('schema_version:    ', d.get('schema_version'))
print('decoded_fields:    ', json.dumps(d.get('decoded_fields')))
"
echo "$AFTER" | json "
f = d.get('decoded_fields') or {}
assert d.get('schema_version') == ${NEW_VERSION}, 'schema version did not change'
assert 'fee_amount' in f and 'amount' not in f, 'decoded field names did not change'
" || fail "replay did not update the decoded output to v${NEW_VERSION}"
echo "OK: replay reproduced the v${NEW_VERSION} decoded output"

step "7. Revert: remove v${NEW_VERSION}, publish the previous versions again, replay, check v1 returns"
psql_q "DELETE FROM event_schemas WHERE id = '${NEW_ID}';" >/dev/null
NEW_VERSION=""
LIST="$(printf "'%s'," $ARCHIVED_IDS)"
LIST="${LIST%,}"
psql_q "UPDATE event_schemas SET status = 'published' WHERE id IN (${LIST}) AND status = 'archived';" >/dev/null
ARCHIVED_IDS=""
docker exec "$WORKER" /app/atlas replay --from-ledger "$LEDGER" --to-ledger "$LEDGER" 2>&1 | grep -E "replay completed|Error|error" || fail "revert replay failed"
REVERTED="$(get "${BASE_URL}/v1/events/${EVENT_ID}?network=${NETWORK}")"
echo "$REVERTED" | json "
print('schema_version:    ', d.get('schema_version'))
print('decoded_fields:    ', json.dumps(d.get('decoded_fields')))
"
echo "$REVERTED" | json "assert d.get('schema_version') == 1" || fail "revert did not return to v1"
echo "OK: revert returned to schema v1"

echo
echo "DONE: watch and replay demo finished."
