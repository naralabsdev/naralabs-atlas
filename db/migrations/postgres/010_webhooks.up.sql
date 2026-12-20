CREATE TABLE IF NOT EXISTS webhook_endpoints (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    user_id UUID NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    network TEXT NOT NULL,
    url TEXT NOT NULL,
    -- Signing secret, returned once on create and used for HMAC signatures.
    secret TEXT NOT NULL,
    contract_ids TEXT[] NOT NULL,
    event_names TEXT[] NOT NULL DEFAULT '{}',
    -- Events in ledgers after this one are delivered. Earlier history is not.
    start_ledger BIGINT NOT NULL,
    active BOOLEAN NOT NULL DEFAULT TRUE,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE INDEX IF NOT EXISTS webhook_endpoints_user_idx
    ON webhook_endpoints (user_id, created_at DESC);

CREATE INDEX IF NOT EXISTS webhook_endpoints_network_active_idx
    ON webhook_endpoints (network)
    WHERE active;

CREATE TABLE IF NOT EXISTS webhook_deliveries (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    endpoint_id UUID NOT NULL REFERENCES webhook_endpoints(id) ON DELETE CASCADE,
    event_id TEXT NOT NULL,
    network TEXT NOT NULL,
    contract_id TEXT NOT NULL,
    ledger BIGINT NOT NULL,
    kind TEXT NOT NULL CHECK (kind IN ('decoded', 'raw')),
    -- Stored once so every retry sends the same body.
    payload JSONB NOT NULL,
    status TEXT NOT NULL DEFAULT 'pending' CHECK (status IN ('pending', 'delivered', 'failed')),
    attempts INTEGER NOT NULL DEFAULT 0,
    -- While a dispatcher holds a delivery, this is the lease expiry.
    next_attempt_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    last_status_code INTEGER,
    last_error TEXT NOT NULL DEFAULT '',
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    delivered_at TIMESTAMPTZ,
    -- At most one delivery per event per endpoint, so re-ingesting an event
    -- never sends it twice.
    UNIQUE (endpoint_id, event_id)
);

CREATE INDEX IF NOT EXISTS webhook_deliveries_due_idx
    ON webhook_deliveries (next_attempt_at)
    WHERE status = 'pending';

CREATE INDEX IF NOT EXISTS webhook_deliveries_endpoint_idx
    ON webhook_deliveries (endpoint_id, created_at DESC);
