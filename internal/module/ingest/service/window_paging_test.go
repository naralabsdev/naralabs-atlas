package service

import (
	"context"
	"fmt"
	"testing"

	"github.com/naralabs/naralabs-atlas/internal/client/stellar"
)

// limitedStellar behaves like the RPC client: events in [start, end] ordered by
// ledger, one per ledger, cut at the page limit, returning the position reached.
type limitedStellar struct {
	events []stellar.ContractEvent
	head   uint32
}

func (l *limitedStellar) LatestLedger(context.Context) (uint32, error) { return l.head, nil }

func (l *limitedStellar) FetchEvents(
	_ context.Context,
	_ string,
	in stellar.FetchEventsInput,
) ([]stellar.ContractEvent, uint32, error) {
	var out []stellar.ContractEvent
	var pos uint32
	for _, e := range l.events {
		if e.Ledger < in.StartLedger || e.Ledger > in.EndLedger {
			continue
		}
		out = append(out, e)
		pos = e.Ledger
		if uint32(len(out)) == in.Limit {
			return out, pos, nil
		}
	}
	return out, l.head, nil
}

func denseEvents(ledgers, perLedger uint32) []stellar.ContractEvent {
	var out []stellar.ContractEvent
	for l := uint32(1); l <= ledgers; l++ {
		for i := uint32(0); i < perLedger; i++ {
			out = append(out, stellar.ContractEvent{
				ID:         fmt.Sprintf("e-%d-%d", l, i),
				Network:    "testnet",
				ContractID: "C1",
				Ledger:     l,
			})
		}
	}
	return out
}

// A window with more events than one page must return all of them.
func TestFetchWindowEventsReadsWholeWindow(t *testing.T) {
	src := &limitedStellar{events: denseEvents(200, 10), head: 200} // 2000 events
	got, err := fetchWindowEvents(context.Background(), src, "testnet", 500, 1, 200, []string{"C1"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2000 {
		t.Fatalf("got %d events, want 2000", len(got))
	}
}

// One ledger larger than the page limit cannot be paged past; it must fail
// loudly instead of silently dropping events.
func TestFetchWindowEventsErrorsOnOversizedLedger(t *testing.T) {
	src := &limitedStellar{events: denseEvents(1, 600), head: 1}
	if _, err := fetchWindowEvents(context.Background(), src, "testnet", 500, 1, 1, []string{"C1"}, nil); err == nil {
		t.Fatal("expected stall error for a ledger above the page limit")
	}
}

// Like the real RPC, this source ignores EndLedger and keeps serving pages to
// the chain head. The window must still stop at toLedger.
type headlessStellar struct {
	events []stellar.ContractEvent
	head   uint32
}

func (h *headlessStellar) LatestLedger(context.Context) (uint32, error) { return h.head, nil }

func (h *headlessStellar) FetchEvents(
	_ context.Context,
	_ string,
	in stellar.FetchEventsInput,
) ([]stellar.ContractEvent, uint32, error) {
	var out []stellar.ContractEvent
	var pos uint32
	for _, e := range h.events {
		if e.Ledger < in.StartLedger {
			continue
		}
		out = append(out, e)
		pos = e.Ledger
		if uint32(len(out)) == in.Limit {
			return out, pos, nil
		}
	}
	return out, h.head, nil
}

func TestFetchWindowEventsStopsAtWindowEnd(t *testing.T) {
	src := &headlessStellar{events: denseEvents(5000, 10), head: 5000} // 50k events to head
	got, err := fetchWindowEvents(context.Background(), src, "testnet", 1000, 1, 12, []string{"C1"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 120 {
		t.Fatalf("got %d events, want 120 (ledgers 1-12)", len(got))
	}
	for _, e := range got {
		if e.Ledger > 12 {
			t.Fatalf("event past window end: ledger %d", e.Ledger)
		}
	}
}
