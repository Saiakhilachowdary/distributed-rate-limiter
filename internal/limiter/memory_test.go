package limiter

import (
	"context"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

type fakeClock struct {
	mu sync.Mutex
	t  time.Time
}

func (c *fakeClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.t
}

func (c *fakeClock) Advance(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.t = c.t.Add(d)
}

func newTestLimiter(t *testing.T, cfg Config) (*Memory, *fakeClock) {
	t.Helper()
	clock := &fakeClock{t: time.Unix(1_700_000_000, 0)}
	l, err := newMemoryWithClock(cfg, clock.Now)
	if err != nil {
		t.Fatalf("newMemoryWithClock: %v", err)
	}
	return l, clock
}

func TestInvalidConfig(t *testing.T) {
	for _, cfg := range []Config{{0, 1}, {1, 0}, {-1, 1}} {
		if _, err := NewMemory(cfg); err == nil {
			t.Errorf("expected error for %+v", cfg)
		}
	}
}

func TestAllowsBurstUpToCapacity(t *testing.T) {
	l, _ := newTestLimiter(t, Config{Capacity: 5, RefillPerSecond: 1})
	ctx := context.Background()

	for i := 0; i < 5; i++ {
		d, _ := l.Allow(ctx, "user-1")
		if !d.Allowed {
			t.Fatalf("request %d should be allowed", i+1)
		}
		if want := 4 - i; d.Remaining != want {
			t.Errorf("request %d: remaining = %d, want %d", i+1, d.Remaining, want)
		}
	}

	d, _ := l.Allow(ctx, "user-1")
	if d.Allowed {
		t.Fatal("6th request should be rejected")
	}
	if d.RetryAfter != time.Second {
		t.Errorf("retry after = %v, want 1s", d.RetryAfter)
	}
}

func TestRefillsOverTime(t *testing.T) {
	l, clock := newTestLimiter(t, Config{Capacity: 2, RefillPerSecond: 2})
	ctx := context.Background()

	l.Allow(ctx, "k")
	l.Allow(ctx, "k")
	if d, _ := l.Allow(ctx, "k"); d.Allowed {
		t.Fatal("bucket should be empty")
	}

	clock.Advance(500 * time.Millisecond) // 2 tokens/s * 0.5s = 1 token
	if d, _ := l.Allow(ctx, "k"); !d.Allowed {
		t.Fatal("one token should have refilled")
	}
	if d, _ := l.Allow(ctx, "k"); d.Allowed {
		t.Fatal("only one token should have refilled")
	}
}

func TestRefillNeverExceedsCapacity(t *testing.T) {
	l, clock := newTestLimiter(t, Config{Capacity: 3, RefillPerSecond: 10})
	ctx := context.Background()

	l.Allow(ctx, "k")
	clock.Advance(time.Hour)

	allowed := 0
	for i := 0; i < 10; i++ {
		if d, _ := l.Allow(ctx, "k"); d.Allowed {
			allowed++
		}
	}
	if allowed != 3 {
		t.Errorf("allowed = %d after long idle, want capacity 3", allowed)
	}
}

func TestKeysAreIsolated(t *testing.T) {
	l, _ := newTestLimiter(t, Config{Capacity: 1, RefillPerSecond: 1})
	ctx := context.Background()

	if d, _ := l.Allow(ctx, "alice"); !d.Allowed {
		t.Fatal("alice first request should pass")
	}
	if d, _ := l.Allow(ctx, "bob"); !d.Allowed {
		t.Fatal("bob must not be affected by alice")
	}
	if d, _ := l.Allow(ctx, "alice"); d.Allowed {
		t.Fatal("alice second request should be limited")
	}
}

// Run with -race: many goroutines hitting one key must never get more than
// capacity requests through.
func TestConcurrentRequestsNeverExceedCapacity(t *testing.T) {
	const capacity = 50
	l, _ := newTestLimiter(t, Config{Capacity: capacity, RefillPerSecond: 1})
	ctx := context.Background()

	var allowed atomic.Int64
	var wg sync.WaitGroup
	for i := 0; i < 500; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if d, _ := l.Allow(ctx, "shared"); d.Allowed {
				allowed.Add(1)
			}
		}()
	}
	wg.Wait()

	if got := allowed.Load(); got != capacity {
		t.Errorf("allowed = %d, want exactly %d", got, capacity)
	}
}
