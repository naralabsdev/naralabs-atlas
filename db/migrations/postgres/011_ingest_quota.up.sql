-- Intake quota counters: events taken in per window, contract, and event name.
-- Counters only grow within a run; stored events are never removed by quota.
CREATE TABLE IF NOT EXISTS ingest_quota_usage (
    network TEXT NOT NULL,
    window_id BIGINT NOT NULL,
    contract_id TEXT NOT NULL,
    event_name TEXT NOT NULL,
    used BIGINT NOT NULL DEFAULT 0,
    updated_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    PRIMARY KEY (network, window_id, contract_id, event_name)
);
