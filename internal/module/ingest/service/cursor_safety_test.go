package service

import (
	"context"
	"fmt"
	"testing"

	"github.com/naralabs/naralabs-atlas/internal/client/stellar"
	"github.com/naralabs/naralabs-atlas/internal/module/ingest/model"
)

// contractStellar serves events per contract, like the RPC client does with
// one filter per contract: a batch that drains reports the chain head, a batch
// cut at the page limit reports the position it reached.
type contractStellar struct {
	head   uint32
	events map[string][]stellar.ContractEvent // contract -> events by ledger
}

func (c *contractStellar) LatestLedger(context.Context) (uint32, error) { return c.head, nil }

func (c *contractStellar) FetchEvents(
	_ context.Context,
	_ string,
	in stellar.FetchEventsInput,
) ([]stellar.ContractEvent, uint32, error) {
	var out []stellar.ContractEvent
	for _, id := range in.ContractIDs {
		for _, e := range c.events[id] {
			if e.Ledger < in.StartLedger || e.Ledger > in.EndLedger {
				continue
			}
			out = append(out, e)
			if uint32(len(out)) == in.Limit {
				return out, e.Ledger, nil
			}
		}
	}
	return out, c.head, nil
}

// Two contract batches: a quiet one that drains to the head, and a busy one that
// hits the page limit early. The cursor may only advance to where the busy batch
// stopped reading, or events after that point are skipped forever.
func TestIngestOnceCursorDoesNotSkipBusyBatch(t *testing.T) {
	var ids []string
	for i := 0; i < 26; i++ {
		ids = append(ids, fmt.Sprintf("C%02d", i))
	}
	busy := ids[25] // second batch (batch size 25)

	var busyEvents []stellar.ContractEvent
	for l := uint32(101); l <= 200; l++ {
		for i := 0; i < 15; i++ {
			busyEvents = append(busyEvents, stellar.ContractEvent{
				ID: fmt.Sprintf("e-%d-%d", l, i), Network: "testnet", ContractID: busy, Ledger: l,
			})
		}
	}

	cfg := testConfig()
	cfg.Ingest.WatchedContracts = joinCSV(ids)
	cfg.Ingest.PageLimit = 1000
	src := &contractStellar{head: 200, events: map[string][]stellar.ContractEvent{busy: busyEvents}}
	cursor := &fakeCursorRepo{state: model.IngestState{LastLedger: 100}}
	events := &fakeEventRepo{}

	w := NewIngestWorkerService(cfg, testLogger(), src, cursor, events, &fakeDerivedRepo{}, nil, nil)
	if _, err := w.ingestOnce(context.Background()); err != nil {
		t.Fatal(err)
	}
	// Every busy-batch event must be persisted in the same cycle: the 1000-event
	// page cut must be resumed, not skipped by moving the cursor to the head.
	seen := make(map[string]bool, len(events.events))
	for _, e := range events.events {
		seen[e.ID] = true
	}
	if len(seen) != len(busyEvents) {
		t.Fatalf("persisted %d distinct events, want %d (events skipped)", len(seen), len(busyEvents))
	}
	if cursor.lastLedger != 200 {
		t.Fatalf("cursor=%d, want 200", cursor.lastLedger)
	}
}

func joinCSV(ids []string) string {
	out := ""
	for i, id := range ids {
		if i > 0 {
			out += ","
		}
		out += id
	}
	return out
}
