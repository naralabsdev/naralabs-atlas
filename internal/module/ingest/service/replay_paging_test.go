package service

import (
	"context"
	"fmt"
	"testing"

	"github.com/naralabs/naralabs-atlas/internal/module/ingest/model"
)

// pagingEventRepo mimics ListByLedgerRange: ordered by ledger, capped at limit.
type pagingEventRepo struct {
	*fakeEventRepo
	all   []model.ContractEvent
	calls int
}

func (p *pagingEventRepo) ListByLedgerRange(
	_ context.Context,
	_ string,
	from, to uint32,
	limit int,
) ([]model.ContractEvent, error) {
	p.calls++
	out := make([]model.ContractEvent, 0, limit)
	for _, e := range p.all {
		if e.Ledger < from || e.Ledger > to {
			continue
		}
		out = append(out, e)
		if len(out) == limit {
			break
		}
	}
	return out, nil
}

// Dense ledgers (more events than the batch size per window) must not stall
// the replay cursor or process any event twice.
func TestReplayServiceAdvancesThroughDenseLedgers(t *testing.T) {
	const ledgers = 100
	const perLedger = 30 // 3000 events total, batch size 500

	var all []model.ContractEvent
	for l := uint32(1); l <= ledgers; l++ {
		for i := 0; i < perLedger; i++ {
			all = append(all, model.ContractEvent{
				ID:         fmt.Sprintf("e-%d-%d", l, i),
				Network:    "testnet",
				ContractID: "C1",
				Ledger:     l,
				TopicsXDR:  []string{},
			})
		}
	}

	cfg := testConfig()
	cfg.Replay.BatchSize = 500
	repo := &pagingEventRepo{fakeEventRepo: &fakeEventRepo{}, all: all}
	svc := NewReplayService(cfg, testLogger(), repo, &fakeDerivedRepo{}, nil)

	if err := svc.Run(context.Background(), 1, ledgers); err != nil {
		t.Fatal(err)
	}

	if got := len(repo.events); got != len(all) {
		t.Fatalf("upserted=%d want=%d", got, len(all))
	}
	seen := make(map[string]bool, len(all))
	for _, e := range repo.events {
		if seen[e.ID] {
			t.Fatalf("event %s replayed twice", e.ID)
		}
		seen[e.ID] = true
	}
	// One query per ~batch of ledgers, not one per handful of events.
	if repo.calls > 2*ledgers*perLedger/500+5 {
		t.Fatalf("too many range queries: %d", repo.calls)
	}
}

// A single ledger with more events than the batch size must be replayed whole.
// Mainnet ledgers can hold well over 500 Soroban events; before the fix, the
// replay read the first batch of such a ledger and moved on, leaving the rest
// of its events un-decoded and never re-upserted.
func TestReplayServiceReplaysLedgerLargerThanBatchWhole(t *testing.T) {
	const big = 1200
	var all []model.ContractEvent
	for i := 0; i < big; i++ {
		all = append(all, model.ContractEvent{
			ID:         fmt.Sprintf("big-%d", i),
			Network:    "testnet",
			ContractID: "C1",
			Ledger:     7,
			TopicsXDR:  []string{},
		})
	}
	all = append(all, model.ContractEvent{ID: "after", Network: "testnet", ContractID: "C1", Ledger: 8, TopicsXDR: []string{}})

	cfg := testConfig()
	cfg.Replay.BatchSize = 500
	repo := &pagingEventRepo{fakeEventRepo: &fakeEventRepo{}, all: all}
	svc := NewReplayService(cfg, testLogger(), repo, &fakeDerivedRepo{}, nil)

	if err := svc.Run(context.Background(), 1, 10); err != nil {
		t.Fatal(err)
	}
	seen := make(map[string]bool, len(all))
	for _, e := range repo.events {
		seen[e.ID] = true
	}
	for i := 0; i < big; i++ {
		if id := fmt.Sprintf("big-%d", i); !seen[id] {
			t.Fatalf("event %s of the large ledger was never replayed", id)
		}
	}
	if !seen["after"] {
		t.Fatal("event in the following ledger was not replayed")
	}
}
