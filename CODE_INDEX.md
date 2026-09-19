# CODE_INDEX — 服务器管理面板代码索引

> 自动梳理于 2026-09-19，基于工作区全部源码逐文件阅读。
> 用途：新人上手 / AI 辅助开发时的地图。修改代码后请同步更新。

## 1. 项目概览

多服务器统一管理面板，Master + Agent 双单二进制架构，Go + Vue3。

```
浏览器 (Vue3 + Element Plus 按需 + echarts + xterm.js)
  │ HTTPS/WSS  /api/v1 (JWT Bearer) + /api/v1/ws/terminal/:serverID
Master (gin + gorm/sqlite(WAL) + Hub 内存态)   ← internal/master + cmd/master
  │ WSS /ws/agent（AgentToken sha256，Header 或 query）
Agent (gopsutil + creack/pty + ufw/firewalld/nft + realm + frpc + docker) ← internal/agent
```

- 规模：Go 72 文件约 9.3k 行（含测试），前端 20 视图 + 组件/组合式函数约 2.7k 行。
- 数据：单 SQLite 文件 `data/panel.db`，备份目录 `data/backups/`。
- 扩展点：新功能 = `internal/modules` 新包 + `cmd/master/main.go` 一行 Register；
  新 Agent 能力 = `internal/proto` 加 Cmd 常量 + `internal/agent` 新文件 + readLoop 一 case。

## 2. 目录地图

```
cmd/master/          main.go 入口装配、certload.go TLS 证书热重载
cmd/agent/           main.go 入口（token 支持 env/file，--upgrade-watchdog 模式）
internal/proto/      协议层：Envelope/消息常量/指标结构、disk.go 磁盘口径、public_ip.go 公网 IP 判定
internal/master/     控制面（见 §3）
internal/agent/      受控端（见 §4）
internal/modules/    可插拔业务模块：firewall / realm / frp / watchlist（服务+证书监控清单）+ module.go 注册接口
web/                 Vue3 前端（见 §5）
deploy/              GitHub 版安装脚本（对应 release 下载）
internal/master/scripts/  自托管版安装脚本（go:embed，Master /install-*.sh 下发）
```

## 3. Master（internal/master）

### 3.1 文件职责

| 文件 | 职责 |
|---|---|
| server.go | App 装配、gin 路由、metrics 异步落库队列（单 worker）、JWT 中间件、审计中间件、CORS/PublicBase/可信反代 |
| hub.go | 在线 Agent 注册表、下行发送、终端 fanout（termSubs）、live 指标内存快照 |
| rendezvous.go | exec/下发回执槽（pending map + TTL 回收 + 节流） |
| agent_ws.go | Agent 长连接（token 认证、register/heartbeat/metrics 处理）、浏览器终端 WS 中继 |
| handlers.go | 登录、服务器 CRUD、指标查询（降采样 360 点）、审计分页 |
| servers_admin.go | 删除服务器（事务清 7 张表 + 踢连接）、publicBase 防投毒 |
| auth.go | bcrypt、JWT 签发/校验、安装 token 生成与常量时间比对 |
| mfa.go | TOTP（RFC6238，±1 步容差 + DB CAS 防重放）、恢复码（sha256 存储） |
| tokens.go | AgentToken 列表/吊销（踢连接）/轮换（事务 + 不断连） |
| ratelimit.go | 滑动窗口限流：登录按 IP/账号、API 全局按 IP |
| settings.go | 全局阈值、frps token 脱敏回显、改密（token_version 轮换）、Webhook SSRF 校验 |
| ops_settings.go | 维护模块：自动备份、异地推送（rclone copy 到远端/第二块盘，字符集白名单 + rclone 前置检查 + 推送状态回显）、Webhook/Telegram 通知、证书/磁盘巡检 |
| backups.go | VACUUM INTO 快照（全局互斥）、下载、删除、恢复（暂存 + 校验 + 启动前原子替换） |
| janitor.go | 10 分钟巡检：指标/审计保留期清理、卡死 online 修复、离线告警 |
| traffic.go | 月度流量报表：checkpoint 增量 + big.Int 十进制累加（防溢出）、覆盖率统计 |
| alerts.go | 阈值告警：去抖（连续 N 次超限才 fire/恢复，alertStreaks 计数已持久化至 alert_streaks 表，30s 落库/启动恢复）、维护静默窗口（MuteUntil）、站点证书到期告警、服务停止告警（AlertEvent.Sub=服务名，同名多实例独立去重）、webhook/Telegram 推送 |
| exec_api.go | exec 下发（confirm 门 + 8000 字限 + 审计记 hash）、日志快捷通道（白名单拼脚本，旧 Agent 回退通道保留） |
| agent_admin.go | Agent 重启/升级（对 release 二进制算 sha256 随命令下发） |
| scripts_serve.go | /install-*.sh 模板渲染、/dl/:name 白名单下载 |
| docker_view_api.go | 容器只读快照（rendezvous 20s 等待） |
| fileops_api.go | 文件管理 API（0.5.0+）：list/read/write/mkdir/rename/delete，经 CmdFileOp + trace 回传；Agent 侧纯 os 调用无 shell、写走临时文件原子替换、单文件 2MB 上限；旧 Agent 400 提示升级 |
| terminal_audit.go | 终端会话开/关审计 |
| store.go | SQLite DSN（WAL + busy_timeout + NORMAL）、遗留 rules 表迁移 |
| models.go | User/Server/AgentToken/ServerMetric/AuditLog/Backup/Settings/AlertEvent |
| config.go | 全部可调参数（限流/队列/保留期/回执槽） |
| errors.go | 包级哨兵错误 |
| backup_replace_*.go | Windows/Unix 原子替换差异 |

### 3.2 API 路由表（均 JWT，除标注）

| 方法 路径 | 说明 |
|---|---|
| GET /healthz · /readyz | 存活 / 深度健康（DB + 队列丢弃计数） |
| GET /api/v1/version | master/agent/protocol/build 四版本 |
| GET /install-agent.sh · /install-master.sh | 一键安装脚本（{{BASE}} 预填） |
| GET /dl/:name | 白名单二进制/脚本下载（downloads/ 或 release/） |
| POST /api/v1/login | 登录（限流 IP+账号，MFA 可选） |
| GET /me · POST /password | 账户信息 / 改密 |
| GET·PUT /settings | 阈值/frps/webhook 设置 |
| GET·POST /alerts · POST /alerts/:id/ack | 告警列表/确认 |
| GET·POST /servers · GET·PATCH·DELETE /servers/:id | 服务器 CRUD（删除需 confirm） |
| POST /servers/:id/restart · /upgrade | Agent 重启/升级（sha256） |
| GET /servers/:id/metrics?range= | 历史指标（1h/6h/24h/7d 降采样） |
| POST /servers/:id/token-reset | 旧轮换入口（委托 tokens.rotate） |
| GET /servers/:id/tokens · POST …/tokens/rotate · /tokens/:tid/revoke | Agent 凭证管理 |
| GET /servers/:id/traffic?month= | 月度流量报表 |
| GET /servers/:id/docker | 容器只读快照 |
| POST /servers/:id/exec · GET /servers/:id/exec/:trace | 任意脚本下发（confirm）/回执轮询 |
| POST /servers/:id/logs | 日志快捷拉取（service/path 白名单） |
| GET /audit-logs | 审计分页 |
| GET·POST /backups · GET /backups/:id/download · DELETE · POST /backups/:id/restore | 备份管理 |
| GET /maintenance · PUT /maintenance · GET /maintenance/notifications | 维护/通知配置 |
| GET /api/v1/mfa/status · POST /mfa/setup·enable·disable·recovery-codes | MFA 全流程 |
| GET /ws/agent（无 JWT，token 认证） | Agent 长连接 |
| GET /api/v1/ws/terminal/:serverID（JWT query） | 浏览器终端 WS |
| GET /api/v1/ws/logs/:serverID（JWT query） | 浏览器实时日志 WS（0.3.0+ Agent 流式中继） |
| 模块路由 | /servers/:id/firewall/*、/servers/:id/realm/*、/frp/*、GET·PUT /servers/:id/watchlist（服务+证书清单，PUT 即下发） |

### 3.3 WS 协议（internal/proto）

- 帧格式 `Envelope{v, type, server_id, trace_id, payload}`，未知 type 忽略（前向兼容）。
- Agent→Master：register / heartbeat / metrics / exec_result / log_chunk / terminal / apply_result / docker_view_result。
- Master→Agent：exec / terminal / apply_firewall / apply_realm / apply_frp / fetch_logs / restart_agent / upgrade_agent / docker_view / apply_services / apply_certs / file_op。
- 流式日志（0.3.0）：CmdFetchLogs 携带 FetchLogsPayload{session, op:start/stop, source:journal/file, service, path, lines, follow}；
  Agent 以 MsgLogChunk{LogChunkPayload{session, data, done, err}} 回传，Master 按 session fanout 到浏览器。
- 能力协商：capabilities.log_stream ≥ 0.3.0、files ≥ 0.5.0；旧 Agent 前端自动回退 POST /servers/:id/logs 一次性拉取。
- 下发回执：SendTrace 注册 pending 槽（上限 1024，满 429）→ 轮询 Wait(3s) → 10min TTL 后台回收。

## 4. Agent（internal/agent）

| 文件 | 职责 | 关键点 |
|---|---|---|
| agent.go | 主循环：dial → register → tick 采集/heartbeat/ping | 重连退避 3s→1min；写超时 10s |
| collect.go | gopsutil 采集：CPU/内存/磁盘/网速（计数器回绕保护）/Top10 进程/服务状态 | cpu.Percent(0) 不阻塞 |
| exec.go | 任意脚本执行：4 并发信号量、256KB 输出限长、30s 超时、进程组击杀 | Windows cmd /C，Unix bash -c |
| pty.go | 终端会话：上限 8、空闲 15min 回收、shell 白名单、session 格式校验 | creack/pty |
| firewall.go | ufw/firewalld/nft 三后端自适应全量应用，命令 30s 超时 | 见优化项 P0-1 |
| realm.go | TOML 落盘 → realm check → restart，失败回滚 .bak | |
| frp.go | frpc.toml 落盘 → frpc verify → restart，失败恢复 .bak | |
| docker_view.go | docker ps/inspect/stats 只读快照：ID 校验、输出限长、15s 总超时、TryLock 防并发 | 不回传 env/mounts |
| upgrade.go | 事务化自升级：sha256 + ELF 校验、磁盘锁、systemd rollback timer 看门狗、健康标记 | 仅 Linux+root+https |
| fileops.go | 文件管理执行：list/read/write/mkdir/rename/delete，绝对路径 Clean 校验、原子写、2MB 限长、删除仅限文件/空目录 | 0.5.0 |
| services.go | systemctl is-active 批量探测：清单由 Master 下发（CmdApplyServices），空则用内置默认，60s 缓存 | 0.4.0 |
| certs.go | 站点证书到期探测：TLS 拨号读 NotAfter（域名或 域名:端口），5s/域、60s 批次封顶、5min 缓存；清单经 CmdApplyCerts 下发 | 0.4.0 |
| logs.go | 流式日志采集：journal（-u 单元白名单）/ file（/var/log 白名单+Lstat 防符号链接）、follow（journalctl -f / tail -F，stdbuf 行缓冲）、并发 4、follow 10min/50MB、backlog 2MB 上限 | proto 0.3.0 |
| hostip.go | 公网网卡地址采集（私网/保留段过滤） | |
| wsutil.go | 单连接写串行化锁 | |
| apply.go | apply_result 回执封装 | |
| fw_error.go / exec_group_*.go | 哨兵错误 / 进程组差异 | |

## 5. 前端（web/src）

- **main.ts**：19 条路由全部懒加载；`/servers/:id` 为壳路由（ServerShell）内嵌详情/终端/防火墙/转发/日志/管理子页；beforeEach 检查 token 与 must_change。
- **api.ts**：axios 实例 + Bearer 拦截器；401 统一踢回登录；终端 WS URL（token 走 query，仅 WS 允许）；备份走 blob 鉴权下载。
- **composables/**：useServers（模块级共享缓存 + 15s 轮询 + 页面隐藏暂停 + 引用计数启停）、useTheme。
- **components/**：PageHead / StatusBanner / Meter / ApplyHint / TokenManager / **LogViewer**（日志查看器：流式 WS + 旧版回退、级别高亮/过滤、关键词高亮、实时跟随、下载，单机日志 tab 与全局日志中心共用）。
- **views/**（20 个）：Dashboard（异常驱动总览 + 集群均值图）、Servers/ServerDetail/ServerManage、Terminal（xterm，每标签唯一 session）、Firewall/Realm/Frp/Network（转发总览）、Containers、Traffic（流量报表）、**Logs（单机日志，LogViewer 薄封装）/ OpsLogs（日志中心，跨机选择 + LogViewer）**、Alerts、Audit、Backups、Maintenance、Settings、Login。
- **构建**：Element Plus 按需（unplugin）、manualChunks 分 vue/echarts/xterm 三包、es2020 target。

## 6. 测试覆盖现状

已有：master 的 handlers/mfa/tokens/traffic/ops_settings/security/logs_capability/offsite/alerts_debounce/**fileops**；agent 的 upgrade/docker_view/collect/realm_error/main/logs；modules 的 firewall/frp/realm（含 sync）/**watchlist**。

缺口：hub.go / agent_ws.go / rendezvous.go（并发核心）、exec_api.go、backups.go 恢复流程、janitor.go、alerts.go、agent 侧 firewall.go/frp.go/pty.go/exec.go、前端无任何单测。

## 7. 构建与部署

- `Makefile`：vet/test/build/typecheck/web-build；ldflags 注入版本 + `-s -w`。
- CI（.github/workflows/ci.yml）：go vet + test、npm typecheck + build。缺 lint/race/vulncheck/覆盖率。
- Docker：master 多阶段（Go 构建 + 前端构建 + debian-slim 非 root + healthcheck + 日志轮转）；agent 两阶段但无版本注入。
- docker-compose：master 单服务，restart + healthcheck + env 注入。
- 安装脚本：deploy/（GitHub release 版）与 internal/master/scripts/（自托管版）两套并存。
