package stellar

import "testing"

func TestGetEventsRequestUsesStartLedgerWithoutCursor(t *testing.T) {
	req, err := newGetEventsRequest(FetchEventsInput{
		StartLedger: 66167484,
		Limit:       1000,
		ContractIDs: []string{"CAS3J7GYLGXMF6TDJBBYYSE3HQ6BBSMLNUQ34T6TZMYMW2EVH34XOWMA"},
		EventNames:  []string{"transfer"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if req.StartLedger != 66167484 || req.Pagination.Cursor != nil {
		t.Fatalf("first page must send startLedger and no cursor, got start=%d cursor=%v", req.StartLedger, req.Pagination.Cursor)
	}
}

func TestGetEventsRequestSendsOnlyCursorOnContinuation(t *testing.T) {
	// Cursor produced by the RPC for a previous page (format: "<ledger>-<index>").
	req, err := newGetEventsRequest(FetchEventsInput{
		StartLedger: 66167484,
		Cursor:      "66170000-1",
		Limit:       1000,
		ContractIDs: []string{"CAS3J7GYLGXMF6TDJBBYYSE3HQ6BBSMLNUQ34T6TZMYMW2EVH34XOWMA"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if req.StartLedger != 0 {
		t.Fatalf("continuation page must not send startLedger (RPC rejects both), got %d", req.StartLedger)
	}
	if req.Pagination.Cursor == nil {
		t.Fatal("continuation page must send the cursor")
	}
}
