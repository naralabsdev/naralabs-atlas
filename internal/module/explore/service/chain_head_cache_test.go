package service

import (
	"context"
	"testing"
	"time"

	"github.com/naralabs/naralabs-atlas/internal/module/explore/model"
)

type countingHeadStellar struct {
	fakeStellarClient
	calls int
}

func (c *countingHeadStellar) LatestLedger(context.Context) (uint32, error) {
	c.calls++
	return c.head, nil
}

func TestGetStatsSharesChainHeadLookup(t *testing.T) {
	stellar := &countingHeadStellar{fakeStellarClient: fakeStellarClient{head: 110}}
	svc := NewExploreService(&fakeExploreRepo{stats: model.NetworkStats{LastIngestedLedger: 100}}, stellar).WithQueryCache(time.Minute, 10*time.Minute, 3)

	for i := 0; i < 5; i++ {
		stats, err := svc.GetStats(context.Background(), "testnet")
		if err != nil {
			t.Fatal(err)
		}
		if stats.ChainHeadLedger == nil || *stats.ChainHeadLedger != 110 {
			t.Fatalf("chain head = %v, want 110", stats.ChainHeadLedger)
		}
	}
	if stellar.calls != 1 {
		t.Fatalf("RPC LatestLedger called %d times for 5 stats calls, want 1", stellar.calls)
	}
}

func TestGetStatsReadsIngestCursorLive(t *testing.T) {
	stellar := &countingHeadStellar{fakeStellarClient: fakeStellarClient{head: 200}}
	repo := &fakeExploreRepo{stats: model.NetworkStats{LastIngestedLedger: 100}, cursorLedger: 195}
	svc := NewExploreService(repo, stellar).WithQueryCache(time.Minute, 10*time.Minute, 3)

	// Cached aggregates say 100. The live cursor says 195, and that is what is served.
	if _, err := svc.GetStats(context.Background(), "testnet"); err != nil {
		t.Fatal(err)
	}
	repo.cursorLedger = 198
	stats, err := svc.GetStats(context.Background(), "testnet")
	if err != nil {
		t.Fatal(err)
	}
	if stats.LastIngestedLedger != 198 {
		t.Fatalf("last ingested = %d, want live cursor 198", stats.LastIngestedLedger)
	}
	if stats.IngestLagLedgers == nil || *stats.IngestLagLedgers != 2 {
		t.Fatalf("lag = %v, want 2", stats.IngestLagLedgers)
	}
}

func TestGetStatsUsesHeadClientForRequestedNetwork(t *testing.T) {
	testnet := &countingHeadStellar{fakeStellarClient: fakeStellarClient{head: 110}}
	mainnet := &countingHeadStellar{fakeStellarClient: fakeStellarClient{head: 300}}
	svc := NewExploreService(&fakeExploreRepo{stats: model.NetworkStats{LastIngestedLedger: 100}}, testnet).
		WithQueryCache(time.Minute, 10*time.Minute, 3).
		WithHeadClient("mainnet", mainnet)

	stats, err := svc.GetStats(context.Background(), "mainnet")
	if err != nil {
		t.Fatal(err)
	}
	if stats.ChainHeadLedger == nil || *stats.ChainHeadLedger != 300 {
		t.Fatalf("mainnet head = %v, want 300", stats.ChainHeadLedger)
	}
	stats, err = svc.GetStats(context.Background(), "testnet")
	if err != nil {
		t.Fatal(err)
	}
	if stats.ChainHeadLedger == nil || *stats.ChainHeadLedger != 110 {
		t.Fatalf("testnet head = %v, want 110", stats.ChainHeadLedger)
	}
	if testnet.calls != 1 || mainnet.calls != 1 {
		t.Fatalf("calls testnet=%d mainnet=%d, want 1 each", testnet.calls, mainnet.calls)
	}
}
