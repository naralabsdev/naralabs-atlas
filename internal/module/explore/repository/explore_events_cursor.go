package repository

import (
	"context"
	"fmt"
	"strings"

	"github.com/naralabs/naralabs-atlas/internal/module/explore/model"
)

// ListEventsCursor returns one page of events, newest first, starting strictly
// after the position in `after` (nil for the first page). It runs no count
// query: it reads pageSize+1 rows, and the extra row only tells whether a next
// page exists.
func (r *ExploreRepositoryImpl) ListEventsCursor(
	ctx context.Context,
	network string,
	after *model.EventCursor,
	pageSize int,
	search, eventType, decodeStatusFilter string,
) (model.EventsCursorPage, error) {
	if pageSize <= 0 {
		pageSize = 20
	}
	if pageSize > 100 {
		pageSize = 100
	}

	whereParts := []string{"network = ?"}
	args := []any{network}

	search = strings.TrimSpace(search)
	if search != "" {
		whereParts = append(whereParts,
			"(positionCaseInsensitive(id, ?) > 0 OR positionCaseInsensitive(contract_id, ?) > 0 OR positionCaseInsensitive(txn_hash, ?) > 0 OR positionCaseInsensitive(topics_json, ?) > 0 OR positionCaseInsensitive(value_json, ?) > 0)",
		)
		args = append(args, search, search, search, search, search)
	}

	eventType = strings.ToLower(strings.TrimSpace(eventType))
	if eventType != "" {
		whereParts = append(whereParts, "positionCaseInsensitive(topics_json, ?) > 0")
		args = append(args, fmt.Sprintf(`"symbol":"%s"`, eventType))
	}

	switch strings.ToLower(strings.TrimSpace(decodeStatusFilter)) {
	case "decoded":
		whereParts = append(whereParts, "semantic_decoded > 0")
	case "raw":
		whereParts = append(whereParts, "semantic_decoded = 0")
	}

	if after != nil {
		// Same order as the sort below: (ingested_at, ledger, id) descending.
		whereParts = append(whereParts,
			"(ingested_at < ? OR (ingested_at = ? AND (ledger < ? OR (ledger = ? AND id < ?))))",
		)
		args = append(args, after.IngestedAt, after.IngestedAt, after.Ledger, after.Ledger, after.ID)
	}

	whereClause := strings.Join(whereParts, " AND ")

	rows, err := r.ch.Query(ctx, fmt.Sprintf(`
		SELECT
			id,
			contract_id,
			ledger,
			txn_hash,
			topics_json,
			value_json,
			semantic_decoded,
			decode_summary,
			ingested_at
		FROM events FINAL
		WHERE %s
		ORDER BY ingested_at DESC, ledger DESC, id DESC
		LIMIT ?
	`, whereClause), append(args, pageSize+1)...)
	if err != nil {
		return model.EventsCursorPage{}, fmt.Errorf("list events: %w", err)
	}
	defer rows.Close()

	items := make([]model.EventItem, 0, pageSize+1)
	for rows.Next() {
		var item model.EventItem
		var topicsJSON, valueJSON, decodeSummary string
		var semanticDecoded uint8
		if err := rows.Scan(
			&item.ID,
			&item.ContractID,
			&item.Ledger,
			&item.TxnHash,
			&topicsJSON,
			&valueJSON,
			&semanticDecoded,
			&decodeSummary,
			&item.IngestedAt,
		); err != nil {
			return model.EventsCursorPage{}, fmt.Errorf("scan event: %w", err)
		}
		item.EventType = eventTypeFromTopics(topicsJSON)
		item.SummaryPreview = eventSummaryPreview(item.EventType, topicsJSON, valueJSON, decodeSummary)
		item.DecodeStatus = decodeStatus(semanticDecoded)
		items = append(items, item)
	}
	if err := rows.Err(); err != nil {
		return model.EventsCursorPage{}, fmt.Errorf("iterate events: %w", err)
	}

	page := model.EventsCursorPage{PageSize: pageSize}
	if len(items) > pageSize {
		items = items[:pageSize]
		last := items[len(items)-1]
		page.NextCursor = model.EncodeEventCursor(model.EventCursor{
			IngestedAt: last.IngestedAt,
			Ledger:     last.Ledger,
			ID:         last.ID,
		})
	}
	page.Items = items
	return page, nil
}
