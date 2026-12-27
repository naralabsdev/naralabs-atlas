package service

import (
	"context"
	"github.com/naralabs/naralabs-atlas/internal/module/ingest/quota"
	"log/slog"
	"sync/atomic"
	"time"

	"github.com/naralabs/naralabs-atlas/config"
	"github.com/naralabs/naralabs-atlas/internal/client/stellar"
	"github.com/naralabs/naralabs-atlas/internal/module/ingest/model"
	"github.com/naralabs/naralabs-atlas/internal/module/ingest/repository"
	"github.com/naralabs/naralabs-atlas/lib/realtime"
	"github.com/naralabs/naralabs-atlas/lib/rpcchain"
	"github.com/naralabs/naralabs-atlas/lib/scval"
)

type IngestWorkerService struct {
	cfg atomic.Pointer[config.Config]
	log *slog.Logger

	stellar     stellar.Client
	cursorRepo  repository.CursorRepository
	eventRepo   repository.EventRepository
	derivedRepo repository.DerivedRepository
	publisher   realtime.Publisher
	semantic    *SemanticEnricher
	webhooks    WebhookEnqueuer
	// intake limits how many events are taken in; nil takes every event.
	intake *quota.Ledger

	pollInterval atomic.Int64
	lastReorg    atomic.Int64

	// drainedAt is the head ledger the last cycle read in full, or 0. The next
	// cycle starts at that ledger again, and its events were already taken in.
	// Only the poll loop touches it.
	drainedAt uint32

	// stage holds the time spent in each stage of the current cycle. Only the
	// poll loop touches it.
	stage cycleStage
}

type cycleStage struct {
	fetch   time.Duration
	persist time.Duration
}

func NewIngestWorkerService(
	cfg *config.Config,
	log *slog.Logger,
	stellarClient stellar.Client,
	cursorRepo repository.CursorRepository,
	eventRepo repository.EventRepository,
	derivedRepo repository.DerivedRepository,
	publisher realtime.Publisher,
	semantic *SemanticEnricher,
) *IngestWorkerService {
	w := &IngestWorkerService{
		log:         log,
		stellar:     stellarClient,
		cursorRepo:  cursorRepo,
		eventRepo:   eventRepo,
		derivedRepo: derivedRepo,
		publisher:   publisher,
		semantic:    semantic,
	}
	w.SetConfig(cfg)
	return w
}

// SetIntake turns on the intake quota for live ingest.
func (w *IngestWorkerService) SetIntake(l *quota.Ledger) {
	w.intake = l
}

func (w *IngestWorkerService) SetConfig(cfg *config.Config) {
	if cfg == nil {
		return
	}
	w.cfg.Store(cfg)
	w.pollInterval.Store(cfg.Ingest.PollInterval.Nanoseconds())
}

func (w *IngestWorkerService) cfgSnapshot() *config.Config {
	return w.cfg.Load()
}

func (w *IngestWorkerService) Run(ctx context.Context) error {
	cfg := w.cfgSnapshot()
	w.log.Info("atlas ingest worker started",
		"service", cfg.ServiceName,
		"network", cfg.Stellar.Network,
		"poll_interval", cfg.Ingest.PollInterval.String(),
	)

	if _, err := w.ingestOnce(ctx); err != nil {
		w.log.Error("initial ingest cycle failed", "error", err)
	}

	for {
		interval := time.Duration(w.pollInterval.Load())
		if interval <= 0 {
			interval = w.cfgSnapshot().Ingest.PollInterval
		}
		timer := time.NewTimer(interval)
		select {
		case <-ctx.Done():
			timer.Stop()
			w.log.Info("atlas ingest worker stopped")
			return ctx.Err()
		case <-timer.C:
			caughtUp, err := w.ingestOnce(ctx)
			if err != nil {
				w.log.Error("ingest cycle failed", "error", err)
			}
			cfg = w.cfgSnapshot()
			next := NextAdaptivePoll(interval, cfg.Ingest.PollIntervalMin, cfg.Ingest.PollIntervalMax, caughtUp)
			w.pollInterval.Store(next.Nanoseconds())
		}
	}
}

func (w *IngestWorkerService) ingestOnce(ctx context.Context) (bool, error) {
	cfg := w.cfgSnapshot()
	state, err := w.cursorRepo.Get(ctx, cfg.Stellar.Network)
	if err != nil {
		return false, err
	}

	w.stage = cycleStage{}
	cycleStart := time.Now()
	latestLedger, err := w.stellar.LatestLedger(ctx)
	if err != nil {
		return false, err
	}
	headDur := time.Since(cycleStart)

	startLedger, err := ResolveColdStart(
		state.LastLedger,
		latestLedger,
		cfg.Ingest.RetentionLedgers,
		cfg.Ingest.StartLedgerRaw,
	)
	if err != nil {
		return false, err
	}

	if startLedger >= latestLedger {
		w.log.Debug("already caught up",
			"last_ledger", state.LastLedger,
			"latest_ledger", latestLedger,
		)
		return true, nil
	}

	if err := w.maybeRescanReorg(ctx, cfg, state, startLedger); err != nil {
		return false, err
	}

	// Each contract batch keeps its own read position. The cursor is the lowest
	// of them, so nothing unread is ever skipped. Batches that drain to the
	// head are not fetched again; a busy batch cut at the page limit keeps
	// reading from where it stopped.
	cursor, n, err := w.ingestBatches(ctx, cfg, startLedger, latestLedger, func(next uint32) error {
		return w.cursorRepo.Upsert(ctx, cfg.Stellar.Network, next, "")
	})
	if err != nil {
		return false, err
	}
	w.drainedAt = 0
	if cursor >= latestLedger {
		w.drainedAt = latestLedger
	}
	if cursor <= startLedger {
		// No forward progress: a re-anchor, or one ledger holding more events than
		// the page limit. Never jump to the chain head: that skips events.
		w.log.Warn("ingest made no ledger progress; holding cursor",
			"last_ledger", startLedger, "latest_ledger", latestLedger)
		return false, nil
	}

	w.log.Info("ingest cycle completed",
		"events", n,
		"from_ledger", startLedger,
		"to_ledger", cursor,
		"latest_ledger", latestLedger,
		"scval_failures", scval.FailureCount(),
		"ms_total", time.Since(cycleStart).Milliseconds(),
		"ms_head", headDur.Milliseconds(),
		"ms_fetch", w.stage.fetch.Milliseconds(),
		"ms_persist", w.stage.persist.Milliseconds(),
	)

	return cursor >= latestLedger, nil
}

// maxIngestPasses bounds how long one poll cycle runs before it yields to the
// next poll. A pass fetches only the batches that still have events to read.
const maxIngestPasses = 200

// ingestBatches reads every contract batch from `from` through `latest`,
// persisting as it goes, and returns the lowest ledger that all batches have
// read through. `commit` is called with that position after each pass, so a
// crash replays at most one pass (writes are idempotent: the read API uses FINAL).
func (w *IngestWorkerService) ingestBatches(
	ctx context.Context,
	cfg *config.Config,
	from, latest uint32,
	commit func(uint32) error,
) (uint32, int, error) {
	batches, err := watchBatches(cfg)
	if err != nil {
		return from, 0, err
	}
	pos := make([]uint32, len(batches))
	done := make([]bool, len(batches))
	for i := range pos {
		pos[i] = from
	}
	lowest := func() uint32 {
		m := pos[0]
		for _, p := range pos[1:] {
			if p < m {
				m = p
			}
		}
		return m
	}

	total := 0
	committed := from
	for pass := 0; pass < maxIngestPasses; pass++ {
		progressed := false
		for i, batch := range batches {
			if done[i] {
				continue
			}
			fetchStart := time.Now()
			events, next, fetchErr := w.stellar.FetchEvents(ctx, cfg.Stellar.Network, stellar.FetchEventsInput{
				StartLedger: pos[i],
				EndLedger:   latest,
				Limit:       uint32(cfg.Ingest.PageLimit),
				ContractIDs: batch.ContractIDs,
				EventNames:  batch.EventNames,
			})
			w.stage.fetch += time.Since(fetchStart)
			if rpcchain.IsReanchorCursor(fetchErr) {
				w.log.Warn("rpc endpoint switched during pagination, re-anchoring",
					"from_ledger", pos[i],
					"batch", stellar.FilterBatchLabel(batch.ContractIDs),
				)
				return lowest(), total, nil
			}
			if fetchErr != nil {
				return lowest(), total, fetchErr
			}

			events = dropAlreadyRead(events, from, w.drainedAt)
			admitted, admitErr := admitIntake(ctx, w.intake, events)
			if admitErr != nil {
				return lowest(), total, admitErr
			}
			materialized := w.materializeBatch(ctx, admitted)
			persistStart := time.Now()
			if err := w.persist(ctx, materialized); err != nil {
				discardIntake(w.intake)
				return lowest(), total, err
			}
			if err := commitIntake(ctx, w.intake); err != nil {
				return lowest(), total, err
			}
			w.stage.persist += time.Since(persistStart)
			total += len(materialized)

			switch {
			case next >= latest:
				done[i] = true
				pos[i] = latest
				progressed = true
			case next > pos[i]:
				pos[i] = next
				progressed = true
			}
		}

		cursor := lowest()
		if cursor > committed {
			if err := commit(cursor); err != nil {
				return committed, total, err
			}
			committed = cursor
		}
		if committed >= latest || ctx.Err() != nil {
			break
		}
		if !progressed {
			// A batch cannot move past a ledger holding more events than the page
			// limit. Hold here and say so; the cursor never jumps past unread events.
			w.log.Warn("ingest made no ledger progress; holding cursor",
				"last_ledger", committed, "latest_ledger", latest)
			break
		}
	}
	return committed, total, nil
}

func (w *IngestWorkerService) persist(ctx context.Context, events []model.ContractEvent) error {
	if len(events) == 0 {
		return nil
	}
	cfg := w.cfgSnapshot()
	chunkSize := cfg.Ingest.BatchSize
	if chunkSize <= 0 {
		chunkSize = len(events)
	}
	for i := 0; i < len(events); i += chunkSize {
		end := i + chunkSize
		if end > len(events) {
			end = len(events)
		}
		chunk := events[i:end]
		if err := w.eventRepo.UpsertBatch(ctx, chunk); err != nil {
			return err
		}
		addrs, tokens := ExtractDerived(chunk)
		if len(addrs) > 0 {
			if err := w.derivedRepo.UpsertAddresses(ctx, addrs); err != nil {
				return err
			}
		}
		if len(tokens) > 0 {
			if err := w.derivedRepo.UpsertTokenEvents(ctx, tokens); err != nil {
				return err
			}
		}
		if w.webhooks != nil {
			// Returning the error keeps the cursor where it is, so this batch is
			// retried. Deliveries are idempotent per event, so a retry cannot
			// send an event twice.
			if err := w.webhooks.Enqueue(ctx, cfg.Stellar.Network, chunk); err != nil {
				return err
			}
		}
		w.publishIngest(ctx, chunk)
	}
	return nil
}

func (w *IngestWorkerService) maybeRescanReorg(
	ctx context.Context,
	cfg *config.Config,
	state model.IngestState,
	startLedger uint32,
) error {
	if cfg.Ingest.ReorgWindow == 0 {
		return nil
	}
	now := time.Now().UnixNano()
	last := w.lastReorg.Load()
	if last > 0 && time.Duration(now-last) < cfg.Ingest.ReorgInterval {
		return nil
	}
	reorgFrom := ReorgFromLedger(state.LastLedger, cfg.Ingest.ReorgWindow)
	if reorgFrom == 0 || reorgFrom >= startLedger {
		return nil
	}

	w.log.Info("reorg rescan starting", "from_ledger", reorgFrom, "to_ledger", startLedger)
	batches, err := watchBatches(cfg)
	if err != nil {
		return err
	}
	existing, err := w.eventRepo.ExistingIDs(ctx, cfg.Stellar.Network, reorgFrom, startLedger)
	if err != nil {
		return err
	}
	for _, batch := range batches {
		events, err := fetchWindowEvents(ctx, w.stellar, cfg.Stellar.Network, uint32(cfg.Ingest.PageLimit), reorgFrom, startLedger, batch.ContractIDs, batch.EventNames)
		if err != nil {
			return err
		}
		// Stored events were counted when first taken in, so they are re-stored
		// without counting again. Events not yet stored go through the intake quota.
		known, fresh := splitStored(events, existing)
		admitted, err := admitIntake(ctx, w.intake, fresh)
		if err != nil {
			return err
		}
		if err := w.persist(ctx, w.materializeBatch(ctx, append(known, admitted...))); err != nil {
			discardIntake(w.intake)
			return err
		}
		if err := commitIntake(ctx, w.intake); err != nil {
			return err
		}
	}
	w.lastReorg.Store(now)
	return nil
}

// splitStored separates events already in the store from the rest, by event ID.
func splitStored(events []stellar.ContractEvent, stored map[string]struct{}) (known, fresh []stellar.ContractEvent) {
	for _, e := range events {
		if _, ok := stored[e.ID]; ok {
			known = append(known, e)
		} else {
			fresh = append(fresh, e)
		}
	}
	return known, fresh
}

func (w *IngestWorkerService) materializeBatch(ctx context.Context, events []stellar.ContractEvent) []model.ContractEvent {
	out := MaterializeEvents(events, scval.DefaultParser)
	if w.semantic != nil {
		w.semantic.ApplyBatch(ctx, out, false)
	}
	return out
}

// watchBatches returns the RPC batches for every watched contract, each with its own event names.
func watchBatches(cfg *config.Config) ([]stellar.WatchBatch, error) {
	watches, err := cfg.ContractWatches()
	if err != nil {
		return nil, err
	}
	specs := make([]stellar.WatchSpec, 0, len(watches))
	for _, w := range watches {
		specs = append(specs, stellar.WatchSpec{ContractID: w.ContractID, EventNames: w.EventNames})
	}
	return stellar.BuildWatchBatches(specs, cfg.WatchedEventNames(), 25), nil
}

// dropAlreadyRead removes events of the ledger the previous cycle read in full.
// That cycle took them in already, and the next cycle starts at the same ledger,
// so keeping them would count them against the intake quota a second time.
func dropAlreadyRead(events []stellar.ContractEvent, from, drainedAt uint32) []stellar.ContractEvent {
	if from == 0 || from != drainedAt {
		return events
	}
	out := make([]stellar.ContractEvent, 0, len(events))
	for _, e := range events {
		if e.Ledger != from {
			out = append(out, e)
		}
	}
	return out
}
