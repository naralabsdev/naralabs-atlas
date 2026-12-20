package repository

import (
	"context"

	"github.com/ClickHouse/clickhouse-go/v2"
	"github.com/ClickHouse/clickhouse-go/v2/lib/driver"
)

// readMaxThreads caps how many CPU threads one explore read may use in ClickHouse.
// Explore reads scan the whole events table with FINAL. Without a cap, a few of
// them take every core of a small host and slow down the ingest worker's writes.
const readMaxThreads = 1

// readConn applies the read settings to every query the explore repository runs.
// Other methods (inserts, exec) pass through unchanged.
type readConn struct {
	clickhouse.Conn
}

func withReadSettings(ctx context.Context) context.Context {
	return clickhouse.Context(ctx, clickhouse.WithSettings(clickhouse.Settings{
		"max_threads": readMaxThreads,
	}))
}

func (c readConn) Query(ctx context.Context, query string, args ...any) (driver.Rows, error) {
	return c.Conn.Query(withReadSettings(ctx), query, args...)
}

func (c readConn) QueryRow(ctx context.Context, query string, args ...any) driver.Row {
	return c.Conn.QueryRow(withReadSettings(ctx), query, args...)
}
