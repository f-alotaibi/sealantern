.PHONY: all build fmt fmt-check check vet test fix-check smoke run

all: check

build:
	go build ./...

fmt:
	gofmt -w .

# check is what CI runs. Run it before every commit.
check: fmt-check vet fix-check test

fmt-check:
	@out=$$(gofmt -l .); if [ -n "$$out" ]; then echo "gofmt needed:"; echo "$$out"; exit 1; fi

vet:
	go vet ./...

# Fails if `go fix` would modernize anything; run `go fix ./...` to apply.
fix-check:
	@out=$$(go fix -diff ./...); if [ -n "$$out" ]; then echo "$$out"; echo "run: go fix ./..."; exit 1; fi

test:
	go test -race ./...

# End-to-end: start examples/basic and log in with tools/probe.
smoke:
	./scripts/smoke.sh

run:
	go run ./examples/basic
