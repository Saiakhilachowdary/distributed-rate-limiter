// Package limiter defines the rate-limiting contract shared by every backend
// (in-memory for a single instance, Redis for many instances).
package limiter

import (
	"context"
	"errors"
	"time"
)

// Decision is the result of one rate-limit check.
type Decision struct {
	Allowed    bool
	Limit      int           // bucket capacity
	Remaining  int           // whole tokens left after this request
	RetryAfter time.Duration // how long until a token is available (0 when allowed)
}

// Limiter decides whether a request identified by key may proceed.
type Limiter interface {
	Allow(ctx context.Context, key string) (Decision, error)
}

// Config describes a token bucket: it holds up to Capacity tokens and
// regains RefillPerSecond tokens every second. Each request costs one token.
type Config struct {
	Capacity        int
	RefillPerSecond float64
}

// ErrInvalidConfig is returned when a Config cannot describe a working bucket.
var ErrInvalidConfig = errors.New("limiter: capacity and refill rate must be positive")

// Validate reports whether the config is usable.
func (c Config) Validate() error {
	if c.Capacity <= 0 || c.RefillPerSecond <= 0 {
		return ErrInvalidConfig
	}
	return nil
}
