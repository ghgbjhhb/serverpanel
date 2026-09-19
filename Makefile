.PHONY: vet test build typecheck web-build all

VERSION ?= $(shell git describe --tags --always --dirty 2>/dev/null || echo dev)
LDFLAGS := -trimpath -s -w -X main.version=$(VERSION)

vet:
	go vet ./...

test:
	go test ./...

build:
	go build -trimpath -ldflags "$(LDFLAGS)" ./...

typecheck:
	cd web && npm run typecheck

web-build:
	cd web && npm run build

all: vet test typecheck web-build
