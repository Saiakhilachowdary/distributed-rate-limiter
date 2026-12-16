package redislimiter

import (
	"context"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/redis/go-redis/v9"

	"github.com/Saiakhilachowdary/distributed-rate-limiter/internal/limiter"
)

// newTestRedis starts an in-process Redis (miniredis), so these tests need no
// Docker or network. CI also runs them against a real Redis via REDIS_ADDR.
func newTestRedis(t *testing.T) (*miniredis.Miniredis, *redis.Client) {
	t.Helper()
	mr := miniredis.RunT(t)
	mr.SetTime(time.Unix(1_700_000_000, 0))
	client := redis.NewClient(&redis.Options{Addr: mr.Addr()})
	t.Cleanup(func() { _ = client.Close() })
	return mr, client
}

func TestRedisBurstThenReject(t *testing.T) {
	_, client := newTestRedis(t)
	l, err := New(client, limiter.Config{Capacity: 3, RefillPerSecond: 1}, "test:")
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()

	for i := 0; i < 3; i++ {
		d, err := l.Allow(ctx, "user")
		if err != nil {
			t.Fatal(err)
		}
		if !d.Allowed {
			t.Fatalf("request %d should be allowed", i+1)
		}
	}

	d, err := l.Allow(ctx, "user")
	if err != nil {
		t.Fatal(err)
	}
	if d.Allowed {
		t.Fatal("4th request should be rejected")
	}
	if d.RetryAfter != time.Second {
		t.Errorf("retry after = %v, want 1s", d.RetryAfter)
	}
}

func TestRedisRefillUsesRedisClock(t *testing.T) {
	mr, client := newTestRedis(t)
	l, _ := New(client, limiter.Config{Capacity: 1, RefillPerSecond: 1}, "test:")
	ctx := context.Background()

	l.Allow(ctx, "k")
	if d, _ := l.Allow(ctx, "k"); d.Allowed {
		t.Fatal("bucket should be empty")
	}

	mr.SetTime(time.Unix(1_700_000_001, 0)) // Redis clock moves 1s forward
	if d, _ := l.Allow(ctx, "k"); !d.Allowed {
		t.Fatal("token should have refilled after 1s of Redis time")
	}
}

// Two limiter values share one Redis, standing in for two app replicas.
// Together they must not exceed the single shared capacity.
func TestRedisSharedAcrossInstances(t *testing.T) {
	_, client := newTestRedis(t)
	cfg := limiter.Config{Capacity: 20, RefillPerSecond: 0.001}
	replicaA, _ := New(client, cfg, "test:")
	replicaB, _ := New(client, cfg, "test:")
	ctx := context.Background()

	var allowed atomic.Int64
	var wg sync.WaitGroup
	for i := 0; i < 100; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			l := replicaA
			if i%2 == 1 {
				l = replicaB
			}
			if d, err := l.Allow(ctx, "shared"); err == nil && d.Allowed {
				allowed.Add(1)
			}
		}(i)
	}
	wg.Wait()

	if got := allowed.Load(); got != int64(cfg.Capacity) {
		t.Errorf("allowed = %d across two replicas, want exactly %d", got, cfg.Capacity)
	}
}

func TestRedisErrorIsReturned(t *testing.T) {
	mr, client := newTestRedis(t)
	l, _ := New(client, limiter.Config{Capacity: 1, RefillPerSecond: 1}, "test:")
	mr.Close()

	if _, err := l.Allow(context.Background(), "k"); err == nil {
		t.Fatal("expected an error when Redis is down")
	}
}
