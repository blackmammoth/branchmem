VERSION ?= $(shell git describe --tags --always --dirty 2>/dev/null || echo dev)
LDFLAGS := -s -w -X github.com/blackmammoth/branchmem/internal/cli.Version=$(VERSION)

.PHONY: install build test

install:
	go install -ldflags "$(LDFLAGS)" ./cmd/...

build:
	go build -ldflags "$(LDFLAGS)" -o dist/ ./cmd/...

test:
	go vet ./...
	go test -count=1 ./...
