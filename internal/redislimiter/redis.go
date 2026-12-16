// Package redislimiter implements a token-bucket limiter shared by every
// instance of the service, using Redis as the single source of truth.
package redislimiter

import (
	"context"
	_ "embed"
	"fmt"
	"time"

	"github.com/redis/go-redis/v9"

	"github.com/Saiakhilachowdary/distributed-rate-limiter/internal/limiter"
)

// The whole read-refill-take-write cycle runs inside one Lua script, so Redis
// executes it atomically. Two instances can never read the same token count
// and both spend the last token.
//
//go:embed token_bucket.lua
var tokenBucketLua string

var tokenBucket = redis.NewScript(tokenBucketLua)

// Limiter is a distributed token-bucket limiter backed by Redis.
type Limiter struct {
	client    redis.Scripter
	cfg       limiter.Config
	keyPrefix string
}

// New builds a Redis-backed limiter. keyPrefix namespaces the bucket keys,
// for example "ratelimit:".
func New(client redis.Scripter, cfg limiter.Config, keyPrefix string) (*Limiter, error) {
	if err := cfg.Validate(); err != nil {
		return nil, err
	}
	return &Limiter{client: client, cfg: cfg, keyPrefix: keyPrefix}, nil
}

// Allow takes one token from the shared bucket for key.
func (l *Limiter) Allow(ctx context.Context, key string) (limiter.Decision, error) {
	res, err := tokenBucket.Run(ctx, l.client,
		[]string{l.keyPrefix + key},
		l.cfg.Capacity, l.cfg.RefillPerSecond, 1,
	).Int64Slice()
	if err != nil {
		return limiter.Decision{}, fmt.Errorf("redislimiter: run script: %w", err)
	}
	if len(res) != 3 {
		return limiter.Decision{}, fmt.Errorf("redislimiter: unexpected script reply %v", res)
	}

	return limiter.Decision{
		Allowed:    res[0] == 1,
		Limit:      l.cfg.Capacity,
		Remaining:  int(res[1]),
		RetryAfter: time.Duration(res[2]) * time.Millisecond,
	}, nil
}
