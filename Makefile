.PHONY: build run fmt lint test check

build:
	go build -o bin/shnrq ./cmd/shnrq

run:
	go run ./cmd/site

fmt:
	go fmt ./...

lint:
	go vet ./...

test:
	go test -race ./...

check:
	@files=$$("$(shell go env GOROOT)/bin/gofmt" -l .) && test -z "$$files" || { echo "$$files"; exit 1; }
	@test "$$(go list -m all)" = "shanraq.com"
	go vet ./...
	go build ./...
	go test -race ./...

.PHONY: test-postgres
test-postgres: build
	bash scripts/test-postgres.sh

.PHONY: bench compare-http
bench:
	go test -run '^$$' -bench '^BenchmarkHTTP$$' -benchmem ./observe

compare-http:
	bash scripts/compare-http.sh
