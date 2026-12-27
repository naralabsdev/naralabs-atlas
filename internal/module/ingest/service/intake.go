package service

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/naralabs/naralabs-atlas/config"
	"github.com/naralabs/naralabs-atlas/internal/client/stellar"
	"github.com/naralabs/naralabs-atlas/internal/module/ingest/quota"
	ingestrepo "github.com/naralabs/naralabs-atlas/internal/module/ingest/repository"
	"github.com/naralabs/naralabs-atlas/lib/scval"
)

// NewIntakeLedger builds the intake quota from config, or returns nil when the quota is off.
func NewIntakeLedger(cfg *config.Config, pool *pgxpool.Pool) (*quota.Ledger, error) {
	if cfg.Ingest.IntakeDailyBudget == 0 {
		return nil, nil
	}
	names, err := cfg.IntakeNameBudgetMap()
	if err != nil {
		return nil, err
	}
	ledger, err := quota.NewLedger(quota.Limits{
		DailyBudget:       cfg.Ingest.IntakeDailyBudget,
		WindowLedgers:     cfg.Ingest.IntakeWindowLedgers,
		ContractWindowCap: cfg.Ingest.IntakeContractWindowCap,
		NameDaily:         names,
	}, ingestrepo.NewQuotaStore(pool, cfg.Stellar.Network))
	if err != nil {
		return nil, fmt.Errorf("intake quota: %w", err)
	}
	return ledger, nil
}

// admitIntake returns the events that fit the quota, in their original order.
// A nil ledger takes every event.
func admitIntake(ctx context.Context, l *quota.Ledger, events []stellar.ContractEvent) ([]stellar.ContractEvent, error) {
	if l == nil {
		return events, nil
	}
	cands := make([]quota.Candidate, len(events))
	for i, e := range events {
		cands[i] = quota.Candidate{Ledger: e.Ledger, ContractID: e.ContractID, Name: topicSymbol(e)}
	}
	mask, err := l.Admit(ctx, cands)
	if err != nil {
		return nil, err
	}
	out := make([]stellar.ContractEvent, 0, len(events))
	for i, e := range events {
		if mask[i] {
			out = append(out, e)
		}
	}
	return out, nil
}

// commitIntake records the admitted counts once their events are stored.
func commitIntake(ctx context.Context, l *quota.Ledger) error {
	if l == nil {
		return nil
	}
	return l.Commit(ctx)
}

// discardIntake drops the admitted counts for events that were not stored.
func discardIntake(l *quota.Ledger) {
	if l != nil {
		l.Discard()
	}
}

// topicSymbol is the first topic's symbol, the name budgets are keyed by. The RPC
// may send topics as XDR only, so they are normalized the same way the stored event is.
func topicSymbol(e stellar.ContractEvent) string {
	topics := scval.DefaultParser.NormalizeTopics(e.TopicsXDR, e.TopicsJSON)
	var items []json.RawMessage
	if err := json.Unmarshal(topics, &items); err != nil || len(items) == 0 {
		return ""
	}
	var t struct {
		Symbol string `json:"symbol"`
	}
	if err := json.Unmarshal(items[0], &t); err != nil {
		return ""
	}
	return t.Symbol
}
