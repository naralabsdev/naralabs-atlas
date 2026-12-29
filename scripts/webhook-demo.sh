#!/usr/bin/env bash
# Demonstrate SOW 2 Deliverable 3 (decoded event webhooks) end to end on a local stack:
#   contract activity -> ingest -> decoded or raw payload -> signed POST -> delivery log
#   -> same event in the read API.
#
# Covers: authenticated registration (API key), create/list/update/pause/resume/delete,
# three or more contracts (decoded and raw fallback), HMAC signature check, retry on a
# receiver failure, delivery log, and a cross-check against /v1/events/{id}.
#
# Usage:
#   BASE_URL=http://127.0.0.1:8080 PG_CONTAINER=naralabs-postgres ./scripts/webhook-demo.sh
#   DEMO_WAIT=300 FAIL_EVERY=4 ./scripts/webhook-demo.sh
#
# Local only. The stack must run with WEBHOOK_ALLOW_HTTP=true and
# WEBHOOK_ALLOW_PRIVATE_TARGETS=true, because the receiver address is private.
# Step 3 sets the demo account as verified through psql, which is why this script
# needs PG_CONTAINER and must not be pointed at production.
#
# Requires: curl, python3, docker (for psql), and a running ingest worker.

set -euo pipefail

BASE_URL="${BASE_URL:-http://127.0.0.1:8080}"
NETWORK="${NETWORK:-testnet}"
PG_CONTAINER="${PG_CONTAINER:-naralabs-postgres}"
PG_USER="${PG_USER:-atlas}"
PG_DB="${PG_DB:-atlas}"
RECEIVER_PORT="${RECEIVER_PORT:-9100}"
# The worker runs in a container, so the receiver must listen on the Docker bridge
# gateway and be addressed as host.docker.internal (127.0.0.1 is the container itself).
RECEIVER_BIND="${RECEIVER_BIND:-$(docker network inspect bridge -f '{{(index .IPAM.Config 0).Gateway}}')}"
DEMO_WAIT="${DEMO_WAIT:-300}"
FAIL_EVERY="${FAIL_EVERY:-4}"
# Three decoded contracts (fee/transfer, rested/settled/filled, transfer/mint/burn) and
# one contract with no schema, so the raw fallback is shown too.
CONTRACTS="${CONTRACTS:-CDLZFC3SYJYDZT7K67VZ75HPJVIEUVNIXF47ZG2FB2RMQQVU2HHGCYSC,CAYPAQDKNWMHRATKU5DQ327VDHVRSIVK7UGVWT2A5SUZCUFTLUHXH2JA,CBIELTK6YBZJU5UP2WWQEUCYKLPU6AUNZ2BQ4WWFEIE3USCIHMXQDAMA,CD7F3ZY5WGYR27K6FOOYK46FDZOAXDFENIB6TXJNYYH5FA7X4K3CCHU2}"

STAMP="$(date -u +%Y%m%d%H%M%S)"
DEMO_EMAIL="webhook-demo-${STAMP}@example.invalid"
DEMO_PASSWORD="Webhook-Demo-${STAMP}"
WORK="$(mktemp -d)"
RECEIVER_LOG="${WORK}/receiver.jsonl"
RECEIVER_PID=""
USER_ID=""
WEBHOOK_ID=""

step() { printf '\n== %s ==\n' "$1"; }
psql_q() { docker exec -i "$PG_CONTAINER" psql -U "$PG_USER" -d "$PG_DB" -tAc "$1"; }
post_json() { curl -fsS -m 30 -X POST -H 'Content-Type: application/json' "$@"; }

cleanup() {
  set +e
  if [[ -n "$WEBHOOK_ID" && -n "${API_KEY:-}" ]]; then
    curl -sS -m 10 -X DELETE -H "Authorization: Bearer ${API_KEY}" "${BASE_URL}/v1/webhooks/${WEBHOOK_ID}" >/dev/null
  fi
  if [[ -n "$USER_ID" ]]; then
    psql_q "DELETE FROM users WHERE id = '${USER_ID}'" >/dev/null
  fi
  if [[ -n "$RECEIVER_PID" ]]; then
    kill "$RECEIVER_PID" 2>/dev/null
  fi
}
trap cleanup EXIT

step "1. Preconditions"
curl -sS -m 10 "${BASE_URL}/health"; echo
if curl -sS -m 3 "http://${RECEIVER_BIND}:${RECEIVER_PORT}/" >/dev/null 2>&1; then
  echo "port ${RECEIVER_PORT} is already in use; set RECEIVER_PORT" >&2
  exit 1
fi
STATS="$(curl -sS -m 30 "${BASE_URL}/v1/stats?network=${NETWORK}")"
echo "$STATS" | python3 -c "import sys,json; d=json.load(sys.stdin); print('last_ingested_ledger:', d['last_ingested_ledger'], ' lag:', d.get('ingest_lag_ledgers'))"

step "2. Start local receiver (answers 500 on every ${FAIL_EVERY}th request to show retries)"
python3 "$(dirname "$0")/webhook-receiver.py" --bind "$RECEIVER_BIND" --port "$RECEIVER_PORT" --log "$RECEIVER_LOG" --fail-every "$FAIL_EVERY" &
RECEIVER_PID=$!
for _ in $(seq 1 20); do
  (exec 3<>"/dev/tcp/${RECEIVER_BIND}/${RECEIVER_PORT}") 2>/dev/null && break
  sleep 0.2
done
echo "receiver pid ${RECEIVER_PID} on ${RECEIVER_BIND}:${RECEIVER_PORT} (worker reaches it as host.docker.internal), log ${RECEIVER_LOG}"

step "3. Demo account and API key"
# The server creates the user first and then sends a verification email. The local
# stack's email provider only sends to the owner's address, so the call can return 500
# after the user row exists. The account is verified below, so that case is not fatal.
post_json "${BASE_URL}/v1/auth/register" -d "{\"email\":\"${DEMO_EMAIL}\",\"password\":\"${DEMO_PASSWORD}\"}" >/dev/null \
  || echo "register returned an error (verification email not sent by the local stack); continuing with the created account"
USER_ID="$(psql_q "SELECT id FROM users WHERE email = '${DEMO_EMAIL}'")"
psql_q "UPDATE users SET email_verified_at = NOW() WHERE id = '${USER_ID}'" >/dev/null
TOKEN="$(post_json "${BASE_URL}/v1/auth/login" -d "{\"email\":\"${DEMO_EMAIL}\",\"password\":\"${DEMO_PASSWORD}\"}" | python3 -c "import sys,json; print(json.load(sys.stdin)['token'])")"
API_KEY="$(post_json -H "Authorization: Bearer ${TOKEN}" "${BASE_URL}/v1/api-keys" -d '{"label":"webhook-demo"}' | python3 -c "import sys,json; print(json.load(sys.stdin)['key'])")"
echo "demo user ${USER_ID} verified; API key prefix ${API_KEY:0:12}..."

step "4. Register webhook (authenticated with the API key)"
REG="$(post_json -H "Authorization: Bearer ${API_KEY}" "${BASE_URL}/v1/webhooks" \
  -d "$(python3 -c "import json,sys; print(json.dumps({'url':'http://host.docker.internal:${RECEIVER_PORT}/naralabs/events','contract_ids':sys.argv[1].split(',')}))" "$CONTRACTS")")"
WEBHOOK_ID="$(echo "$REG" | python3 -c "import sys,json; print(json.load(sys.stdin)['id'])")"
WH_SECRET="$(echo "$REG" | python3 -c "import sys,json; print(json.load(sys.stdin)['secret'])")"
echo "$REG" | python3 -c "
import sys,json
d=json.load(sys.stdin)
print('id:           ', d['id'])
print('url:          ', d['url'])
print('contract_ids: ', len(d['contract_ids']), 'contracts')
print('start_ledger: ', d['start_ledger'])
print('active:       ', d['active'])
print('secret:       ', d['secret'][:10] + '... (shown once)')
"

step "5. Management: list, pause, resume"
curl -sS -m 10 -H "Authorization: Bearer ${API_KEY}" "${BASE_URL}/v1/webhooks" | python3 -c "import sys,json; print('registrations listed:', len(json.load(sys.stdin)['endpoints']))"
curl -sS -m 10 -X PATCH -H "Authorization: Bearer ${API_KEY}" -H 'Content-Type: application/json' \
  -d '{"active":false}' "${BASE_URL}/v1/webhooks/${WEBHOOK_ID}" | python3 -c "import sys,json; print('paused, active =', json.load(sys.stdin)['active'])"
curl -sS -m 10 -X PATCH -H "Authorization: Bearer ${API_KEY}" -H 'Content-Type: application/json' \
  -d '{"active":true}' "${BASE_URL}/v1/webhooks/${WEBHOOK_ID}" | python3 -c "import sys,json; print('resumed, active =', json.load(sys.stdin)['active'])"

step "6. Wait for deliveries (up to ${DEMO_WAIT}s)"
DELIVERIES="${WORK}/deliveries.json"
deadline=$(( $(date +%s) + DEMO_WAIT ))
while :; do
  curl -sS -m 10 -H "Authorization: Bearer ${API_KEY}" "${BASE_URL}/v1/webhooks/${WEBHOOK_ID}/deliveries?limit=200" > "$DELIVERIES"
  # Progress is counted at the receiver, which sees every request. The delivery
  # log shows only the newest 200 rows, so it is not used for the count.
  READY="$(RECEIVER_LOG="$RECEIVER_LOG" python3 -c "
import json, os
recs = [json.loads(l) for l in open(os.environ['RECEIVER_LOG'])] if os.path.exists(os.environ['RECEIVER_LOG']) else []
ok = [r for r in recs if not r['failed_on_purpose']]
contracts = set()
for r in ok:
    contracts.add(json.loads(r['body'])['event']['contract_id'])
failed_ids = {json.loads(r['body'])['event']['id'] for r in recs if r['failed_on_purpose']}
ok_ids = {json.loads(r['body'])['event']['id'] for r in ok}
raw = sum(1 for r in ok if json.loads(r['body'])['type'] == 'event.raw')
print(len(ok), len(contracts), len(failed_ids & ok_ids), raw)
")"
  read -r received contracts_seen retried raw_seen <<< "$READY"
  echo "received=${received} distinct_contracts=${contracts_seen} retried_then_delivered=${retried} raw=${raw_seen}"
  # Stop once there are deliveries from 3+ contracts, at least one event that was
  # retried after a 500 and then delivered, and at least one raw (no-schema)
  # payload, or when the time is up.
  if (( received >= 10 && contracts_seen >= 3 && retried >= 1 && raw_seen >= 1 )) || (( $(date +%s) >= deadline )); then
    break
  fi
  sleep 10
done

step "7. Delivery log (newest 200 rows)"
python3 - "$DELIVERIES" <<'PY'
import json, sys, collections
rows = json.load(open(sys.argv[1]))["deliveries"]
by_status = collections.Counter(r["status"] for r in rows)
by_kind = collections.Counter(r["kind"] for r in rows)
retried = [r for r in rows if r["attempts"] > 1 and r["status"] == "delivered"]
print("rows:", len(rows), "by status:", dict(by_status), "by kind:", dict(by_kind))
print("delivered after a retry:", len(retried))
for r in retried[:2]:
    print("  event", r["event_id"], "attempts", r["attempts"], "status", r["status"], "last_error", r["last_error"] or "-")
PY

step "8. Receiver check: signatures, payloads, dedupe"
WH_SECRET="$WH_SECRET" RECEIVER_LOG="$RECEIVER_LOG" DELIVERIES="$DELIVERIES" python3 - <<'PY'
import hashlib, hmac, json, os, collections
from datetime import datetime, timezone
secret = os.environ["WH_SECRET"]
records = [json.loads(line) for line in open(os.environ["RECEIVER_LOG"])]
bad_sig = 0
types = collections.Counter()
contracts = set()
event_ids = set()
failed_on_purpose = 0
for rec in records:
    body = rec["body"].encode()
    hdr = rec["headers"].get("X-Naralabs-Signature", "")
    parts = dict(p.split("=", 1) for p in hdr.split(","))
    mac = hmac.new(secret.encode(), f'{parts["t"]}.'.encode() + body, hashlib.sha256).hexdigest()
    # Check the timestamp against when the receiver got the request, not "now",
    # which is how an integrator must check it.
    received = datetime.strptime(rec["received_at"], "%Y-%m-%dT%H:%M:%SZ").replace(tzinfo=timezone.utc)
    skew = abs(received.timestamp() - int(parts["t"]))
    if not hmac.compare_digest(mac, parts.get("v1", "")) or skew > 300:
        bad_sig += 1
    if rec["failed_on_purpose"]:
        failed_on_purpose += 1
        continue
    payload = json.loads(body)
    types[payload["type"]] += 1
    contracts.add(payload["event"]["contract_id"])
    event_ids.add(payload["event"]["id"])

delivered_ids = {r["event_id"] for r in json.load(open(os.environ["DELIVERIES"]))["deliveries"] if r["status"] == "delivered"}
print("requests received:          ", len(records), "(", failed_on_purpose, "answered 500 on purpose )")
print("bad signatures (HMAC or skew > 300s at receipt):", bad_sig)
print("event types received:       ", dict(types))
print("distinct contracts received:", len(contracts))
print("distinct events received:   ", len(event_ids))
print("delivered events not seen by receiver:", len(delivered_ids - event_ids))
# Events that got a 500 first and were delivered on a later attempt.
ok_ids = {json.loads(r["body"])["event"]["id"] for r in records if not r["failed_on_purpose"]}
failed_ids = {json.loads(r["body"])["event"]["id"] for r in records if r["failed_on_purpose"]}
print("events answered 500 then delivered on retry:", len(failed_ids & ok_ids))
PY

step "9. Raw fallback payload (event with no registered schema)"
python3 - "$RECEIVER_LOG" <<'PY'
import json, sys
for line in open(sys.argv[1]):
    rec = json.loads(line)
    if rec["failed_on_purpose"]:
        continue
    p = json.loads(rec["body"])
    if p["type"] == "event.raw":
        print(json.dumps(p, indent=2))
        break
else:
    print("no raw event received in this window; raw fallback is covered by unit tests")
PY

step "10. Same event in the read API"
SAMPLE_ID="$(python3 - "$DELIVERIES" <<'PY'
import json, sys
rows = [r for r in json.load(open(sys.argv[1]))["deliveries"] if r["status"] == "delivered" and r["kind"] == "decoded"]
print(rows[0]["event_id"] if rows else "")
PY
)"
if [[ -n "$SAMPLE_ID" ]]; then
  echo "webhook delivery for event ${SAMPLE_ID}:"
  python3 - "$RECEIVER_LOG" "$SAMPLE_ID" <<'PY'
import json, sys
for line in open(sys.argv[1]):
    rec = json.loads(line)
    if rec["failed_on_purpose"]:
        continue
    p = json.loads(rec["body"])
    if p["event"]["id"] == sys.argv[2]:
        print(json.dumps(p, indent=2))
        break
PY
  echo "read API /v1/events/${SAMPLE_ID}:"
  curl -sS -m 30 "${BASE_URL}/v1/events/${SAMPLE_ID}" | python3 -c "
import sys,json
d=json.load(sys.stdin)
keys=['id','contract_id','ledger','event_type','decode_status','summary_preview']
print(json.dumps({k:d.get(k) for k in keys}, indent=2))
"
else
  echo "no delivered decoded event yet; increase DEMO_WAIT"
fi

step "11. Cleanup"
curl -sS -m 10 -X DELETE -H "Authorization: Bearer ${API_KEY}" "${BASE_URL}/v1/webhooks/${WEBHOOK_ID}" | python3 -c "import sys,json; print('webhook deleted:', json.load(sys.stdin)['deleted'])"
WEBHOOK_ID=""
echo "demo done; receiver stopped and demo account removed on exit"
