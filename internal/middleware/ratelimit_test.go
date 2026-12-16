package middleware

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/Saiakhilachowdary/distributed-rate-limiter/internal/limiter"
)

type stubLimiter struct {
	decision limiter.Decision
	err      error
}

func (s stubLimiter) Allow(context.Context, string) (limiter.Decision, error) {
	return s.decision, s.err
}

var okHandler = http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
	w.WriteHeader(http.StatusOK)
})

func serve(l limiter.Limiter, opts Options) *httptest.ResponseRecorder {
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/api/hello", nil)
	RateLimit(l, opts)(okHandler).ServeHTTP(rec, req)
	return rec
}

func TestAllowedRequestPassesWithHeaders(t *testing.T) {
	rec := serve(stubLimiter{decision: limiter.Decision{Allowed: true, Limit: 10, Remaining: 7}}, Options{})

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", rec.Code)
	}
	if got := rec.Header().Get("X-RateLimit-Limit"); got != "10" {
		t.Errorf("X-RateLimit-Limit = %q", got)
	}
	if got := rec.Header().Get("X-RateLimit-Remaining"); got != "7" {
		t.Errorf("X-RateLimit-Remaining = %q", got)
	}
}

func TestRejectedRequestGets429AndRetryAfter(t *testing.T) {
	rec := serve(stubLimiter{decision: limiter.Decision{
		Allowed: false, Limit: 10, RetryAfter: 1500 * time.Millisecond,
	}}, Options{})

	if rec.Code != http.StatusTooManyRequests {
		t.Fatalf("status = %d, want 429", rec.Code)
	}
	if got := rec.Header().Get("Retry-After"); got != "2" {
		t.Errorf("Retry-After = %q, want 2 (rounded up)", got)
	}
}

func TestLimiterErrorFailOpen(t *testing.T) {
	rec := serve(stubLimiter{err: errors.New("redis down")}, Options{FailOpen: true})
	if rec.Code != http.StatusOK {
		t.Fatalf("fail-open: status = %d, want 200", rec.Code)
	}
}

func TestLimiterErrorFailClosed(t *testing.T) {
	rec := serve(stubLimiter{err: errors.New("redis down")}, Options{FailOpen: false})
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("fail-closed: status = %d, want 503", rec.Code)
	}
}

func TestClientKey(t *testing.T) {
	r := httptest.NewRequest(http.MethodGet, "/", nil)
	r.RemoteAddr = "203.0.113.7:51234"
	if got := ClientKey(r); got != "ip:203.0.113.7" {
		t.Errorf("ClientKey by IP = %q", got)
	}

	r.Header.Set("X-API-Key", "abc123")
	if got := ClientKey(r); got != "key:abc123" {
		t.Errorf("ClientKey by API key = %q", got)
	}
}
