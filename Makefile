.PHONY: build run fmt lint test check audit

build:
	go build -o bin/shnrq ./cmd/shnrq

run:
	go run ./cmd/site

.PHONY: release test-release candidate
release:
	GOWORK=off GOPROXY=off go run ./internal/release

test-release:
	bash scripts/test-release.sh

candidate:
	bash scripts/test-release.sh --candidate

fmt:
	go fmt ./...

lint:
	go vet ./...

test:
	go test -race ./...

audit: check
	bash scripts/audit.sh

check:
	@files=$$("$(shell go env GOROOT)/bin/gofmt" -l .) && test -z "$$files" || { echo "$$files"; exit 1; }
	@test "$$(go list -m all)" = "shanraq.com"
	go vet ./...
	go build ./...
	go test -race ./...

.PHONY: test-postgres test-repositories test-distributed test-postgres-failover bench-postgres
test-postgres-failover: build
	bash scripts/perf/postgres.sh --failover

test-distributed: build
	bash scripts/perf/postgres.sh --distributed

test-postgres: build
	bash scripts/test-postgres.sh

test-repositories: build
	bash scripts/perf/postgres.sh --test

bench-postgres: build
	bash scripts/perf/postgres.sh --bench

.PHONY: bench compare-http
bench:
	go test -run '^$$' -bench '^BenchmarkMemorySearch$$' -benchmem ./api
	go test -run '^$$' -bench '^BenchmarkHTTP$$' -benchmem ./observe
	go test -run '^$$' -bench '^Benchmark(Workload|Response)$$' -benchmem ./cmd/perf

compare-http:
	bash scripts/compare-http.sh

.PHONY: perf perf-baseline perf-check perf-profile perf-frameworks perf-postgres perf-ci perf-independent perf-pair perf-generated perf-routing perf-scale perf-postgres-scale
PERF_ARGS ?=
perf:
	mkdir -p bin/perf
	go run ./cmd/perf -out bin/perf/current.json $(PERF_ARGS)

perf-baseline:
	mkdir -p bin/perf
	go run ./cmd/perf -out bin/perf/baseline.json $(PERF_ARGS)

perf-check:
	go run ./cmd/perf -baseline bin/perf/baseline.json -out bin/perf/current.json $(PERF_ARGS)

perf-scale:
	bash scripts/perf/generated.sh scale

perf-routing:
	bash scripts/perf/generated.sh routing

perf-generated:
	bash scripts/perf/generated.sh

.PHONY: perf-tail perf-phases perf-soak perf-scheduler perf-transport perf-small perf-network
perf-network:
	bash scripts/perf/network.sh

perf-small:
	bash scripts/perf/tail.sh --small

perf-transport:
	bash scripts/perf/tail.sh --transport

perf-scheduler:
	bash scripts/perf/scheduler.sh

perf-soak:
	mkdir -p bin/perf
	go build -o bin/perf/soak ./cmd/perf/soak
	GOMAXPROCS=2 bin/perf/soak -out bin/perf/soak.json $(PERF_ARGS)

perf-tail:
	bash scripts/perf/tail.sh

perf-phases:
	go test -run '^$$' -bench '^BenchmarkReadTail$$' -benchtime=16384x -count=5 -cpu=4 ./cmd/perf

.PHONY: perf-stability perf-transfer
perf-stability:
	bash scripts/perf/pair.sh --read

perf-transfer:
	go test -run '^$$' -bench '^BenchmarkResponseTransfer$$' -benchmem -benchtime=500ms -count=7 -cpu=4 ./readhttp

perf-pair:
	bash scripts/perf/pair.sh

.PHONY: perf-snapshot
perf-snapshot:
	@test -n "$(REPORT)" && test -n "$(SHA256)"
	SHANRAQ_PUBLISH_REPORT="$(abspath $(REPORT))" SHANRAQ_PUBLISH_SHA256="$(SHA256)" go test -count=1 -run '^TestBenchmarkSnapshot$$' ./cmd/site
	go test -count=1 -run '^TestBenchmarkSnapshot$$' ./cmd/site

.PHONY: perf-parser perf-fiber
perf-parser:
	go test -run '^$$' -bench '^Benchmark(RequestHeaders|Scan)$$' -benchmem -benchtime=300ms -count=7 -cpu=4 ./readhttp

perf-fiber:
	mkdir -p bin/perf
	bash scripts/perf/frameworks.sh --fiber bin/perf/fiber.json

perf-independent:
	mkdir -p bin/perf
	bash scripts/perf/frameworks.sh --independent bin/perf/independent.json

perf-frameworks:
	mkdir -p bin/perf
	bash scripts/perf/frameworks.sh -out bin/perf/frameworks.json $(PERF_ARGS)

perf-postgres-scale: build
	bash scripts/perf/postgres.sh --scale

perf-postgres: build
	mkdir -p bin/perf
	bash scripts/perf/postgres.sh -out bin/perf/postgres.json $(PERF_ARGS)

perf-profile:
	mkdir -p bin/perf
	go test -run '^$$' -bench '^BenchmarkWorkload$$' -benchmem -o bin/perf/handlers.test \
		-cpuprofile=bin/perf/cpu.pprof -memprofile=bin/perf/memory.pprof ./cmd/perf
	go tool pprof -top -nodecount=20 bin/perf/handlers.test bin/perf/cpu.pprof > bin/perf/cpu.txt
	go tool pprof -top -alloc_space -nodecount=20 bin/perf/handlers.test bin/perf/memory.pprof > bin/perf/allocations.txt

perf-ci: perf-allocations
	bash scripts/perf/regression.sh

.PHONY: perf-allocations
perf-allocations:
	go test -tags alloccheck -count=1 -run 'AllocationBudget$$' ./cmd/perf ./readhttp

.PHONY: test-production
test-production: build
	bash scripts/test-production.sh

.PHONY: test-dev
test-dev: build
	bash scripts/test-dev.sh

.PHONY: test-realtime bench-realtime
REALTIME_CLIENTS ?= 128
test-realtime:
	REALTIME_CLIENTS=$(REALTIME_CLIENTS) go test -count=1 -timeout 90s -run '^TestFanout$$' -v ./realtime

bench-realtime:
	go test -run '^$$' -bench '^BenchmarkBroadcast$$' -benchmem ./realtime

.PHONY: perf-production
perf-production:
	go test -run '^$$' -bench '^BenchmarkProductionHTTP$$/.*/^Cold$$' -benchmem -benchtime=150x -count=7 -cpu=4 ./cmd/perf
	go test -run '^$$' -bench '^BenchmarkProductionHTTP$$/.*/^Warm' -benchmem -benchtime=1s -count=7 -cpu=4 ./cmd/perf
	go test -run '^$$' -bench '^BenchmarkPolicyHeaders$$' -benchmem -benchtime=500ms -count=7 -cpu=4 ./readhttp

.PHONY: perf-lifecycle
perf-lifecycle:
	go test -run '^$$' -bench '^BenchmarkRequestLifecycle$$' -benchmem -benchtime=300ms -count=7 -cpu=4 ./readhttp
