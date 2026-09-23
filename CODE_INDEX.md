# CODE_INDEX — 服务器管理面板代码索引

> 自动梳理于 2026-09-23，基于工作区全部源码逐文件阅读（覆盖未提交变更）。
> 用途：新人上手 / AI 辅助开发时的地图。修改代码后请同步更新。

## 1. 项目概览

多服务器统一管理面板，Master + Agent 双单二进制架构，Go + Vue3。

```
浏览器 (Vue3 + Element Plus 按需 + echarts + xterm.js)
  │ HTTPS/WSS  /api/v1 (JWT Bearer) + /api/v1/ws/terminal/:serverID + /api/v1/ws/logs/:serverID
Master (gin + gorm/sqlite(WAL) + Hub 内存态)   ← internal/master + cmd/master
  │ WSS /ws/agent（AgentToken sha256，Header 或 query）
Agent (gopsutil + creack/pty + ufw/firewalld/nft + realm + frpc + docker) ← internal/agent
```

- 规模：Go 84 文件约 10.5k 行（含测试），前端 `web/src` 37 文件约 3.6k 行（views 21 + components 6）。
- 数据：单 SQLite 文件 `data/panel.db`，备份目录 `data/backups/`。
- 扩展点：新功能 = `internal/modules` 新包 + `cmd/master/main.go` 一行 Register；
  新 Agent 能力 = `internal/proto` 加 Cmd 常量 + `internal/agent` 新文件 + readLoop 一 case。
- 版本演进（相对 09-19 旧索引）：v0.3.0 流式日志/异地备份/运维加固 → v0.4.0 告警去抖+静默+服务/证书 watchlist →
  v0.5.0 文件管理+streak 持久化 → v0.5.1 服务停止告警+streak 清理 → 自定义命名/inline 改名 + PATCH 部分更新修复（未提交）。

## 2. 目录地图

```
cmd/master/          main.go 入口装配、certload.go TLS 证书热重载
cmd/agent/           main.go 入口（token 支持 env/file，--upgrade-watchdog 模式）+ main_test.go
internal/proto/      协议层：protocol.go Envelope/消息常量/指标结构、disk.go 磁盘口径、public_ip.go 公网 IP 判定
internal/master/     控制面（见 §3，共 40 个 .go + 2 个 .sh）
internal/agent/      受控端（见 §4，共 24 个 .go）
internal/modules/    可插拔业务模块：firewall / realm / frp / watchlist（服务+证书监控清单）+ module.go 注册接口
web/                 Vue3 前端（见 §5，src 下 37 文件）
deploy/              GitHub 版安装脚本（对应 release 下载）
internal/master/scripts/  自托管版安装脚本（go:embed，Master /install-*.sh 下发）
```

## 3. Master（internal/master，共 40 .go）

### 3.1 文件职责

| 文件 | 职责 |
|---|---|
| server.go | App 装配、gin 路由总表、metrics 异步落库队列（单 worker）、JWT 中间件（滑动续期半衰期换新头）、审计中间件、CORS/PublicBase/可信反代 |
| hub.go | 在线 Agent 注册表、下行发送、终端 fanout（termSubs）+ 日志 fanout、live 指标内存快照 |
| rendezvous.go | exec/下发回执槽（pending map + 结果保留复用 + TTL 回收 + 节流，满 1024 报 429） |
| agent_ws.go | Agent 长连接（token 认证、register/heartbeat/metrics 处理）、浏览器终端/日志 WS 中继 |
| handlers.go | 登录（含验证码门 + 定时对齐）、服务器 CRUD、指标查询（降采样 360 点）、审计分页 |
| captcha.go | SVG 验证码签发/一次焚毁 + 登录失败计数（3 次后强制） |
| servers_admin.go | 删除服务器（显式 confirm + 事务清 11 类关联 + 内存去抖清理 + 踢连接）；PATCH 已搬至 handlers.go |
| sync.go | Agent 重连重推：firewall/realm/frp/watchlist 全量下发，解 offline 误告警（旧索引漏记） |
| auth.go | bcrypt、JWT 签发/校验、安装 token 生成与常量时间比对 |
| mfa.go | TOTP（RFC6238，±1 步容差 + DB CAS 防重放）、恢复码（sha256 存储，一次性） |
| tokens.go | AgentToken 列表（不返 hash）/吊销（踢连接）/轮换（事务 + 不断连） |
| ratelimit.go | 滑动窗口限流：登录按 IP/账号（包级 `loginIPBucket`）、API 全局按 IP |
| settings.go | 全局阈值、显示时区（默认上海，非法回退）、邮件通知（SMTP+登录提醒）、frps token 脱敏回显、改密（token_version 轮换）、Webhook SSRF 校验 |
| ops_settings.go | 维护模块：自动备份、异地推送（rclone copy，白名单 + 前置检查 + 状态回显）、Webhook/Telegram 通知、证书/磁盘巡检 |
| backups.go | VACUUM INTO 快照（全局互斥）、下载、删除、恢复（暂存 + 校验 + 启动前原子替换） |
| backup_replace_unix.go | Unix 原子替换（os.Rename） |
| backup_replace_windows.go | Windows 原子替换（MoveFileEx 覆盖写透） |
| janitor.go | 10 分钟巡检：指标/审计保留期清理、卡死 online 修复、离线告警、streak 兜底清理 |
| traffic.go | 月度流量报表：checkpoint 增量 + big.Int 十进制累加（防溢出）、覆盖率统计；模型 TrafficDay/Checkpoint；小时维度 QueryHourly（原始采样，跨小时归结束小时，保留期内 1-168h） |
| alerts.go | 阈值告警：去抖（连续 N 次超限才 fire/恢复，计数持久化至 alert_streaks 表，30s 落库/启动恢复）、维护静默窗口（MuteUntil）、站点证书到期告警、服务停止告警（Sub=服务名独立去重）、webhook/Telegram 推送 |
| exec_api.go | exec 下发（confirm 门 + 8000 字限 + 审计记 hash）、日志快捷通道（白名单拼脚本，旧 Agent 回退保留） |
| agent_admin.go | Agent 重启/升级（按 arch 选包，sha256 随命令下发） |
| scripts_serve.go | /install-*.sh 模板渲染、/dl/:name 白名单下载 |
| docker_view_api.go | 容器只读快照代理（rendezvous 20s 等待，无用户输入进命令路径） |
| fileops_api.go | 文件管理 API（0.5.0+）：list/read/write/mkdir/rename/delete，经 CmdFileOp + trace 回传；版本门控，旧 Agent 400 提示升级 |
| terminal_audit.go | 终端会话开/关审计 |
| store.go | SQLite DSN（WAL + busy_timeout + NORMAL）、遗留 rules 表迁移、AllModels 注册 |
| models.go | User/Server/AgentToken/ServerMetric/TrafficDay/TrafficCheckpoint/AuditLog/Backup/Settings/AlertEvent/AlertStreak |
| config.go | 全部可调参数（监听/保留期/回执槽/限流/队列） |
| errors.go | 包级哨兵错误（agent offline、webhook 非公网拦截） |
| scripts/install-agent.sh | Agent 一键脚本：arch 识别、hash 校验、systemd 落盘 |
| scripts/install-master.sh | Master 一键脚本：下载解包、生成 JWT_SECRET、注册服务 |

### 3.2 关键逻辑（2026-09-22/23 现状，与旧索引差异处）

- `PATCH /servers/:id`（`handlers.go:handlePatchServer`，e9d3671）：`map[string]any` 按 key 是否存在决定更新，
  只发 `{name}` 不覆盖 group/note；`name` trim 非空校验、`group→group_name` 映射、`note` 直写；空更新集 400 `nothing to update`；
  返回 `Updates + First + fillLive`。路由仍在 `server.go` authed.PATCH。
- `DELETE /servers/:id?confirm=true`（`servers_admin.go`，未提交扩增）：事务级联删 11 类——
  AgentToken / ServerMetric / TrafficDay / TrafficCheckpoint / firewall.Rule / realm.Rule /
  realm.ManagedServer / frp.Proxy / watchlist.Item / AlertEvent / AlertStreak（`key = id OR LIKE id|%`）+ Server 行；
  内存 `alertStreaks` 同步清 `id` 与 `id|*` 前缀（janitor 每 10min 兜底）；`Hub.DropLive` + 踢在线连接防幽灵上报；审计日志保留。
- `testApp`（`handlers_test.go`，未提交）：每用例重置包级 `loginIPBucket = newBucket(1000, time.Minute)` 防 429 串扰；
  注册新增 `watchlist.New(db)`。

### 3.3 API 路由表（均 JWT，除标注）

| 方法 路径 | 说明 |
|---|---|
| GET /healthz · /readyz | 存活 / 深度健康（DB + 队列丢弃计数） |
| GET /api/v1/version | master/agent/protocol/build 四版本 |
| GET /install-agent.sh · /install-master.sh | 一键安装脚本（{{BASE}} 预填） |
| GET /dl/:name | 白名单二进制/脚本下载（downloads/ 或 release/） |
| POST /api/v1/login | 登录（限流 IP+账号，失败 3 次后要验证码，MFA 可选） |
| GET /api/v1/captcha | 验证码 SVG（公开接口，自带限流） |
| GET /me · POST /password | 账户信息 / 改密 |
| GET·PUT /settings | 阈值/frps/webhook 设置 |
| GET·POST /alerts · POST /alerts/:id/ack | 告警列表/确认 |
| GET·POST /servers · GET·PATCH·DELETE /servers/:id | 服务器 CRUD（POST 支持自定义 name；PATCH 部分更新；DELETE 需 confirm=true） |
| POST /servers/:id/restart · /upgrade | Agent 重启/升级（sha256） |
| GET /servers/:id/metrics?range= | 历史指标（1h/6h/24h/7d 降采样） |
| POST /servers/:id/token-reset | 旧轮换入口（委托 tokens.rotate） |
| GET /servers/:id/tokens · POST …/tokens/rotate · /tokens/:tid/revoke | Agent 凭证管理 |
| GET /servers/:id/traffic?month= /report | 月度流量报表 |
| GET /servers/:id/traffic/hourly?hours= | 小时流量（1-168，原始采样，保留期内） |
| GET /traffic/summary | 全机今日+累计流量汇总（总览卡片一次拉全） |
| GET /servers/:id/docker · POST …/containers/refresh | 容器只读快照 |
| POST /servers/:id/exec · GET /servers/:id/exec/:trace | 任意脚本下发（confirm）/回执轮询 |
| POST /servers/:id/logs | 日志快捷拉取（service/path 白名单，旧 Agent 回退通道） |
| POST /servers/:id/fileops（实际见 fileops_api.go） | 文件六操作代理（0.5.0+，旧 Agent 400） |
| GET /audit-logs | 审计分页 |
| GET·POST /backups · GET /backups/:id/download · DELETE · POST /backups/:id/restore | 备份管理 |
| GET /maintenance · PUT /maintenance · GET /maintenance/notifications | 维护/通知配置 |
| GET /api/v1/mfa/status · POST /mfa/setup·enable·disable·recovery-codes | MFA 全流程 |
| GET /ws/agent（无 JWT，token 认证） | Agent 长连接 |
| GET /api/v1/ws/terminal/:serverID（一次性 ticket query） | 浏览器终端 WS |
| GET /api/v1/ws/logs/:serverID（一次性 ticket query） | 浏览器实时日志 WS（0.3.0+ Agent 流式中继） |
| POST /api/v1/ws/ticket（JWT） | 签发浏览器 WS 一次性 ticket（60 秒单次，绑定机器+用途） |
| 模块路由 | /servers/:id/firewall/*、/servers/:id/realm/*、/frp/*、GET·PUT /servers/:id/watchlist（服务+证书清单，PUT 即下发；证书支持 domain:port） |

### 3.4 WS 协议（internal/proto 5 文件：protocol.go/disk.go/public_ip.go + 2 测试）

- 帧格式 `Envelope{v, type, server_id, trace_id, payload}`，未知 type 忽略（前向兼容）。
- Agent→Master：register / heartbeat / metrics / exec_result / log_chunk / terminal / apply_result / docker_view_result / file_op_result。
- Master→Agent：exec / terminal / apply_firewall / apply_realm / apply_frp / fetch_logs / restart_agent / upgrade_agent / docker_view / apply_services / apply_certs / file_op。
- 流式日志（0.3.0）：CmdFetchLogs 携带 FetchLogsPayload{session, op:start/stop, source:journal/file, service, path, lines, follow}；
  Agent 以 MsgLogChunk{LogChunkPayload{session, data, done, err}} 回传，Master 按 session fanout 到浏览器。
- 能力协商：capabilities.log_stream ≥ 0.3.0、files ≥ 0.5.0；旧 Agent 前端自动回退 POST /servers/:id/logs 一次性拉取。
- 下发回执：SendTrace 注册 pending 槽（上限 1024，满 429，结果保留复用）→ 轮询 Wait(3s) → 10min TTL 后台回收。
- disk.go：过滤 snap/overlay 等伪 FS，根优先或取最大使用率；public_ip.go：过滤私网/保留段，NAT 优先对端地址。

## 4. Agent（internal/agent，24 文件：19 实现 + 5 测试）

| 文件 | 职责 | 关键点 |
|---|---|---|
| agent.go | 主循环：dial → register → tick 采集/heartbeat/ping | 重连退避 3s→1min；写超时 10s |
| collect.go | gopsutil 采集：CPU/内存/磁盘/网速（计数器回绕保护）/Top10 进程/服务状态 | cpu.Percent(0) 不阻塞 |
| exec.go | 任意脚本执行：4 并发信号量、256KB 输出限长、30s 超时、进程组击杀 | Windows cmd /C，Unix bash -c |
| exec_group_unix.go / exec_group_windows.go | 进程组差异：Unix Setpgid+kill 负 PID；Windows 空实现直接 Kill | |
| pty.go | 终端会话：上限 8、空闲 15min 回收、shell 白名单、session 格式校验 | creack/pty |
| firewall.go | ufw/firewalld/nft 三后端自适应全量应用，命令 30s 超时 | 幂等 |
| realm.go | TOML 落盘 → realm check → restart，失败回滚 .bak | |
| frp.go | frpc.toml 落盘 → frpc verify → restart，失败恢复 .bak | |
| docker_view.go | docker ps/inspect/stats 只读快照：ID 校验、输出限长、15s 总超时、TryLock 防并发 | 不回传 env/mounts |
| upgrade.go | 事务化自升级：sha256 + ELF 校验、磁盘锁、systemd rollback timer 看门狗、健康标记 | 仅 Linux+root+https |
| fileops.go | 文件管理执行：list/read/write/mkdir/rename/delete，绝对路径 Clean 校验、原子写、2MB 限长、删除仅限文件/空目录 | 0.5.0 |
| services.go | systemctl is-active 批量探测：清单由 Master 下发（CmdApplyServices），空则用内置默认，60s 缓存 | 0.4.0 |
| certs.go | 站点证书到期探测：TLS 拨号读 NotAfter（域名或 域名:端口），5s/域、60s 批次封顶、5min 缓存；清单经 CmdApplyCerts 下发 | 0.4.0 |
| logs.go | 流式日志采集：journal（-u 单元白名单）/ file（/var/log 白名单+Lstat 防符号链接）、follow（journalctl -f / tail -F，stdbuf 行缓冲）、并发 4、follow 10min/50MB、backlog 2MB 上限 | proto 0.3.0 |
| hostip.go | 公网网卡地址采集（私网/保留段过滤） | |
| wsutil.go | 单连接写串行化锁（mutex + 10s 超时） | |
| apply.go | apply_result 回执封装 | |
| fw_error.go | 哨兵错误：无可用防火墙后端 | |
| 测试 5 个 | collect/docker_view/logs/upgrade/realm_error：采样截断、mock 三命令、follow 参数、升级回滚、cause 透传 | |

## 5. 前端（web/src，37 文件约 3.6k 行）

- **main.ts**：17 条顶层路由记录（16 业务 + 1 兜底 `/:pathMatch(.*)* → /`），其中 `/servers/:id` 含 **7 个 children**，合计 24 条；
  `/servers/:id` 为壳路由（ServerShell）内嵌详情/终端/防火墙/转发/日志/文件/管理子页；beforeEach 检查 token 与 must_change；全懒加载。
- **api.ts**（61 行）：axios 实例 + Bearer 拦截器；401 统一踢回登录（`sessionStorage.auth_expired=1`）；终端/日志 WS URL（token 走 query，仅 WS 允许）；备份走 blob 鉴权下载；重导出 types + format 工具。
- **types.ts**（62 行）：后端对齐的共享类型中心（Server/LiveMetrics/AlertItem/SettingsState…）。
- **composables/**：useServers（84 行，模块级共享缓存 + 15s 轮询 + 页面隐藏暂停 + 引用计数启停；另 `useServer(id)` 单机 15s 刷新）/ useTheme（明暗切换 + localStorage）/ useTimezone（全局显示时区：App 启动同步后端，设置页保存即时生效）。
- **utils/format.ts**：字节/时间/错误文案；fmtTime/fmtAxis 按所选时区换算（默认上海，非法回退）。
- **utils/audit.ts**：审计中英文映射（未收录原样返回方便调试）/ **utils/installScripts.ts**：Docker/realm 一键安装脚本（exec 后台化 + 轮询 + 日志尾）。
- **components/**（6）：PageHead / StatusBanner / Meter / ApplyHint（被动 load，不再自轮询）/ TokenManager（凭证列表+轮换/吊销+一次性安装命令）/ **LogViewer**（328 行最大组件：WS 流式 + 旧版回退、级别过滤/关键词高亮/跟随/下载，上限 5000 渲染/20000 缓存）。
- **views/**（21 个，旧索引 20 个 + 新增 Files.vue，另补录 ServerShell.vue）：
  Dashboard（每机摘要卡 1Panel 风格 + 异常队列，无集群图零额外请求；卡片改名/备注/今日累计流量，备注与名称独立）/ Servers（列表：搜索过滤 + 自定义命名 + 行内改名 + 行内删除）/ ServerShell（单机壳：切机下拉 + 7 tab + keep-alive，`ServerTerminal` max=6）/
  ServerDetail（KPI+历史曲线+磁盘/进程/服务）/ ServerManage（资料表单 name/group/note + Agent 重启/升级 + 监控清单 + TokenManager + 删除危险区）/
  Terminal（xterm，每标签唯一 session，断线任意键重连；右侧常用命令面板一键运行+备注，localStorage；运行断线自动重连再下发）/ Firewall（规则增删开关，22 端口危险确认）/ Realm（转发规则下发 + 一键安装 realm）/
  Logs（单机日志，LogViewer 薄封装 22 行）/ OpsLogs（日志中心，跨机选机 + LogViewer 34 行）/ Files（220 行：面包屑+常用路径，需 capabilities.files，单文件 2MB 上限）/
  Frp（全局映射页，name 可空后端生成 p-\<port\>）/ Network（转发总览：跨机计数汇总 + 直接新增转发到指定机器）/ Containers（只读快照 + Docker 一键安装/启动）/
  Traffic（天/小时维度切换 + 柱状图，小时仅保留期内）/ Alerts（服务一键修复 + 忽略语义 + 状态中文）/ Audit（中文映射 + 未收录原样 + 展开看原始记录）/ Backups（快照新建/下载/恢复/删除）/
  Maintenance（自动快照+异地 rclone+通知+自监控）/ Settings（改密+2FA+通知+主题+frps+显示时区+邮件通知）/ Sites（我的服务网址导航，localStorage）/ Login（按需 OTP 框 + 失败验证码）。
- **Servers.vue 现状**（未提交，193 行）：添加对话框 `form{name(空则 server-MMDD-HHmm，maxlength 60), group}` → POST /servers → 一键接入命令对话框；
  行内改名（名称 span 点击 + ✎ 按钮，`@click.stop` 防跳详情，PATCH `{name}`）；新增“操作”列删除按钮（ElMessageBox 二次确认 → `DELETE ?confirm=true` → reload）。
- **构建**：Element Plus 按需（unplugin-auto-import/components + ElementPlusResolver）；manualChunks 分 vue/echarts/xterm 三包；
  es2020 target；vite proxy /api→MASTER（默认 127.0.0.1:18081）。

## 6. 测试覆盖现状

已有：master 的 handlers（集成脚手架+CRUD+PATCH+去抖）/servers_admin（删除级联 11 类+内存+连接）/mfa/tokens/traffic（月报+小时桶）/settings（时区默认与校验）/ops_settings/security/logs_capability/offsite/service_alert/alerts_debounce；
agent 的 upgrade/docker_view/collect/logs/realm_error/main（watchdog fail-closed）；
modules 的 firewall/frp/realm（含 sync）/watchlist。

缺口：hub.go / agent_ws.go / rendezvous.go（并发核心）、exec_api.go、backups.go 恢复流程、janitor.go、alerts.go 主引擎、agent 侧 firewall.go/frp.go/pty.go/exec.go、前端无任何单测。

## 7. 构建与部署

- `Makefile`：vet/test/build/typecheck/web-build；ldflags 注入版本 + `-s -w`。
- CI（.github/workflows/ci.yml）：go vet + test、npm typecheck + build。缺 lint/race/vulncheck/覆盖率。
- Docker：master 多阶段（Go 构建 + 前端构建 + debian-slim 非 root + healthcheck + 日志轮转）；agent 两阶段但无版本注入。
- docker-compose：master 单服务，restart + healthcheck + env 注入。
- 安装脚本：deploy/（GitHub release 版）与 internal/master/scripts/（自托管版）两套并存。
