package service

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestQueryCacheReturnsFreshValueWithoutQuerying(t *testing.T) {
	c := newQueryCache[int](time.Minute, 0, 10)
	var calls atomic.Int32
	fn := func(context.Context) (int, error) { calls.Add(1); return 7, nil }

	for i := 0; i < 3; i++ {
		got, err := c.Do(context.Background(), "k", fn)
		if err != nil || got != 7 {
			t.Fatalf("call %d: got (%d, %v), want (7, nil)", i, got, err)
		}
	}
	if n := calls.Load(); n != 1 {
		t.Fatalf("query ran %d times, want 1", n)
	}
}

func TestQueryCacheExpiresAfterTTL(t *testing.T) {
	now := time.Unix(1000, 0)
	c := newQueryCache[int](10*time.Second, 0, 10)
	c.now = func() time.Time { return now }
	var calls atomic.Int32
	fn := func(context.Context) (int, error) { return int(calls.Add(1)), nil }

	if v, _ := c.Do(context.Background(), "k", fn); v != 1 {
		t.Fatalf("first value = %d, want 1", v)
	}
	now = now.Add(9 * time.Second)
	if v, _ := c.Do(context.Background(), "k", fn); v != 1 {
		t.Fatalf("value inside TTL = %d, want cached 1", v)
	}
	now = now.Add(2 * time.Second)
	if v, _ := c.Do(context.Background(), "k", fn); v != 2 {
		t.Fatalf("value after TTL = %d, want fresh 2", v)
	}
}

func TestQueryCacheDoesNotStoreErrors(t *testing.T) {
	c := newQueryCache[int](time.Minute, 0, 10)
	var calls atomic.Int32
	boom := errors.New("clickhouse down")
	fn := func(context.Context) (int, error) {
		if calls.Add(1) == 1 {
			return 0, boom
		}
		return 5, nil
	}

	if _, err := c.Do(context.Background(), "k", fn); !errors.Is(err, boom) {
		t.Fatalf("first call err = %v, want %v", err, boom)
	}
	got, err := c.Do(context.Background(), "k", fn)
	if err != nil || got != 5 {
		t.Fatalf("retry after error = (%d, %v), want (5, nil)", got, err)
	}
}

func TestQueryCacheSharesConcurrentExecution(t *testing.T) {
	c := newQueryCache[int](time.Minute, 0, 10)
	var calls atomic.Int32
	release := make(chan struct{})
	fn := func(context.Context) (int, error) {
		calls.Add(1)
		<-release
		return 9, nil
	}

	const callers = 20
	var wg sync.WaitGroup
	results := make([]int, callers)
	for i := 0; i < callers; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			results[i], _ = c.Do(context.Background(), "same", fn)
		}(i)
	}
	time.Sleep(50 * time.Millisecond)
	close(release)
	wg.Wait()

	if n := calls.Load(); n != 1 {
		t.Fatalf("query ran %d times for %d concurrent callers, want 1", n, callers)
	}
	for i, v := range results {
		if v != 9 {
			t.Fatalf("caller %d got %d, want 9", i, v)
		}
	}
}

func TestQueryCacheCallerCancelDoesNotCancelSharedQuery(t *testing.T) {
	c := newQueryCache[int](time.Minute, 0, 10)
	release := make(chan struct{})
	fn := func(ctx context.Context) (int, error) {
		<-release
		if err := ctx.Err(); err != nil {
			return 0, err
		}
		return 3, nil
	}

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { _, err := c.Do(ctx, "k", fn); done <- err }()
	time.Sleep(20 * time.Millisecond)
	cancel()
	if err := <-done; !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled caller err = %v, want context.Canceled", err)
	}

	close(release)
	got, err := c.Do(context.Background(), "k", fn)
	if err != nil || got != 3 {
		t.Fatalf("later caller = (%d, %v), want (3, nil): shared query was cancelled", got, err)
	}
}

func TestQueryCacheDisabledWhenTTLZero(t *testing.T) {
	c := newQueryCache[int](0, 0, 10)
	var calls atomic.Int32
	fn := func(context.Context) (int, error) { return int(calls.Add(1)), nil }

	for i := 0; i < 3; i++ {
		c.Do(context.Background(), "k", fn)
	}
	if n := calls.Load(); n != 3 {
		t.Fatalf("query ran %d times with TTL 0, want 3", n)
	}
}

func TestQueryCacheStaysBounded(t *testing.T) {
	c := newQueryCache[int](time.Minute, 0, 4)
	for i := 0; i < 50; i++ {
		key := string(rune('a'+i%26)) + string(rune('A'+i/26))
		c.Do(context.Background(), key, func(context.Context) (int, error) { return i, nil })
	}
	if n := len(c.items); n > 4 {
		t.Fatalf("cache holds %d items, bound is 4", n)
	}
}

func TestQueryGateLimitsConcurrency(t *testing.T) {
	gate := newQueryGate(2)
	var running, peak atomic.Int32
	var wg sync.WaitGroup
	for i := 0; i < 10; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, _ = runGated(context.Background(), gate, func(context.Context) (int, error) {
				n := running.Add(1)
				for {
					p := peak.Load()
					if n <= p || peak.CompareAndSwap(p, n) {
						break
					}
				}
				time.Sleep(10 * time.Millisecond)
				running.Add(-1)
				return 0, nil
			})
		}()
	}
	wg.Wait()
	if p := peak.Load(); p > 2 {
		t.Fatalf("peak concurrency %d, want <= 2", p)
	}
}

func TestQueryGateTimesOutWhileQueued(t *testing.T) {
	gate := newQueryGate(1)
	hold := make(chan struct{})
	go runGated(context.Background(), gate, func(context.Context) (int, error) {
		<-hold
		return 0, nil
	})
	time.Sleep(20 * time.Millisecond)

	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	_, err := runGated(ctx, gate, func(context.Context) (int, error) { return 1, nil })
	close(hold)
	if !errors.Is(err, errQueryGateTimeout) || !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("queued call err = %v, want queue timeout wrapping deadline", err)
	}
}

func TestQueryCacheServesStaleWhileRefreshing(t *testing.T) {
	now := time.Unix(1000, 0)
	c := newQueryCache[int](10*time.Second, time.Minute, 10)
	c.now = func() time.Time { return now }
	var calls atomic.Int32
	fn := func(context.Context) (int, error) { return int(calls.Add(1)), nil }

	if v, _ := c.Do(context.Background(), "k", fn); v != 1 {
		t.Fatalf("first value = %d, want 1", v)
	}
	now = now.Add(30 * time.Second) // past ttl, inside maxStale

	// The stale value comes back at once, and one refresh runs in the background.
	if v, err := c.Do(context.Background(), "k", fn); err != nil || v != 1 {
		t.Fatalf("stale call = (%d, %v), want cached (1, nil)", v, err)
	}
	waitFor(t, func() bool { return calls.Load() == 2 })
	waitFor(t, func() bool { c.mu.Lock(); defer c.mu.Unlock(); return len(c.calls) == 0 })

	// The refreshed value is now fresh.
	if v, _ := c.Do(context.Background(), "k", fn); v != 2 {
		t.Fatalf("after refresh = %d, want 2", v)
	}
}

func TestQueryCacheStaleRefreshFailureKeepsValue(t *testing.T) {
	now := time.Unix(1000, 0)
	c := newQueryCache[int](10*time.Second, time.Minute, 10)
	c.now = func() time.Time { return now }
	var calls atomic.Int32
	fn := func(context.Context) (int, error) {
		if calls.Add(1) == 1 {
			return 5, nil
		}
		return 0, errors.New("clickhouse busy")
	}

	c.Do(context.Background(), "k", fn)
	now = now.Add(30 * time.Second)
	c.Do(context.Background(), "k", fn) // starts a failing refresh
	waitFor(t, func() bool { return calls.Load() == 2 })
	waitFor(t, func() bool { c.mu.Lock(); defer c.mu.Unlock(); return len(c.calls) == 0 })

	if v, err := c.Do(context.Background(), "k", fn); err != nil || v != 5 {
		t.Fatalf("after failed refresh = (%d, %v), want previous (5, nil)", v, err)
	}
}

func TestQueryCacheDropsValueAfterMaxStale(t *testing.T) {
	now := time.Unix(1000, 0)
	c := newQueryCache[int](10*time.Second, time.Minute, 10)
	c.now = func() time.Time { return now }
	var calls atomic.Int32
	fn := func(context.Context) (int, error) { return int(calls.Add(1)), nil }

	c.Do(context.Background(), "k", fn)
	now = now.Add(2 * time.Minute) // past ttl + maxStale
	if v, _ := c.Do(context.Background(), "k", fn); v != 2 {
		t.Fatalf("value after maxStale = %d, want a blocking refresh (2)", v)
	}
}

func waitFor(t *testing.T, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatal("condition not reached in time")
		}
		time.Sleep(time.Millisecond)
	}
}
