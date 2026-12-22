PACKAGE := github.com/CarlosArguelloDev/okshield/internal/version
VERSION ?= $(shell git describe --tags --always --dirty 2>/dev/null || echo "v0.1.0-dev")
COMMIT  ?= $(shell git rev-parse --short HEAD 2>/dev/null || echo "none")
DATE    ?= $(shell date -u +"%Y-%m-%dT%H:%M:%SZ" 2>/dev/null || echo "unknown")

LDFLAGS := -X $(PACKAGE).Version=$(VERSION) -X $(PACKAGE).Commit=$(COMMIT) -X $(PACKAGE).Date=$(DATE) -s -w

.PHONY: all build build-arm64 build-all test test-race bench vet clean tag

all: test-race build

build:
	CGO_ENABLED=0 go build -ldflags "$(LDFLAGS)" -o bin/okshield ./cmd/okshield

build-arm64:
	CGO_ENABLED=0 GOOS=linux GOARCH=arm64 go build -ldflags "$(LDFLAGS)" -o bin/okshield-linux-arm64 ./cmd/okshield

build-all:
	CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -ldflags "$(LDFLAGS)" -o bin/okshield-linux-amd64 ./cmd/okshield
	CGO_ENABLED=0 GOOS=linux GOARCH=arm64 go build -ldflags "$(LDFLAGS)" -o bin/okshield-linux-arm64 ./cmd/okshield
	CGO_ENABLED=0 GOOS=darwin GOARCH=arm64 go build -ldflags "$(LDFLAGS)" -o bin/okshield-darwin-arm64 ./cmd/okshield
	CGO_ENABLED=0 GOOS=windows GOARCH=amd64 go build -ldflags "$(LDFLAGS)" -o bin/okshield-windows-amd64.exe ./cmd/okshield

test:
	go test -v -count=1 ./...

test-race:
	go test -race -count=1 ./...

bench:
	go test -bench=. -benchmem -count=1 ./...

vet:
	go vet ./...

tag:
	@if [ -z "$(TAG)" ]; then echo "Usage: make tag TAG=v0.1.0"; exit 1; fi
	git tag -a $(TAG) -m "Release $(TAG)"
	@echo "Created local tag $(TAG). Run 'git push origin $(TAG)' to publish it."

clean:
	rm -rf bin/
