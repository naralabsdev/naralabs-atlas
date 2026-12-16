package stellar

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"

	rpc "github.com/stellar/go-stellar-sdk/protocols/rpc"
)

// pagedRPC serves one event per ledger from ledger 1 to head, honoring the
// requested page limit. Ids and cursors use the RPC "<TOID>-<index>" form.
func pagedRPC(t *testing.T, head uint32) *httptest.Server {
	t.Helper()
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			ID     any                  `json:"id"`
			Params rpc.GetEventsRequest `json:"params"`
		}
		_ = json.NewDecoder(r.Body).Decode(&req)

		start := uint32(1)
		if req.Params.Pagination != nil && req.Params.Pagination.Cursor != nil {
			start = req.Params.Pagination.Cursor.Ledger + 1
		} else if req.Params.StartLedger > 0 {
			start = req.Params.StartLedger
		}
		limit := uint32(1000)
		if req.Params.Pagination != nil && req.Params.Pagination.Limit > 0 {
			limit = uint32(req.Params.Pagination.Limit)
		}

		var events []rpc.EventInfo
		var cursor string
		for l := start; l <= head && uint32(len(events)) < limit; l++ {
			toid := uint64(l) << 32
			events = append(events, rpc.EventInfo{
				ID:         fmt.Sprintf("%d-0", toid),
				ContractID: "C1",
				Ledger:     int32(l),
				EventType:  rpc.EventTypeContract,
			})
			cursor = fmt.Sprintf("%d-0", toid)
		}
		_ = json.NewEncoder(w).Encode(jsonRPCResponse{
			JSONRPC: "2.0",
			Result: rpc.GetEventsResponse{
				Events:       events,
				LatestLedger: head,
				Cursor:       cursor,
			},
			ID: req.ID,
		})
	}))
}

// When the page limit stops a fetch mid-range, the returned ledger must be the
// last ledger actually read, not the chain head. Otherwise the caller advances
// its cursor past events that were never fetched.
func TestFetchEventsLimitStopsAtReadLedger(t *testing.T) {
	const head = 100
	server := pagedRPC(t, head)
	defer server.Close()

	client, err := NewResilientClient(testResilientConfig(server.URL), slog.Default())
	if err != nil {
		t.Fatal(err)
	}
	events, nextLedger, err := client.FetchEvents(context.Background(), "testnet", FetchEventsInput{
		StartLedger: 1,
		EndLedger:   head,
		Limit:       10,
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(events) != 10 {
		t.Fatalf("events=%d want=10", len(events))
	}
	if nextLedger >= head {
		t.Fatalf("nextLedger=%d jumps to head %d; events between ledger 11 and %d were skipped", nextLedger, head, head)
	}
}

// Real RPC cursors are "<TOID>-<index>"; the ledger is TOID >> 32.
func TestParseCursorLedgerReadsTOID(t *testing.T) {
	ledger, err := parseCursorLedger("26810435697111040-0000000012")
	if err != nil || ledger != 6242290 {
		t.Fatalf("ledger=%d err=%v want 6242290", ledger, err)
	}
}
