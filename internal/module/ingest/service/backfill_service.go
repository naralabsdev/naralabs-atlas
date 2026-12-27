package service

import (
	"context"
	"fmt"
	"log/slog"
	"time"

	"github.com/naralabs/naralabs-atlas/config"
	"github.com/naralabs/naralabs-atlas/internal/client/horizon"
	"github.com/naralabs/naralabs-atlas/internal/client/stellar"
	"github.com/naralabs/naralabs-atlas/internal/module/ingest/quota"
	"github.com/naralabs/naralabs-atlas/internal/module/ingest/repository"
	"github.com/naralabs/naralabs-atlas/lib/scval"
)

type BackfillService struct {
	cfg          *config.Config
	log          *slog.Logger
	stellar      stellar.Client
	horizon      *horizon.Client
	eventRepo    repository.EventRepository
	derivedRepo  repository.DerivedRepository
	backfillRepo repository.BackfillRepository
	semantic     *SemanticEnricher
	// intake limits how many events are taken in; nil takes every event.
	intake *quota.Ledger
}

// SetIntake applies the intake quota to backfill as well as live ingest.
func (s *BackfillService) SetIntake(l *quota.Ledger) {
	s.intake = l
}

func NewBackfillService(
	cfg *config.Config,
	log *slog.Logger,
	stellarClient stellar.Client,
	horizonClient *horizon.Client,
	eventRepo repository.EventRepository,
	derivedRepo repository.DerivedRepository,
	backfillRepo repository.BackfillRepository,
	semantic *SemanticEnricher,
) *BackfillService {
	return &BackfillService{
		cfg:          cfg,
		log:          log,
		stellar:      stellarClient,
		horizon:      horizonClient,
		eventRepo:    eventRepo,
		derivedRepo:  derivedRepo,
		backfillRepo: backfillRepo,
		semantic:     semantic,
	}
}

func (s *BackfillService) Run(ctx context.Context, fromLedger, toLedger uint32) error {
	if toLedger > 0 && fromLedger > toLedger {
		return fmt.Errorf("from_ledger must be <= to_ledger")
	}
	if toLedger == 0 {
		latest, err := s.stellar.LatestLedger(ctx)
		if err != nil {
			return err
		}
		toLedger = latest
	}

	state, err := s.backfillRepo.Start(ctx, s.cfg.Stellar.Network, fromLedger, toLedger)
	if err != nil {
		return err
	}

	cursor := state.NextLedger
	if cursor == 0 {
		cursor = fromLedger
	}

	interval := s.cfg.Backfill.Interval
	if interval <= 0 {
		interval = 100 * time.Millisecond
	}
	batchSize := s.cfg.Backfill.BatchSize
	if batchSize <= 0 {
		batchSize = 200
	}

	for cursor <= toLedger {
		if err := ctx.Err(); err != nil {
			return err
		}

		end := cursor + uint32(batchSize) - 1
		if end > toLedger {
			end = toLedger
		}

		if err := s.backfillLedgerWindow(ctx, cursor, end); err != nil {
			return err
		}
		if err := s.backfillRepo.UpdateProgress(ctx, s.cfg.Stellar.Network, end+1); err != nil {
			return err
		}
		cursor = end + 1

		timer := time.NewTimer(interval)
		select {
		case <-ctx.Done():
			timer.Stop()
			return ctx.Err()
		case <-timer.C:
		}
	}

	if err := s.backfillRepo.Complete(ctx, s.cfg.Stellar.Network); err != nil {
		return err
	}
	s.log.Info("backfill completed",
		"network", s.cfg.Stellar.Network,
		"from_ledger", fromLedger,
		"to_ledger", toLedger,
	)
	return nil
}

func (s *BackfillService) backfillLedgerWindow(ctx context.Context, fromLedger, toLedger uint32) error {
	batches, err := watchBatches(s.cfg)
	if err != nil {
		return err
	}
	for _, batch := range batches {
		events, err := fetchWindowEvents(ctx, s.stellar, s.cfg.Stellar.Network, uint32(s.cfg.Ingest.PageLimit), fromLedger, toLedger, batch.ContractIDs, batch.EventNames)
		if err != nil {
			return err
		}
		admitted, err := admitIntake(ctx, s.intake, events)
		if err != nil {
			return err
		}
		materialized := MaterializeEvents(admitted, scval.DefaultParser)
		if s.semantic != nil {
			s.semantic.ApplyBatch(ctx, materialized, false)
		}
		if len(materialized) > 0 {
			if err := s.eventRepo.UpsertBatch(ctx, materialized); err != nil {
				discardIntake(s.intake)
				return err
			}
			addrs, tokens := ExtractDerived(materialized)
			if len(addrs) > 0 {
				if err := s.derivedRepo.UpsertAddresses(ctx, addrs); err != nil {
					discardIntake(s.intake)
					return err
				}
			}
			if len(tokens) > 0 {
				if err := s.derivedRepo.UpsertTokenEvents(ctx, tokens); err != nil {
					discardIntake(s.intake)
					return err
				}
			}
		}
		if err := commitIntake(ctx, s.intake); err != nil {
			return err
		}
	}

	// Horizon pass helps discover transaction hashes for ledgers with sparse RPC coverage.
	if s.horizon != nil {
		txs, err := s.horizon.TransactionsByLedgerRange(ctx, int64(fromLedger), int64(toLedger), s.cfg.Backfill.BatchSize)
		if err != nil {
			s.log.Warn("horizon backfill lookup failed", "error", err)
			return nil
		}
		s.log.Debug("horizon transactions scanned", "count", len(txs), "from", fromLedger, "to", toLedger)
	}
	return nil
}

// fetchWindowEvents returns every event for batch in [fromLedger, toLedger].
// A single FetchEvents call stops at the page limit, so this follows the
// returned position until the window is complete.
func fetchWindowEvents(
	ctx context.Context,
	client stellar.Client,
	network string,
	limit uint32,
	fromLedger, toLedger uint32,
	batch []string,
	eventNames []string,
) ([]stellar.ContractEvent, error) {
	if limit == 0 {
		limit = 1000
	}
	var all []stellar.ContractEvent
	// Each page restarts at the boundary ledger, so the same event can come back twice.
	seen := make(map[string]struct{})
	cursor := fromLedger
	for {
		events, next, err := client.FetchEvents(ctx, network, stellar.FetchEventsInput{
			StartLedger: cursor,
			EndLedger:   toLedger,
			Limit:       limit,
			ContractIDs: batch,
			EventNames:  eventNames,
		})
		if err != nil {
			return nil, err
		}
		// The RPC does not stop at toLedger, so events past the window are dropped
		// here, and reaching past it ends the window. Without this a full page at
		// the window end keeps paging to the chain head.
		pastEnd := next > toLedger
		for _, e := range events {
			if e.Ledger > toLedger {
				pastEnd = true
				continue
			}
			if _, dup := seen[e.ID]; dup {
				continue
			}
			seen[e.ID] = struct{}{}
			all = append(all, e)
		}
		if pastEnd {
			return all, nil
		}
		// A page shorter than the limit means the window was read to its end.
		// A full page must be followed, even at toLedger, since more events may
		// remain in that ledger.
		if uint32(len(events)) < limit {
			return all, nil
		}
		if next <= cursor {
			return nil, fmt.Errorf("backfill stalled at ledger %d: more than %d events in one ledger", cursor, limit)
		}
		cursor = next
	}
}
