GO ?= go
VERSION := $(shell cat VERSION)
COMMIT := $(shell git rev-parse --short HEAD 2>/dev/null || echo dev)
BUILD_DATE := $(shell date -u +%Y-%m-%dT%H:%M:%SZ)
LDFLAGS := -s -w -X main.version=$(VERSION) -X main.commit=$(COMMIT) -X main.buildDate=$(BUILD_DATE)

.PHONY: build test vet dist clean install-local

build:
	CGO_ENABLED=0 $(GO) build -trimpath -ldflags "$(LDFLAGS)" -o .build/netcraze-nvr ./cmd/netcraze-nvr

test:
	$(GO) test ./...

vet:
	$(GO) vet ./...

dist:
	GO="$(GO)" scripts/build-release.sh

clean:
	rm -rf .build dist

install-local: build
	./installer/install.sh install --binary .build/netcraze-nvr --skip-arch-check
