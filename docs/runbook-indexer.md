# Indexer Runbook (SOW 2 · Deliverable 1)

Operator guide for the Soroban event indexer: start, health checks, recovery, backfill, and replay. Every behavior below is taken from the code in this repository.

## 1. Components

| Process | Command | Role |
| --- | --- | --- |
| Ingest worker | `./bin/atlas worker` | Polls Stellar RPC for events from `WATCHED_CONTRACTS` (or all contracts when empty), decodes at ingest, persists to ClickHouse, advances the cursor. |
| HTTP API | `./bin/atlas server` | Read API (`/v1/events`, `/v1/stats`, …). Reads only. |
| Backfill | `./bin/atlas backfill` | One-shot historical fetch over a ledger range. Resumable. |
| Replay | `./bin/atlas replay` | Re-runs decode over events already stored. Used after a schema change. |

Storage:
- **Postgres**: registry (schemas), `ingest_state` (indexer cursor), `backfill_state` (backfill progress).
- **ClickHouse**: `events`, `event_addresses`, `token_events`.

Each row in `events` carries `semantic_decoded`, `decoded_event_name`, `schema_version`, `decode_summary`, and `decoded_fields_json`. The read API exposes this as `decode_status` (`decoded` or `raw`).

## 2. Start

Docker Compose (full stack):

```bash
cp .env.example .env          # set AUTH_JWT_SECRET; RESEND_API_KEY if email is needed
docker compose up --build -d
docker compose ps             # worker, server, postgres, clickhouse, redis should be healthy/running
curl http://localhost:8080/health
```

Host binaries (databases from compose, processes on the host):

```bash
make docker-db                # postgres + clickhouse only
make run                      # worker (loads .env)
make run-server               # API on :8080
```

Migrations run automatically on worker startup. A failing migration shows up as a worker restart loop. Check `docker logs naralabs-atlas-worker`.

Required for ingest: `RPC_URL` reachable, and `NETWORK` set to the network being indexed. `WATCHED_CONTRACTS` is empty by default, which means index all contracts. Set it to a comma-separated list of contract IDs to narrow the scope.

The intake budget is off by default (`INGEST_DAILY_EVENT_BUDGET=0`). When it is on, events beyond the budget are not stored. See section 4a.

## 3. Health and lag

Operator visibility is on `/v1/stats`, not `/health`.

```bash
curl -s "http://localhost:8080/v1/stats?network=mainnet" | jq
```

| Field | Meaning |
| --- | --- |
| `last_ingested_ledger` | Newest ledger present in storage. |
| `chain_head_ledger` | Latest ledger reported by RPC. |
| `ingest_lag_ledgers` | `chain_head_ledger - last_ingested_ledger`. Absent when the head is unknown. |
| `last_indexed_at` | Timestamp of the most recent indexed event. |
| `events_24h`, `total_events`, `contract_count` | Volume checks. |
| `oldest_stored_ledger` | Start of the retained window. |

`/health` only confirms the HTTP process is alive. It does not report ingest state.

Typical lag guidance: lag stays small and steady while the worker runs. A growing lag means RPC errors or a stalled worker. Check the worker logs for `ingest cycle failed`.

Each ingest cycle logs `ingest cycle completed` with `from_ledger`, `to_ledger`, `latest_ledger`, and `events`.

## 4. Watch configuration

| Setting | Effect | Hot reload |
| --- | --- | --- |
| `WATCHED_CONTRACTS` | Contract IDs to index. Empty means all. | Yes, via SIGHUP |
| `WATCHED_EVENTS` | Event names to keep, matched against the first topic (for example `fee,transfer`). Empty keeps all events. Up to 5 names, letters, digits, and `_`, up to 32 characters each. | Yes, via SIGHUP |
| `POLL_INTERVAL`, `POLL_INTERVAL_MIN`, `POLL_INTERVAL_MAX` | Adaptive poll bounds. | Yes, via SIGHUP |
| `WATCHED_CONTRACT_EVENTS` | Per-contract event names, `CONTRACT:name\|name,CONTRACT:name` (up to 5 names per contract). A listed contract keeps only those names. Watched contracts not listed use `WATCHED_EVENTS`. | Yes, via SIGHUP |
| `INGEST_DAILY_EVENT_BUDGET`, `INGEST_WINDOW_LEDGERS`, `INGEST_CONTRACT_WINDOW_CAP`, `INGEST_NAME_DAILY_BUDGETS` | Intake budget, see section 4a. | No, restart the worker (the budget is built at startup) |
| `NETWORK`, `RPC_URL`, `START_LEDGER`, `RETENTION_LEDGERS` | Network and cold-start behavior. | No, restart the worker |

Reload works in two ways, depending on how the worker runs:

- **Worker on the host** (`make run`): the reload reads `.env` from the working directory. Edit `.env`, then send `kill -HUP <worker-pid>`.
- **Worker in Docker Compose**: the image does not contain `.env`, so a reload only sees the environment the container was created with. Editing `.env` has no effect. Change the value under `x-atlas-env` in `docker-compose.yml` (or the `environment` of the service), then run `docker compose up -d --force-recreate atlas`. Use SIGHUP only for a signal test: `docker kill -s HUP naralabs-atlas-worker`.

After a reload, confirm the log line `config reloaded via SIGHUP` with the new `watched_contracts` value. If the reload fails, the log shows `config reloaded via SIGHUP rejected` and the old config stays active.

The cursor is not reset by a reload or a restart. The worker continues from the last stored ledger.

### Watch example

Index one token contract (mainnet, TREAD) and keep only its `transfer` events:

```bash
# .env (host worker) or the shell (Docker Compose interpolates these into the worker environment)
WATCHED_CONTRACTS=CC6ND3DVRKSSYAZVNRF63XPZUDMPCQPHCMQSTY6FHNM6ZIAAMDOLRENJ
WATCHED_EVENTS=transfer

# Docker Compose: recreate the worker so the new environment is applied
WATCHED_CONTRACTS=CC6ND3DVRKSSYAZVNRF63XPZUDMPCQPHCMQSTY6FHNM6ZIAAMDOLRENJ WATCHED_EVENTS=transfer docker compose up -d atlas
```

Check that the scope applied: after a few minutes, `GET /v1/contracts/<CONTRACT_ID>/events?network=mainnet` returns only `event_type` `transfer` for events ingested since the change. `scripts/watch-replay-demo.sh` runs this check and then restores the default scope. The script defaults to testnet; for mainnet pass `NETWORK=mainnet WATCH_CONTRACT=CC6ND3DVRKSSYAZVNRF63XPZUDMPCQPHCMQSTY6FHNM6ZIAAMDOLRENJ WATCH_EVENT=transfer`.

Limits from the Stellar RPC, enforced by the indexer:
- Up to 5 contract IDs per RPC filter, and up to 5 filters per request. Contracts are grouped by their event-name set, then split into requests of 25 contracts (`stellar.BuildWatchBatches`).
- Up to 5 event names per watch, applied as topic filters inside each filter.
- An event name filter is applied at the RPC, so events that do not match are not fetched or stored.

### 4a. Intake budget

The intake budget caps how many events are stored per day. It is set with `INGEST_DAILY_EVENT_BUDGET` (0 turns it off). Stored events are never deleted by the budget. There is no TTL and no pruning.

How it works:
- A day is split into windows of `INGEST_WINDOW_LEDGERS` ledgers (864 by default, about 72 minutes). The total per window is `daily × window ÷ 17280`. A daily budget of 1,000,000 gives 50,000 per window.
- `INGEST_CONTRACT_WINDOW_CAP` (1000 by default) limits how many events one contract can take in per window.
- `INGEST_NAME_DAILY_BUDGETS` (`name:budget,...`) gives a listed event name a floor. Once that name has appeared in a window, its unused floor stays reserved for it, and other names can use only the rest. A name not listed has no floor. It is taken only from capacity that no listed floor reserves.
- Events are admitted in the order the worker reads them, so the first events in a window use up the total first.
- An event rejected by the budget is not stored, is not counted, and is not sent to webhooks. The cursor still moves past it, so live ingest does not fetch it again. The only exception is the reorg rescan (section 5), which can take in an event rejected earlier in the same window if capacity is free.
- Counters are kept in Postgres table `ingest_quota_usage` (network, window, contract, event name, used). They survive restarts. To inspect a window:

```sql
SELECT window_id, sum(used) AS taken, count(DISTINCT contract_id) AS contracts
FROM ingest_quota_usage WHERE network = 'mainnet' GROUP BY window_id ORDER BY window_id DESC LIMIT 5;
```

Effects to know:
- For a busy network, RPC returns more events than are stored. A watched contract can therefore have gaps in its stored history when a window is full.
- Backfill uses the same budget (section 6). Replay does not take in new events, so it is not affected.
- Changing any of these values needs a worker restart.
- The budget was added after the SOW 2 evidence was recorded. The sample files in `docs/evidence/` were taken without it.

## 5. Cursor and recovery

The cursor is the `last_ledger` value in the Postgres `ingest_state` table, one row per network.

- On restart, the worker resumes from `last_ledger`.
- On first start with no cursor, it uses `START_LEDGER` if set, otherwise `latest - RETENTION_LEDGERS`.
- Periodically (at most once per `REORG_RESCAN_INTERVAL`), the worker re-scans `REORG_WINDOW` ledgers behind the cursor to pick up late or reorganized ledgers. Writes are upserts, so re-scanning does not duplicate events.
- If the RPC endpoint changes mid-pagination, the cycle is abandoned and retried from the same start.

Recovery steps:

1. Restart the worker: `docker compose restart atlas`, or stop and start `make run`. It resumes from the cursor.
2. If a ledger range was skipped, run a backfill for that range (section 6). Do not edit `ingest_state` by hand.
3. Check `/v1/stats` and confirm `ingest_lag_ledgers` falls back to a small value.

## 6. Backfill

Fetches events from RPC for a fixed ledger range and writes them through the same decode path as live ingest.

```bash
./bin/atlas backfill --from-ledger 1000000 --to-ledger 1010000
./bin/atlas backfill --from-ledger 1000000            # --to-ledger 0 (default) means latest
```

Behavior:
- Progress is stored in Postgres `backfill_state`, with `next_ledger`, `from_ledger`, `to_ledger`, and `status`.
- If the command is interrupted, re-running it resumes from `next_ledger`.
- Batch and pacing are controlled by `BACKFILL_BATCH_SIZE` and `BACKFILL_REQUEST_INTERVAL`.
- Horizon metadata comes from `HORIZON_URL`.
- Backfill is subject to the intake budget (section 4a). For a range in which the budget was reached, storage holds only the admitted events, not every event RPC returns. Do not describe such a range as complete. Compare with RPC only for a range where the budget did not bind.
- To store every event in a range regardless of the budget, run with `INGEST_DAILY_EVENT_BUDGET=0 ./bin/atlas backfill ...`. This stores more data and is an operator decision.

## 7. Replay after a schema change

Replay re-runs level 2 and level 3 decoding over events already stored in ClickHouse. It does not fetch from RPC. Use it when a schema is added or updated and historical events should show the new decoded output.

```bash
./bin/atlas replay --from-ledger 1000000 --to-ledger 1010000
```

Steps for a schema update (as in `scripts/watch-replay-demo.sh`):

1. Pick the ledger range to replay, for example the ledger of one stored event (`GET /v1/contracts/<CONTRACT_ID>/events?event_type=<name>&page_size=1`). Use an explicit range.
2. Note the current decoded output for that event: `GET /v1/events/<EVENT_ID>` shows `schema_version`, `decoded_event_name`, and `decoded_fields`.
3. Publish the new version. Only one `published` schema with `trust_tier = verified` may exist per contract, network, and event name. So archive the old version first (`status = 'archived'`), then publish the new version (`status = 'published'`). Decoding uses the highest published version.
4. Run replay over the range (`./bin/atlas replay --from-ledger L --to-ledger L`, or `docker exec naralabs-atlas-worker /app/atlas replay ...` in Docker Compose).
5. Query the same event again. `schema_version` and `decoded_fields` now show the new version.

To roll back, remove the new version, set the old version back to `published`, and replay the same range again.

Replay is idempotent, so running it twice on the same range gives the same rows.

Always pass an explicit `--to-ledger`. With `--to-ledger 0` (open-ended), replay stops at the first gap of `REPLAY_BATCH_SIZE` ledgers with no stored events, so it can finish early.

Requirements: Postgres (registry) and ClickHouse must be reachable.

Replay is idempotent. Re-running the same range produces the same rows.

To verify a replay, query the same event before and after:

```bash
curl -s "http://localhost:8080/v1/events?network=mainnet&decode_status=decoded&page_size=5" | jq
```

## 8. Querying indexed events

```bash
# All events, with paging
curl -s "http://localhost:8080/v1/events?network=mainnet&page=1&page_size=20"

# Only decoded events
curl -s "http://localhost:8080/v1/events?network=mainnet&decode_status=decoded"

# Only raw events (no matching schema)
curl -s "http://localhost:8080/v1/events?network=mainnet&decode_status=raw"

# Events for one contract, filtered by event type
curl -s "http://localhost:8080/v1/contracts/<CONTRACT_ID>/events?network=mainnet&event_type=transfer"
```

`page` is 1-based, and `page_size` is capped at 100.

## 9. Known limits (MVP)

- `/health` is a liveness check only. Ingest health is read from `/v1/stats`.
- Replay and backfill run as separate processes. Stop the worker first if they touch the same range, to avoid competing writes.
- Live continuous ingest depends on the RPC endpoint. Use `RPC_FALLBACK_URLS` for failover.
- Each RPC fetch stops at `INGEST_PAGE_LIMIT` events. The cursor moves only to the last ledger actually read, so the next cycle continues from there. If a single ledger holds more events than that limit, the worker logs `ingest made no ledger progress` and holds the cursor, and backfill fails with `backfill stalled`. Raise `INGEST_PAGE_LIMIT` to clear it.
- Watch scope changes (`WATCHED_CONTRACTS`, `WATCHED_EVENTS`, `WATCHED_CONTRACT_EVENTS`) apply to new ingest only. Events already stored outside the new scope stay in storage. Use the read API filters to hide them.
- The intake budget can leave gaps in stored history (section 4a). This is intended. It is not a fault, but it means stored counts are below RPC counts on a busy network.
- `events` is a `ReplacingMergeTree`. Re-ingest (reorg rescans, backfill, replay) can write the same event more than once until ClickHouse merges. The read API uses `FINAL`, so counts and pages are deduplicated, at some query cost.

## 10. Webhooks (decoded event delivery)

Integrator guide: [docs/webhooks.md](webhooks.md). This section covers operating the feature.

**Where it runs.** Only events admitted by the intake budget (section 4a) are stored and queued. The worker matches each newly stored event to active registrations and writes one row per match to `webhook_deliveries`. A dispatcher goroutine in the same worker sends them. Ingest is never blocked by a slow receiver. Matching is part of the ingest pass, so an event is queued before the cursor moves past it. If queueing fails, the cycle is retried, and per-event uniqueness prevents duplicates.

**Settings** (all optional, defaults in `config/config.go`):

| Variable | Default | Meaning |
|---|---|---|
| `WEBHOOK_ALLOW_HTTP` | `false` | Allow `http://` targets. Local demos only. |
| `WEBHOOK_ALLOW_PRIVATE_TARGETS` | `false` | Allow private and loopback addresses. Local demos only. Enabling it on a shared host lets endpoints reach internal services. |
| `WEBHOOK_RATE_PER_SECOND` | `20` | Requests per second to one registration. |
| `WEBHOOK_CONCURRENCY` | `8` | Requests in flight across all registrations. |
| `WEBHOOK_DISPATCH_BATCH` | `50` | Deliveries claimed per pass. |
| `WEBHOOK_MAX_ENDPOINTS_PER_USER` | `10` | Registrations per account. |

Both target flags must stay `false` in production.

**Checks.**

```bash
# Queue and outcome counts per status
docker exec naralabs-postgres psql -U atlas -d atlas -c "
  SELECT status, COUNT(*) FROM webhook_deliveries GROUP BY status;"

# Oldest pending delivery (a growing age means the dispatcher is behind or a receiver is failing)
docker exec naralabs-postgres psql -U atlas -d atlas -c "
  SELECT MIN(created_at) AS oldest_pending FROM webhook_deliveries WHERE status = 'pending';"

# Failures in the worker log
docker logs --since 10m naralabs-atlas-worker 2>&1 | grep 'webhook delivery failed'
```

**Common problems.**

- *Registration returns 422 "url must use https"*: the URL is `http://` and `WEBHOOK_ALLOW_HTTP` is off.
- *Registration returns 422 "private and loopback addresses are not allowed"*: the URL is a literal private IP. Hostnames that resolve to private addresses are refused at send time, not at registration.
- *Deliveries stay `pending` with `attempts = 0`*: the dispatcher is not running, or the endpoint is paused (`active = false`). Check the worker log for `webhook dispatch pass failed`.
- *Deliveries fail with `connection refused` or timeouts*: the receiver is down or unreachable from the worker. The registration's remaining deliveries wait 5 s between passes. They are not dropped.
- *Deliveries fail with `receiver returned HTTP 500`*: the receiver is failing. Each delivery retries on the schedule in `docs/webhooks.md`. After 8 attempts a delivery is `failed` and is not sent again.
- *A delivery is missing*: check that the contract is in the worker's ingest scope (`WATCHED_CONTRACTS`, `WATCHED_CONTRACT_EVENTS`). An event outside that scope is never stored and never queued. Also check the intake budget (section 4a): an event rejected for the budget is never stored and never queued. Query `ingest_quota_usage` for its window and contract.

**Recovering.** There is no redeliver command. For a `failed` delivery, the receiver can fetch the event from `/v1/events/{id}` and reconcile on its side. Deleting a registration removes its pending deliveries.

**Known limits.** The signing secret is stored in plain text. Replay and backfill never queue webhooks. The delivery log has no retention policy yet.
