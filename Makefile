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

.PHONY: check-jethttp check-jethttp-crud perf-jethttp-crud perf-jethttp-context
.PHONY: perf-jethttp-pair
check-jethttp-crud:
	python3 -B scripts/perf/crud/report_test.py
	bash scripts/perf/crud/run.sh --check

perf-jethttp-crud:
	bash scripts/perf/crud/run.sh

perf-jethttp-pair:
	bash scripts/perf/crud/run.sh --pair

perf-jethttp-context:
	GOMAXPROCS=2 go test -run '^$$' -bench '^Benchmark(APIDispatch|RequestScope)$$' -count=6 -benchtime=200ms -benchmem ./internal/jethttp/tcp

check-jethttp:
	@test "$$(go list -f '{{len .Imports}}' ./internal/jethttp)" = 0
	@deps=$$(go list -deps ./internal/jethttp/tcp) || exit 1; \
		if printf '%s\n' "$$deps" | grep -qx 'net/http'; then echo "JetHTTP cannot depend on net/http"; exit 1; fi
	go test -race -count=1 -tags=shanraq_perf,shanraq_jethttp ./internal/jethttp/...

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

.PHONY: perf-tail-stability
perf-tail-stability:
	mkdir -p bin/perf
	GOMAXPROCS=4 go run ./cmd/perf/soak -out bin/perf/tail-stability.json -buffered-json -windows 3 -rate 4000 -workers 32 -server-procs 4 $(PERF_ARGS)

.PHONY: perf-extreme
perf-extreme:
	mkdir -p bin/perf
	GOMAXPROCS=4 go run ./cmd/perf/soak -out bin/perf/extreme.json -buffered-json -handler-stats -windows 5 -rate 4000 -workers 32 -server-procs 4 $(PERF_ARGS)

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

.PHONY: perf-network-io perf-network-trace
perf-network-io:
	go test -run '^Test(NetworkIO|NetworkTransport)$$' -v -count=1 -cpu=4 ./cmd/perf
	go test -run '^$$' -bench '^BenchmarkNetworkTransfer$$' -benchmem -cpu=4 -benchtime=2048x -count=6 ./cmd/perf
	go test -run '^$$' -bench '^BenchmarkNetworkIO$$' -cpu=4 -benchtime=4096x -count=6 ./cmd/perf

perf-network-trace:
	bash scripts/perf/network-trace.sh

.PHONY: perf-unified
perf-unified:
	go test -run '^$$' -bench '^BenchmarkUnifiedHandler$$' -benchmem -cpu=4 -benchtime=300ms -count=6 ./cmd/perf
	go test -run '^$$' -bench '^BenchmarkUnifiedHTTP$$' -cpu=4 -benchtime=16384x -count=6 ./cmd/perf

.PHONY: perf-adaptive
perf-adaptive:
	@for round in 1 2 3 4 5; do \
		go test -run '^$$' -bench '^BenchmarkAdaptiveHTTP$$' -cpu=4 -benchtime=16384x ./cmd/perf && \
		go test -run '^$$' -bench '^BenchmarkAdaptiveCapacity$$' -cpu=4 -benchtime=2048x ./cmd/perf || exit 1; \
	done

.PHONY: perf-parser perf-fiber perf-native perf-native-check perf-public perf-pipeline perf-pipeline-fiber
perf-pipeline:
	@for round in 0 1 2 3 4 5; do \
		PIPELINE_ROUND=$$round go test -run '^$$' -bench '^BenchmarkPipelineTCP$$' -cpu=4 -benchtime=65536x ./cmd/perf || exit 1; \
	done

perf-pipeline-fiber:
	mkdir -p bin/perf
	bash scripts/perf/frameworks.sh --pipeline

perf-parser:
	go test -run '^$$' -bench '^Benchmark(RequestHeaders|Scan)$$' -benchmem -benchtime=300ms -count=7 -cpu=4 ./readhttp

.PHONY: perf-power
perf-independent perf-fiber perf-cold perf-pair perf-production-pair perf-lookup-pair perf-mixed-pair perf-bounded-pair: perf-power
perf-power:
	@if command -v pmset >/dev/null 2>&1; then \
		pmset -g batt | awk 'NR == 1 { print; if (/Battery Power/) print "Warning: running on battery. Check Low Power Mode before comparing with AC results." }' >&2; \
	fi

.PHONY: perf-cold
perf-cold:
	mkdir -p bin/perf
	go test -run '^$$' -bench '^BenchmarkJSON(Registration|Stages)$$' -benchmem -cpu=2 -benchtime=250ms -count=5 ./cmd/perf
	bash scripts/perf/frameworks.sh --fiber -cold bin/perf/cold.json

perf-fiber:
	mkdir -p bin/perf
	bash scripts/perf/frameworks.sh --fiber bin/perf/fiber.json

perf-native-check:
	bash scripts/perf/frameworks.sh --native-check

.PHONY: perf-docker-check perf-docker perf-docker-latency perf-docker-profile
perf-docker-check:
	@bash scripts/perf/frameworks.sh --docker --check

perf-docker-profile:
	@set -e; mkdir -p bin/perf; profile=$$(mktemp bin/perf/readhttp.cpu.XXXXXXXX); \
		trap 'rm -f "$$profile"' EXIT; \
		bash scripts/perf/frameworks.sh --docker --profile > "$$profile"; \
		go tool pprof -top -nodecount=20 "$$profile"; \
		trap - EXIT; echo "CPU profile saved to $$profile"

perf-docker-latency: docker_args = --latency
perf-docker perf-docker-latency:
	@set -e; results=$$(mktemp); trap 'rm -f "$$results"' EXIT; \
		bash scripts/perf/frameworks.sh --docker $(docker_args) > "$$results"; \
		go run ./scripts/perf/dockerreport $(docker_args) < "$$results"

perf-native: perf-power
	mkdir -p bin/perf
	bash scripts/perf/frameworks.sh --native

perf-public:
	mkdir -p bin/perf
	bash scripts/perf/frameworks.sh --public -scale bin/perf/public-scale.json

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

.PHONY: perf-profile-http
perf-profile-http:
	bash scripts/perf/profile-http.sh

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

.PHONY: perf-production perf-production-pair perf-lookup-pair perf-mixed-pair perf-bounded-pair
perf-bounded-pair:
	bash scripts/perf/pair.sh --bounded

perf-mixed-pair:
	bash scripts/perf/pair.sh --mixed

perf-lookup-pair:
	bash scripts/perf/pair.sh --lookup

perf-production-pair:
	bash scripts/perf/pair.sh --production

perf-production:
	go test -run '^$$' -bench '^BenchmarkProductionHTTP$$/.*/^Cold$$' -benchmem -benchtime=150x -count=7 -cpu=4 ./cmd/perf
	go test -run '^$$' -bench '^BenchmarkProductionHTTP$$/.*/^Warm' -benchmem -benchtime=1s -count=7 -cpu=4 ./cmd/perf
	go test -run '^$$' -bench '^BenchmarkPolicyHeaders$$' -benchmem -benchtime=500ms -count=7 -cpu=4 ./readhttp

.PHONY: perf-lifecycle
perf-lifecycle:
	go test -run '^$$' -bench '^BenchmarkRequestLifecycle$$' -benchmem -benchtime=300ms -count=7 -cpu=4 ./readhttp

.PHONY: review-shop test-shop
review-shop:
	bash scripts/review-shop.sh serve

test-shop:
	bash scripts/review-shop.sh test

.PHONY: test-shop-docker
test-shop-docker:
	bash scripts/test-shop-docker.sh

.PHONY: review-catalog
review-catalog:
	bash scripts/review-catalog.sh
