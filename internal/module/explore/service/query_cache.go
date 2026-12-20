package service

import (
	"context"
	"errors"
	"sync"
	"time"
)

// sharedQueryTimeout bounds one shared execution. The execution runs detached
// from any single caller, so a caller that gives up does not cancel the query
// other callers are waiting for. It is longer than a cold FINAL scan on a large
// events table, so a refresh is not cut short.
const sharedQueryTimeout = 90 * time.Second

// queryCache keeps successful results of read-only ClickHouse queries and lets
// concurrent callers with the same key share one execution.
//
// A result is fresh for ttl. After that, for up to maxStale, the last result is
// still returned at once while one background refresh runs. Callers therefore
// do not wait for a heavy scan once a key has a value. Results are the output of
// the same FINAL queries, so they are exact as of their age. A ttl of zero
// disables caching and sharing.
type queryCache[V any] struct {
	ttl      time.Duration
	maxStale time.Duration
	maxItems int
	now      func() time.Time

	mu    sync.Mutex
	items map[string]cacheEntry[V]
	calls map[string]*sharedCall[V]
}

type cacheEntry[V any] struct {
	value V
	fresh time.Time // until this instant the value is served without refresh
	stale time.Time // until this instant the value may be served while refreshing
}

type sharedCall[V any] struct {
	done  chan struct{}
	value V
	err   error
}

func newQueryCache[V any](ttl, maxStale time.Duration, maxItems int) *queryCache[V] {
	if maxItems <= 0 {
		maxItems = 256
	}
	if maxStale < 0 {
		maxStale = 0
	}
	return &queryCache[V]{
		ttl:      ttl,
		maxStale: maxStale,
		maxItems: maxItems,
		now:      time.Now,
		items:    make(map[string]cacheEntry[V]),
		calls:    make(map[string]*sharedCall[V]),
	}
}

// Do returns the cached value for key when it is fresh. A stale value is returned
// at once while one background refresh runs. Without any value, the callers with
// the same key share one execution. Errors are returned to the callers that were
// waiting, and are never stored. A failed refresh keeps the previous value.
func (c *queryCache[V]) Do(ctx context.Context, key string, fn func(context.Context) (V, error)) (V, error) {
	if c.ttl <= 0 {
		return fn(ctx)
	}

	c.mu.Lock()
	if entry, ok := c.items[key]; ok {
		now := c.now()
		if now.Before(entry.fresh) {
			c.mu.Unlock()
			return entry.value, nil
		}
		if now.Before(entry.stale) {
			if _, busy := c.calls[key]; !busy {
				call := &sharedCall[V]{done: make(chan struct{})}
				c.calls[key] = call
				go c.run(ctx, key, call, fn)
			}
			c.mu.Unlock()
			return entry.value, nil
		}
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
			if !now.Before(entry.stale) {
				delete(c.items, k)
			}
		}
	}
	if len(c.items) >= c.maxItems {
		c.items = make(map[string]cacheEntry[V])
	}
	c.items[key] = cacheEntry[V]{
		value: value,
		fresh: now.Add(c.ttl),
		stale: now.Add(c.ttl + c.maxStale),
	}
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
