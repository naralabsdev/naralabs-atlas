package server

import (
	"context"
	"log/slog"
	"time"

	"github.com/naralabs/naralabs-atlas/internal/module/explore/service"
)

// exploreWarmInterval is how often the default explorer reads are refreshed.
// It is well inside the explore cache's max-stale window (10 minutes by
// default), so the cache is not left empty after an idle period.
const exploreWarmInterval = 5 * time.Minute

// warmExploreCache keeps the first page of events and the network stats in the
// explore cache. The events count scans the whole events table, which takes
// tens of seconds when cold. Without this, the first visitor after a restart or
// an idle period waits for that query. The calls use ctx, not a request
// context, so the query finishes and fills the cache even when no request is
// waiting for it.
func warmExploreCache(ctx context.Context, svc *service.ExploreService, network string, log *slog.Logger) {
	for {
		warmExploreOnce(ctx, svc, network, log)
		select {
		case <-ctx.Done():
			return
		case <-time.After(exploreWarmInterval):
		}
	}
}

func warmExploreOnce(ctx context.Context, svc *service.ExploreService, network string, log *slog.Logger) {
	// Allow for a cold count on a large table, but stop before the next cycle.
	runCtx, cancel := context.WithTimeout(ctx, 5*time.Minute)
	defer cancel()

	// Same arguments as GET /v1/events?page=1&page_size=20, so the cache key matches.
	if _, err := svc.ListEvents(runCtx, network, 1, 20, "", "", ""); err != nil && ctx.Err() == nil {
		log.Warn("explore cache warm failed", "read", "events", "error", err)
	}
	if _, err := svc.GetStats(runCtx, network); err != nil && ctx.Err() == nil {
		log.Warn("explore cache warm failed", "read", "stats", "error", err)
	}
}
