# SOW 2 · Week 4: Ingest lag smoke notes · Evidence

Written for: Instawards ambassador reviewer checking the SOW 2 Week 4 output ("ingest lag smoke notes") and Deliverable 1 operator visibility.

## 1. What this note covers

The SOW asks for ingest lag smoke notes in Week 4. This note records how ingest lag was checked during the sprint, what the samples show, and what was checked again on 2026-12-21. The sprint details and the accepted gaps are in `sow2-d1-evidence.md`. This note does not replace that file. It adds the smoke-test reading.

Lag is `chain_head_ledger - last_ingested_ledger` from `GET /v1/stats`. The API floors lag at 0. Lag 2 is about 10 to 20 seconds behind the chain head.

## 2. Method

- **Sampler:** `scripts/ingest-sampler.sh`. Each row calls `/health` and `/v1/stats`, and records `health`, `last_ingested_ledger`, `chain_head_ledger`, `ingest_lag_ledgers`, `total_events`, and `decoded_events`. `health` is `ok` when stats answer, `stats_down` when the process answers but stats fail, and `down` when it does not answer.
- **Primary record:** the production VPS (`https://atlas.naralabs.io`), `docs/evidence/ingest-samples-vps.csv`.
- **Secondary record:** the laptop, `docs/evidence/ingest-samples.csv`.
- **Window used for the smoke result:** 2026-12-16 15:15 UTC to 2026-12-19 15:15 UTC, the sprint window.
- **Live check:** five read-only samples of the local stack on 2026-12-21, 30 seconds apart (section 5).

## 3. VPS sprint window (2026-12-16 15:15 to 2026-12-19 15:15 UTC)

| Item | Result |
|---|---|
| Samples in window | 761 |
| Samples inside the ClickHouse stop (2026-12-18 09:51 to 14:33 UTC) | 56. Lag is unknown here (`ingest_lag_ledgers` empty). Cause and status are in `sow2-d1-evidence.md`, section 7 |
| Samples outside the stop | 681 with a lag value, 24 without |
| Lag values outside the stop | 0 in 59 samples, 1 in 452, 2 in 170. Never above 2 |
| Health in window | `ok` in 757, `stats_down` in 4 |

Lag stayed at 0 to 2 ledgers in every sample that has a value outside the stop. This meets the close criterion set on 2026-12-20: lag at or below 2 throughout the window, except the recorded gaps.

Two points that the reader should know:
- **Sample gap.** The VPS file has no samples from 2026-12-18 08:19 to 09:56 UTC (about 97 minutes). This starts before the ClickHouse stop at 09:51 UTC. The cause is not recorded. The gap is now listed in `sow2-d1-evidence.md`, section 7.
- **Sampling interval.** Most rows are about 336 seconds apart (about 5.6 minutes). A cron job checks the sampler every 10 minutes, but the samples themselves come from the loop's 300 s sleep plus request time. `sow2-d1-evidence.md` section 5 has been corrected to match.

## 4. Laptop record (secondary)

- Full file: 485 samples from 2026-12-14 11:56 UTC to 2026-12-16 21:45 UTC. Health `ok` in 406 samples and `down` in 79.
- The laptop had two reboots and long `down` periods on 2026-12-15 (03:56 to 10:16 UTC, and about 22:31 UTC). Lag reached thousands of ledgers in those periods. These are the gaps recorded in `sow2-d1-evidence.md`, section 5.
- From 2026-12-15 11:54 UTC onward: 286 samples, 284 with a lag value. Lag was 2 or below in all of them except one sample at 2026-12-16 15:09 UTC with lag 1525, which was taken about 5 minutes after the `down` period ended at 15:04 UTC. This is a recovery sample and is kept in the file.

## 5. Live check on the local stack (2026-12-21)

| Time (UTC) | health | last ingested | chain head | lag | total events |
|---|---|---|---|---|---|
| 13:16:09 | ok | 6367062 | 6367063 | 1 | 12048018 |
| 13:16:46 | ok | 6367068 | 6367063 | 0 | 12048018 |
| 13:17:16 | ok | 6367074 | 6367069 | 0 | 12048018 |
| 13:17:46 | ok | 6367080 | 6367075 | 0 | 12049374 |
| 13:18:16 | ok | 6367087 | 6367081 | 0 | 12049374 |

The last ingested ledger moved forward about 6 ledgers every 30 seconds, and total events increased between samples. The local stack had been restarted earlier that day, and lag was higher before the worker caught up. Lag 0 in the rows where the last ingested ledger is ahead of the chain head is the API flooring the value at 0.

## 6. Result

- Lag outside the ClickHouse stop stayed at 0 to 2 ledgers on the VPS, over 681 samples with values.
- The gaps in section 3 and section 4 are recorded in the CSV files and not removed.
- The live check on 2026-12-21 showed lag 0 to 1 with ingest moving forward.

The smoke test meets the Week 4 ingest lag notes. The remaining gaps are the ones already listed in `sow2-d1-evidence.md`.
