package service

import (
	"encoding/json"
	"testing"

	"github.com/naralabs/naralabs-atlas/internal/client/stellar"
)

func TestTopicSymbolFromXDROnly(t *testing.T) {
	// ScVal symbol "transfer", as the RPC sends it when no JSON topics are included.
	e := stellar.ContractEvent{TopicsXDR: []string{"AAAADwAAAAh0cmFuc2Zlcg=="}}
	if got := topicSymbol(e); got != "transfer" {
		t.Fatalf("topicSymbol from XDR = %q, want transfer", got)
	}
}

func TestTopicSymbolFromRPCJSON(t *testing.T) {
	e := stellar.ContractEvent{TopicsJSON: []json.RawMessage{json.RawMessage(`{"symbol":"mint"}`)}}
	if got := topicSymbol(e); got != "mint" {
		t.Fatalf("topicSymbol from JSON = %q, want mint", got)
	}
}
