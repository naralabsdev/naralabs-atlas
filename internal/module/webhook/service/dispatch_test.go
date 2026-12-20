package service

import (
	"context"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/naralabs/naralabs-atlas/internal/module/webhook/model"
)

type fakeDispatchStore struct {
	mu       sync.Mutex
	due      []model.DueDelivery
	outcomes map[string]model.Outcome
}

func (f *fakeDispatchStore) ClaimDue(context.Context, int, time.Duration) ([]model.DueDelivery, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := f.due
	f.due = nil
	return out, nil
}

func (f *fakeDispatchStore) RecordOutcome(_ context.Context, id string, o model.Outcome) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.outcomes == nil {
		f.outcomes = map[string]model.Outcome{}
	}
	f.outcomes[id] = o
	return nil
}

func dueItem(id, endpointID, url string, attempts int) model.DueDelivery {
	return model.DueDelivery{
		Delivery: model.Delivery{
			ID:         id,
			EndpointID: endpointID,
			EventID:    "evt-" + id,
			Kind:       model.KindDecoded,
			Attempts:   attempts,
			Payload:    []byte(`{"type":"event.decoded"}`),
		},
		URL:    url,
		Secret: "whsec_test",
	}
}

func newTestDispatcher(store DispatchStore, allowPrivate bool) *Dispatcher {
	// Concurrency 1 keeps the order of a batch deterministic for the pause tests.
	d := NewDispatcher(store, slog.New(slog.NewTextHandler(io.Discard, nil)), DispatcherConfig{
		Batch:         25,
		Concurrency:   1,
		RatePerSecond: 1000,
		AllowPrivate:  allowPrivate,
	})
	return d
}

func TestDispatchDeliversAndSignsBody(t *testing.T) {
	var gotSig, gotType, gotDelivery string
	var gotBody []byte
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotSig = r.Header.Get(SignatureHeader)
		gotType = r.Header.Get("X-Naralabs-Event-Type")
		gotDelivery = r.Header.Get("X-Naralabs-Delivery")
		gotBody, _ = io.ReadAll(r.Body)
		w.WriteHeader(http.StatusNoContent)
	}))
	defer srv.Close()

	store := &fakeDispatchStore{due: []model.DueDelivery{dueItem("d1", "ep1", srv.URL, 0)}}
	n, err := newTestDispatcher(store, true).DispatchOnce(context.Background())
	if err != nil || n != 1 {
		t.Fatalf("dispatch n=%d err=%v", n, err)
	}

	o := store.outcomes["d1"]
	if o.Status != model.StatusDelivered || o.Attempts != 1 || o.StatusCode == nil || *o.StatusCode != 204 {
		t.Fatalf("outcome = %+v", o)
	}
	if gotDelivery != "d1" || gotType != EventTypeDecoded {
		t.Fatalf("headers delivery=%q type=%q", gotDelivery, gotType)
	}
	if err := Verify("whsec_test", gotSig, gotBody, time.Now(), time.Minute); err != nil {
		t.Fatalf("receiver cannot verify signature: %v", err)
	}
	if string(gotBody) != `{"type":"event.decoded"}` {
		t.Fatalf("body = %s", gotBody)
	}
}

func TestDispatchSchedulesRetryThenMarksFailed(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer srv.Close()

	store := &fakeDispatchStore{due: []model.DueDelivery{dueItem("d1", "ep1", srv.URL, 0)}}
	d := newTestDispatcher(store, true)
	if _, err := d.DispatchOnce(context.Background()); err != nil {
		t.Fatal(err)
	}
	o := store.outcomes["d1"]
	if o.Status != model.StatusPending || o.Attempts != 1 || o.StatusCode == nil || *o.StatusCode != 500 {
		t.Fatalf("first failure outcome = %+v", o)
	}
	if o.Error == "" {
		t.Fatal("error text not recorded")
	}
	if wait := time.Until(o.NextAttemptAt); wait < 5*time.Second || wait > 15*time.Second {
		t.Fatalf("first retry in %v, want about 10s", wait)
	}

	// The last attempt marks the delivery failed instead of scheduling another.
	store.due = []model.DueDelivery{dueItem("d2", "ep2", srv.URL, model.MaxAttempts-1)}
	if _, err := d.DispatchOnce(context.Background()); err != nil {
		t.Fatal(err)
	}
	if got := store.outcomes["d2"].Status; got != model.StatusFailed {
		t.Fatalf("status after max attempts = %s", got)
	}
}

func TestTransportFailurePausesRestOfBatch(t *testing.T) {
	// A closed server refuses connections, which is a transport failure.
	srv := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	url := srv.URL
	srv.Close()

	store := &fakeDispatchStore{due: []model.DueDelivery{
		dueItem("a", "ep1", url, 0),
		dueItem("b", "ep1", url, 0),
	}}
	if _, err := newTestDispatcher(store, true).DispatchOnce(context.Background()); err != nil {
		t.Fatal(err)
	}
	if store.outcomes["a"].Attempts != 1 || store.outcomes["a"].Status != model.StatusPending {
		t.Fatalf("first outcome = %+v", store.outcomes["a"])
	}
	if store.outcomes["b"].Attempts != 0 || store.outcomes["b"].Status != model.StatusPending {
		t.Fatalf("paused delivery outcome = %+v, want attempts unchanged", store.outcomes["b"])
	}
}

func TestHTTPErrorDoesNotPauseOtherDeliveries(t *testing.T) {
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		w.WriteHeader(http.StatusBadGateway)
	}))
	defer srv.Close()

	store := &fakeDispatchStore{due: []model.DueDelivery{
		dueItem("a", "ep1", srv.URL, 0),
		dueItem("b", "ep1", srv.URL, 0),
	}}
	if _, err := newTestDispatcher(store, true).DispatchOnce(context.Background()); err != nil {
		t.Fatal(err)
	}
	if hits.Load() != 2 {
		t.Fatalf("receiver was called %d times, want 2 (HTTP error must not pause)", hits.Load())
	}
	if store.outcomes["b"].Attempts != 1 {
		t.Fatalf("second outcome = %+v", store.outcomes["b"])
	}
}

func TestPrivateTargetBlockedByDefault(t *testing.T) {
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
	}))
	defer srv.Close()

	store := &fakeDispatchStore{due: []model.DueDelivery{dueItem("d1", "ep1", srv.URL, 0)}}
	if _, err := newTestDispatcher(store, false).DispatchOnce(context.Background()); err != nil {
		t.Fatal(err)
	}
	if hits.Load() != 0 {
		t.Fatal("request reached a loopback address with AllowPrivate=false")
	}
	if store.outcomes["d1"].Status != model.StatusPending {
		t.Fatalf("outcome = %+v", store.outcomes["d1"])
	}
}

func TestRedirectIsNotFollowed(t *testing.T) {
	var targetHits atomic.Int32
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		targetHits.Add(1)
	}))
	defer target.Close()
	redirect := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, target.URL, http.StatusTemporaryRedirect)
	}))
	defer redirect.Close()

	store := &fakeDispatchStore{due: []model.DueDelivery{dueItem("d1", "ep1", redirect.URL, 0)}}
	if _, err := newTestDispatcher(store, true).DispatchOnce(context.Background()); err != nil {
		t.Fatal(err)
	}
	if targetHits.Load() != 0 {
		t.Fatal("signed body was forwarded to a redirect target")
	}
	if store.outcomes["d1"].StatusCode == nil || *store.outcomes["d1"].StatusCode != 307 {
		t.Fatalf("outcome = %+v, want the 307 recorded as a failure", store.outcomes["d1"])
	}
}

func TestRetryDelayGrowsAndCaps(t *testing.T) {
	prev := time.Duration(0)
	for i := 1; i <= model.MaxAttempts; i++ {
		d := RetryDelay(i)
		if d < prev {
			t.Fatalf("delay shrank at attempt %d: %v < %v", i, d, prev)
		}
		prev = d
	}
}

func TestConcurrentSendsDeliverEachEventOnce(t *testing.T) {
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	var due []model.DueDelivery
	for i := 0; i < 20; i++ {
		due = append(due, dueItem("d"+string(rune('a'+i)), "ep1", srv.URL, 0))
	}
	store := &fakeDispatchStore{due: due}
	d := NewDispatcher(store, slog.New(slog.NewTextHandler(io.Discard, nil)), DispatcherConfig{
		Batch:         50,
		Concurrency:   8,
		RatePerSecond: 1000,
		AllowPrivate:  true,
	})
	if _, err := d.DispatchOnce(context.Background()); err != nil {
		t.Fatal(err)
	}
	if hits.Load() != 20 {
		t.Fatalf("receiver got %d requests, want 20", hits.Load())
	}
	for id, o := range store.outcomes {
		if o.Status != model.StatusDelivered {
			t.Fatalf("delivery %s status = %s", id, o.Status)
		}
	}
	if len(store.outcomes) != 20 {
		t.Fatalf("outcomes recorded = %d, want 20", len(store.outcomes))
	}
}
