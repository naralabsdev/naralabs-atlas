# SOW 2 · Deliverable 1: Soroban Event Indexer · Evidence

Written for: Instawards ambassador reviewer checking SOW 2 Deliverable 1.

**Status (2026-12-29): complete on mainnet.** The 24-hour mainnet sprint ran from 2026-12-28 09:24:57 UTC to 2026-12-29 09:24:57 UTC with 288 of 288 samples ok, no sampling gaps, and no ingest stalls. The result and the analysis are in [sow2-d1-mainnet-sprint-evidence.md](sow2-d1-mainnet-sprint-evidence.md), and the raw samples are in [ingest-samples-mainnet-sprint-2026-12-28.csv](ingest-samples-mainnet-sprint-2026-12-28.csv). The testnet sections below (sections 3 to 7) are the earlier runs and are kept as history.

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

**Status (updated 2026-12-20): Deliverable 1 is done. Code is committed (`639a9f0`, on `origin/main`). The three-day sprint window ended 2026-12-19 15:15 UTC. Its evidence is the VPS sampler CSV with the gaps listed below, and the closing criterion was chosen on 2026-12-20. The final demo ran on the local stack on 2026-12-20.**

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
| Hot reload (runbook §4) | Done | Testnet, 2026-12-15: local worker, `.env` changed `POLL_INTERVAL` 5s to 7s, SIGHUP: `config reloaded via SIGHUP` with `poll_interval: 7s`. Mainnet, 2026-12-29: host worker, `.env` changed 5s to 7s and back, each reload logged as `config reloaded via SIGHUP` with the new value. In Docker, change the compose env and recreate (runbook §4) |
| Sprint-long ingest evidence | Done with recorded gaps (2026-12-20), see section 7 | Sprint length is 3 days (decided 2026-12-17; previously planned as 1 week). SOW 2 puts Deliverable 1 in Week 1 of its breakdown (section 5.1), and gives no end date (sprint start date is blank). **Primary evidence source is the production VPS** (Tencent Cloud, host `VM-19-150-ubuntu`, public URL `https://atlas.naralabs.io`). Its sampler starts at `@reboot`. A cron job runs `scripts/ingest-sampler-ensure.sh` every 10 minutes and restarts the sampler if it is not running. The sampler loop sleeps 300 s between samples plus request time, so samples are about 5.6 minutes apart (median 336 s in the VPS file), not 10 minutes. It writes to `docs/evidence/ingest-samples-vps.csv` on the VPS. VPS window: 2026-12-16 15:15 UTC to 2026-12-19 15:15 UTC. Known VPS gaps, kept in the file and not removed: 3 samples with no lag value (2026-12-16 17:08, 17:36, and 20:03 UTC), and 12 samples with no decoded count, because the public endpoint timed out. The laptop sampler is a secondary record. Its clean window ran from 2026-12-15 11:54 UTC, with a gap from 03:56 to 10:16 UTC on 2026-12-15 (77 `down` samples, host reboot) and a second reboot about 22:31 UTC on 2026-12-15 (one `down` sample). Lag fell back to 0–2 within about 5 minutes after each reboot. Both gaps stay in the file. Close criterion, as chosen on 2026-12-20: lag must stay at or below 2 ledgers throughout the VPS window, except the recorded gaps (check `ingest_lag_ledgers` in the CSV). Result for the window 2026-12-16 15:15 to 2026-12-19 15:15 UTC (761 samples): 56 samples fall inside the OOM gap (2026-12-18 09:51 to 14:33 UTC). Of the 705 samples outside it, 59 have lag 0, 452 lag 1, 170 lag 2, and 24 have no lag value. Lag never exceeded 2. The 24 empty-lag rows and 110 rows with no `decoded_events` value outside the OOM gap are recorded gaps: the public stats call timed out, and the earlier sampler wrote `ok` with empty fields. The 4 `stats_down` rows outside the OOM gap are also gaps. Lag 2 is about 10 to 20 seconds behind chain head. **Gap accepted (2026-12-18):** the VPS ClickHouse container was killed by the kernel for out-of-memory at 2026-12-18 09:51 UTC. The worker could not write, and the public stats endpoint returned 500. ClickHouse was started again at about 14:33 UTC, with restart policy `unless-stopped`, and lag recovered from 732 ledgers. Rows from 09:51 to 14:31 UTC show health `ok` with empty numeric fields, because the old sampler recorded the process as up even when stats failed. Those rows mean stats unavailable and count as a gap. The sampler now records `stats_down` when the process answers but stats fail, and `down` when it does not answer. The fix is in `scripts/ingest-sampler.sh` and was installed on the VPS at 14:36 UTC. **Interim evidence (committed 2026-12-17, 04:42 WIB):** both CSVs run up to 2026-12-16 21:40 UTC. The final evidence is added after the window ends on 2026-12-19 15:15 UTC. |
| Scoped network | Done | The earlier sprint window (2026-12-16 to 2026-12-19) ran on testnet and is kept as history below. The scoped network is mainnet (`NETWORK=mainnet`) from 2026-12-28, and the 24-hour mainnet sprint is complete (see the status at the top of this file). |
| Source committed | Done | Commit `639a9f0` (indexer fixes and this evidence) is on `origin/main`. Sampler OUT_FILE change is in `321cbcb`. Evidence CSVs are not committed yet; they are committed after the sprint ends and the owner accepts |
| Schema source | Known | Decoded events come from community-sourced schemas loaded from `scripts/seed-production-registry.sql`. Describe this in the submission |
| Screenshots | Not required for D1 | Required for D3 |

**Deliverable 1 is done as of 2026-12-20, on the VPS and the local stack.** Final demo: `scripts/indexer-demo.sh` ran to completion on the local stack (exit 0) on 2026-12-20, output in `docs/evidence/sow2-d1-demo-output-local-2026-12-20.txt`. An earlier VPS run on 2026-12-20 stopped at step 2 because the stats endpoint timed out under load (websocket stats refresh queries from the previous build). After the deploy described in section 6, the VPS demo ran to completion (exit 0) on 2026-12-20 at 03:27 UTC, output in `docs/evidence/sow2-d1-demo-output-vps-2026-12-20.txt`. The interim VPS-independent demo is `docs/evidence/sow2-d1-demo-output.txt` (2026-12-17, `8b88bd5`). Remaining item:
1. Evidence CSVs: `ingest-samples-vps.csv` (VPS) and the laptop `ingest-samples.csv` are not committed yet. Commit them when asked. Source code is already committed (`639a9f0`).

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

## 6. Deploy and VPS verification, 2026-12-20

- **Gap, 03:03 to 03:24 UTC.** The sampler recorded `stats_down` for every sample in this window (`ingest-samples-vps.csv`). Cause: ClickHouse was saturated by websocket stats refresh and home snapshot queries from the previous build (`639a9f0`). The queries ran 20 to 110 seconds each, and the server logged refresh timeouts. Ingest kept running (worker log shows cycles completing), and lag returned to 1 after the deploy. One stuck event-detail query (about 97 seconds) was stopped at 03:13 UTC with `KILL QUERY`. The rest were left to finish.
- **Deploy, 03:24 UTC.** The `atlas` worker and `server` containers were recreated from images built from the working tree on the laptop. The previous images are kept on the VPS as `naralabs-atlas-*:pre-d1d2` for rollback. The compose file gained the watch variables (`WATCHED_CONTRACTS`, `WATCHED_EVENTS`, empty by default, so ingest scope is unchanged) and the realtime and CORS settings that were previously only on the VPS. ClickHouse, Postgres and Redis were not restarted.
- **Result after deploy.** Load average fell from about 25 to about 1. `/v1/stats` took about 0.7 seconds on the local API port after the first call, and 0.9 seconds through the public domain. No refresh timeouts were logged in the 3 minutes after the restart.
- **VPS demo, 03:27 UTC.** `scripts/indexer-demo.sh` ran unchanged and exited 0. Steps 1 to 8 passed, including backfill and replay over ledgers 6342687 to 6342712 (3,005 events, 0 scval failures). Output: `docs/evidence/sow2-d1-demo-output-vps-2026-12-20.txt`.
- **Config fix on the VPS.** `EMAIL_FROM` in the VPS `.env` was unquoted, which made the demo print a shell syntax error. It is now quoted. The container value is unchanged. The original file is kept as `.env.pre-d1d2`.
- **Correction on lag readings, 2026-12-20.** Between 03:54 and 06:26 UTC, the `ingest_lag_ledgers` values in `ingest-samples-vps.csv` (lag 9 to 69) were not real ingest lag. The API cached `last_ingested_ledger` for up to ten minutes, and the sampler reads it every six minutes. From the deploy at 06:27 UTC the cursor is read live from Postgres. Checked directly on 2026-12-20 at 08:39 to 08:42 UTC, 12 samples comparing the RPC head with the Postgres cursor: lag 0 in 10 samples and 1 in 2. The worker logs show `to_ledger` equal to `latest_ledger` on every cycle in that period. This correction is after the sprint window (ended 2026-12-19 15:15 UTC), so the sprint evidence above is not affected.

## 7. Continuity against the SOW target

The SOW target is continuous ingest for the scoped network during the sprint. The VPS sampler shows continuous ingest except for the gaps below. The gaps stay in the evidence files and are not removed.

| Window (UTC) | Length | What the sampler shows | What is known |
| --- | --- | --- | --- |
| 2026-12-18 09:51 to 14:33 | About 4 h 42 min, 56 samples | `health` is `ok`, but `ingest_lag_ledgers` is empty, so lag is unknown during the window | The ClickHouse container stopped at 09:51:08 UTC with exit code 0 and started again at 14:32:37 UTC. Exit code 0 is a clean stop, not a kill for out-of-memory, so the earlier label "OOM gap" is not confirmed. The repository and the VPS logs that remain do not record who or what stopped it. The worker logs for this window are no longer on the VPS, so it is not confirmed whether ingest ran during the gap. |
| 2026-12-18 08:19 to 09:56 | About 97 min, no samples | No rows at all in `ingest-samples-vps.csv`. Starts before the ClickHouse stop above | Not recorded. The VPS sampler log (`sampler-supervisor.log`) starts on 2026-12-20, so the cause cannot be checked from the VPS. Ingest during this window is not confirmed. |
| 2026-12-20 03:03 to 03:24 | 21 min | `stats_down` on the sampler | Section 6. Ingest kept running. |

In the VPS window 2026-12-16 15:15 to 2026-12-19 15:15 UTC, lag stayed at 0 to 2 ledgers outside the recorded gaps (section 5 and the 2026-12-18 08:19 to 09:56 row above).

Result: the evidence shows continuous ingest in the VPS window outside the recorded gaps. It does not show whether ingest ran during the gaps, so the continuity target is met only with those gaps recorded.
