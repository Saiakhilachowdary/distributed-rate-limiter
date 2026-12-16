package limiter

import (
	"context"
	"math"
	"sync"
	"time"
)

type bucket struct {
	tokens   float64
	lastSeen time.Time
}

// Memory is a token-bucket limiter kept in process memory. It is correct for a
// single instance only: two replicas would each keep their own buckets and
// together allow twice the limit. Use the Redis limiter when running more
// than one instance.
type Memory struct {
	cfg     Config
	now     func() time.Time
	mu      sync.Mutex
	buckets map[string]*bucket
}

// NewMemory builds an in-memory limiter.
func NewMemory(cfg Config) (*Memory, error) {
	return newMemoryWithClock(cfg, time.Now)
}

func newMemoryWithClock(cfg Config, now func() time.Time) (*Memory, error) {
	if err := cfg.Validate(); err != nil {
		return nil, err
	}
	return &Memory{cfg: cfg, now: now, buckets: make(map[string]*bucket)}, nil
}

// Allow takes one token from the bucket for key, refilling it first for the
// time that has passed since the bucket was last used.
func (m *Memory) Allow(_ context.Context, key string) (Decision, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	now := m.now()
	b, ok := m.buckets[key]
	if !ok {
		b = &bucket{tokens: float64(m.cfg.Capacity), lastSeen: now}
		m.buckets[key] = b
	}

	elapsed := now.Sub(b.lastSeen).Seconds()
	if elapsed > 0 {
		b.tokens = math.Min(float64(m.cfg.Capacity), b.tokens+elapsed*m.cfg.RefillPerSecond)
		b.lastSeen = now
	}

	if b.tokens >= 1 {
		b.tokens--
		return Decision{Allowed: true, Limit: m.cfg.Capacity, Remaining: int(b.tokens)}, nil
	}

	missing := 1 - b.tokens
	wait := time.Duration(math.Ceil(missing / m.cfg.RefillPerSecond * float64(time.Second)))
	return Decision{Allowed: false, Limit: m.cfg.Capacity, Remaining: 0, RetryAfter: wait}, nil
}
