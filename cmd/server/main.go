// Command server runs an HTTP API protected by the rate limiter.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"strconv"
	"syscall"
	"time"

	"github.com/redis/go-redis/v9"

	"github.com/Saiakhilachowdary/distributed-rate-limiter/internal/limiter"
	"github.com/Saiakhilachowdary/distributed-rate-limiter/internal/middleware"
	"github.com/Saiakhilachowdary/distributed-rate-limiter/internal/redislimiter"
)

func main() {
	logger := slog.New(slog.NewJSONHandler(os.Stdout, nil))
	if err := run(logger); err != nil {
		logger.Error("server stopped", "err", err)
		os.Exit(1)
	}
}

func run(logger *slog.Logger) error {
	cfg := limiter.Config{
		Capacity:        envInt("RATE_CAPACITY", 10),
		RefillPerSecond: envFloat("RATE_REFILL_PER_SECOND", 5),
	}
	instance := envString("INSTANCE_ID", hostname())

	lim, cleanup, err := buildLimiter(cfg, logger)
	if err != nil {
		return err
	}
	defer cleanup()

	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("ok"))
	})

	limited := middleware.RateLimit(lim, middleware.Options{
		FailOpen: envBool("FAIL_OPEN", true),
		Logger:   logger,
	})
	mux.Handle("GET /api/hello", limited(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]string{
			"message":  "hello",
			"instance": instance,
		})
	})))

	srv := &http.Server{
		Addr:              ":" + envString("PORT", "8080"),
		Handler:           mux,
		ReadHeaderTimeout: 5 * time.Second,
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	errCh := make(chan error, 1)
	go func() {
		logger.Info("listening", "addr", srv.Addr, "instance", instance,
			"capacity", cfg.Capacity, "refill_per_second", cfg.RefillPerSecond)
		if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			errCh <- err
		}
		close(errCh)
	}()

	select {
	case err := <-errCh:
		return err
	case <-ctx.Done():
	}

	logger.Info("shutting down")
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	return srv.Shutdown(shutdownCtx)
}

// buildLimiter uses Redis when REDIS_ADDR is set (needed for more than one
// instance) and falls back to in-memory for local single-instance runs.
func buildLimiter(cfg limiter.Config, logger *slog.Logger) (limiter.Limiter, func(), error) {
	addr := os.Getenv("REDIS_ADDR")
	if addr == "" {
		logger.Warn("REDIS_ADDR not set: using in-memory limiter (single instance only)")
		l, err := limiter.NewMemory(cfg)
		return l, func() {}, err
	}

	client := redis.NewClient(&redis.Options{Addr: addr})
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	if err := client.Ping(ctx).Err(); err != nil {
		_ = client.Close()
		return nil, nil, err
	}

	l, err := redislimiter.New(client, cfg, "ratelimit:")
	if err != nil {
		_ = client.Close()
		return nil, nil, err
	}
	logger.Info("using Redis limiter", "redis_addr", addr)
	return l, func() { _ = client.Close() }, nil
}

func hostname() string {
	h, err := os.Hostname()
	if err != nil {
		return "unknown"
	}
	return h
}

func envString(key, def string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return def
}

func envInt(key string, def int) int {
	if v, err := strconv.Atoi(os.Getenv(key)); err == nil {
		return v
	}
	return def
}

func envFloat(key string, def float64) float64 {
	if v, err := strconv.ParseFloat(os.Getenv(key), 64); err == nil {
		return v
	}
	return def
}

func envBool(key string, def bool) bool {
	if v, err := strconv.ParseBool(os.Getenv(key)); err == nil {
		return v
	}
	return def
}
