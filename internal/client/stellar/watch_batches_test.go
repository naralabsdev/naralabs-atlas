package stellar

import (
	"reflect"
	"testing"
)

func TestBuildWatchBatchesGroupsByEventSet(t *testing.T) {
	defaults := []string{"transfer"}
	watches := []WatchSpec{
		{ContractID: "A", EventNames: []string{"transfer", "mint"}},
		{ContractID: "B", EventNames: nil},
		{ContractID: "C", EventNames: []string{"transfer", "mint"}},
		{ContractID: "D", EventNames: nil},
	}
	got := BuildWatchBatches(watches, defaults, 25)
	want := []WatchBatch{
		{ContractIDs: []string{"A", "C"}, EventNames: []string{"transfer", "mint"}},
		{ContractIDs: []string{"B", "D"}, EventNames: []string{"transfer"}},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %+v, want %+v", got, want)
	}
}

func TestBuildWatchBatchesSplitsLargeGroups(t *testing.T) {
	var watches []WatchSpec
	for i := 0; i < 27; i++ {
		watches = append(watches, WatchSpec{ContractID: string(rune('A' + i)), EventNames: []string{"x"}})
	}
	got := BuildWatchBatches(watches, nil, 25)
	if len(got) != 2 || len(got[0].ContractIDs) != 25 || len(got[1].ContractIDs) != 2 {
		t.Fatalf("want batches of 25 and 2, got %d batches", len(got))
	}
}

func TestBuildWatchBatchesNoWatchesMeansAllContracts(t *testing.T) {
	got := BuildWatchBatches(nil, []string{"fee"}, 25)
	if len(got) != 1 || got[0].ContractIDs != nil || !reflect.DeepEqual(got[0].EventNames, []string{"fee"}) {
		t.Fatalf("want one all-contract batch, got %+v", got)
	}
}
