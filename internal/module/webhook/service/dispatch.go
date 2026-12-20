package service

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"sync"
	"time"

	"github.com/naralabs/naralabs-atlas/internal/module/webhook/model"
)

// DispatchStore is the part of the repository the dispatcher needs.
type DispatchStore interface {
	ClaimDue(ctx context.Context, limit int, lease time.Duration) ([]model.DueDelivery, error)
	RecordOutcome(ctx context.Context, id string, o model.Outcome) error
}

type DispatcherConfig struct {
	// Batch is how many deliveries one pass claims.
	Batch int
	// Concurrency is how many POSTs run at once across all endpoints.
	Concurrency int
	// RatePerSecond caps POSTs to one endpoint.
	RatePerSecond int
	// AllowPrivate permits delivery to private addresses (local demos only).
	AllowPrivate   bool
	RequestTimeout time.Duration
	// Lease is how long a claimed delivery is held before another pass may claim it.
	Lease time.Duration
}

// retrySchedule is the wait before attempt N+1, after N failed attempts.
// With model.MaxAttempts = 8 the last wait is one hour, so a delivery is
// retried for roughly two hours before it is marked failed.
var retrySchedule = []time.Duration{
	10 * time.Second,
	30 * time.Second,
	time.Minute,
	5 * time.Minute,
	15 * time.Minute,
	30 * time.Minute,
	time.Hour,
}

// pausedRetry is how long a delivery waits when its endpoint had a transport
// failure earlier in the same pass and it was not sent.
const pausedRetry = 5 * time.Second

// RetryDelay returns the wait after the given number of failed attempts.
func RetryDelay(attempts int) time.Duration {
	i := attempts - 1
	if i < 0 {
		i = 0
	}
	if i >= len(retrySchedule) {
		i = len(retrySchedule) - 1
	}
	return retrySchedule[i]
}

// Dispatcher sends due deliveries to their endpoints. It runs inside the
// worker, separate from the ingest loop, so a slow receiver cannot delay
// ingest.
//
// Sends run concurrently, up to Concurrency at a time. Each endpoint is spaced
// at RatePerSecond. A transport failure pauses the rest of that endpoint's
// claimed deliveries for the pass. An HTTP error affects only its own delivery.
type Dispatcher struct {
	store  DispatchStore
	client *http.Client
	log    *slog.Logger
	cfg    DispatcherConfig
	now    func() time.Time

	mu       sync.Mutex
	nextSend map[string]time.Time
	paused   map[string]bool
}

func NewDispatcher(store DispatchStore, log *slog.Logger, cfg DispatcherConfig) *Dispatcher {
	if cfg.Batch <= 0 {
		cfg.Batch = 50
	}
	if cfg.Concurrency <= 0 {
		cfg.Concurrency = 8
	}
	if cfg.RatePerSecond <= 0 {
		cfg.RatePerSecond = 20
	}
	if cfg.RequestTimeout <= 0 {
		cfg.RequestTimeout = 10 * time.Second
	}
	if cfg.Lease <= 0 {
		cfg.Lease = 2 * time.Minute
	}
	return &Dispatcher{
		store: store,
		client: &http.Client{
			Transport: newDeliveryTransport(cfg.AllowPrivate),
			Timeout:   cfg.RequestTimeout,
			// A redirect would send the signed body to a host the integrator did not register.
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		},
		log:      log,
		cfg:      cfg,
		now:      time.Now,
		nextSend: map[string]time.Time{},
	}
}

// Run dispatches until ctx is cancelled.
func (d *Dispatcher) Run(ctx context.Context) {
	for {
		n, err := d.DispatchOnce(ctx)
		if ctx.Err() != nil {
			return
		}
		wait := time.Second
		if err != nil {
			d.log.Warn("webhook dispatch pass failed", "error", err)
			wait = 5 * time.Second
		} else if n >= d.cfg.Batch {
			// A full batch means more is probably due, so run again at once.
			continue
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(wait):
		}
	}
}

// DispatchOnce claims one batch and sends it. It returns how many deliveries it
// claimed.
func (d *Dispatcher) DispatchOnce(ctx context.Context) (int, error) {
	due, err := d.store.ClaimDue(ctx, d.cfg.Batch, d.cfg.Lease)
	if err != nil {
		return 0, err
	}

	d.mu.Lock()
	d.paused = map[string]bool{}
	d.mu.Unlock()

	sem := make(chan struct{}, d.cfg.Concurrency)
	var wg sync.WaitGroup
	for _, item := range due {
		if ctx.Err() != nil {
			break
		}
		sem <- struct{}{}
		wg.Add(1)
		go func(item model.DueDelivery) {
			defer wg.Done()
			defer func() { <-sem }()
			d.process(ctx, item)
		}(item)
	}
	wg.Wait()
	return len(due), ctx.Err()
}

// process sends one claimed delivery and records the outcome.
func (d *Dispatcher) process(ctx context.Context, item model.DueDelivery) {
	endpointID := item.Delivery.EndpointID

	d.mu.Lock()
	skip := d.paused[endpointID]
	d.mu.Unlock()
	if skip {
		d.record(ctx, item.Delivery.ID, model.Outcome{
			Status:        model.StatusPending,
			Attempts:      item.Delivery.Attempts,
			NextAttemptAt: d.now().Add(pausedRetry),
		})
		return
	}

	if err := d.waitForSlot(ctx, endpointID); err != nil {
		// Shutting down. The lease expires and the delivery is sent later.
		return
	}

	code, sendErr := d.send(ctx, item)
	now := d.now()
	attempts := item.Delivery.Attempts + 1

	if sendErr == nil {
		d.record(ctx, item.Delivery.ID, model.Outcome{
			Status:        model.StatusDelivered,
			Attempts:      attempts,
			NextAttemptAt: now,
			StatusCode:    code,
			DeliveredAt:   &now,
		})
		d.log.Info("webhook delivered",
			"delivery_id", item.Delivery.ID,
			"endpoint_id", endpointID,
			"event_id", item.Delivery.EventID,
			"attempt", attempts,
			"status", *code)
		return
	}

	// A transport failure (receiver down, timeout, refused connection) pauses the
	// rest of this endpoint's batch, so a dead receiver does not cost a timeout
	// per event. An HTTP error only affects its own delivery.
	if code == nil {
		d.mu.Lock()
		d.paused[endpointID] = true
		d.mu.Unlock()
	}

	msg := truncate(sendErr.Error(), 500)
	outcome := model.Outcome{
		Status:        model.StatusPending,
		Attempts:      attempts,
		NextAttemptAt: now.Add(RetryDelay(attempts)),
		StatusCode:    code,
		Error:         msg,
	}
	if attempts >= model.MaxAttempts {
		outcome.Status = model.StatusFailed
		outcome.NextAttemptAt = now
	}
	d.record(ctx, item.Delivery.ID, outcome)
	d.log.Warn("webhook delivery failed",
		"delivery_id", item.Delivery.ID,
		"endpoint_id", endpointID,
		"event_id", item.Delivery.EventID,
		"attempt", attempts,
		"status", outcome.Status,
		"error", msg)
}

func (d *Dispatcher) record(ctx context.Context, id string, o model.Outcome) {
	if err := d.store.RecordOutcome(ctx, id, o); err != nil {
		// The lease expires on its own and the delivery is sent again. The
		// receiver can deduplicate on the event ID.
		d.log.Error("record webhook outcome failed", "delivery_id", id, "error", err)
	}
}

// waitForSlot reserves the next send time for an endpoint and waits for it. The
// reservation is made under the lock, so concurrent sends to one endpoint are
// spaced at RatePerSecond.
func (d *Dispatcher) waitForSlot(ctx context.Context, endpointID string) error {
	interval := time.Second / time.Duration(d.cfg.RatePerSecond)

	d.mu.Lock()
	slot := d.now()
	if next, ok := d.nextSend[endpointID]; ok && next.After(slot) {
		slot = next
	}
	d.nextSend[endpointID] = slot.Add(interval)
	d.mu.Unlock()

	wait := time.Until(slot)
	if wait <= 0 {
		return nil
	}
	timer := time.NewTimer(wait)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}

// send POSTs the stored body. A 2xx response is success. The code is returned
// even on failure, so the delivery log can show what the receiver answered. A
// nil code means the request never got an HTTP response.
func (d *Dispatcher) send(ctx context.Context, item model.DueDelivery) (*int, error) {
	ts := d.now().Unix()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, item.URL, bytes.NewReader(item.Delivery.Payload))
	if err != nil {
		return nil, fmt.Errorf("build request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", "naralabs-atlas-webhooks/1")
	req.Header.Set("X-Naralabs-Delivery", item.Delivery.ID)
	req.Header.Set("X-Naralabs-Event-Type", eventTypeFor(item.Delivery.Kind))
	req.Header.Set(SignatureHeader, Sign(item.Secret, ts, item.Delivery.Payload))

	resp, err := d.client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))

	code := resp.StatusCode
	if code >= 200 && code < 300 {
		return &code, nil
	}
	return &code, fmt.Errorf("receiver returned HTTP %d", code)
}

func eventTypeFor(kind string) string {
	if kind == model.KindDecoded {
		return EventTypeDecoded
	}
	return EventTypeRaw
}

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n]
}
