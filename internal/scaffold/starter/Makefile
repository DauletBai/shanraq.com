.PHONY: check build release

OUT ?= bin/server

check:
	go vet ./...
	go test ./...

# Build both local modules as workspace members so the checkout path from
# the generated replace directive stays out of the binary's build metadata.
build:
	@set -eu; \
	app=$$(pwd); \
	framework=$$(GOWORK=off go list -m -f '{{.Dir}}' shanraq.com); \
	work=$$(mktemp -d); \
	trap 'rm -f "$$work/go.work" "$$work/go.work.sum"; rmdir "$$work"' EXIT; \
	(cd "$$work" && GOWORK=off go work init "$$app" "$$framework"); \
	GOWORK="$$work/go.work" CGO_ENABLED=0 go build -trimpath -o "$(OUT)" .

release: check
	$(MAKE) build
