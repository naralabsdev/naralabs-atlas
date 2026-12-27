package service

import (
	"context"
	"fmt"
	"time"

	"github.com/naralabs/naralabs-atlas/internal/client/stellar"
	"github.com/naralabs/naralabs-atlas/internal/module/explore/model"
	"github.com/naralabs/naralabs-atlas/internal/module/explore/repository"
)

type ExploreService struct {
	repo    repository.ExploreRepository
	stellar stellar.Client

	// Set by WithQueryCache. Without it, every call runs its query directly.
	statsCache    *queryCache[model.NetworkStats]
	eventsCache   *queryCache[model.PaginatedListResponse[model.EventItem]]
	cursorCache   *queryCache[model.EventsCursorPage]
	recentCache   *queryCache[[]model.EventItem]
	contractCache *queryCache[[]model.ContractItem]
	listCache     *queryCache[model.PaginatedListResponse[model.ContractItem]]
	headCache     *queryCache[uint32]
	gate          *queryGate
	// heads holds extra chain-head clients by network, for stats on a network
	// other than the one this server runs on.
	heads map[string]stellar.Client
}

// WithHeadClient sets the chain-head client for one network.
func (s *ExploreService) WithHeadClient(network string, client stellar.Client) *ExploreService {
	if s.heads == nil {
		s.heads = map[string]stellar.Client{}
	}
	s.heads[network] = client
	return s
}

func NewExploreService(repo repository.ExploreRepository, stellarClient stellar.Client) *ExploreService {
	return &ExploreService{repo: repo, stellar: stellarClient}
}

// WithQueryCache enables a cache and a concurrency limit for the read queries
// that scan the events table with FINAL. A result is fresh for ttl, and may be
// served stale for up to maxStale while one refresh runs in the background.
func (s *ExploreService) WithQueryCache(ttl, maxStale time.Duration, concurrency int) *ExploreService {
	s.statsCache = newQueryCache[model.NetworkStats](ttl, maxStale, 64)
	s.eventsCache = newQueryCache[model.PaginatedListResponse[model.EventItem]](ttl, maxStale, 256)
	s.cursorCache = newQueryCache[model.EventsCursorPage](ttl, maxStale, 256)
	s.recentCache = newQueryCache[[]model.EventItem](ttl, maxStale, 64)
	s.contractCache = newQueryCache[[]model.ContractItem](ttl, maxStale, 64)
	s.listCache = newQueryCache[model.PaginatedListResponse[model.ContractItem]](ttl, maxStale, 256)
	s.headCache = newQueryCache[uint32](headCacheTTL, headCacheMaxStale, 1)
	s.gate = newQueryGate(concurrency)
	return s
}

// Chain head is read from RPC on every stats call without a cache. With the cache
// on, it is shared for a few seconds, so lag is at most that much out of date.
const (
	headCacheTTL      = 5 * time.Second
	headCacheMaxStale = 30 * time.Second
)

func (s *ExploreService) chainHead(ctx context.Context, network string) (uint32, error) {
	client := s.stellar
	if c, ok := s.heads[network]; ok {
		client = c
	}
	if s.headCache == nil {
		return client.LatestLedger(ctx)
	}
	return s.headCache.Do(ctx, "head:"+network, func(ctx context.Context) (uint32, error) {
		return client.LatestLedger(ctx)
	})
}

func (s *ExploreService) GetStats(ctx context.Context, network string) (model.NetworkStats, error) {
	stats, err := s.statsValue(ctx, network)
	if err != nil {
		return model.NetworkStats{}, err
	}
	// The ingest cursor is read live. Only the event aggregates above are cached,
	// so last_ingested_ledger and lag are not out of date by the cache age.
	if ledger, at, err := s.repo.IngestCursor(ctx, network); err == nil && ledger > 0 {
		stats.LastIngestedLedger = ledger
		stats.LastIndexedAt = at
	}
	if head, err := s.chainHead(ctx, network); err == nil && head > 0 {
		h := uint64(head)
		stats.ChainHeadLedger = &h
		// The head may be up to a few seconds older than the live cursor. Then the
		// worker is not behind, so the lag is zero.
		var lag uint64
		if stats.LastIngestedLedger <= h {
			lag = h - stats.LastIngestedLedger
		}
		stats.IngestLagLedgers = &lag
	}
	return stats, nil
}

func (s *ExploreService) ListRecentEvents(ctx context.Context, network string, limit int) ([]model.EventItem, error) {
	if s.recentCache == nil {
		return s.repo.ListRecentEvents(ctx, network, limit)
	}
	key := fmt.Sprintf("recent|%s|%d", network, limit)
	return s.recentCache.Do(ctx, key, func(ctx context.Context) ([]model.EventItem, error) {
		return runGated(ctx, s.gate, func(ctx context.Context) ([]model.EventItem, error) {
			return s.repo.ListRecentEvents(ctx, network, limit)
		})
	})
}

func (s *ExploreService) ListActiveContracts(ctx context.Context, network string, limit int) ([]model.ContractItem, error) {
	if s.contractCache == nil {
		return s.repo.ListActiveContracts(ctx, network, limit)
	}
	key := fmt.Sprintf("active|%s|%d", network, limit)
	return s.contractCache.Do(ctx, key, func(ctx context.Context) ([]model.ContractItem, error) {
		return runGated(ctx, s.gate, func(ctx context.Context) ([]model.ContractItem, error) {
			return s.repo.ListActiveContracts(ctx, network, limit)
		})
	})
}

func (s *ExploreService) ListEvents(
	ctx context.Context,
	network string,
	page, pageSize int,
	search, eventType, decodeStatus string,
) (model.PaginatedListResponse[model.EventItem], error) {
	if s.eventsCache == nil {
		return s.repo.ListEvents(ctx, network, page, pageSize, search, eventType, decodeStatus)
	}
	key := fmt.Sprintf("events|%s|%d|%d|%s|%s|%s", network, page, pageSize, search, eventType, decodeStatus)
	return s.eventsCache.Do(ctx, key, func(ctx context.Context) (model.PaginatedListResponse[model.EventItem], error) {
		return runGated(ctx, s.gate, func(ctx context.Context) (model.PaginatedListResponse[model.EventItem], error) {
			return s.repo.ListEvents(ctx, network, page, pageSize, search, eventType, decodeStatus)
		})
	})
}

// ListEventsCursor decodes the cursor before the cache lookup, so an invalid
// token fails without a query and is never cached.
func (s *ExploreService) ListEventsCursor(
	ctx context.Context,
	network string,
	cursor string,
	pageSize int,
	search, eventType, decodeStatus string,
) (model.EventsCursorPage, error) {
	var after *model.EventCursor
	if cursor != "" {
		c, err := model.DecodeEventCursor(cursor)
		if err != nil {
			return model.EventsCursorPage{}, err
		}
		after = &c
	}
	if s.cursorCache == nil {
		return s.repo.ListEventsCursor(ctx, network, after, pageSize, search, eventType, decodeStatus)
	}
	key := fmt.Sprintf("events-cursor|%s|%s|%d|%s|%s|%s", network, cursor, pageSize, search, eventType, decodeStatus)
	return s.cursorCache.Do(ctx, key, func(ctx context.Context) (model.EventsCursorPage, error) {
		return runGated(ctx, s.gate, func(ctx context.Context) (model.EventsCursorPage, error) {
			return s.repo.ListEventsCursor(ctx, network, after, pageSize, search, eventType, decodeStatus)
		})
	})
}

func (s *ExploreService) ListContracts(
	ctx context.Context,
	network string,
	page, pageSize int,
	search, schemaStatus string,
) (model.PaginatedListResponse[model.ContractItem], error) {
	if s.listCache == nil {
		return s.repo.ListContracts(ctx, network, page, pageSize, search, schemaStatus)
	}
	key := fmt.Sprintf("contracts|%s|%d|%d|%s|%s", network, page, pageSize, search, schemaStatus)
	return s.listCache.Do(ctx, key, func(ctx context.Context) (model.PaginatedListResponse[model.ContractItem], error) {
		return runGated(ctx, s.gate, func(ctx context.Context) (model.PaginatedListResponse[model.ContractItem], error) {
			return s.repo.ListContracts(ctx, network, page, pageSize, search, schemaStatus)
		})
	})
}

func (s *ExploreService) GetHome(ctx context.Context, network string, recentLimit, contractLimit int) (model.HomePayload, error) {
	stats, err := s.GetStats(ctx, network)
	if err != nil {
		return model.HomePayload{}, fmt.Errorf("home stats: %w", err)
	}
	events, err := s.ListRecentEvents(ctx, network, recentLimit)
	if err != nil {
		return model.HomePayload{}, fmt.Errorf("home events: %w", err)
	}
	contracts, err := s.ListActiveContracts(ctx, network, contractLimit)
	if err != nil {
		return model.HomePayload{}, fmt.Errorf("home contracts: %w", err)
	}
	return model.HomePayload{
		Stats:           stats,
		RecentEvents:    events,
		ActiveContracts: contracts,
	}, nil
}

func (s *ExploreService) GetEvent(ctx context.Context, network, id string) (model.EventDetail, error) {
	return s.repo.GetEventByID(ctx, network, id)
}

func (s *ExploreService) GetContract(
	ctx context.Context,
	network, contractID string,
) (model.ContractDetail, error) {
	return s.repo.GetContractByID(ctx, network, contractID)
}

func (s *ExploreService) ListContractEvents(
	ctx context.Context,
	network, contractID string,
	page, pageSize int,
	search, eventType, decodeStatus string,
) (model.PaginatedListResponse[model.EventItem], error) {
	if _, err := s.repo.GetContractByID(ctx, network, contractID); err != nil {
		return model.PaginatedListResponse[model.EventItem]{}, err
	}
	return s.repo.ListContractEvents(ctx, network, contractID, page, pageSize, search, eventType, decodeStatus)
}

// statsValue runs the stats query under the cache and the concurrency gate. The
// chain head lookup stays outside the cache so the RPC call is not repeated.
func (s *ExploreService) statsValue(ctx context.Context, network string) (model.NetworkStats, error) {
	if s.statsCache == nil {
		return s.repo.GetStats(ctx, network)
	}
	return s.statsCache.Do(ctx, "stats|"+network, func(ctx context.Context) (model.NetworkStats, error) {
		return runGated(ctx, s.gate, func(ctx context.Context) (model.NetworkStats, error) {
			return s.repo.GetStats(ctx, network)
		})
	})
}
