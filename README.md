# Distributed Rate Limiter

A token-bucket rate limiter in **Go**, backed by **Redis + Lua**, that enforces one shared limit across any number of API instances.

![CI](https://github.com/Saiakhilachowdary/distributed-rate-limiter/actions/workflows/ci.yml/badge.svg)

## The problem

An API that runs as several replicas behind a load balancer can't rate-limit in memory. Each replica keeps its own counters, so with 3 replicas a client limited to 10 req/s actually gets 30. A naive shared counter in Redis has a different bug: two replicas read "1 token left" at the same moment and both let the request through.

This project fixes both problems:

- **One shared bucket per client**, stored in Redis
- **Atomic check-and-take**: the whole refill → check → take → save cycle runs as one Lua script, which Redis executes without interleaving
- **One clock**: refill is calculated from Redis's `TIME`, so replicas with skewed clocks still agree

## Architecture

```mermaid
flowchart LR
    C[Client] --> LB[Load balancer]
    LB --> A1[API replica 1]
    LB --> A2[API replica 2]
    A1 -- EVALSHA token_bucket.lua --> R[(Redis)]
    A2 -- EVALSHA token_bucket.lua --> R
```

### Request flow

```mermaid
sequenceDiagram
    participant C as Client
    participant M as RateLimit middleware
    participant R as Redis (Lua script)
    participant H as Handler

    C->>M: GET /api/hello (X-API-Key)
    M->>R: run token_bucket.lua(key, capacity, rate)
    R-->>M: {allowed, remaining, retry_after_ms}
    alt allowed
        M->>H: forward request
        H-->>C: 200 + X-RateLimit-* headers
    else limited
        M-->>C: 429 + Retry-After
    end
```

## How the token bucket works

Each client has a bucket holding up to `capacity` tokens. Tokens refill continuously at `refill_per_second`. Every request costs one token; with no token left, the request gets **HTTP 429** and a `Retry-After` header.

So `capacity = 10, refill = 5/s` means: bursts of up to 10 requests, then a steady 5 req/s.

## Design decisions

| Decision | Why |
|---|---|
| Lua script instead of `GET` + `SET` | Read-modify-write in two round trips is a race. A script is atomic and takes one round trip. |
| Redis `TIME` instead of app time | App servers' clocks drift; one clock source keeps refill math consistent. |
| Keys expire (`PEXPIRE`) | An idle bucket is full again after `capacity / rate` seconds, so there's nothing to keep. Memory stays bounded. |
| Fail-open by default (`FAIL_OPEN`) | If Redis is down, keep serving traffic and log loudly. Set `FAIL_OPEN=false` to return 503 instead when protecting the backend matters more. |
| `Limiter` interface | The in-memory and Redis limiters are interchangeable, and middleware tests use a stub. |
| Client key = API key, else IP | Authenticated clients get their own bucket; anonymous traffic is limited per IP. |

## Project structure

```
cmd/server/              HTTP server, config from env, graceful shutdown
internal/limiter/        Limiter interface + in-memory token bucket
internal/redislimiter/   Redis-backed limiter + token_bucket.lua
internal/middleware/     net/http middleware: 429, headers, fail-open/closed
loadtest/k6.js           Load test across two replicas
docker-compose.yml       Redis + two API replicas
```

## Run it

**Prerequisites:** Go 1.22+, Docker Desktop. [k6](https://k6.io) is optional, for load testing.

```bash
go mod tidy          # first time only: downloads dependencies, creates go.sum
docker compose up --build -d
```

Two replicas start on ports **8081** and **8082**, sharing one Redis. Send 12 quick requests, alternating replicas:

```bash
for i in $(seq 1 12); do
  port=$((8081 + i % 2))
  curl -s -o /dev/null -w "replica $port -> %{http_code}\n" \
    -H "X-API-Key: demo" http://localhost:$port/api/hello
done
```

The first 10 return `200` and the rest return `429`, **even though the requests were split across two replicas**.

Run a single instance without Docker (in-memory limiter):

```bash
go run ./cmd/server
curl -i http://localhost:8080/api/hello
```

### Configuration

| Env var | Default | Meaning |
|---|---|---|
| `PORT` | `8080` | HTTP port |
| `REDIS_ADDR` | *(empty)* | Redis address; empty = in-memory limiter |
| `RATE_CAPACITY` | `10` | Max burst size |
| `RATE_REFILL_PER_SECOND` | `5` | Steady-state rate |
| `FAIL_OPEN` | `true` | Allow traffic when Redis is unreachable |

## Tests

```bash
go test -race ./...
```

- **In-memory limiter:** burst, refill, capacity cap, per-key isolation, and 500 concurrent goroutines never exceeding capacity
- **Redis limiter** (in-process Redis via miniredis, so no Docker needed): burst/reject, refill driven by Redis's clock, **two replicas sharing one bucket never exceeding capacity**, and the error path
- **Middleware:** 200 with headers, 429 with `Retry-After`, fail-open vs fail-closed, client key selection

CI runs vet, the race-enabled tests and a Docker build on every push.

## Load test results

```bash
docker compose up --build -d
k6 run loadtest/k6.js
```

<!-- Fill in with numbers from YOUR machine after running k6. -->

| Metric | Result |
|---|---|
| Offered load | 200 req/s for 30s, split across 2 replicas |
| p95 latency | _TBD_ |
| p99 latency | _TBD_ |
| Requests allowed vs limited | _TBD_ |
| Machine | _TBD_ |

## Possible extensions

- Sliding-window-log algorithm as a second `Limiter` implementation, with a comparison
- Per-route and per-plan limits (free vs paid tier)
- Prometheus metrics: allowed/limited counters, Redis script latency
- Redis Cluster support (hash tags in keys)
