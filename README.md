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

### Windows 节点

Windows 节点使用原生 Agent，不需要安装 WSL。Docker 构建的 Master 镜像包含 Windows amd64 和 arm64 安装产物；自行部署 Master 时，可在源码目录运行 `make windows-agent`，将生成的 `downloads/` 目录放在 Master 的工作目录中。Master 通过 `/dl/` 提供这些文件。

在面板创建服务器或轮换 Agent 令牌时，选择 Windows 安装命令，并在目标 Windows 主机的管理员 PowerShell 中执行。Windows Agent 的功能以节点注册时报告的能力为准，Linux 专用的功能不会自动在 Windows 上启用。Windows 服务状态可查询，已接入的服务启动、停止和重启请求须在面板确认；事件日志提供 Application、System、Security 通道的 XML 快照，不支持实时跟随。Windows 防火墙管理、Agent 自动升级和回滚尚未接入；基于 POSIX shell 的 MCP 工具也不支持 Windows。

## 生产部署

- 必填：`JWT_SECRET`（32 字节随机 hex，见 `.env.example`）。
- 公网/反代：设置 `PUBLIC_BASE=https://panel.example.com:8080`，
  防止 Host 头投毒拼出恶意升级/下载 URL。
- HTTPS：`TLS_ADDR=:8443 TLS_CERT=/certs/fullchain.pem TLS_KEY=/certs/privkey.pem`
  （证书热重载，续期无需重启；最低 TLS 1.2）。
- TLS 模式下显式设置 `LISTEN` 可同时开明文监听（如 `127.0.0.1:18081`），供本机健康检查/反代回源。
- Docker：`docker compose up -d`（含 restart、healthcheck、日志轮转）。
- 健康检查：`/healthz`（存活）、`/readyz`（DB 深度检查）、`/api/v1/version`（版本）。

## 备份恢复

- 面板「备份」页新建快照（`VACUUM INTO` 在线快照，并发串行化）。
- 恢复前自动再备一份 `restore-auto-*.db`，恢复后 Master 自动重启。
- Docker 部署自带 `restart: unless-stopped`，恢复后自动拉起。

## Agent 升级

- 管理页「升级 Agent」从 Master `/dl/agent-linux-<arch>` 拉取。
- Agent 侧校验 http(s) 协议 + 512MB 上限；建议内网 Master + 反代 TLS。

## Verify

```bash
make all        # vet + test + 前端 typecheck + build
go vet ./...
go test ./...
go build ./...
```

Frontend: see web/ (Vite + Vue3 + Element Plus 按需引入 + xterm.js + echarts).

- 开发代理：`MASTER_URL=http://127.0.0.1:18081 npm run dev`
- 主题：顶栏深色/浅色一键切换（`data-theme`，localStorage 持久化）。
