package horizon

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strconv"
	"testing"
	"time"
)

// Horizon paging cursors are TOIDs (ledger<<32), not ledger numbers.
func TestTransactionsByLedgerRangeUsesTOIDCursor(t *testing.T) {
	var gotCursor string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotCursor = r.URL.Query().Get("cursor")
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"_embedded":{"records":[]},"_links":{"next":{"href":""}}}`))
	}))
	defer server.Close()

	if _, err := NewClient(server.URL).TransactionsByLedgerRange(context.Background(), 6242500, 6242520, 10); err != nil {
		t.Fatal(err)
	}
	want := strconv.FormatUint(uint64(6242500)<<32, 10)
	if gotCursor != want {
		t.Fatalf("cursor=%s want=%s", gotCursor, want)
	}
}

// An empty page must end the scan even if the next link points back at itself.
func TestTransactionsByLedgerRangeStopsOnEmptyPage(t *testing.T) {
	calls := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"_embedded":{"records":[]},"_links":{"next":{"href":"` + "http://" + r.Host + r.URL.RequestURI() + `"}}}`))
	}))
	defer server.Close()

	done := make(chan error, 1)
	go func() {
		_, err := NewClient(server.URL).TransactionsByLedgerRange(context.Background(), 100, 200, 10)
		done <- err
	}()
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("scan did not terminate on empty page")
	}
	if calls != 1 {
		t.Fatalf("calls=%d want=1", calls)
	}
}
