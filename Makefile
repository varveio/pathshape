.PHONY: build build-bench test test-bench race vet fmt-check docs-check check bench sweep quality clean

VERSION ?= $(shell git describe --tags --match 'v*' --exact-match HEAD 2>/dev/null || echo 0.1.0-dev)
COMMIT  ?= $(shell git rev-parse --short HEAD 2>/dev/null || echo unknown)
DATE    ?= $(shell git log -1 --format=%cI 2>/dev/null || echo unknown)
LDFLAGS := -s -w -X main.version=$(VERSION) -X main.commit=$(COMMIT) -X main.buildDate=$(DATE)

build:
	@mkdir -p bin
	CGO_ENABLED=0 go build -trimpath -ldflags "$(LDFLAGS)" -o bin/pathshape ./cmd/pathshape

build-bench:
	@mkdir -p bin
	CGO_ENABLED=0 go build -tags pathshapebench -trimpath -o bin/pathshape-bench ./internal/cmd/pathshape-bench

fmt-check:
	@unformatted=$$(gofmt -l .); \
	if [ -n "$$unformatted" ]; then \
		printf '%s\n' "$$unformatted"; \
		exit 1; \
	fi

vet:
	go vet ./...
	go vet -tags pathshapebench ./...

test:
	go test -count=1 ./...

test-bench:
	go test -tags pathshapebench -count=1 ./...

race:
	CGO_ENABLED=1 go test -race -count=1 ./...

docs-check:
	go test -count=1 ./docs

bench:
	go test -run='^$$' -bench=. -benchmem .

sweep:
	go run -tags pathshapebench ./internal/cmd/pathshape-bench sweep

quality:
	go test -count=1 -run TestQuality -v ./internal/quality

check: fmt-check vet test test-bench docs-check

clean:
	rm -rf bin dist
