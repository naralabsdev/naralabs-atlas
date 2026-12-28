package service

import (
	"context"
	"fmt"
	"log/slog"

	"github.com/naralabs/naralabs-atlas/config"
	"github.com/naralabs/naralabs-atlas/internal/module/ingest/model"
	"github.com/naralabs/naralabs-atlas/internal/module/ingest/repository"
	"github.com/naralabs/naralabs-atlas/lib/scval"
)

// wholeLedgerLimit bounds how many events of one ledger replay reads at once.
// Soroban ledgers on mainnet hold on the order of a few thousand events at most.
const wholeLedgerLimit = 100000

type ReplayService struct {
	cfg       *config.Config
	log       *slog.Logger
	eventRepo repository.EventRepository
	derived   repository.DerivedRepository
	semantic  *SemanticEnricher
}

func NewReplayService(
	cfg *config.Config,
	log *slog.Logger,
	eventRepo repository.EventRepository,
	derived repository.DerivedRepository,
	semantic *SemanticEnricher,
) *ReplayService {
	return &ReplayService{
		cfg:       cfg,
		log:       log,
		eventRepo: eventRepo,
		derived:   derived,
		semantic:  semantic,
	}
}

func (s *ReplayService) Run(ctx context.Context, fromLedger, toLedger uint32) error {
	if toLedger > 0 && fromLedger > toLedger {
		return fmt.Errorf("from_ledger must be <= to_ledger")
	}

	limit := s.cfg.Replay.BatchSize
	if limit <= 0 {
		limit = 500
	}

	cursor := fromLedger
	total := 0
	for {
		if toLedger > 0 && cursor > toLedger {
			break
		}
		upper := cursor + uint32(limit) - 1
		if toLedger > 0 && upper > toLedger {
			upper = toLedger
		}

		events, err := s.eventRepo.ListByLedgerRange(ctx, s.cfg.Stellar.Network, cursor, upper, limit)
		if err != nil {
			return err
		}
		if len(events) == 0 {
			if toLedger > 0 && cursor >= toLedger {
				break
			}
			if toLedger == 0 {
				break
			}
			cursor = upper + 1
			continue
		}

		// The query is capped at `limit` events, so a full batch may end inside
		// a ledger. Defer that last ledger to the next batch so every ledger is
		// processed whole, and advance the cursor by ledgers, not events.
		next := upper + 1
		if len(events) >= limit {
			lastLedger := events[len(events)-1].Ledger
			keep := len(events)
			for keep > 0 && events[keep-1].Ledger == lastLedger {
				keep--
			}
			if keep > 0 {
				events = events[:keep]
				next = lastLedger
			} else {
				// One ledger holds more than `limit` events. Read that ledger
				// whole, so no event of it is skipped, then move past it.
				s.log.Warn("replay batch is a single ledger larger than batch size; reading the whole ledger",
					"ledger", lastLedger, "batch_size", limit)
				whole, err := s.eventRepo.ListByLedgerRange(ctx, s.cfg.Stellar.Network, lastLedger, lastLedger, wholeLedgerLimit)
				if err != nil {
					return err
				}
				if len(whole) >= wholeLedgerLimit {
					return fmt.Errorf("ledger %d has at least %d events; raise wholeLedgerLimit", lastLedger, wholeLedgerLimit)
				}
				events = whole
				next = lastLedger + 1
			}
		}

		rematerialized := rematerialize(events)
		if s.semantic != nil {
			s.semantic.ApplyBatch(ctx, rematerialized, true)
		}
		if err := s.eventRepo.UpsertBatch(ctx, rematerialized); err != nil {
			return err
		}
		addrs, tokens := ExtractDerived(rematerialized)
		if len(addrs) > 0 {
			if err := s.derived.UpsertAddresses(ctx, addrs); err != nil {
				return err
			}
		}
		if len(tokens) > 0 {
			if err := s.derived.UpsertTokenEvents(ctx, tokens); err != nil {
				return err
			}
		}

		total += len(rematerialized)
		cursor = next
	}

	s.log.Info("decoder replay completed",
		"network", s.cfg.Stellar.Network,
		"from_ledger", fromLedger,
		"to_ledger", toLedger,
		"events", total,
		"semantic", s.semantic != nil,
		"scval_failures", scval.FailureCount(),
	)
	return nil
}

func rematerialize(events []model.ContractEvent) []model.ContractEvent {
	parser := scval.DefaultParser
	out := make([]model.ContractEvent, 0, len(events))
	for _, event := range events {
		topicsJSON := parser.NormalizeTopics(event.TopicsXDR, nil)
		valueJSON := parser.NormalizeValue(event.ValueXDR, nil)
		out = append(out, model.ContractEvent{
			ID:              event.ID,
			Network:         event.Network,
			ContractID:      event.ContractID,
			Ledger:          event.Ledger,
			TxnHash:         event.TxnHash,
			EventType:       event.EventType,
			TopicsXDR:       append([]string(nil), event.TopicsXDR...),
			ValueXDR:        event.ValueXDR,
			TopicsJSON:      string(topicsJSON),
			ValueJSON:       string(valueJSON),
			SemanticDecoded: event.SemanticDecoded,
			IngestedAt:      event.IngestedAt,
		})
	}
	return out
}
