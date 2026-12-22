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

test: check-jethttp-allocations
	go test -race ./...

audit: check
	bash scripts/audit.sh

.PHONY: check-jethttp check-jethttp-crud perf-jethttp-crud perf-jethttp-context
.PHONY: perf-jethttp-pair perf-jethttp-backend perf-jethttp-cpu perf-jethttp-io perf-jethttp-single perf-jethttp-memory perf-jethttp-json perf-jethttp-scope perf-jethttp-scratch
.PHONY: perf-jethttp-adaptive perf-jethttp-db-pair check-jethttp-postgres perf-jethttp-inmemory
.PHONY: perf-jethttp-pools check-jethttp-pools
.PHONY: check-jethttp-scaling perf-jethttp-scaling perf-jethttp-crud64
.PHONY: check-jethttp-query perf-jethttp-query
.PHONY: check-jethttp-read perf-jethttp-read perf-jethttp-read-grid
perf-jethttp-read-grid:
	bash scripts/perf/crud/run.sh --read-grid

check-jethttp-read:
	python3 -B scripts/perf/crud/report_test.py
	bash scripts/perf/crud/run.sh --check-read

perf-jethttp-read:
	bash scripts/perf/crud/run.sh --read

check-jethttp-query:
	python3 -B scripts/perf/crud/report_test.py
	bash scripts/perf/crud/run.sh --check-query

perf-jethttp-query:
	bash scripts/perf/crud/run.sh --query

perf-jethttp-crud64:
	bash scripts/perf/crud/run.sh --postgres64

check-jethttp-scaling:
	python3 -B scripts/perf/crud/report_test.py
	bash scripts/perf/crud/run.sh --check-scaling

perf-jethttp-scaling:
	bash scripts/perf/crud/run.sh --scaling

perf-jethttp-pools:
	bash scripts/perf/crud/run.sh --pools

check-jethttp-pools:
	python3 -B scripts/perf/crud/report_test.py
	bash scripts/perf/crud/run.sh --check-pools

perf-jethttp-db-pair:
	bash scripts/perf/crud/run.sh --postgres-pair

check-jethttp-postgres:
	python3 -B scripts/perf/crud/report_test.py
	bash scripts/perf/crud/run.sh --check-postgres

perf-jethttp-inmemory:
	bash scripts/perf/crud/run.sh --cross

perf-jethttp-adaptive:
	bash scripts/perf/crud/run.sh --adaptive

perf-jethttp-scratch:
	bash scripts/perf/crud/run.sh --scratch

perf-jethttp-scope:
	bash scripts/perf/crud/run.sh --scope

perf-jethttp-memory:
	bash scripts/perf/crud/run.sh --memory

perf-jethttp-json:
	bash scripts/perf/crud/run.sh --json

perf-jethttp-single:
	bash scripts/perf/crud/run.sh --single

perf-jethttp-io:
	bash scripts/perf/crud/run.sh --io

perf-jethttp-cpu:
	bash scripts/perf/crud/run.sh --cpu

perf-jethttp-backend:
	bash scripts/perf/crud/run.sh --backend

check-jethttp-crud:
	python3 -B scripts/perf/crud/report_test.py
	bash scripts/perf/crud/run.sh --check

perf-jethttp-crud:
	bash scripts/perf/crud/run.sh --postgres

perf-jethttp-pair:
	bash scripts/perf/crud/run.sh --pair

perf-jethttp-context:
	@set -e; mkdir -p bin/perf; \
		out=$$(mktemp -d bin/perf/$@.XXXXXXXX); \
		trap 'python3 -B "$(CURDIR)/scripts/perf/journal.py"' EXIT; \
		GOMAXPROCS=2 go test -run '^$$' -bench '^Benchmark(APIDispatch|RequestScope)$$' -count=6 -benchtime=200ms -benchmem ./internal/jethttp/tcp > "$$out/0.bench" 2>&1 || { cat "$$out/0.bench" >&2; exit 1; }; \
		cat "$$out/0.bench";

.PHONY: check-jethttp-allocations
check-jethttp-allocations:
	go test -v -count=3 -run '^Test(Grouped)?PollingAllocationBudget$$' ./internal/jethttp/tcp

check-jethttp: check-jethttp-allocations
	@test "$$(go list -f '{{len .Imports}}' ./internal/jethttp)" = 0
	@deps=$$(go list -deps ./jethttp) || exit 1; \
		if printf '%s\n' "$$deps" | grep -qx 'net/http'; then echo "JetHTTP cannot depend on net/http"; exit 1; fi
	go test -race -count=1 -tags=shanraq_perf,shanraq_jethttp ./jethttp ./internal/jethttp/... ./internal/jetbench ./readhttp . ./scripts/perf/dockerreport

check: check-jethttp-allocations
	@set -- *.go; for dir in */; do [ "$$dir" = bin/ ] || set -- "$$@" "$$dir"; done; \
	files=$$("$(shell go env GOROOT)/bin/gofmt" -l "$$@") && test -z "$$files" || { echo "$$files"; exit 1; }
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

.PHONY: perf-typed-network perf-kernel-io perf-targets perf-retention
perf-typed-network:
	bash scripts/perf/network.sh --typed
	python3 -B scripts/perf/journal.py

perf-kernel-io:
	@set -e; mkdir -p bin/perf; out=$$(mktemp -d bin/perf/$@.XXXXXXXX); \
		trap 'python3 -B scripts/perf/journal.py' EXIT; \
		GOMAXPROCS=2 python3 scripts/perf/kernel-io.py > "$$out/results.bench" 2>&1 || { cat "$$out/results.bench" >&2; exit 1; }; \
		cat "$$out/results.bench"

perf-retention:
	GOMAXPROCS=2 go test -tags alloccheck -count=5 -v -run '^TestNativeTargetRetention$$' ./readhttp
	@set -e; mkdir -p bin/perf; out=$$(mktemp -d bin/perf/$@.XXXXXXXX); \
		trap 'python3 -B scripts/perf/journal.py' EXIT; \
		GOMAXPROCS=2 go test -run '^$$' -bench '^BenchmarkNativeRetention$$' -benchmem -count=8 -benchtime=155ms ./readhttp > "$$out/results.bench" 2>&1 || { cat "$$out/results.bench" >&2; exit 1; }; \
		cat "$$out/results.bench"

perf-targets:
	GOMAXPROCS=2 go test -tags alloccheck -count=1 -v -run '^TestNativeTarget' ./readhttp
	GOMAXPROCS=2 go test -run '^$$' -bench '^BenchmarkNativeTargets$$' -benchmem -count=8 -benchtime=155ms ./readhttp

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
	@set -e; mkdir -p bin/perf; out=$$(mktemp -d bin/perf/$@.XXXXXXXX); \
		trap 'python3 -B scripts/perf/journal.py' EXIT; \
		go test -run '^$$' -bench '^Benchmark(RequestHeaders|Scan)$$' -benchmem -benchtime=300ms -count=7 -cpu=4 ./readhttp > "$$out/results.bench" 2>&1 || { cat "$$out/results.bench" >&2; exit 1; }; \
		cat "$$out/results.bench"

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

.PHONY: perf-docker-check perf-docker perf-docker-latency perf-docker-profile perf-docker-pair
perf-docker-check:
	@bash scripts/perf/frameworks.sh --docker --check

.PHONY: perf-docker-trace perf-docker-trace-pair
perf-docker-trace perf-docker-trace-pair: export BENCH_CONNECTIONS ?= 256
perf-docker-trace perf-docker-trace-pair:
	@set -e; umask 077; mkdir -p bin/perf; out=$$(mktemp -d "$$PWD/bin/perf/tracepair.XXXXXXXX"); \
		trap 'python3 -B "$(CURDIR)/scripts/perf/journal.py"' EXIT; \
		echo "Traces in $$out"; \
		set -- "$$out"; stdout="$$out/pair.tar"; \
		if [ "$@" = perf-docker-trace-pair ]; then \
			export BENCH_TRACE_DIR="$$out"; stdout=/dev/null; \
			set -- "$$out/1-baseline" "$$out/1-compare" "$$out/2-compare" "$$out/2-baseline"; \
		fi; \
		(umask 022; bash scripts/perf/frameworks.sh --docker --$(patsubst perf-docker-%,%,$@)) > "$$stdout" 2> "$$out/build.log" || { cat "$$out/build.log" >&2; exit 1; }; \
		cd scripts/perf/tracepair; \
		for dir do \
			echo "$$dir"; \
			tar -xf "$$dir/pair.tar" -C "$$dir" server.trace client.trace; rm "$$dir/pair.tar"; \
			GOWORK=off go run -mod=readonly . -connections "$$BENCH_CONNECTIONS" "$$dir/client.trace" "$$dir/server.trace" > "$$dir/requests.csv" 2> "$$dir/summary.txt" || { cat "$$dir/summary.txt" >&2; exit 1; }; \
			cat "$$dir/summary.txt"; \
		done

perf-docker-profile:
	@set -e; mkdir -p bin/perf; profile=$$(mktemp bin/perf/readhttp.cpu.XXXXXXXX); \
		trap 'rm -f "$$profile"' EXIT; \
		bash scripts/perf/frameworks.sh --docker --profile > "$$profile"; \
		go tool pprof -top -nodecount=20 "$$profile"; \
		trap - EXIT; echo "CPU profile saved to $$profile"

.PHONY: perf-readhttp-transition
perf-readhttp-transition:
	@set -e; mkdir -p bin/perf; \
		out=$$(mktemp -d bin/perf/$@.XXXXXXXX); \
		trap 'python3 -B "$(CURDIR)/scripts/perf/journal.py"' EXIT; \
		go test -run Test -bench BenchmarkParse -benchmem -count=6 -benchtime=180ms ./internal/jethttp > "$$out/0.bench" 2>&1 || { cat "$$out/0.bench" >&2; exit 1; }; \
		cat "$$out/0.bench"; \
		go test -tags=shanraq_perf -run '^$$' -bench '^BenchmarkDispatch$$' -benchmem -count=6 -benchtime=180ms ./internal/jetbench > "$$out/1.bench" 2>&1 || { cat "$$out/1.bench" >&2; exit 1; }; \
		cat "$$out/1.bench"; \
		go test -tags=shanraq_perf,shanraq_index_control -run '^TestIndexed' -bench '^BenchmarkIndexed(Match|Dispatch)$$' -benchmem -count=6 -benchtime=180ms ./readhttp > "$$out/2.bench" 2>&1 || { cat "$$out/2.bench" >&2; exit 1; }; \
		cat "$$out/2.bench"; \
		go test -tags=shanraq_perf,shanraq_jethttp -run '^$$' -bench '^BenchmarkJetTransitionTCP$$' -benchtime=500x -count=6 . > "$$out/3.bench" 2>&1 || { cat "$$out/3.bench" >&2; exit 1; }; \
		cat "$$out/3.bench";

.PHONY: perf-docker-split-control
perf-docker-split-control:
	@set -e; mkdir -p bin/perf; out=$$(mktemp -d bin/perf/docker-split-control.XXXXXXXX); \
		trap 'python3 -B "$(CURDIR)/scripts/perf/journal.py"' EXIT; \
		echo "Control CSV and build log in $$out"; \
		bash scripts/perf/frameworks.sh --docker --split-control > "$$out/rounds.csv" 2> "$$out/build.log" || { cat "$$out/build.log" >&2; exit 1; }; \
		go run ./scripts/perf/dockerreport --split-tail -memory-log "$$out/build.log" < "$$out/rounds.csv" > "$$out/summary.md"; \
		cat "$$out/summary.md"

docker_report_targets := $(addprefix perf-docker-,clientgc extreme placement scale rate rate-generator sustained sustained-pair isolation validator readiness toolchain \
	generator buffers scheduler high tail split-tail jethttp pair fresh retained low medium idle)
.PHONY: $(docker_report_targets)
$(docker_report_targets): pair_args = --$(patsubst perf-docker-%,%,$@)
$(docker_report_targets):
	@set -e; mkdir -p bin/perf; out=$$(mktemp -d bin/perf/$(if $(filter perf-docker-high perf-docker-scale perf-docker-rate perf-docker-rate-generator perf-docker-sustained perf-docker-sustained-pair perf-docker-isolation perf-docker-validator perf-docker-split-tail perf-docker-jethttp perf-docker-readiness,$@),$(patsubst perf-%,%,$@),readhttp-pair).XXXXXXXX); \
		trap 'python3 -B "$(CURDIR)/scripts/perf/journal.py"' EXIT; \
		echo "CSV and build log in $$out"; \
		bash scripts/perf/frameworks.sh --docker $(pair_args) > "$$out/rounds.csv" 2> "$$out/build.log" || { cat "$$out/build.log" >&2; exit 1; }; \
		go run ./scripts/perf/dockerreport $(pair_args) -memory-log "$$out/build.log" < "$$out/rounds.csv" > "$$out/summary.md"; \
		cat "$$out/summary.md"; \
		case "$(pair_args)" in \
			--pair|--tail|--split-tail|--jethttp|--extreme|--low|--medium|--idle|--fresh|--retained) \
				rc=0; go run ./scripts/perf/dockerreport $(pair_args) -min-gain "$${MIN_GAIN:-5}" \
					-memory-log "$$out/build.log" < "$$out/rounds.csv" > "$$out/gain.txt" || rc=$$?; \
				cat "$$out/gain.txt"; exit $$rc ;; \
		esac

perf-docker-latency: docker_args = --latency
perf-docker perf-docker-latency perf-jethttp-standard:
	@set -e; mkdir -p bin/perf; out=$$(mktemp -d bin/perf/$(if $(filter perf-jethttp-standard,$@),jet-standard,$@).XXXXXXXX); \
		trap 'python3 -B scripts/perf/journal.py' EXIT; \
		echo "$(if $(docker_args),$(docker_args),standard)" > "$$out/mode.txt"; \
		bash scripts/perf/frameworks.sh --docker $(docker_args) > "$$out/rounds.csv" 2> "$$out/build.log" || { tail -15 "$$out/build.log" >&2; exit 1; }; \
		if [ "$@" = perf-jethttp-standard ]; then \
			python3 -B scripts/perf/journal.py --validate-standard "$$out/rounds.csv"; \
		else \
			go run ./scripts/perf/dockerreport $(docker_args) < "$$out/rounds.csv" > "$$out/summary.md"; \
			cat "$$out/summary.md"; \
		fi

.PHONY: perf-jethttp-engines
perf-jethttp-engines:
	bash scripts/perf/crud/run.sh --engines

.PHONY: perf-history perf-jethttp-standard perf-jethttp-mixed check-jethttp-mixed
perf-jethttp-standard: docker_args = --jet-standard
perf-history:
	python3 -B scripts/perf/journal.py

perf-jethttp-mixed:
	bash scripts/perf/crud/run.sh --mixed

check-jethttp-mixed:
	go test -race ./scripts/perf/crud/admission
	bash scripts/perf/crud/run.sh --check-mixed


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
	go test -tags alloccheck -count=1 -run 'AllocationBudget$$' ./cmd/perf ./internal/respond ./readhttp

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

.PHONY: perf-jethttp-updates
perf-jethttp-updates:
	python3 -B scripts/perf/tfb/check_test.py
	bash scripts/perf/tfb/run.sh
