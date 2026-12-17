package stellar

import (
	"encoding/json"
	"testing"

	rpc "github.com/stellar/go-stellar-sdk/protocols/rpc"
	"github.com/stellar/go-stellar-sdk/strkey"
	"github.com/stellar/go-stellar-sdk/xdr"
)

// contractIDs returns n valid Soroban contract strkeys.
func contractIDs(t *testing.T, n int) []string {
	t.Helper()
	out := make([]string, n)
	for i := range out {
		payload := make([]byte, 32)
		payload[0] = byte(i + 1)
		id, err := strkey.Encode(strkey.VersionByteContract, payload)
		if err != nil {
			t.Fatal(err)
		}
		out[i] = id
	}
	return out
}

func mustValid(t *testing.T, filters []rpc.EventFilter) {
	t.Helper()
	if len(filters) > 5 {
		t.Fatalf("got %d filters, RPC allows 5", len(filters))
	}
	for i := range filters {
		if err := filters[i].Valid(); err != nil {
			t.Fatalf("filter %d invalid: %v", i, err)
		}
		if _, err := json.Marshal(filters[i]); err != nil {
			t.Fatalf("filter %d does not marshal: %v", i, err)
		}
	}
}

func TestBuildEventFiltersAllContracts(t *testing.T) {
	filters, err := buildEventFilters(nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(filters) != 1 || len(filters[0].ContractIDs) != 0 || len(filters[0].Topics) != 0 {
		t.Fatalf("unexpected filters: %+v", filters)
	}
	mustValid(t, filters)
}

func TestBuildEventFiltersGroupsContractsFivePerFilter(t *testing.T) {
	ids := contractIDs(t, 25)
	filters, err := buildEventFilters(ids, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(filters) != 5 {
		t.Fatalf("25 contracts should use 5 filters, got %d", len(filters))
	}
	seen := 0
	for _, f := range filters {
		if len(f.ContractIDs) > 5 {
			t.Fatalf("filter has %d contract IDs, max is 5", len(f.ContractIDs))
		}
		seen += len(f.ContractIDs)
	}
	if seen != 25 {
		t.Fatalf("covered %d contracts, want 25", seen)
	}
	mustValid(t, filters)
}

func TestBuildEventFiltersRejectsMoreThanFiveFilters(t *testing.T) {
	if _, err := buildEventFilters(contractIDs(t, 26), nil); err == nil {
		t.Fatal("26 contracts need 6 filters and must be rejected")
	}
}

func TestBuildEventFiltersWithEventNames(t *testing.T) {
	filters, err := buildEventFilters(contractIDs(t, 2), []string{"fee", "transfer"})
	if err != nil {
		t.Fatal(err)
	}
	if len(filters) != 1 {
		t.Fatalf("got %d filters, want 1", len(filters))
	}
	f := filters[0]
	if len(f.ContractIDs) != 2 || len(f.Topics) != 2 {
		t.Fatalf("contracts=%d topics=%d", len(f.ContractIDs), len(f.Topics))
	}
	mustValid(t, filters)
}

func TestBuildEventFiltersRejectsMoreThanFiveNames(t *testing.T) {
	names := []string{"a", "b", "c", "d", "e", "f"}
	if _, err := buildEventFilters(nil, names); err == nil {
		t.Fatal("six event names must be rejected")
	}
}

func TestEventNameFilterMatchesFirstTopicSymbol(t *testing.T) {
	filters, err := buildEventFilters(nil, []string{"fee"})
	if err != nil {
		t.Fatal(err)
	}
	topic := filters[0].Topics[0]

	feeSym := xdr.ScSymbol("fee")
	otherSym := xdr.ScSymbol("mint")
	amount := xdr.Int128Parts{Lo: 5}
	fee := []xdr.ScVal{
		{Type: xdr.ScValTypeScvSymbol, Sym: &feeSym},
		{Type: xdr.ScValTypeScvI128, I128: &amount},
	}
	mint := []xdr.ScVal{
		{Type: xdr.ScValTypeScvSymbol, Sym: &otherSym},
		{Type: xdr.ScValTypeScvI128, I128: &amount},
	}
	if !topic.Matches(fee) {
		t.Fatal("fee event should match the fee filter")
	}
	if topic.Matches(mint) {
		t.Fatal("mint event should not match the fee filter")
	}
}
