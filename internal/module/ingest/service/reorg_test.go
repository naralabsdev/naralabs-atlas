package service

import (
	"context"
	"testing"
	"time"

	"github.com/naralabs/naralabs-atlas/internal/client/stellar"
	"github.com/naralabs/naralabs-atlas/internal/module/ingest/model"
)

func TestMaybeRescanReorgSkipsWhenDisabled(t *testing.T) {
	cfg := testConfig()
	cfg.Ingest.ReorgWindow = 0
	w := NewIngestWorkerService(cfg, testLogger(), &fakeStellarClient{}, &fakeCursorRepo{}, &fakeEventRepo{}, &fakeDerivedRepo{}, nil, nil)
	if err := w.maybeRescanReorg(context.Background(), cfg, model.IngestState{LastLedger: 100}, 110); err != nil {
		t.Fatal(err)
	}
}

func TestMaybeRescanReorgFetchesWindow(t *testing.T) {
	cfg := testConfig()
	cfg.Ingest.ReorgWindow = 10
	cfg.Ingest.ReorgInterval = time.Millisecond
	stellarClient := &fakeStellarClient{
		events: []stellar.ContractEvent{{ID: "e1", Ledger: 95}},
	}
	events := &fakeEventRepo{}
	w := NewIngestWorkerService(cfg, testLogger(), stellarClient, &fakeCursorRepo{state: model.IngestState{LastLedger: 100}}, events, &fakeDerivedRepo{}, nil, nil)
	if err := w.maybeRescanReorg(context.Background(), cfg, model.IngestState{LastLedger: 100}, 110); err != nil {
		t.Fatal(err)
	}
	if stellarClient.fetchCalls == 0 {
		t.Fatal("expected fetch")
	}
	if events.upserts == 0 {
		t.Fatal("expected upsert")
	}
}

func TestSplitStoredSeparatesKnownEvents(t *testing.T) {
	events := []stellar.ContractEvent{{ID: "a"}, {ID: "b"}, {ID: "c"}}
	known, fresh := splitStored(events, map[string]struct{}{"b": {}})
	if len(known) != 1 || known[0].ID != "b" {
		t.Fatalf("known = %+v, want only b", known)
	}
	if len(fresh) != 2 || fresh[0].ID != "a" || fresh[1].ID != "c" {
		t.Fatalf("fresh = %+v, want a and c", fresh)
	}
}

func TestDropAlreadyReadKeepsOnlyNewLedgers(t *testing.T) {
	events := []stellar.ContractEvent{{ID: "a", Ledger: 100}, {ID: "b", Ledger: 101}, {ID: "c", Ledger: 100}}
	got := dropAlreadyRead(events, 100, 100)
	if len(got) != 1 || got[0].ID != "b" {
		t.Fatalf("got %+v, want only ledger 101 event b", got)
	}
}

func TestDropAlreadyReadKeepsEverythingWithoutDrainedCycle(t *testing.T) {
	events := []stellar.ContractEvent{{ID: "a", Ledger: 100}, {ID: "b", Ledger: 101}}
	if got := dropAlreadyRead(events, 100, 0); len(got) != 2 {
		t.Fatalf("partial previous cycle must keep the boundary ledger, got %d", len(got))
	}
	if got := dropAlreadyRead(events, 100, 99); len(got) != 2 {
		t.Fatalf("different drained ledger must keep events, got %d", len(got))
	}
}
