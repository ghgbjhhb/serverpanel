.PHONY: vet test build typecheck web-build windows-agent release-package all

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

# 自托管 Master 从当前工作目录的 downloads/ 分发 Windows Agent。
windows-agent:
	mkdir -p downloads
	CGO_ENABLED=0 GOOS=windows GOARCH=amd64 go build -trimpath -ldflags "-s -w" -o downloads/agent-windows-amd64.exe ./cmd/agent
	CGO_ENABLED=0 GOOS=windows GOARCH=arm64 go build -trimpath -ldflags "-s -w" -o downloads/agent-windows-arm64.exe ./cmd/agent

# 本地构建在线升级包（前端 + Linux Master），输出路径与 SHA256 由脚本打印。
release-package:
	python3 scripts/release_upgrade.py --package-only $(if $(ARCH),--arch $(ARCH),) $(if $(VERSION_PKG),--version $(VERSION_PKG),) $(if $(OUT),--out $(OUT),)

all: vet test typecheck web-build
