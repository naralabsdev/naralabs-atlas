# SOW 2 · Deliverable 2: Event Monitoring and Indexer Operations · Evidence

Written for: Instawards ambassador reviewer checking SOW 2 Deliverable 2.

**Status (2026-12-29): complete on mainnet.** Watch configuration, reload with a changed value (host worker on mainnet, 2026-12-29: `POLL_INTERVAL` 5s to 7s and back, each change logged as `config reloaded via SIGHUP`), and replay after a schema change (mainnet, 2026-12-28: [sow2-d2-demo-output-mainnet-2026-12-28.txt](sow2-d2-demo-output-mainnet-2026-12-28.txt)). The testnet runs below are kept as history.

Status (2026-12-20): done against the SOW 2 targets. Implemented and demonstrated on the local stack (testnet, `scripts/watch-replay-demo.sh`, 2026-12-17). The SOW does not require production deployment for D2. The D2 code is deployed to the VPS (2026-12-20, 03:24 UTC, see `sow2-d1-evidence.md` section 6). `WATCHED_CONTRACTS` and `WATCHED_EVENTS` are empty on the VPS, so production ingest scope is unchanged. The watch and schema-change demo was run on the local stack only. It was not repeated on production, because it temporarily archives and republishes a production schema and changes the ingest scope.

## 1. Deliverable requirements and evidence

| SOW 2 requirement (D2) | Evidence | Where |
| --- | --- | --- |
| Contract watch configuration: network, contract ID | `NETWORK`, `WATCHED_CONTRACTS` (comma-separated contract IDs) | `docs/runbook-indexer.md` §4 |
| Contract watch configuration: optional event filters | `WATCHED_EVENTS` (event names, matched on the first topic at the RPC). Demo keeps only `fee` events for one contract | §3, demo step 1; runbook §4 |
| Reload watch settings without restart | SIGHUP re-reads `WATCHED_CONTRACTS`, `WATCHED_EVENTS`, and poll settings. Docker Compose applies the watch env on recreate | runbook §4 |
| Backfill for a ledger range | `atlas backfill --from-ledger --to-ledger` (D1, unchanged) | runbook §6 |
| Replay after a schema update | Demo publishes schema v2, replays a fixed ledger range, and the decoded output changes (`amount` to `fee_amount`, `schema_version` 1 to 2). Then rolls back | §3, demo steps 3–7; runbook §7 |
| Idempotency or reorg behavior, as implemented | Runbook §5 (reorg rescan window) and §9 (replay is idempotent; duplicates merge in ClickHouse; read API uses `FINAL`) | `docs/runbook-indexer.md` |
| At least one documented watch configuration | Watch example in runbook §4, applied and checked by the demo | runbook §4 "Watch example" |
| Successful replay of a defined ledger range after a schema change | Demo steps 5–6 (replay of ledger 6296396) | §3 |
| Published runbook for watch, backfill, and replay | `docs/runbook-indexer.md` §4, §6, §7 | Repository |
| Automated tests for replay and cursor behavior | Replay after schema change; event filter construction; config limits; cursor safety (D1) | §4 |
| Demonstration | `scripts/watch-replay-demo.sh`, output in `sow2-d2-demo-output.txt` | Repository |

## 2. How to reproduce

```bash
docker compose up --build -d              # full stack, testnet
BASE_URL=http://localhost:8080 ./scripts/watch-replay-demo.sh
```

The demo changes the local worker's watch scope for about 90 seconds, changes the local registry (archives schema v1, publishes v2), and restores both at the end. It does not touch the VPS.

## 3. Demonstration output

Run on 2026-12-17 (local stack, testnet). Full output: [sow2-d2-demo-output.txt](sow2-d2-demo-output.txt).

- **Watch applied** (step 1): worker recreated with `WATCHED_CONTRACTS=CDLZFC3SYJYDZT7K67VZ75HPJVIEUVNIXF47ZG2FB2RMQQVU2HHGCYSC` and `WATCHED_EVENTS=fee`. 100 events ingested after the change, all with event type `fee`.
- **Before the schema change** (step 3): event on ledger 6296396, `schema_version` 1, `decoded_fields` `{"amount": "-4815"}`.
- **Schema change** (step 4): v1 archived, v2 published with the field renamed to `fee_amount`. The registry allows one published verified schema per event name, so v1 is archived first.
- **Replay** (step 5): `decoder replay completed` for ledger 6296396, 0 scval failures.
- **After the schema change** (step 6): `schema_version` 2, `decoded_fields` `{"fee_amount": "-4815"}`.
- **Rollback** (step 7): v2 removed, v1 set back to published, replay again. `schema_version` 1, `decoded_fields` `{"amount": "-4815"}`.

The replay event count printed in the log differs between runs (110, then 165) for the same ledger. That number is the count of events sent to the upsert in that run (`replay_service.go`), not the number of stored rows. Checked on 2026-12-20 on the local stack: ledger 6296396 holds 115 rows, with no duplicate keys on `(network, contract_id, ledger, id)`, and `FINAL` returns the same 115. Replay is therefore idempotent for this ledger. Why the sent count differs between runs was not determined.

## 4. Verification beyond the demo

- `go test ./...` passes for the whole repository.
- New tests:
  - `TestReplayAfterSchemaChangeUpdatesDecodedOutput`: replay with schema v1, then v2, and the decoded output changes.
  - `TestBuildEventFiltersGroupsContractsFivePerFilter`: 25 contracts become 5 filters of 5 contract IDs.
  - `TestBuildEventFiltersRejectsMoreThanFiveFilters`: a 26-contract batch is rejected before it reaches the RPC.
  - `TestBuildEventFiltersWithEventNames`, `TestEventNameFilterMatchesFirstTopicSymbol`: name filters are valid RPC filters and match only the watched symbol.
  - `TestValidateWatchedEventsLimits`, `TestWatchedEventNamesParsesCSV` (config): at most 5 names, names up to 32 characters of letters, digits, or `_`.

## 5. Bug found and fixed while preparing D2

**Watch lists with more than 5 contracts failed at the RPC.** Each batch of 25 contracts was sent as 25 filters, and Stellar RPC accepts at most 5 filters per `getEvents` request. The Go SDK does not check this, so the error only came from the server.

- Probe against the testnet RPC (run once, then removed): 5 filters returned no error; 6 filters returned `-32602 maximum 5 filters per request`.
- Fix: contract IDs are grouped 5 per filter (`internal/client/stellar/event_filters.go`). A batch of 25 contracts now uses 5 filters, and a batch that would need more is rejected before the request.
- Live check after the fix: six contracts watched on the local worker for about 2.5 minutes. No `maximum 5 filters` error and no `ingest cycle failed` in the log. Events were stored for 3 of the 6 contracts in that window (204, 58, and 2 events). The other 3 had no events in the window.

## 6. Changes in this round

- `config/config.go`: `WATCHED_EVENTS` with validation (at most 5 names, letters, digits, or `_`, up to 32 characters).
- `internal/client/stellar/event_filters.go`: filter construction with contract grouping and event-name topic filters.
- `internal/client/stellar/resilient_client.go`, `stellar_rpc_client.go`, `stellar_dto.go`: `EventNames` carried through the fetch input.
- `internal/module/ingest/service/ingest_worker_service.go`, `backfill_service.go`: event names passed to every fetch (ingest, backfill, reorg rescan).
- `docker-compose.yml`: `WATCHED_CONTRACTS` and `WATCHED_EVENTS` read from `.env` or the shell, default empty (all contracts, all events). **The VPS compose file has local changes. Merge this change there when the sprint ends.**
- `scripts/watch-replay-demo.sh`: watch and schema-change demo, with cleanup.
- `docs/runbook-indexer.md`: watch example, filter limits, schema-update steps, scope-change note.

## 7. Known limits

- Event name filters apply to the first topic only (the event symbol). Filters on later topics or on event data are not supported.
- A watch change applies to new ingest only. Events already stored outside the new scope stay in storage.
- A schema update needs the old version archived first (one published verified schema per event name).
- The VPS runs the D2 code since 2026-12-20 03:24 UTC.

## 8. Open items

1. None for the SOW targets. Production watch scope can be set later through `WATCHED_CONTRACTS` and `WATCHED_EVENTS` in the VPS `.env` when an operator decides it.
2. The D2 code, runbook, and evidence docs are committed. The VPS compose file matches the repository at `ea73e07` (checked 2026-12-20).
