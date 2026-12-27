package repository

import (
	"context"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/naralabs/naralabs-atlas/internal/module/ingest/quota"
)

// QuotaStore keeps intake counters in Postgres, scoped to one network.
type QuotaStore struct {
	pool    *pgxpool.Pool
	network string
}

func NewQuotaStore(pool *pgxpool.Pool, network string) *QuotaStore {
	return &QuotaStore{pool: pool, network: network}
}

func (s *QuotaStore) LoadWindow(ctx context.Context, window uint64) ([]quota.UsageRow, error) {
	rows, err := s.pool.Query(ctx,
		`SELECT contract_id, event_name, used FROM ingest_quota_usage WHERE network = $1 AND window_id = $2`,
		s.network, int64(window))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []quota.UsageRow
	for rows.Next() {
		var r quota.UsageRow
		var used int64
		if err := rows.Scan(&r.ContractID, &r.Name, &used); err != nil {
			return nil, err
		}
		r.Window = window
		r.Used = uint64(used)
		out = append(out, r)
	}
	return out, rows.Err()
}

// AddUsage adds the counts in one statement. Each count is added to the stored value,
// so a retried write adds again; that only lowers intake and never removes events.
func (s *QuotaStore) AddUsage(ctx context.Context, rows []quota.UsageRow) error {
	if len(rows) == 0 {
		return nil
	}
	windows := make([]int64, len(rows))
	contracts := make([]string, len(rows))
	names := make([]string, len(rows))
	used := make([]int64, len(rows))
	for i, r := range rows {
		windows[i] = int64(r.Window)
		contracts[i] = r.ContractID
		names[i] = r.Name
		used[i] = int64(r.Used)
	}
	_, err := s.pool.Exec(ctx, `
		INSERT INTO ingest_quota_usage (network, window_id, contract_id, event_name, used)
		SELECT $1, u.w, u.c, u.n, u.used
		FROM unnest($2::bigint[], $3::text[], $4::text[], $5::bigint[]) AS u(w, c, n, used)
		ON CONFLICT (network, window_id, contract_id, event_name)
		DO UPDATE SET used = ingest_quota_usage.used + EXCLUDED.used, updated_at = now()`,
		s.network, windows, contracts, names, used)
	return err
}
