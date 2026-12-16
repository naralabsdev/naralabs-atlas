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

## 3. Health and lag

Operator visibility is on `/v1/stats`, not `/health`.

```bash
curl -s "http://localhost:8080/v1/stats?network=testnet" | jq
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
| `POLL_INTERVAL`, `POLL_INTERVAL_MIN`, `POLL_INTERVAL_MAX` | Adaptive poll bounds. | Yes, via SIGHUP |
| `NETWORK`, `RPC_URL`, `START_LEDGER`, `RETENTION_LEDGERS` | Network and cold-start behavior. | No, restart the worker |

Reload works in two ways, depending on how the worker runs:

- **Worker on the host** (`make run`): the reload reads `.env` from the working directory. Edit `.env`, then send `kill -HUP <worker-pid>`.
- **Worker in Docker Compose**: the image does not contain `.env`, so a reload only sees the environment the container was created with. Editing `.env` has no effect. Change the value under `x-atlas-env` in `docker-compose.yml` (or the `environment` of the service), then run `docker compose up -d --force-recreate atlas`. Use SIGHUP only for a signal test: `docker kill -s HUP naralabs-atlas-worker`.

After a reload, confirm the log line `config reloaded via SIGHUP` with the new `watched_contracts` value. If the reload fails, the log shows `config reloaded via SIGHUP rejected` and the old config stays active.

The cursor is not reset by a reload or a restart. The worker continues from the last stored ledger.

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

## 7. Replay after a schema change

Replay re-runs level 2 and level 3 decoding over events already stored in ClickHouse. It does not fetch from RPC. Use it when a schema is added or updated and historical events should show the new decoded output.

```bash
./bin/atlas replay --from-ledger 1000000 --to-ledger 1010000
```

Always pass an explicit `--to-ledger`. With `--to-ledger 0` (open-ended), replay stops at the first gap of `REPLAY_BATCH_SIZE` ledgers with no stored events, so it can finish early.

Requirements: Postgres (registry) and ClickHouse must be reachable.

Replay is idempotent. Re-running the same range produces the same rows.

To verify a replay, query the same event before and after:

```bash
curl -s "http://localhost:8080/v1/events?network=testnet&decode_status=decoded&page_size=5" | jq
```

## 8. Querying indexed events

```bash
# All events, with paging
curl -s "http://localhost:8080/v1/events?network=testnet&page=1&page_size=20"

# Only decoded events
curl -s "http://localhost:8080/v1/events?network=testnet&decode_status=decoded"

# Only raw events (no matching schema)
curl -s "http://localhost:8080/v1/events?network=testnet&decode_status=raw"

# Events for one contract, filtered by event type
curl -s "http://localhost:8080/v1/contracts/<CONTRACT_ID>/events?network=testnet&event_type=transfer"
```

`page` is 1-based, and `page_size` is capped at 100.

## 9. Known limits (MVP)

- `/health` is a liveness check only. Ingest health is read from `/v1/stats`.
- Replay and backfill run as separate processes. Stop the worker first if they touch the same range, to avoid competing writes.
- Live continuous ingest depends on the RPC endpoint. Use `RPC_FALLBACK_URLS` for failover.
- Each RPC fetch stops at `INGEST_PAGE_LIMIT` events. The cursor moves only to the last ledger actually read, so the next cycle continues from there. If a single ledger holds more events than that limit, the worker logs `ingest made no ledger progress` and holds the cursor, and backfill fails with `backfill stalled`. Raise `INGEST_PAGE_LIMIT` to clear it.
- `events` is a `ReplacingMergeTree`. Re-ingest (reorg rescans, backfill, replay) can write the same event more than once until ClickHouse merges. The read API uses `FINAL`, so counts and pages are deduplicated, at some query cost.
