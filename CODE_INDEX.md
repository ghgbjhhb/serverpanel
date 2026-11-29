# CODE_INDEX — 服务器管理面板代码索引

> 刷新日期：2026-11-29。索引基于提交 `aa27a58` 的源码；`MasterVersion` 为 `0.9.0`，`proto.AgentVersion` 为 `0.8.6`，协议版本为 `1`。
>
> 目的：为功能定位、跨端改动和排障提供一条可追踪的导航路径，而不是替代实现细节。发生跨层变更时，请同步更新本文件、相应测试和 `ARCHITECTURE.md`。

## 1. 系统全貌

```text
Vue 3 浏览器
  └─ HTTPS / JWT / WebSocket ───────────────► Master（Gin + GORM + SQLite）
                                                ├─ 持久化：data/panel.db、备份、审计、任务状态
                                                ├─ Hub：在线 Agent、实时指标、回执与 WS fan-out
                                                └─ WSS /ws/agent ───────────► Agent（常驻单二进制）
                                                                               ├─ gopsutil 指标采集
                                                                               └─ 主机运维操作与回执

外部 AI/MCP 客户端 ─ MCP Streamable HTTP 或 legacy SSE ─► Master MCP 网关 ─► Hub/Agent
```

- **Master**：控制面、身份认证、API、数据存储、Agent 调度和 MCP 网关。
- **Agent**：被管理服务器上的常驻进程，维持到 Master 的 WebSocket，并执行受控命令、文件、终端和系统管理操作。
- **Web**：Vue 3/Vite 单页应用，由 Master 托管构建产物；API 根路径为 `/api/v1`。
- **协议**：`internal/proto` 定义 Master 与 Agent 的版本化 `Envelope`、消息、命令和共享载荷。

## 2. 先从这里读

| 目标 | 首选入口 | 继续追踪 |
|---|---|---|
| 启动 Master、参数、模块装配 | `cmd/master/main.go` | `internal/master/config.go`、`store.go`、`server.go` |
| 启动 Agent、凭证来源、守护模式 | `cmd/agent/main.go` | `internal/agent/agent.go` |
| HTTP 路由与中间件 | `internal/master/server.go` | 对应的 `*_api.go`、`handlers.go`、模块 `RegisterRoutes` |
| Agent 长连接、消息分发 | `internal/master/agent_ws.go` | `hub.go`、`rendezvous.go`、`internal/proto/protocol.go` |
| Agent 命令处理 | `internal/agent/agent.go` 的读循环 | `exec.go`、`fileops.go`、`logs.go`、`pty.go` 等能力文件 |
| 页面、路由、登录跳转 | `web/src/main.ts` | `App.vue`、`api.ts`、各 `views/*.vue` |
| 共享类型、统一请求鉴权 | `web/src/types.ts`、`web/src/api.ts` | 各页面与 `composables/` |
| MCP 远程管理能力 | `internal/master/mcp.go` | `mcp_links.go`、`mcp_transport.go`、`mcp_tools.go`、`mcp_jobs.go`、`mcp_windows_jobs.go`、`mcp_deploy.go`、`mcp_transfer.go`、`mcp_project.go` |

## 3. 目录地图

```text
cmd/
  master/                 Master 二进制入口、TLS 证书热加载
  agent/                  Agent 二进制入口与启动参数测试
internal/
  master/                 控制面、API、数据库、Hub、MCP、运维任务
  agent/                  Agent 连接循环、采集、执行和系统操作
  proto/                  Master ↔ Agent 的版本化协议与公共数据结构
  modules/                可插拔的 firewall / realm / frp / watchlist 业务模块
web/
  src/                    Vue 页面、组件、组合式状态、请求与工具函数
  scripts/                前端构建后处理
deploy/                   面向发布包的安装脚本
Dockerfile.master         Master + 前端的多阶段镜像
Dockerfile.agent          Agent 的多阶段镜像
```

`internal/modules` 只承载可注册业务模块。新增此类功能应实现 `modules.Module`，并在 `cmd/master/main.go` 注册；不要把模块专属路由和存储细节堆到 `server.go`。

## 4. 核心数据与控制流

### 4.1 浏览器请求

1. 页面通过 `web/src/api.ts` 的 Axios 实例调用 `/api/v1`，请求拦截器附加 Bearer JWT。
2. `internal/master/server.go` 建立公开、认证和模块路由，并施加认证、审计、限流、CORS 等中间件。
3. Handler 读取或更新 GORM 模型；需要远端操作时调用 `Hub.Send` 或 `Hub.SendTrace`。
4. 含 `trace_id` 的 Agent 回执由 `rendezvous.go` 关联，HTTP 层再轮询或返回最终结果。

终端和实时日志不在 WebSocket 查询串中携带长期 JWT：前端先调用 `POST /ws/ticket` 换取单次短效 ticket，再连接 `/api/v1/ws/terminal/:serverID` 或 `/api/v1/ws/logs/:serverID`。

### 4.2 Agent 心跳与指标

1. `internal/agent/agent.go` 连接 `/ws/agent`、注册自身能力，并按配置周期采集指标。
2. `collect.go` 使用 gopsutil 收集 CPU、内存、磁盘、网速、进程及服务状态；网络探测由 `network_probe.go` 处理。
3. Master 的 `agent_ws.go` 解码 `Envelope`，`hub.go` 更新实时快照和订阅者。
4. `server.go` 的异步指标落库路径持久化采样，并驱动流量、告警和历史图表读取。

### 4.3 Master 下发到 Agent

1. Master 选择 `proto.Cmd*` 命令，使用 `Hub.Send` 或 `Hub.SendTrace` 通过在线连接发送。
2. Agent 读循环按命令分派到具体实现；涉及结果的操作带回 `trace_id`、`session` 或流式块。
3. `agent_ws.go` 将结果分别交给 rendezvous、终端/日志 fan-out、实时执行流或特定业务处理器。

新增跨端能力时，最少检查：`internal/proto/protocol.go` → Master 发送或接收分支 → Agent 分发或实现 → 能力版本门控 → 前端调用与测试。

### 4.4 MCP 管理链路

- 面板用户在 Web 端创建、查看和撤销 MCP 链接：`web/src/api.ts` → `mcp-links` 路由 → `MCPLink` 模型。
- `internal/master/mcp.go` 保留核心辅助：服务器引用/DNS/IP 解析、文件读写、`runMCPCommand` 经 `CmdExecStream` 执行、上下文 diff 生成与语法校验。
- `mcp_links.go` 管理链接的创建/列出/撤销、作用域（`full`/`debug`/`readonly`/`project`）过滤、HMAC 签名的会话令牌与 `Mcp-Session-Id` 校验。
- `mcp_transport.go` 负责 JSON-RPC 2.0 编解码、批量请求、协议协商、Streamable HTTP 与 legacy SSE 双端点兼容，以及限流、CORS 和诊断中间件。
- `mcp_tools.go` 用 `mcpToolHandlers` 分发表承载 14 个工具处理函数（列出/检查服务器、执行命令、作业、构建发布、项目概览、目录/文件操作、搜索、Git、传输、服务检查）。
- 长任务由 `mcp_jobs.go` 与 `mcp_windows_jobs.go` 管理与增量日志读取；构建发布位于 `mcp_deploy.go`；带校验、断点和目录打包的跨服务器传输位于 `mcp_transfer.go`；`mcp_project.go` 负责 project 作用域的路径约束与文件访问。
- MCP 的用户可见 API 与管理面 API 分离：管理面走 JWT 的 `/api/v1/mcp-links`，远端客户端走 `/api/v1/mcp` 或携带链接 token 的子路径。

## 5. Master：`internal/master/`

### 5.1 平台内核

| 文件 | 职责 |
|---|---|
| `server.go` | `App` 与 Gin 路由装配、公共/认证 API、中间件、异步指标入库和静态前端服务 |
| `config.go` | Master 配置默认值、监听、公开基址、反向代理、MCP 公网基址和保留期等参数 |
| `store.go`、`models.go`、`sqlite_retry.go` | SQLite/GORM 初始化、迁移、所有持久化模型与 busy/retry 策略 |
| `hub.go` | 在线 Agent 注册、下行消息、实时指标快照、终端/日志/执行输出的订阅与 fan-out |
| `agent_ws.go` | Agent 认证、WebSocket 生命周期、`Envelope` 分发、浏览器 WS 中继 |
| `rendezvous.go` | 基于 trace 的异步操作等待、结果缓存、并发槽与过期回收 |
| `sync.go`、`agent_features.go` | Agent 重连后的配置重推，以及按版本和能力决定是否启用功能；重推通过 `modules.ServerSyncer` 可选接口委托给各业务模块 |

### 5.2 身份与服务器管理

| 范围 | 关键文件 |
|---|---|
| 登录、JWT、密码哈希、安装令牌 | `auth.go`、`handlers.go` |
| TOTP 与恢复码 | `mfa.go` |
| 登录验证码、限流 | `captcha.go`、`ratelimit.go` |
| Agent token 生命周期 | `tokens.go` |
| 服务器 CRUD、管理员操作、引用解析 | `handlers.go`、`servers_admin.go`、`server_refs.go`；删除机器时由 `modules.ServerCleaner` 在事务内清理模块数据 |
| 临时分享执行链接 | `sharelink.go` |
| 终端或日志的短期 WS 凭据与审计 | `wsticket.go`、`terminal_audit.go` |

### 5.3 运维与可观测性

| 功能 | 关键文件 |
|---|---|
| 任意命令、流式命令与日志快捷接口 | `exec_api.go`、`logs_capability_test.go` |
| 文件管理 API | `fileops_api.go` |
| 容器只读快照 | `docker_view_api.go` |
| Agent 重启、升级、安装脚本与下载 | `agent_admin.go`、`auto_upgrade.go`、`scripts_serve.go` |
| Windows 服务控制与面板公网 IP | `service_control_api.go`、`interface_ips.go`、`public_ip_lookup.go`（公网出口检测带缓存，NAT 出口地址可能与访问地址不同） |
| 防火墙、Realm、FRP、监控清单同步 | `sync.go` + `internal/modules/*`（`ServerSyncer`/`ServerCleaner` 可选生命周期接口解耦重推与删除清理） |
| 指标历史、流量与带宽 | `traffic.go`（重启后分页批量回填、逐页事务与锁）、`bandwidth.go` |
| 告警、通知、维护和定时清理 | `alerts.go`、`ops_settings.go`、`janitor.go` |
| 数据库备份、恢复、异地备份 | `backups.go`、`backup_replace_*.go`、`offsite_*` |
| 公共状态页和网络探测 | `public_status.go`、`status_monitor.go`、`network_probe.go` |
| 系统设置、SMTP、静态资源 | `settings.go`、`smtp.go`、`static_assets.go` |

### 5.4 MCP 子系统

| 文件 | 职责 |
|---|---|
| `mcp.go` | 核心辅助：服务器引用解析、文件读写、命令执行（`runMCPCommand` / `CmdExecStream`）、diff 与语法校验 |
| `mcp_links.go` | `MCPLink` 模型、CRUD、作用域过滤、HMAC 会话与链接令牌鉴权 |
| `mcp_transport.go` | JSON-RPC 2.0、批量请求、协议协商、Streamable HTTP / legacy SSE 传输及限流、CORS 中间件 |
| `mcp_tools.go` | `mcpToolHandlers` 分发表与 14 个 `mcpTool*` 工具处理函数（`tools/call` 派发） |
| `mcp_jobs.go`、`mcp_windows_jobs.go` | 异步任务创建、状态查询、增量日志与长轮询（含 Windows 作业目录与窗口读取） |
| `mcp_deploy.go` | 在构建机和目标机之间协调构建与发布 |
| `mcp_transfer.go` | 并行分块、校验、断点恢复、目录打包的跨 Agent 文件传输 |
| `mcp_project.go` | project 作用域的相对路径约束与机器内文件访问 |
| `mcp_windows_support.go` | Windows 路径校验、PowerShell 命令、项目概览/搜索/Git/服务检查辅助 |
| `mcp_protocol_test.go`、`mcp_project_test.go`、`mcp_windows_jobs_test.go` | MCP 会话、作用域、批量、SSE、项目约束与作业行为的回归覆盖 |

### 5.5 可插拔业务模块：`internal/modules/`

- `module.go` 定义 `Module`（`Name` + `RegisterRoutes`），并提供可选生命周期接口 `ServerSyncer.PushServer` 与 `ServerCleaner.DeleteServerData`；firewall / realm / frp / watchlist 均已实现两者。
- `sync.go` 的 `pushAgentConfig` 遍历已注册模块并断言 `ServerSyncer`，`servers_admin.go` 的删除流程断言 `ServerCleaner` 在同一事务内清理模块数据；Master 不再在核心路径里硬编码各模块的推送与清理逻辑。
- 新模块实现 `modules.Module` 后在 `cmd/master/main.go` 注册；是否参与重推/删除取决于其实现的接口。

## 6. Agent：`internal/agent/`

| 文件组 | 职责与边界 |
|---|---|
| `agent.go`、`features.go`、`wsutil.go`、`apply.go` | 连接、重连、能力注册、心跳、串行化 WebSocket 写入和配置应用回执 |
| `cmd/agent/service_windows.go`、`scripts/install-agent-windows.ps1` | Windows 服务运行及安装；Master 内嵌安装脚本和 Windows Agent 下载入口 |
| `windows_ops_*.go`、`service_control.go` | Windows 事件日志快照、SCM 服务查询与控制及防火墙辅助函数；具体可用能力以 Agent 注册结果和端到端接线为准 |
| `collect.go`、`hostip.go`、`network_probe.go` | 主机指标、公网地址与网络质量采集 |
| `command.go`、`exec.go`、`exec_stream.go`、`exec_group_*`、`output_window.go` | 受限并发的命令执行、流式输出、超时与跨平台进程终止 |
| `pty.go`、`pty_unix.go`、`pty_windows.go` | 终端会话与跨平台实现：Unix PTY、Windows ConPTY，以及会话数量和空闲回收 |
| `logs.go` | journal/file 日志读取与 follow 流控制 |
| `fileops.go` | list/read/write/mkdir/rename/delete/stat/hash/chunk/replace/chmod；走 Go 文件 API，不经 shell。Agent 原生单次内容或分块上限为 5 MiB；普通面板文件 API 仍在 Master 侧限制为 2 MiB，较大文件应走 MCP 分块流程 |
| `docker_view.go` | Docker 只读摘要，不返回敏感的环境变量或挂载信息 |
| `firewall.go`、`realm.go`、`frp.go` | 防火墙、Realm、FRP 配置的落盘、校验、重载与回滚 |
| `services.go`、`certs.go` | systemd 服务状态及 TLS 证书有效期探测 |
| `upgrade.go` | Agent 下载、校验、自替换、watchdog 回滚与健康标记 |

平台差异必须放在带 `_unix.go` 或 `_windows.go` 构建约束的文件中；不要在公共路径中散布操作系统分支。

## 7. 协议：`internal/proto/`

- `protocol.go`：`Envelope{v,type,server_id,trace_id,payload}`，消息类型、下行 `Cmd*`、文件操作载荷、指标与能力信息。
- `disk.go`：磁盘选择和伪文件系统过滤规则。
- `public_ip.go`：公网地址与保留地址的判定。

约定：未知消息类型应安全忽略以保持前向兼容；新 Agent 用 `capabilities.v1` 表示完整能力清单，Master 按当前连接的实际能力对命令做门控；未声明该标记的旧 Agent 保持版本兼容逻辑。Windows Event Log 使用 `logs.eventlog.snapshot.v1`，仅支持指定通道的快照，不支持实时跟随。

## 8. 前端：`web/src/`

### 8.1 基础设施

| 位置 | 职责 |
|---|---|
| `main.ts` | Vue 应用、懒加载路由、登录/强制改密守卫；`/servers/:id` 是单机功能壳路由 |
| `App.vue`、`style.css` | 全局布局、导航、主题和基础样式 |
| `api.ts` | Axios 基址、JWT 注入、401 处理、刷新 token、WS ticket、MCP 链接和备份下载 |
| `types.ts` | 前端与后端数据形状的共享 TypeScript 定义 |
| `composables/useServers.ts` | 服务器列表/单机数据共享缓存与轮询生命周期：`inFlight` 合并并发刷新，按 serverID 维护带引用计数的快照缓存与 15s 定时器 |
| `composables/useTheme.ts`、`useTimezone.ts`、`sharedAlerts.ts` | 跨页 UI 状态 |
| `composables/useECharts.ts`、`usePolling.ts` | ECharts 实例复用与 `ResizeObserver` 自适应；通用轮询与页面可见性暂停 |
| `components/ServerPicker.vue`、`ServerRenameDialog.vue` | 共享服务器选择器与重命名弹窗 |
| `data/storeApps.ts` | 应用商店精选应用模板数据（与 `DockerStore.vue` 视图解耦） |
| `utils/` | 格式化、审计文案、请求去重、预取、服务器选择/地址（`serverAddress.ts` 优先 IPv4、回退 IPv6）、保存脚本（`savedScripts.ts`）、终端结果和 Docker 操作辅助函数 |

### 8.2 页面按领域定位

| 领域 | 页面 |
|---|---|
| 总览与服务器 | `Dashboard.vue`、`Servers.vue`、`ServerShell.vue`、`ServerDetail.vue`、`ServerManage.vue` |
| 远程操作 | `Terminal.vue`、`Logs.vue`、`OpsLogs.vue`、`Files.vue` |
| 网络与服务 | `Firewall.vue`、`Realm.vue`、`Frp.vue`、`Network.vue`、`Sites.vue` |
| 容器与流量 | `Containers.vue`、`DockerStore.vue`、`Traffic.vue` |
| 可靠性与审计 | `Alerts.vue`、`StatusMonitor.vue`、`PublicStatus.vue`、`Audit.vue`、`Backups.vue`、`Maintenance.vue` |
| 账户和配置 | `Login.vue`、`Settings.vue` |

可复用 UI 优先放在 `components/`；新页面的 API 调用应复用 `api.ts` 和现有组合式状态，不要重复实现 token、轮询或错误跳转逻辑。

## 9. 数据、构建、部署与测试

### 9.1 数据

- SQLite 默认位于 `data/panel.db`，由 `OpenDB` 以 WAL 模式打开；相关 WAL/SHM 文件同目录维护。
- 核心模型见 `models.go`：用户、服务器、Agent 凭证、指标、流量、审计、备份、设置、告警、分享链接、MCP 链接、网络探测等。
- 文件型运行状态还包括备份、MCP 传输断点和异步作业目录；清理逻辑集中在 `janitor.go` 与各子系统。

### 9.2 本地验证

```bash
make vet          # go vet ./...
make test         # go test ./...
make build        # 编译全部 Go 包和两个入口
make typecheck    # web 的 vue-tsc
make web-build    # 前端构建与压缩
make all          # 后端检查 + 前端 typecheck/build
```

前端额外命令位于 `web/package.json`：`npm test` 为 Node 测试，`npm run test:e2e` 为浏览器回归。CI（`.github/workflows/ci.yml`）还执行 `go test -race`、`govulncheck`、前端构建及 e2e 覆盖开关。

### 9.3 发布入口

- `Dockerfile.master`：Go 与前端双构建阶段，运行时使用非 root `panel` 用户并提供 `/readyz` healthcheck。
- `Dockerfile.agent`：构建独立 Agent 镜像。
- `docker-compose.yml`：单 Master 服务、持久化 `./data`、重启策略和日志轮转。
- `deploy/`：发行包场景的安装脚本；`internal/master/scripts/`：通过 Master 嵌入并下发的自托管脚本。

## 10. 改动检查清单

### 新 API 或页面

1. 在 `server.go` 注册路由并选择正确的认证、审计和限流边界。
2. 将业务逻辑放到对应领域文件；持久化模型或迁移改动同步进入 `models.go` 或 `store.go`。
3. 前端更新 `types.ts`、`api.ts`（如有共用请求）和所属页面；为路由加守卫时核对公开状态页例外。
4. 增加后端测试及前端适用的 Node/e2e 覆盖。

### 新 Agent 能力

1. 在 `proto` 定义命令、载荷、回执和能力版本。
2. 完整接入 Master 发送、Agent 分发、Master 收集回执与错误映射。
3. 从安全和资源边界开始设计：路径、参数、输出量、并发、超时、取消和审计。
4. 更新前端的能力门控与降级路径；在旧 Agent 在线的场景验证错误提示。

### MCP 工具或传输变更

1. 检查链接 scope、会话令牌、审计字段和 `MCPPublicBase` 反代情形。
2. 复用 `runMCPCommand`、Job 和 Transfer 原语，避免另起未回收的执行或临时文件通道。
3. 扩展 `mcp_protocol_test.go`，至少覆盖正常、拒绝和断线或重试路径。

## 11. 与旧索引相比的重点更新

- 本次按 `aa27a58` 更新到已发布的 `Master 0.9.0` / `Agent 0.8.6`（协议 1）：MCP 从单文件拆分为链接/作用域、传输中间件、工具分发表与多个作业/部署/传输/项目文件，14 个工具由 `mcpToolHandlers` 统一派发。
- 业务模块通过 `ServerSyncer`/`ServerCleaner` 生命周期接口解耦 `sync.go` 与 `servers_admin.go`；`traffic.go` 支持重启后的分页批量回填。
- 前端新增 ECharts/轮询组合式函数、服务器选择/重命名组件、应用商店模板数据与地址/脚本工具；`useServers.ts` 以 `inFlight` 合并并发请求并按 serverID 引用计数缓存。
- 索引仍以源码和测试为准；协议流式执行、5 MiB Agent 文件上限及 CI 的 Race / `govulncheck` / e2e 覆盖均已进入当前基线。
