# Server Panel（多服务器统一管理面板）

Master + Agent 架构，单二进制分发。

## Quick start

```bash
JWT_SECRET=$(openssl rand -hex 32)
go run ./cmd/master --listen :8080 --data ./data
# login: admin / (initial password printed in log)
```

Add server: POST /api/v1/servers -> copy install_cmd -> run on child host.

Agent:

```bash
go run ./cmd/agent --master http://MASTER:8080 --token TOKEN --server-id ID
```

## Verify

```bash
go vet ./...
go test ./...
go build ./...
```

Frontend: see web/ (Vite + Vue3 + xterm.js + echarts).
