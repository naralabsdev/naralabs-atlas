# SOW 2 · Deliverable 3: Decoded Event Webhooks · Evidence

Written for: Instawards ambassador reviewer checking SOW 2 Deliverable 3.

**Status (2026-12-29): complete on mainnet.** Registration, list, pause, and delete, with decoded and raw payloads, delivery logs, and a read-back through the read API: [sow2-d3-demo-output-mainnet-2026-12-28.txt](sow2-d3-demo-output-mainnet-2026-12-28.txt). A public HTTPS delivery test on mainnet, 2026-12-29: 980 requests, all answered 200 on the first attempt, 0 bad signatures ([sow2-d3-https-mainnet-2026-12-29.txt](sow2-d3-https-mainnet-2026-12-29.txt)). An endpoint update on mainnet, 2026-12-29: the URL and the contract changed on a live endpoint, and the requests after the change came only for the new contract ([sow2-d3-update-mainnet-2026-12-29.txt](sow2-d3-update-mainnet-2026-12-29.txt)). The 2026-12-20 status below is kept as history.

**Status (2026-12-20): done on the local stack.** The code, tests, demo, and docs are in the repository. The demo passed on the local stack, with a receiver on the Docker host. On 2026-12-21, a test over public HTTPS delivered 2,500 signed decoded events from the local stack to a receiver on the laptop, through a temporary Cloudflare quick tunnel (see section 6, item 1). The D3 code was deployed to the VPS on 2026-12-20 (commit `32dbfad`, from a git bundle), with no webhook registrations there. No live delivery has been run on the VPS. The SOW accepts staged delivery. See section 6.

## 1. Deliverable requirements and evidence

| SOW 2 requirement (D3) | Evidence | Where |
| --- | --- | --- |
| Authenticated webhook registration (create, list, update, delete) | `POST`, `GET`, `PATCH`, `DELETE /v1/webhooks`. Accepts a session JWT or an API key (`nl_api_`). Owner-scoped: another account gets 404 | `internal/module/webhook/`, demo steps 3–5, unit test `TestOwnershipIsEnforced` |
| Outbound POST with decoded JSON when a schema exists | `event.decoded` body with `decoded_fields`, `schema_version`, and event metadata | demo step 10, `docs/webhooks.md` "Decoded payload" |
| Raw fallback when no schema exists | `event.raw` body with `topics` and `value` | demo step 9, `docs/webhooks.md` "Raw payload" |
| Basic delivery logging | `webhook_deliveries` table; `GET /v1/webhooks/{id}/deliveries` shows status, attempts, last HTTP status, last error | demo step 7 |
| Integration docs | `docs/webhooks.md`: auth, registration rules, request headers, payload examples, signature verification (Python), retries, limits, known gaps | `docs/webhooks.md` |
| End-to-end validation: watch, ingest, webhook delivery, same event in explorer or read API | Demo steps 4 (registration), 6 (ingest and delivery), 8 (receiver check), 10 (same event id in webhook body and `/v1/events/{id}`) | `docs/evidence/sow2-d3-demo-output-local-2026-12-20.txt` |
| Success target: at least one active webhook registration demonstrated | Registration `b81cac09-210c-47c8-b7b0-8f27641c5d38` (demo step 4), active, delivering | demo steps 4–8 |
| Success target: at least three distinct event types or contracts | 3 contracts with events in the run: `CDLZFC3…` (`fee`, `transfer`), `CAYPAQ…` (`rested`, `settled`, `filled`, `top_changed`), `CBIELTK…` (`transfer`, `approve`, `mint`, `burn`). A fourth registered contract, `CD7F3…`, had no events in the run | demo step 8: `distinct contracts received: 3` |
| Success target: documented payload examples for decoded and raw | `docs/webhooks.md`, from the demo output | `docs/webhooks.md` |
| Retries and error handling | Up to 8 attempts with a 10 s to 1 h schedule. A transport failure pauses the rest of the endpoint's batch. HTTP 500 retries only that delivery | demo step 8: `events answered 500 then delivered on retry: 10`; unit tests in `dispatch_test.go` |
| Scoped rate limits | Per registration: 20 requests per second by default. Global concurrency: 8 | `config/config.go` (`WEBHOOK_RATE_PER_SECOND`, `WEBHOOK_CONCURRENCY`); test `TestConcurrentSendsDeliverEachEventOnce` |
| Signed payloads | HMAC-SHA256 over `timestamp.body` in `X-Naralabs-Signature`; the demo checks every request at receipt | demo step 8: `bad signatures: 0`; `signing_test.go` |
| Regression tests for ingest, replay, and webhook dispatch | Existing ingest and replay tests still pass. New tests cover matching, dispatch, retries, pausing, redirect refusal, private-address refusal, and Postgres claim and idempotency | `go test -race ./...`, section 4 |
| API docs, operator runbook | OpenAPI in `/openapi.yaml` and `/docs` (Huma). Runbook section 10 | `docs/runbook-indexer.md` §10 |

## 2. Design

- **Outbox in Postgres.** Matching runs in the ingest pass, after events are stored and before the cursor moves. Each match is one row in `webhook_deliveries`, unique per (endpoint, event). A retried batch cannot send an event twice.
- **Separate dispatcher.** It runs in the worker, in its own goroutine, so a slow receiver cannot delay ingest.
- **Claiming with a lease.** `FOR UPDATE SKIP LOCKED` plus a lease in `next_attempt_at` lets one dispatcher hold a row while sending. If it crashes, the row is sent again after the lease expires.
- **Payload stored once.** The body is written when the delivery is queued, so every retry sends the same bytes.
- **Start at registration.** A registration records the ledger the cursor was at. Only later ledgers are delivered. Re-ingest of older ledgers (reorg rescans) cannot produce a delivery.
- **SSRF guard.** The dialer resolves the host and connects to the resolved IP after checking it is public. Redirects are not followed.

## 3. Demo

Command (local stack, receiver bound to the Docker bridge gateway):

```bash
BASE_URL=http://127.0.0.1:8080 PG_CONTAINER=naralabs-postgres DEMO_WAIT=900 FAIL_EVERY=4 \
  ./scripts/webhook-demo.sh
```

Output of the passing run: `docs/evidence/sow2-d3-demo-output-local-2026-12-20.txt`.

Key results from that run:

- Registration with 4 contracts, `start_ledger` 6347282. Pause and resume work.
- 177 requests received by the receiver. 44 of them answered 500 on purpose, to show retries.
- 0 bad signatures. 133 distinct events received from 3 contracts. 0 delivered events missing at the receiver.
- 10 events answered 500 and then delivered on a later attempt.
- A raw payload (`event.raw`, `transfer` on `CBIELTK…`) and a decoded payload (`event.decoded`, `fee` on `CDLZFC3…`) are shown in full.
- The decoded event `0027261385788358656-0000000000` appears in the webhook body and in `/v1/events/{id}` with the same contract, ledger, event type (`fee`), and summary (`fee: amount=200`).
- The demo deletes its registration and demo account on exit.

## 4. Automated tests

```bash
go test -race -count=1 ./...
WEBHOOK_TEST_POSTGRES_URL='postgres://…/atlas_webhook_test?sslmode=disable' \
  go test -race -count=1 ./internal/module/webhook/repository/
```

- `internal/module/webhook/service`: signing and verification (tampering, wrong secret, stale and future timestamps), private-address classification, retry schedule, endpoint validation (scheme, credentials, literal private IPs, contract IDs, event names, limits), ownership, matching (start ledger, contract, event name, one row per endpoint and event), payload shape for decoded and raw, dispatch (signed delivery, retry then failure, transport-failure pause, HTTP-error no pause, private target refused, redirect not followed, concurrent sends).
- `internal/module/webhook/repository` (Postgres): owner-scoped CRUD, idempotent enqueue, lease so a claimed row is not claimed twice, paused endpoints are not claimed, delivery log.
- `config`: the new settings and their defaults.

All of these passed on 2026-12-20. The full suite, including the existing ingest and replay tests, passed with `-race`.

## 5. Problems found and fixed during validation

These were found by running the demo or the Postgres tests. Each was fixed before the passing run.

1. **Empty `event_names` stored as NULL.** A nil Go slice became SQL NULL, which the NOT NULL column rejected. Fixed in the repository. The Postgres test caught it.
2. **The worker could not reach the receiver.** The worker runs in a container, so `127.0.0.1` pointed at the container itself. The demo now binds the receiver to the Docker bridge gateway, and the worker reaches it as `host.docker.internal` (`extra_hosts: host-gateway` in compose).
3. **`created_at` was `0001-01-01`.** The event's ingest time was not set yet when the delivery was queued. It now uses the queue time.
4. **A single HTTP 500 paused the whole batch for that registration.** Pausing is now only for transport failures (no HTTP response). An HTTP error affects only its own delivery.
5. **Sending was sequential.** At 200 ms of network latency, one sender manages about 5 requests per second, which is below the rate of busy contracts. Sends now run in parallel, up to 8 at a time, with the per-registration rate still applied.
6. **The demo's signature check used the verification time.** Requests sent more than 5 minutes earlier were flagged. The check now uses the time the receiver got the request. This was a bug in the demo, not in the service.
7. **The demo's progress count used the newest 200 rows.** On a busy registration, the newest rows are still pending, so the count was misleading. Progress is now counted at the receiver.

## 6. Open items

1. **VPS.** The code is deployed and migration `010_webhooks` has run. No webhook registration exists on the VPS, and no live delivery has been run there. A live demo needs a receiver the VPS can reach over HTTPS. The local demo uses a private receiver, which the VPS must not allow by default.
   **Public HTTPS (Week 3 test, 2026-12-21).** The local stack delivered to an HTTPS URL on the public internet: a Cloudflare quick tunnel (`cloudflared` 2026.12.2) exposed a receiver on the laptop at `127.0.0.1:9101`. The endpoint was registered with `https://` through the API, with default settings (`WEBHOOK_ALLOW_HTTP=false`, `WEBHOOK_ALLOW_PRIVATE_TARGETS=false`). 2,500 decoded events for one busy testnet contract were delivered with HTTP 2xx and `X-Naralabs-Signature` headers. Deliveries were still pending when the endpoint was removed. The tunnel passes payloads through Cloudflare, so the test used public testnet data only. The endpoint and tunnel were then removed. Two older endpoints that pointed at a private receiver were paused because they flooded the dispatcher with retries.
2. **Secrets in plain text.** The signing secret is stored in `webhook_endpoints.secret`. Encrypting it at rest is needed before a wider release. Documented in `docs/webhooks.md`.
3. **No redeliver call and no retention policy** for the delivery log. Both are documented.
4. **Screenshots.** The SOW lists screenshots as an evidence type. They are in the completion report, not in this repository: the Postman steps (create, list, pause, delete), the delivery log, the receiver payload, and the read API view of the same event.
