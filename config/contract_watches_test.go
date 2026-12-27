package config

import "testing"

const (
	testXLMSAC  = "CAS3J7GYLGXMF6TDJBBYYSE3HQ6BBSMLNUQ34T6TZMYMW2EVH34XOWMA"
	testUSDCSAC = "CCW67TSZV3SSS2HXMBQ5JFGCKJNXKZM7UQUWUZPUTHXSTZLEO7SJMI75"
	testBlend   = "CBAKAZUEJBAFA2DCGBRS2WKJT3FNIMJBHTFL76AY7XMAVEINQNNIQWAO"
)

func TestContractWatchesPerContractNames(t *testing.T) {
	cfg := &Config{}
	cfg.Ingest.WatchedContracts = testXLMSAC + "," + testUSDCSAC
	cfg.Ingest.WatchedContractEvents = testXLMSAC + ":transfer|mint|burn," + testBlend + ":supply|withdraw"

	got, err := cfg.ContractWatches()
	if err != nil {
		t.Fatalf("ContractWatches: %v", err)
	}
	if len(got) != 3 {
		t.Fatalf("want 3 watches, got %d: %+v", len(got), got)
	}
	if got[0].ContractID != testXLMSAC || len(got[0].EventNames) != 3 || got[0].EventNames[0] != "transfer" {
		t.Errorf("XLM watch wrong: %+v", got[0])
	}
	if got[1].ContractID != testUSDCSAC || got[1].EventNames != nil {
		t.Errorf("USDC should fall back to global names (nil), got %+v", got[1])
	}
	if got[2].ContractID != testBlend || len(got[2].EventNames) != 2 {
		t.Errorf("Blend watch from map only should be appended: %+v", got[2])
	}
}

func TestContractWatchesEmpty(t *testing.T) {
	cfg := &Config{}
	got, err := cfg.ContractWatches()
	if err != nil || len(got) != 0 {
		t.Fatalf("want no watches and no error, got %v %v", got, err)
	}
}

func TestContractWatchesRejectsBadEntries(t *testing.T) {
	cases := map[string]string{
		"missing colon":   testXLMSAC,
		"bad contract id": "GABC:transfer",
		"no names":        testXLMSAC + ":",
		"too many names":  testXLMSAC + ":a|b|c|d|e|f",
		"invalid event":   testXLMSAC + ":bad-name",
	}
	for name, raw := range cases {
		cfg := &Config{}
		cfg.Ingest.WatchedContractEvents = raw
		if _, err := cfg.ContractWatches(); err == nil {
			t.Errorf("%s: want error for %q", name, raw)
		}
	}
}

func TestIntakeNameBudgetMap(t *testing.T) {
	cfg := &Config{}
	cfg.Ingest.IntakeNameBudgets = "transfer:500000, mint:200000,clawback:100000"
	got, err := cfg.IntakeNameBudgetMap()
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if got["transfer"] != 500000 || got["mint"] != 200000 || got["clawback"] != 100000 || len(got) != 3 {
		t.Fatalf("unexpected budgets: %v", got)
	}
}

func TestIntakeNameBudgetMapRejectsBadEntries(t *testing.T) {
	for _, raw := range []string{"transfer", "transfer:0", "transfer:abc", "bad-name:10"} {
		cfg := &Config{}
		cfg.Ingest.IntakeNameBudgets = raw
		if _, err := cfg.IntakeNameBudgetMap(); err == nil {
			t.Errorf("want error for %q", raw)
		}
	}
}
