# SOW 2 D1: 24-hour mainnet ingest sprint

Status: complete. Window 2026-12-28 09:24:57 UTC to 2026-12-29 09:24:57 UTC.
Sampler: `scripts/ingest-sampler.sh` on the VPS (`NETWORK=mainnet`, `INTERVAL=300`), one sample every 5 minutes.
Raw data: [ingest-samples-mainnet-sprint-2026-12-28.csv](ingest-samples-mainnet-sprint-2026-12-28.csv) (288 samples, copied from the VPS after the window).

## Result against the SOW target

The SOW target for D1 is "continuous ingest for the scoped network during the sprint".

| Check | Result |
| --- | --- |
| Samples in the 24-hour window | 288 of 288 (first at 09:24:57 UTC, last at 09:25:37 UTC) |
| Health per sample | `ok` in all 288 samples; no `stats_down` or `down` |
| Sampling gaps | None. Intervals between samples were 300 to 304 seconds, so no sample was missing |
| Ingest stalls | None. The cursor (`last_ingested_ledger`) advanced at every sample |
| Ledgers ingested | 17,287 ledgers over 287 intervals (66,231,680 to 66,248,967) |
| Ingest lag (ledgers behind chain head) | average 0.64, median 1, 95th percentile 1, maximum 5 |
| Samples with lag above 10 | 0 |
| Samples with lag 1 or less | 98.6% |

The maximum lag of 5 is one sample, at 2026-12-28 09:30:01 UTC, a few minutes after the sampler started. Every other sample was at 4 or less.

## Event growth

| Metric | Start (09:24:57 UTC, 2026-12-28) | End (09:25:37 UTC, 2026-12-29) | Change |
| --- | --- | --- | --- |
| Total events (`/v1/stats`) | 2,702,745 | 3,381,837 | +679,092 |
| Decoded events (`/v1/stats`) | 4,879 | 595,881 | +591,002 |
| Decoded share | 0.2% | 17.6% | |

The decoded count comes from the read API's cached total, which the sampler reads. Early values were stuck at 4,879 for a short time (the cache), so the first hours understate decoded growth. The ClickHouse counts checked during the sprint agreed with the API within about 2%.

The growth in decoded events is consistent with the schemas published to the mainnet registry on 2026-12-28 (41,662 rows, 5,209 contracts), which were applied at ingest as events arrived.

## Limits of this evidence

- The last sample (09:25:37 UTC) was taken 40 seconds after the window ended. It is included, and the window's 288 samples are complete.
- Ingest continuity means the cursor advanced without gaps. It does not mean every event was stored. Per-contract intake caps (`INGEST_CONTRACT_WINDOW_CAP`, 1,000 events per contract per 864-ledger window) drop events from the busiest contracts by design. Those drops are not counted in the totals above.
- The sampler reads only the public API totals. It does not compare them to the RPC event count.
- The sprint ran on the VPS. The local stack was not used for this evidence.

## Sprint sampler after the window

The sampler (PID 2800803) was stopped after the final sample on 2026-12-29. The worker was not stopped or restarted during the sprint. The older testnet sampler (PID 1677267) was stopped earlier on 2026-12-28.
