package explore

import (
	"context"

	"github.com/naralabs/naralabs-atlas/internal/module/explore/model"
)

type Service interface {
	GetStats(ctx context.Context, network string) (model.NetworkStats, error)
	ListRecentEvents(ctx context.Context, network string, limit int) ([]model.EventItem, error)
	ListActiveContracts(ctx context.Context, network string, limit int) ([]model.ContractItem, error)
	ListEvents(
		ctx context.Context,
		network string,
		page, pageSize int,
		search, eventType, decodeStatus string,
	) (model.PaginatedListResponse[model.EventItem], error)
	// ListEventsCursor is ListEvents without a total: it pages by an opaque
	// cursor. An empty cursor means the first page.
	ListEventsCursor(
		ctx context.Context,
		network string,
		cursor string,
		pageSize int,
		search, eventType, decodeStatus string,
	) (model.EventsCursorPage, error)
	ListContracts(
		ctx context.Context,
		network string,
		page, pageSize int,
		search, schemaStatus string,
	) (model.PaginatedListResponse[model.ContractItem], error)
	GetHome(ctx context.Context, network string, recentLimit, contractLimit int) (model.HomePayload, error)
	GetEvent(ctx context.Context, network, id string) (model.EventDetail, error)
	GetContract(ctx context.Context, network, contractID string) (model.ContractDetail, error)
	ListContractEvents(
		ctx context.Context,
		network, contractID string,
		page, pageSize int,
		search, eventType, decodeStatus string,
	) (model.PaginatedListResponse[model.EventItem], error)
}
