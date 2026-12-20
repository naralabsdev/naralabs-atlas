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
	recentCache   *queryCache[[]model.EventItem]
	contractCache *queryCache[[]model.ContractItem]
	listCache     *queryCache[model.PaginatedListResponse[model.ContractItem]]
	gate          *queryGate
}

func NewExploreService(repo repository.ExploreRepository, stellarClient stellar.Client) *ExploreService {
	return &ExploreService{repo: repo, stellar: stellarClient}
}

// WithQueryCache enables a short-lived cache and a concurrency limit for the
// read queries that scan the events table with FINAL. The results are the same
// queries' results, so they stay exact up to ttl old.
func (s *ExploreService) WithQueryCache(ttl time.Duration, concurrency int) *ExploreService {
	s.statsCache = newQueryCache[model.NetworkStats](ttl, 64)
	s.eventsCache = newQueryCache[model.PaginatedListResponse[model.EventItem]](ttl, 256)
	s.recentCache = newQueryCache[[]model.EventItem](ttl, 64)
	s.contractCache = newQueryCache[[]model.ContractItem](ttl, 64)
	s.listCache = newQueryCache[model.PaginatedListResponse[model.ContractItem]](ttl, 256)
	s.gate = newQueryGate(concurrency)
	return s
}

func (s *ExploreService) GetStats(ctx context.Context, network string) (model.NetworkStats, error) {
	stats, err := s.statsValue(ctx, network)
	if err != nil {
		return model.NetworkStats{}, err
	}
	if head, err := s.stellar.LatestLedger(ctx); err == nil && head > 0 {
		h := uint64(head)
		stats.ChainHeadLedger = &h
		if stats.LastIngestedLedger <= h {
			lag := h - stats.LastIngestedLedger
			stats.IngestLagLedgers = &lag
		}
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
