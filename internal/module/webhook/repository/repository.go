// Package repository stores webhook endpoints and deliveries in Postgres.
package repository

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/naralabs/naralabs-atlas/internal/module/webhook/model"
)

var ErrNotFound = errors.New("webhook not found")

type Repository struct {
	pool *pgxpool.Pool
}

func New(pool *pgxpool.Pool) *Repository {
	return &Repository{pool: pool}
}

const endpointColumns = `id, user_id, network, url, secret, contract_ids, event_names,
	start_ledger, active, created_at, updated_at`

func scanEndpoint(row pgx.Row) (model.Endpoint, error) {
	var e model.Endpoint
	var startLedger int64
	err := row.Scan(
		&e.ID, &e.UserID, &e.Network, &e.URL, &e.Secret, &e.ContractIDs, &e.EventNames,
		&startLedger, &e.Active, &e.CreatedAt, &e.UpdatedAt,
	)
	e.StartLedger = uint64(startLedger)
	return e, err
}

func (r *Repository) CountEndpoints(ctx context.Context, userID string) (int, error) {
	var n int
	err := r.pool.QueryRow(ctx,
		`SELECT COUNT(*) FROM webhook_endpoints WHERE user_id = $1`, userID).Scan(&n)
	if err != nil {
		return 0, fmt.Errorf("count webhook endpoints: %w", err)
	}
	return n, nil
}

func (r *Repository) InsertEndpoint(ctx context.Context, e model.Endpoint) (model.Endpoint, error) {
	// A nil slice is sent as NULL, which the NOT NULL array columns reject.
	if e.EventNames == nil {
		e.EventNames = []string{}
	}
	if e.ContractIDs == nil {
		e.ContractIDs = []string{}
	}
	row := r.pool.QueryRow(ctx, `
		INSERT INTO webhook_endpoints
			(user_id, network, url, secret, contract_ids, event_names, start_ledger, active)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8)
		RETURNING `+endpointColumns,
		e.UserID, e.Network, e.URL, e.Secret, e.ContractIDs, e.EventNames,
		int64(e.StartLedger), e.Active,
	)
	out, err := scanEndpoint(row)
	if err != nil {
		return model.Endpoint{}, fmt.Errorf("insert webhook endpoint: %w", err)
	}
	return out, nil
}

func (r *Repository) ListEndpoints(ctx context.Context, userID string) ([]model.Endpoint, error) {
	rows, err := r.pool.Query(ctx, `
		SELECT `+endpointColumns+`
		FROM webhook_endpoints
		WHERE user_id = $1
		ORDER BY created_at DESC`, userID)
	if err != nil {
		return nil, fmt.Errorf("list webhook endpoints: %w", err)
	}
	defer rows.Close()

	out := []model.Endpoint{}
	for rows.Next() {
		e, err := scanEndpoint(rows)
		if err != nil {
			return nil, fmt.Errorf("scan webhook endpoint: %w", err)
		}
		out = append(out, e)
	}
	return out, rows.Err()
}

func (r *Repository) GetEndpoint(ctx context.Context, userID, id string) (model.Endpoint, error) {
	e, err := scanEndpoint(r.pool.QueryRow(ctx, `
		SELECT `+endpointColumns+`
		FROM webhook_endpoints
		WHERE id = $1 AND user_id = $2`, id, userID))
	if errors.Is(err, pgx.ErrNoRows) {
		return model.Endpoint{}, ErrNotFound
	}
	if err != nil {
		return model.Endpoint{}, fmt.Errorf("get webhook endpoint: %w", err)
	}
	return e, nil
}

// UpdateEndpoint applies the non-nil fields of patch and returns the updated row.
// Only the owner's endpoint is changed; otherwise ErrNotFound.
func (r *Repository) UpdateEndpoint(
	ctx context.Context, userID, id string, patch model.EndpointPatch,
) (model.Endpoint, error) {
	current, err := r.GetEndpoint(ctx, userID, id)
	if err != nil {
		return model.Endpoint{}, err
	}
	if patch.URL != nil {
		current.URL = *patch.URL
	}
	if patch.ContractIDs != nil {
		current.ContractIDs = *patch.ContractIDs
	}
	if patch.EventNames != nil {
		current.EventNames = *patch.EventNames
	}
	if patch.Active != nil {
		current.Active = *patch.Active
	}

	e, err := scanEndpoint(r.pool.QueryRow(ctx, `
		UPDATE webhook_endpoints
		SET url = $3, contract_ids = $4, event_names = $5, active = $6, updated_at = NOW()
		WHERE id = $1 AND user_id = $2
		RETURNING `+endpointColumns,
		id, userID, current.URL, current.ContractIDs, current.EventNames, current.Active,
	))
	if errors.Is(err, pgx.ErrNoRows) {
		return model.Endpoint{}, ErrNotFound
	}
	if err != nil {
		return model.Endpoint{}, fmt.Errorf("update webhook endpoint: %w", err)
	}
	return e, nil
}

func (r *Repository) DeleteEndpoint(ctx context.Context, userID, id string) error {
	tag, err := r.pool.Exec(ctx,
		`DELETE FROM webhook_endpoints WHERE id = $1 AND user_id = $2`, id, userID)
	if err != nil {
		return fmt.Errorf("delete webhook endpoint: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

// ListActiveEndpoints returns every active endpoint on a network. The ingest
// worker uses it to match newly stored events.
func (r *Repository) ListActiveEndpoints(ctx context.Context, network string) ([]model.Endpoint, error) {
	rows, err := r.pool.Query(ctx, `
		SELECT `+endpointColumns+`
		FROM webhook_endpoints
		WHERE network = $1 AND active`, network)
	if err != nil {
		return nil, fmt.Errorf("list active webhook endpoints: %w", err)
	}
	defer rows.Close()

	out := []model.Endpoint{}
	for rows.Next() {
		e, err := scanEndpoint(rows)
		if err != nil {
			return nil, fmt.Errorf("scan webhook endpoint: %w", err)
		}
		out = append(out, e)
	}
	return out, rows.Err()
}

// InsertDeliveries enqueues deliveries. A delivery that already exists for the
// same endpoint and event is skipped, so retrying a batch is safe.
func (r *Repository) InsertDeliveries(ctx context.Context, items []model.NewDelivery) error {
	if len(items) == 0 {
		return nil
	}
	endpointIDs := make([]string, len(items))
	eventIDs := make([]string, len(items))
	networks := make([]string, len(items))
	contractIDs := make([]string, len(items))
	ledgers := make([]int64, len(items))
	kinds := make([]string, len(items))
	payloads := make([]string, len(items))
	for i, d := range items {
		endpointIDs[i] = d.EndpointID
		eventIDs[i] = d.EventID
		networks[i] = d.Network
		contractIDs[i] = d.ContractID
		ledgers[i] = int64(d.Ledger)
		kinds[i] = d.Kind
		payloads[i] = string(d.Payload)
	}

	_, err := r.pool.Exec(ctx, `
		INSERT INTO webhook_deliveries
			(endpoint_id, event_id, network, contract_id, ledger, kind, payload)
		SELECT t.endpoint_id::uuid, t.event_id, t.network, t.contract_id, t.ledger, t.kind, t.payload::jsonb
		FROM unnest($1::text[], $2::text[], $3::text[], $4::text[], $5::bigint[], $6::text[], $7::text[])
			AS t(endpoint_id, event_id, network, contract_id, ledger, kind, payload)
		ON CONFLICT (endpoint_id, event_id) DO NOTHING`,
		endpointIDs, eventIDs, networks, contractIDs, ledgers, kinds, payloads,
	)
	if err != nil {
		return fmt.Errorf("insert webhook deliveries: %w", err)
	}
	return nil
}

// ListDeliveries returns the newest deliveries of one endpoint owned by userID.
func (r *Repository) ListDeliveries(
	ctx context.Context, userID, endpointID string, limit int,
) ([]model.Delivery, error) {
	if _, err := r.GetEndpoint(ctx, userID, endpointID); err != nil {
		return nil, err
	}
	rows, err := r.pool.Query(ctx, `
		SELECT id, endpoint_id, event_id, network, contract_id, ledger, kind, status,
			attempts, last_status_code, last_error, created_at, delivered_at
		FROM webhook_deliveries
		WHERE endpoint_id = $1
		ORDER BY created_at DESC, id
		LIMIT $2`, endpointID, limit)
	if err != nil {
		return nil, fmt.Errorf("list webhook deliveries: %w", err)
	}
	defer rows.Close()

	out := []model.Delivery{}
	for rows.Next() {
		var d model.Delivery
		var ledger int64
		if err := rows.Scan(
			&d.ID, &d.EndpointID, &d.EventID, &d.Network, &d.ContractID, &ledger, &d.Kind,
			&d.Status, &d.Attempts, &d.LastStatusCode, &d.LastError, &d.CreatedAt, &d.DeliveredAt,
		); err != nil {
			return nil, fmt.Errorf("scan webhook delivery: %w", err)
		}
		d.Ledger = uint64(ledger)
		out = append(out, d)
	}
	return out, rows.Err()
}

// ClaimDue leases up to limit pending deliveries whose endpoint is active and
// whose next attempt is due. The lease pushes next_attempt_at forward, so a
// delivery claimed by one dispatcher is not claimed again until the lease
// expires. A crashed dispatcher therefore only delays its deliveries.
func (r *Repository) ClaimDue(ctx context.Context, limit int, lease time.Duration) ([]model.DueDelivery, error) {
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return nil, fmt.Errorf("begin claim: %w", err)
	}
	defer tx.Rollback(ctx) //nolint:errcheck // rollback after commit is a no-op

	rows, err := tx.Query(ctx, `
		SELECT d.id, d.endpoint_id, d.event_id, d.network, d.contract_id, d.ledger, d.kind,
			d.status, d.attempts, d.last_status_code, d.last_error, d.created_at, d.delivered_at,
			d.payload, e.url, e.secret
		FROM webhook_deliveries d
		JOIN webhook_endpoints e ON e.id = d.endpoint_id
		WHERE d.status = 'pending' AND d.next_attempt_at <= NOW() AND e.active
		ORDER BY d.next_attempt_at, d.created_at
		LIMIT $1
		FOR UPDATE OF d SKIP LOCKED`, limit)
	if err != nil {
		return nil, fmt.Errorf("select due deliveries: %w", err)
	}

	var due []model.DueDelivery
	for rows.Next() {
		var item model.DueDelivery
		var ledger int64
		var payload []byte
		if err := rows.Scan(
			&item.Delivery.ID, &item.Delivery.EndpointID, &item.Delivery.EventID,
			&item.Delivery.Network, &item.Delivery.ContractID, &ledger, &item.Delivery.Kind,
			&item.Delivery.Status, &item.Delivery.Attempts, &item.Delivery.LastStatusCode,
			&item.Delivery.LastError, &item.Delivery.CreatedAt, &item.Delivery.DeliveredAt,
			&payload, &item.URL, &item.Secret,
		); err != nil {
			rows.Close()
			return nil, fmt.Errorf("scan due delivery: %w", err)
		}
		item.Delivery.Ledger = uint64(ledger)
		item.Delivery.Payload = payload
		due = append(due, item)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("read due deliveries: %w", err)
	}

	if len(due) > 0 {
		ids := make([]string, len(due))
		for i, item := range due {
			ids[i] = item.Delivery.ID
		}
		if _, err := tx.Exec(ctx, `
			UPDATE webhook_deliveries
			SET next_attempt_at = NOW() + make_interval(secs => $2)
			WHERE id = ANY($1::uuid[])`, ids, lease.Seconds()); err != nil {
			return nil, fmt.Errorf("lease deliveries: %w", err)
		}
	}
	if err := tx.Commit(ctx); err != nil {
		return nil, fmt.Errorf("commit claim: %w", err)
	}
	return due, nil
}

// RecordOutcome stores the result of one attempt.
func (r *Repository) RecordOutcome(ctx context.Context, id string, o model.Outcome) error {
	_, err := r.pool.Exec(ctx, `
		UPDATE webhook_deliveries
		SET status = $2, attempts = $3, next_attempt_at = $4,
			last_status_code = $5, last_error = $6, delivered_at = $7
		WHERE id = $1`,
		id, o.Status, o.Attempts, o.NextAttemptAt, o.StatusCode, o.Error, o.DeliveredAt,
	)
	if err != nil {
		return fmt.Errorf("record delivery outcome: %w", err)
	}
	return nil
}
