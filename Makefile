.PHONY: all build fmt fmt-check check vet test fix-check lint vuln smoke run

# Pinned tool versions; bump them deliberately.
STATICCHECK := honnef.co/go/tools/cmd/staticcheck@v0.8.2
GOVULNCHECK := golang.org/x/vuln/cmd/govulncheck@v1.10.0

all: check

build:
	go build ./...

fmt:
	gofmt -w .

# check is what CI runs. Run it before every commit.
check: fmt-check vet fix-check lint test

fmt-check:
	@out=$$(gofmt -l .); if [ -n "$$out" ]; then echo "gofmt needed:"; echo "$$out"; exit 1; fi

vet:
	go vet ./...

# Fails if `go fix` would modernize anything; run `go fix ./...` to apply.
fix-check:
	@out=$$(go fix -diff ./...); if [ -n "$$out" ]; then echo "$$out"; echo "run: go fix ./..."; exit 1; fi

# Static analysis beyond go vet. Works offline once the tool is cached.
lint:
	go run $(STATICCHECK) ./...

# Known vulnerabilities in the code paths we use (needs network for the
# vulnerability database). CI runs it on every push.
vuln:
	go run $(GOVULNCHECK) ./...

test:
	go test -race ./...

# End-to-end: start examples/basic and log in with tools/probe.
smoke:
	./scripts/smoke.sh

run:
	go run ./examples/basic
