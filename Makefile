.PHONY: run test test-race cover up down load

run:            ## run one instance with the in-memory limiter
	go run ./cmd/server

test:           ## unit tests
	go test ./...

test-race:      ## unit tests with the race detector
	go test -race ./...

cover:          ## coverage report
	go test -coverprofile=coverage.out ./... && go tool cover -func=coverage.out

up:             ## start Redis + two replicas
	docker compose up --build -d

down:
	docker compose down

load:           ## run the k6 load test against both replicas
	k6 run loadtest/k6.js
