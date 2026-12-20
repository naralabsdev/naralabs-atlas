package service

import (
	"context"
	"errors"
	"sync"
	"time"
)

// sharedQueryTimeout bounds one shared execution. The execution runs detached
// from any single caller, so a caller that gives up does not cancel the query
// other callers are waiting for.
const sharedQueryTimeout = 30 * time.Second

// queryCache keeps successful results of read-only ClickHouse queries for a
// short TTL, and lets concurrent callers with the same key share one execution.
// Results are the output of the same FINAL queries, so they are exact as of the
// entry's age. A TTL of zero disables both caching and sharing.
type queryCache[V any] struct {
	ttl      time.Duration
	maxItems int
	now      func() time.Time

	mu    sync.Mutex
	items map[string]cacheEntry[V]
	calls map[string]*sharedCall[V]
}

type cacheEntry[V any] struct {
	value   V
	expires time.Time
}

type sharedCall[V any] struct {
	done  chan struct{}
	value V
	err   error
}

func newQueryCache[V any](ttl time.Duration, maxItems int) *queryCache[V] {
	if maxItems <= 0 {
		maxItems = 256
	}
	return &queryCache[V]{
		ttl:      ttl,
		maxItems: maxItems,
		now:      time.Now,
		items:    make(map[string]cacheEntry[V]),
		calls:    make(map[string]*sharedCall[V]),
	}
}

// Do returns the cached value for key when it is fresh. Otherwise it runs fn once
// for all concurrent callers with the same key. Errors are returned to the callers
// that were waiting, and are never stored.
func (c *queryCache[V]) Do(ctx context.Context, key string, fn func(context.Context) (V, error)) (V, error) {
	if c.ttl <= 0 {
		return fn(ctx)
	}

	c.mu.Lock()
	if entry, ok := c.items[key]; ok && c.now().Before(entry.expires) {
		c.mu.Unlock()
		return entry.value, nil
	}
	if call, ok := c.calls[key]; ok {
		c.mu.Unlock()
		return c.wait(ctx, call)
	}
	call := &sharedCall[V]{done: make(chan struct{})}
	c.calls[key] = call
	c.mu.Unlock()

	go c.run(ctx, key, call, fn)
	return c.wait(ctx, call)
}

func (c *queryCache[V]) run(ctx context.Context, key string, call *sharedCall[V], fn func(context.Context) (V, error)) {
	runCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), sharedQueryTimeout)
	defer cancel()

	value, err := fn(runCtx)

	c.mu.Lock()
	delete(c.calls, key)
	if err == nil {
		c.store(key, value)
	}
	c.mu.Unlock()

	call.value = value
	call.err = err
	close(call.done)
}

// store keeps the cache bounded. Caller holds c.mu.
func (c *queryCache[V]) store(key string, value V) {
	now := c.now()
	if len(c.items) >= c.maxItems {
		for k, entry := range c.items {
			if !now.Before(entry.expires) {
				delete(c.items, k)
			}
		}
	}
	if len(c.items) >= c.maxItems {
		c.items = make(map[string]cacheEntry[V])
	}
	c.items[key] = cacheEntry[V]{value: value, expires: now.Add(c.ttl)}
}

func (c *queryCache[V]) wait(ctx context.Context, call *sharedCall[V]) (V, error) {
	select {
	case <-call.done:
		return call.value, call.err
	case <-ctx.Done():
		var zero V
		return zero, ctx.Err()
	}
}

// queryGate limits how many heavy ClickHouse queries run at once, so they cannot
// use up the whole connection pool and make unrelated requests time out.
type queryGate struct {
	slots chan struct{}
}

func newQueryGate(limit int) *queryGate {
	if limit <= 0 {
		limit = 1
	}
	return &queryGate{slots: make(chan struct{}, limit)}
}

func runGated[V any](ctx context.Context, gate *queryGate, fn func(context.Context) (V, error)) (V, error) {
	var zero V
	if gate == nil {
		return fn(ctx)
	}
	select {
	case gate.slots <- struct{}{}:
	case <-ctx.Done():
		return zero, errors.Join(errQueryGateTimeout, ctx.Err())
	}
	defer func() { <-gate.slots }()
	return fn(ctx)
}

var errQueryGateTimeout = errors.New("explore query queue timed out")
