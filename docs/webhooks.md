# Decoded event webhooks

Written for: developers who receive NaraLabs Atlas events over HTTP.

Atlas POSTs each matching Soroban contract event to a URL you register. When a
schema is registered for the event, the body is the decoded event. Otherwise the
body is the raw event, with its topics and value. Both carry the same metadata,
so one receiver can handle both.

## Guarantees

- **At least once.** A receiver can get the same event more than once after a
  retry. Deduplicate on `event.id`, which is stable for each event.
- **Forward only.** You receive events from the ledger after the registration
  (`start_ledger`). History is not delivered. Use `/v1/events` or
  `/v1/contracts/{id}/events` for history.
- **Signed.** Every request has an HMAC-SHA256 signature. Check it before you
  trust the body (see [Verify the signature](#verify-the-signature)).
- **Not ordered across retries.** A retried event can arrive after newer events.
  Use `event.ledger` to order.

## Authentication

Webhook management calls use one of:

- a session JWT from `POST /v1/auth/login`, sent as `Authorization: Bearer <jwt>`;
- an API key from `POST /v1/api-keys`, sent as `Authorization: Bearer nl_api_...`.

Each account can hold up to 10 registrations (the limit is configurable on the
server). You can only read and change your own registrations.

## Endpoints

| Method | Path | Purpose |
|---|---|---|
| `POST` | `/v1/webhooks` | Register. Returns the signing secret once. |
| `GET` | `/v1/webhooks` | List your registrations. |
| `GET` | `/v1/webhooks/{id}` | Get one registration. |
| `PATCH` | `/v1/webhooks/{id}` | Change `url`, `contract_ids`, `event_names`, or `active`. |
| `DELETE` | `/v1/webhooks/{id}` | Delete the registration and its pending deliveries. |
| `GET` | `/v1/webhooks/{id}/deliveries?limit=50` | Delivery log, newest first (max 200). |

Full schemas are in the OpenAPI document served at `/openapi.yaml` and in `/docs`.

### Register

```bash
curl -sS -X POST "$BASE/v1/webhooks" \
  -H "Authorization: Bearer $API_KEY" -H 'Content-Type: application/json' \
  -d '{
    "url": "https://example.com/naralabs/events",
    "contract_ids": ["CDLZFC3SYJYDZT7K67VZ75HPJVIEUVNIXF47ZG2FB2RMQQVU2HHGCYSC"],
    "event_names": ["fee", "transfer"]
  }'
```

```json
{
  "id": "c0b51db0-a4c5-4507-9fc6-783ec0684b31",
  "network": "testnet",
  "url": "https://example.com/naralabs/events",
  "contract_ids": ["CDLZFC3SYJYDZT7K67VZ75HPJVIEUVNIXF47ZG2FB2RMQQVU2HHGCYSC"],
  "event_names": ["fee", "transfer"],
  "start_ledger": 6347033,
  "active": true,
  "created_at": "2026-12-20T09:20:00Z",
  "updated_at": "2026-12-20T09:20:00Z",
  "secret": "whsec_LdpM..."
}
```

Store `secret` now. The API does not return it again.

### Rules for a registration

- `url`: absolute, `https://`, at most 2048 characters, no credentials. It must
  not be a literal private, loopback, or link-local IP. Redirects are not
  followed.
- `contract_ids`: 1 to 20 contract IDs (`C` followed by 55 base32 characters),
  no duplicates.
- `event_names` (optional): up to 5 names. A name matches the first topic symbol
  of the event (for example `fee`, `transfer`, `mint`). Letters, digits, and `_`,
  up to 32 characters. Empty means every event of the listed contracts.
- An event is delivered when its ledger is after `start_ledger`, its contract is
  in `contract_ids`, and its name matches `event_names` if any are set.

### Pause, resume, change, delete

```bash
# Pause: deliveries wait until you resume them.
curl -sS -X PATCH "$BASE/v1/webhooks/$ID" -H "Authorization: Bearer $API_KEY" \
  -H 'Content-Type: application/json' -d '{"active": false}'

# Resume
curl -sS -X PATCH "$BASE/v1/webhooks/$ID" -H "Authorization: Bearer $API_KEY" \
  -H 'Content-Type: application/json' -d '{"active": true}'
```

Changing `url` applies to deliveries that are still pending. Changing
`contract_ids` or `event_names` applies to events stored after the change.

## Delivery request

Atlas sends:

```
POST <your url>
Content-Type: application/json
User-Agent: naralabs-atlas-webhooks/1
X-Naralabs-Delivery: <delivery id>
X-Naralabs-Event-Type: event.decoded | event.raw
X-Naralabs-Signature: t=<unix seconds>,v1=<hex HMAC-SHA256>
```

`X-Naralabs-Delivery` identifies this attempt in the delivery log. The body does
not change between retries. The signature timestamp is set when each attempt is
sent.

### Decoded payload (`event.decoded`)

Sent when a schema is registered for the event. This example is from the local
demo on 2026-12-20, `fee` on the `CDLZFC3...` contract.

```json
{
  "type": "event.decoded",
  "event": {
    "id": "0027261385788358656-0000000000",
    "ledger": 6347286,
    "decoded": true,
    "txn_hash": "a37e37a8671290cdd8475c4b7c1b535af39351a8fe9a796ee6c9b34e82844852",
    "event_name": "fee",
    "contract_id": "CDLZFC3SYJYDZT7K67VZ75HPJVIEUVNIXF47ZG2FB2RMQQVU2HHGCYSC",
    "decoded_fields": {
      "amount": "200"
    },
    "schema_version": 1
  },
  "network": "testnet",
  "created_at": "2026-12-20T09:48:08.78041191Z",
  "endpoint_id": "b81cac09-210c-47c8-b7b0-8f27641c5d38"
}
```

`decoded_fields` holds the fields of the registered schema, named as in the
schema. `schema_version` is the version used to decode.

### Raw payload (`event.raw`)

Sent when no schema is registered for the event. The topics and value are the
Soroban values as Atlas stores them. This example is from the same demo, a
`transfer` on the `CBIELTK...` contract.

```json
{
  "type": "event.raw",
  "event": {
    "id": "0027261377198428160-0000000000",
    "ledger": 6347284,
    "decoded": false,
    "txn_hash": "35c2c83dd559dd4c3b44ff2ab74a74caf7878fd62fa082fecec9fdeda97c3146",
    "event_name": "transfer",
    "contract_id": "CBIELTK6YBZJU5UP2WWQEUCYKLPU6AUNZ2BQ4WWFEIE3USCIHMXQDAMA",
    "topics": [
      {"symbol": "transfer"},
      {"address": "GCNOVUE2DB4VMR5VTGKSK44LB3DBWUXEOELO4ZADR7RLYXCLXE25WG5V"},
      {"address": "GBKYULFA4CMQKNLFLNU7MNFB26J53CXPKIEDXIUHC5GZVQ7XKCOBKLYZ"},
      {"string": "USDC:GBBD47IF6LWK7P7MDEVSCWR7DPUWV3NY3DTQEVFL4NAT4AQH3ZLLFLA5"}
    ],
    "value": {
      "map": {
        "entries": [
          {"k": {"symbol": "amount"}, "v": {"i128": "972423"}},
          {"k": {"symbol": "to_muxed_id"}, "v": {"u64": 6539456589121746515}}
        ]
      }
    }
  },
  "network": "testnet",
  "created_at": "2026-12-20T09:48:02.296982877Z",
  "endpoint_id": "b81cac09-210c-47c8-b7b0-8f27641c5d38"
}
```

Raw payloads have no `decoded_fields` and no `schema_version`. Use `event_name`
(the first topic symbol) to route them.

### Metadata on both kinds

| Field | Meaning |
|---|---|
| `type` | `event.decoded` or `event.raw` |
| `network` | The network the server runs on, for example `testnet` |
| `endpoint_id` | The registration that matched |
| `created_at` | When the delivery was created (UTC) |
| `event.id` | Stable event ID, `<TOID>-<index>`. Use it to deduplicate. |
| `event.ledger` | Ledger that contained the event |
| `event.contract_id`, `event.txn_hash` | Source contract and transaction |
| `event.event_name` | First topic symbol, or the decoded event name. `null` if the first topic is not a symbol. |

## Verify the signature

The signature covers `"<t>.<raw body>"` with your secret as the HMAC key. Check it
on the raw request body, before you parse JSON. Reject requests whose `t` is more
than 5 minutes from your clock.

Python:

```python
import hashlib, hmac, time

def verify(secret: str, header: str, body: bytes, tolerance: int = 300) -> bool:
    parts = dict(p.split("=", 1) for p in header.split(","))
    ts, sig = parts.get("t", ""), parts.get("v1", "")
    if not ts.isdigit() or abs(time.time() - int(ts)) > tolerance:
        return False
    mac = hmac.new(secret.encode(), f"{ts}.".encode() + body, hashlib.sha256).hexdigest()
    return hmac.compare_digest(mac, sig)

# In your handler:
#   ok = verify(SECRET, request.headers["X-Naralabs-Signature"], request.get_data())
```

Dedupe on `event.id`. A second delivery with the same ID is a retry of the same
event, and the body is the same.

## Responses and retries

- Any `2xx` response means delivered. Respond quickly, then process the event.
  The timeout is 10 seconds.
- Any other response, a timeout, or a connection error means not delivered. Atlas
  retries after 10 s, 30 s, 1 min, 5 min, 15 min, 30 min, and 1 h. That is 8
  attempts in total, then the delivery is marked `failed`.
- A connection error or timeout to your host pauses the rest of the current batch
  for that registration, so a down receiver is not hit repeatedly. Other
  registrations are not affected.
- Redirects are not followed. A `3xx` counts as a failure.

Read the delivery log to see what happened:

```bash
curl -sS "$BASE/v1/webhooks/$ID/deliveries?limit=20" -H "Authorization: Bearer $API_KEY"
```

Each row has `status` (`pending`, `delivered`, or `failed`), `attempts`,
`last_status_code`, `last_error`, and `delivered_at`.

## Limits

- Atlas sends at most 20 requests per second to one registration (default). Other
  registrations are sent in parallel, up to 8 requests at a time (default).
- Only events the worker has stored are sent. If the server's ingest is limited
  to `WATCHED_CONTRACTS` or `WATCHED_CONTRACT_EVENTS`, events outside that scope
  are never stored and never delivered. If an intake budget is set on the
  server, an event over that budget is also never stored and never delivered.
  Check the scope and the budget when a delivery is missing.
- Replay (`atlas replay`) and backfill do not send webhooks. They rewrite stored
  events, and the webhook path only handles events that the live ingest stores.

## Known gaps

- **The signing secret is stored in plain text** in the Atlas database. Rotate it
  by deleting the registration and registering again. Encrypting secrets at rest
  is a follow-up before a wider release.
- There is no manual redeliver call. A delivery that reaches `failed` is not
  sent again. Registering again does not resend past events, because deliveries
  start after the current ledger.
- There is no retention policy for the delivery log yet.
- There is no endpoint to send a test event. Use the demo
  (`scripts/webhook-demo.sh`) against a local receiver to try the flow.
