# SOW 2 · Deliverable 1: Soroban Event Indexer · Evidence

Written for: Instawards ambassador reviewer checking SOW 2 Deliverable 1.

## 1. Deliverable requirements and evidence

| SOW 2 requirement (D1) | Evidence | Where |
| --- | --- | --- |
| Production indexer ingests Soroban events from Stellar RPC and persists them | Live stats: `last_ingested_ledger` advancing, `ingest_lag_ledgers` 0–1 | §3, demo step 2 |
| Decode at ingest when a SEP-0048 schema matches | Live events with `decode_status=decoded` (for example `fee: amount=-5025`) | §3, demo step 3 |
| Cursor management | Worker resumes from the `ingest_state` cursor; cursor advances only to the last ledger actually read | `docs/runbook-indexer.md` §5; `internal/client/stellar/resilient_client.go` |
| Decode status per event (decoded vs raw) | `decode_status` filter and label on every event item | §3, demo steps 3–4 |
| Operator visibility (latest indexed ledger, ingest lag, health or stats) | `/v1/stats` returns last ingested ledger, chain head, lag, and last indexed time | §3, demo step 2 |
| Paginated events API with decode status | `page` and `page_size`; page 2 returns different items than page 1 | §3, demo steps 3–5 |
| Documented backfill or replay CLI for a defined ledger range | `atlas backfill` and `atlas replay` run on a fixed range and complete | §3, demo steps 6–7; `docs/runbook-indexer.md` §6–7 |
| Architecture and runbook for start, recovery, and backfill entry points | Runbook sections 2 (start), 5 (recovery), 6 (backfill), 7 (replay) | `docs/runbook-indexer.md` |
| API documentation | OpenAPI at `/openapi.yaml` and `/docs` documents `/v1/events`, `/v1/events/{id}`, `/v1/contracts/{id}/events`, `/v1/stats`, and `decode_status` | `http://localhost:8080/docs` |
| Source code repository | Repository `naralabs-atlas`; D1 code in `internal/module/ingest`, `internal/module/explore`, `internal/client/stellar`, `internal/client/horizon`, `cmd/backfill`, `cmd/replay` | Commit `639a9f0` on `origin/main` (see §5) |
| Automated tests | `go test ./...` passes; new regression tests for paging, cursor parsing, backfill, and replay | Test output in §4 |
| Demonstration script | `scripts/indexer-demo.sh` | Repository |

## 2. How to reproduce

```bash
docker compose up --build -d          # full stack
make build
BASE_URL=http://localhost:8080 ./scripts/indexer-demo.sh
```

## 3. Demonstration output

Captured from a live run against the Atlas stack on Stellar testnet (interim rerun, 2026-12-17, 04:52 WIB, local stack). Committed in `8b88bd5`. Full output: [sow2-d1-demo-output.txt](sow2-d1-demo-output.txt). A final rerun after the sprint window (2026-12-19) replaces this run.

- **Ingest and stats** (step 2): 5,620,002 total events; last ingested ledger 6286850, chain head 6286852, lag 2 ledgers at the start of the run.
- **Decoded events** (step 3): 3,741,927 decoded events. Sample: `fee` events with decoded `amount` (for example `fee: amount=-4845`).
- **Raw events** (step 4): 1,878,270 raw events. Sample: `pyth_relayed` and `score_change`, which have no registered schema.
- **Pagination** (step 5): page 1 and page 2 return different first items.
- **Backfill CLI** (step 6): range 6286822–6286847 completed.
- **Replay CLI** (step 7): same range completed; 2,356 events re-decoded, no scval failures.
- **Post-run stats** (step 8): 5,620,371 total events, lag 1 ledger, ingest running.

Earlier run for reference: 2026-12-14, 19:17 WIB, testnet, 248,208 decoded and 114,360 raw events. That run also logged a non-fatal Horizon warning (`decode horizon page: context deadline exceeded`). The 2026-12-17 run logged no such warning.

## 4. Verification beyond the demo

- **Backfill completeness.** For ledgers 6242000–6242200, the RPC returns 11,256 distinct events. After backfill, ClickHouse holds 11,256 distinct event IDs for the same range. Counts match.
- **Replay range.** Replay of ledgers 6206582–6242301 completed with exit 0 in 68 seconds, processing 150,345 events.
- **Read API counts.** The events and stats endpoints use `FINAL`, so counts are deduplicated. Before this change, `total_events` double-counted re-written events.
- **Unit and regression tests.** `go test ./...` passes. Regression tests cover:
  - Ingest does not advance past unread events when the page limit is hit.
  - RPC `<TOID>-<index>` cursors parse to the correct ledger.
  - Backfill reads every page of a window, and fails loudly on a ledger larger than the page limit.
  - Replay advances through dense ledgers without re-processing.
  - Horizon cursor uses the TOID form and stops on an empty page.

## 5. Status to 100%

**Status (updated 2026-12-17): code and live ingest are fixed and committed (`639a9f0`, on `origin/main`). The three-day sprint evidence is still running and is the only open item.**

| Item | Status | Evidence / what closes it |
| --- | --- | --- |
| Worker runs the current code | Done | Image rebuilt from current source and recreated 2026-12-15 11:53 UTC |
| Server runs the current code | Done | Image rebuilt and recreated 2026-12-15 11:11 UTC; Docker health check `healthy` (check changed from HEAD to GET) |
| Ingest keeps up with chain head | Done | Lag 1 ledger at 11:53 UTC. One cycle ingested 1,009,845 events (6248761 to 6262075) in about 3 minutes |
| Cursor never skips unread events | Done | `TestIngestOnceCursorDoesNotSkipBusyBatch` fails on the old code and passes now. Each contract batch keeps its own position; the cursor is the lowest of them |
| Reorg rescan bounded to its window | Done | `TestFetchWindowEventsStopsAtWindowEnd`. Before the fix a 12-ledger rescan paged to chain head and ran for more than 10 minutes |
| Schema lookups cached on ingest path | Done | `TestSchemaAdapterCachesListByContract`. Before the fix, one database query per event |
| Gap from earlier cursor bug re-read | Done | `atlas backfill` over 6206582–6248760 completed 2026-12-15 11:52 UTC (`backfill completed`) |
| Backfill completeness spot check | Done | Ledgers 6242000–6242200 (2026-12-15 recount): RPC `getEvents` returns 11,256 distinct event IDs over 2 pages, ClickHouse has 11,256 distinct IDs for the same range. Match |
| Restart and recovery | Partly done | Worker restarts with `restart: unless-stopped`. The 2026-12-15 outage (03:55 UTC) was a host reboot, not a crash. The `@reboot` and 10-minute cron job now runs `docker compose up -d` if the worker or server is down |
| Hot reload (runbook §4) | Done | Local worker, `.env` changed `POLL_INTERVAL` 5s to 7s, SIGHUP: `config reloaded via SIGHUP` with `poll_interval: 7s`. In Docker, change the compose env and recreate (runbook §4) |
| Sprint-long ingest evidence | Open, time-bound | Sprint length is 3 days (decided 2026-12-17; previously planned as 1 week). SOW 2 puts Deliverable 1 in Week 1 of its breakdown (section 5.1), and gives no end date (sprint start date is blank). **Primary evidence source is the production VPS** (Tencent Cloud, host `VM-19-150-ubuntu`, public URL `https://atlas.naralabs.io`). Its sampler runs from `@reboot` and every 10 minutes, and writes to `docs/evidence/ingest-samples-vps.csv` on the VPS. VPS window: 2026-12-16 15:15 UTC to 2026-12-19 15:15 UTC. Known VPS gaps, kept in the file and not removed: 3 samples with no lag value (2026-12-16 17:08, 17:36, and 20:03 UTC), and 12 samples with no decoded count, because the public endpoint timed out. The laptop sampler is a secondary record. Its clean window ran from 2026-12-15 11:54 UTC, with a gap from 03:56 to 10:16 UTC on 2026-12-15 (77 `down` samples, host reboot) and a second reboot about 22:31 UTC on 2026-12-15 (one `down` sample). Lag fell back to 0–2 within about 5 minutes after each reboot. Both gaps stay in the file. Close when the VPS window reaches its end with lag 0–1 throughout (check `ingest_lag_ledgers` in the CSV). **Interim evidence (committed 2026-12-17, 04:42 WIB):** both CSVs run up to 2026-12-16 21:40 UTC. The final evidence is added after the window ends on 2026-12-19 15:15 UTC. |
| Scoped network | Decided | Testnet (`NETWORK=testnet`) is the network for this sprint. Mainnet is not indexed in this sprint, even though the `ingest_state` table has a mainnet row. |
| Source committed | Done | Commit `639a9f0` (indexer fixes and this evidence) is on `origin/main`. Sampler OUT_FILE change is in `321cbcb`. Evidence CSVs are not committed yet; they are committed after the sprint ends and the owner accepts |
| Schema source | Known | Decoded events come from community-sourced schemas loaded from `scripts/seed-production-registry.sql`. Describe this in the submission |
| Screenshots | Not required for D1 | Required for D3 |

**Not 100% yet.** Open items:
1. Sprint-long window: the VPS window runs until 2026-12-19 15:15 UTC (3 days). Re-run `scripts/indexer-demo.sh` at the end so the demo output matches the final state. `docs/evidence/sow2-d1-demo-output.txt` is the interim rerun from 2026-12-17 (`8b88bd5`).
2. Evidence CSVs: `ingest-samples-vps.csv` (VPS) and the laptop `ingest-samples.csv` are not committed. Commit them after the sprint ends and the owner accepts. Source code is already committed (`639a9f0`).

Fixes in this round, verified in tests and against live data:
- Cursor never jumps past unread events. Each contract batch keeps its own position, and the cursor is the lowest of them (`ingest_worker_service.go`).
- Reorg rescan and backfill windows stop at the window end, not at the chain head (`backfill_service.go`).
- Schema lists cached for 30 seconds on the ingest path (`schema_adapter.go`).
- Page limit raised to 10,000, the RPC maximum (`docker-compose.yml`, `config.go`).
- Cursor no longer jumps to the chain head when the page limit is reached (`resilient_client.go`).
- RPC `<TOID>-<index>` cursors parse to the right ledger (`stellar_rpc_client.go`).
- Backfill and reorg rescans follow pagination and fail loudly on an oversized ledger (`backfill_service.go`, `ingest_worker_service.go`).
- Replay advances by ledger, not by event count (`replay_service.go`).
- Horizon cursor uses the TOID form and stops on an empty page (`horizon_client.go`).
- Read API uses `FINAL` so duplicate rows from re-ingest are not counted.

Known limits, documented in the runbook §9:
- A ledger with more events than `INGEST_PAGE_LIMIT` stops ingest with a visible `no ledger progress` warning. It does not skip events.
- Re-ingest can write duplicate rows until ClickHouse merges them. The read API hides them.
