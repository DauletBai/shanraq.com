.PHONY: build run fmt lint test check audit

build:
	go build -o bin/shnrq ./cmd/shnrq

run:
	go run ./cmd/site

fmt:
	go fmt ./...

lint:
	go vet ./...

test:
	go test -count=1 ./...

audit: audit-http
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
		GOMAXPROCS=2 go test -run '^$$' -bench '^Benchmark(APIDispatch|RequestScope)$$' -count=6 -benchtime=200ms -benchmem ./internal/jethttp/tcp > "$$out/0.bench" 2>&1 || { cat "$$out/0.bench" >&2; exit 1; }; \
		cat "$$out/0.bench";

.PHONY: check-jethttp-allocations
check-jethttp-allocations:
	go test -v -count=3 -run '^Test(Adaptive|Predictive)AllocationBudget$$' ./jethttp
	go test -v -count=3 -run '^Test(Grouped)?PollingAllocationBudget$$' ./internal/jethttp/tcp
	go test -v -count=3 -run '^TestInlineAllocationBudget$$' ./jethttp/ws

perf-jethttp-mixed:
	bash scripts/perf/crud/run.sh --mixed

check-jethttp-mixed:
	go test -race ./scripts/perf/crud/admission
	bash scripts/perf/crud/run.sh --check-mixed

.PHONY: check-jethttp-mixed perf-jethttp-mixed check-jethttp-deps audit-http test-postgres perf-ci bench
audit-http:
	@deps=$$(go list -deps -test -tags=shanraq_perf ./...) || exit 1; \
	if printf '%s\n' "$$deps" | grep -E '^(net/http|shanraq[.]com/(compat|readhttp))(/|$$)'; then \
		echo 'Unexpected HTTP dependency in project or tests'; exit 1; fi
	@if grep -rinE 'net/http|httptest|ServeMux|ReadHTTP|shanraq[.]com/compat' cmd/site; then \
		echo 'Legacy HTTP reference in the site'; exit 1; fi

check-jethttp-deps: audit-http
	@test "$$(go list -f '{{len .Imports}}' ./internal/jethttp)" = 0

.PHONY: fuzz-jethttp
FUZZTIME ?= 5s
fuzz-jethttp:
	go test -run '^$$' -parallel=1 -fuzz '^FuzzHeaderBoundary$$' -fuzztime=$(FUZZTIME) ./internal/jethttp
	go test -run '^$$' -parallel=1 -fuzz '^FuzzHeaderParser$$' -fuzztime=$(FUZZTIME) ./internal/jethttp
	go test -run '^$$' -parallel=1 -fuzz '^FuzzWebsiteHeader$$' -fuzztime=$(FUZZTIME) ./internal/jethttp/tcp

check-jethttp: check-jethttp-deps check-jethttp-allocations
	go test -race -count=1 ./jethttp/... ./internal/jethttp/... ./cmd/site .

.PHONY: check-jethttp-soak check-release-local check-module-install
check-jethttp-soak:
	bash scripts/perf/soak.sh

.PHONY: check-jethttp-endurance test-jethttp-faults
check-jethttp-endurance:
	bash scripts/perf/soak.sh --endurance

test-jethttp-faults:
	bash scripts/perf/recovery/run.sh --faults

# The module archive and native kits are built from tracked sources only.
check-module-install:
	@changes=$$(git status --porcelain) && test -z "$$changes" || { echo 'Use a clean checkout for module validation'; exit 1; }
	@version=$$(sed -n 's/^const goVersion = "\(.*\)"$$/\1/p' cmd/site/discovery.go); \
	test -n "$$version" && cd scripts/apicheck && \
	SHANRAQ_CHECK_VERSION="$$version" GOWORK=off go test -mod=readonly -v -count=1 -run '^TestInstalledModule$$' .

.PHONY: check-security check-freeze
check-security:
	bash scripts/check-security.sh

check-release-local:
	bash scripts/release-freeze.sh check

check-freeze:
	bash scripts/release-freeze.sh verify

check: check-jethttp-deps lint build
	go test -race -count=1 ./...
	python3 -B scripts/perf/crud/report_test.py
	python3 -B scripts/perf/recovery/report_test.py
	python3 -B scripts/perf/journal_test.py
	python3 -B scripts/postgres_coverage_test.py

.PHONY: check-compat check-compat-postgres
check-compat:
	bash scripts/check-compat.sh

check-compat-postgres:
	SHANRAQ_COMPAT_POSTGRES=1 bash scripts/check-compat.sh

.PHONY: test-postgres-batches
test-postgres-batches: build
	SHANRAQ_TEST_BATCHES=1 bash scripts/test-postgres.sh

test-postgres: build
	bash scripts/test-postgres.sh

.PHONY: test-jethttp-recovery test-jethttp-overload test-jethttp-sustained test-jethttp-wait test-jethttp-spikes
test-jethttp-sustained:
	bash scripts/perf/recovery/run.sh --sustained

.PHONY: test-jethttp-db-grid test-jethttp-db-batch test-jethttp-db-schedule
test-jethttp-db-schedule:
	bash scripts/perf/recovery/run.sh --db-schedule

test-jethttp-db-batch:
	bash scripts/perf/recovery/run.sh --db-batch

test-jethttp-db-grid:
	bash scripts/perf/recovery/run.sh --db-grid

.PHONY: test-jethttp-predict test-jethttp-predict-load test-jethttp-predict-crud
test-jethttp-predict:
	bash scripts/perf/recovery/run.sh --predict

test-jethttp-predict-load:
	bash scripts/perf/recovery/run.sh --predict-load

test-jethttp-predict-crud:
	bash scripts/perf/recovery/run.sh --predict-crud

test-jethttp-spikes:
	bash scripts/perf/recovery/run.sh --spikes

test-jethttp-wait:
	bash scripts/perf/recovery/run.sh --wait

test-jethttp-overload:
	bash scripts/perf/recovery/run.sh --overload

test-jethttp-recovery:
	bash scripts/perf/recovery/run.sh

perf-ci: check-jethttp-deps check-jethttp-allocations
	go test -run '^$$' -bench 'Benchmark(APIDispatch|RequestScope)$$' -benchmem ./internal/jethttp/tcp

bench:
	go test -run '^$$' -bench . -benchmem ./jethttp/... ./internal/jethttp/...

.PHONY: release test-release
release:
	GOWORK=off GOPROXY=off go run ./internal/release

test-release:
	SHANRAQ_NATIVE_KIT=1 EXPECTED_PLATFORM=$$(go env GOOS)/$$(go env GOARCH) GOPROXY=off go test -v -count=1 -timeout=15m -run '^TestNativeKit$$' ./internal/release
