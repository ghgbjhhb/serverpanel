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

在面板创建服务器或轮换 Agent 令牌时，选择 Windows 安装命令，并在目标 Windows 主机的管理员 PowerShell 中执行。Windows Agent 的功能以节点注册时报告的能力为准，Linux 专用的功能不会自动在 Windows 上启用。Windows 服务状态可查询，已接入的服务启动、停止和重启请求须在面板确认；事件日志提供 Application、System、Security 通道的 XML 快照，不支持实时跟随。Windows 防火墙管理、Agent 自动升级和回滚尚未接入。MCP 已支持 Windows PowerShell、文件操作、项目浏览、Git 和单文件传输；Linux 专用运维操作仍仅支持 Linux。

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

## MCP 增强（0.9.0）

- Windows 整目录传输使用系统 tar.exe 打包、复用原有分块文件传输及 SHA256 校验，再在目标机解包。支持 Linux / Windows 混合传输；Windows 目录需位于盘符根目录之下，源目录父级需要可写。压缩包上限 1 GiB；目录内容变化时不能保证继续原断点。
- Windows 异步命令在执行过程中保留可增量读取的输出，check_job 可使用 next_offset；任务中心详情每 2 秒刷新。输出仍受 Agent 原有输出限制；Master 重启后原 Windows 任务不能保证继续执行。
- MCP 新增项目只读链接，绑定一个服务器 UUID 和绝对项目根目录。仅开放 list_servers、check_servers、list_dir、read_file_lines；项目文件访问由 Agent 的 os.Root 限制在根目录内，单文件最多 5 MiB，禁止任意执行、写入、部署和传输。旧 Agent 不支持时明确拒绝，不降级为无限制读文件。项目根目录由管理员选定，应仅包含允许公开给该链接的资料。
- inspect_service 支持 Windows 服务、进程、TCP/UDP 端口查询。旧全量、调试、只读链接的原有权限不变。
- Master 0.9.0、Agent 0.8.6，协议仍为 v1。由于使用 os.Root，Go 最低构建版本提高至 1.24；项目链接需要升级 Agent。Windows 客户端仍按现有手动升级方式更新。

## VPS 资产与历史指标优化（0.8.21）

- 「运维 → VPS 资产」登记节点的供应商、币种、每期费用、续费周期、到期日期和带宽，按币种汇总折合月费和年费，显示 30 天内到期及已过期的节点。到期日按 UTC 日历日期计算；不自动续费或换算汇率。
- 提前 7 天为默认提醒，支持调整或关闭。续费提醒走既有告警渠道，同一到期日去重，更新日期或关闭提醒后由巡检解除旧告警。
- 监控历史按时间分桶读取整个选定范围（最多 360 个代表采样），不再因旧的 2000 行限制丢失长时间范围中的最新数据。原始计数器不降采样，保留现有七天流量计算口径。
- 过期原始监控数据分批清理，每次最多 20000 行；SQLite 可复用空闲页，不保证立即缩小文件体积。暂不引入长期分级归档或自动 VACUUM，以免影响小时流量统计和在线写入。
- Master 0.8.21，Agent 仍为 0.8.5。

## 自动化任务（0.8.20）

- 「运维 → 自动化任务」可新建、编辑、启用、停用及删除规则，支持同一平台最多 50 台节点的 Bash / PowerShell 定时脚本，以及指定 systemd / Windows 服务的自恢复。
- 按 5 至 43200 分钟的间隔调度，默认停用；启用需明确确认。一次处理一条规则，每条规则最多并行 4 台节点，单次远程执行超时 120 秒。离线节点跳过，不补跑历史次数；当前批次结束后再计算下一次执行时间。停用不撤销已发出的命令。
- 服务恢复仅在 Linux 服务明确为 inactive / failed 或 Windows 服务明确为 Stopped 时尝试启动或重启，并检查恢复结果；不自动重启面板或 Agent 自身。成功运行的服务不保留重复任务日志，其他执行结果进入任务中心。
- 规则及最近执行结果持久化；Master 重启后未确认的执行标记为中断，不自动重跑原执行。升级或迁移任务进行时暂停新一轮调度。Master 0.8.20 复用 Agent 0.8.5，无需变更通信协议。

## 任务中心与连接诊断（0.8.19）

- 「运维 → 任务中心」索引新的 MCP 异步命令、文件传输、构建部署及部署执行任务，保留最近 7 天、最多展示 100 项。文件传输展示当前进度；远端命令状态按需查询，详情保留最近获取的有限日志尾部。面板升级与迁移展示独立进程写入的最新状态。
- Master 重启后，Linux 独立任务可继续查询；中断的 Windows 执行和传输标记为未确认，不自动重跑。
- 「服务器 → 管理 → Agent 连接诊断」显示最近连接、断开、来源地址、累计连接次数和最后心跳。Agent 0.8.5 新增可选协议字段，上报配置连接地址、成功连接时的 DNS 解析、实际连接对端及上次登记后的连接失败分类。旧 Agent 继续兼容；离线期间不假设知道节点内部错误。
- 此版本 Master 0.8.19、Agent 0.8.5，协议仍为 v1；发布时需同步提供对应的 Agent 安装产物，Windows Agent 仍需按现有手工升级方式更新。

## 面板维护（0.8.18）

- 「设置 → 面板自诊断」检查数据库、磁盘、在线 Agent、指标写入、最近备份、DNS、HTTPS、SSL 和 MCP 网关。MCP 探测仅验证未授权请求被拒绝，不代表所有工具都可执行。
- 「设置 → 面板升级」支持 `/opt/server-panel` 下的 Linux systemd 安装，上传可信的 tar.gz 发布包（根目录包含 Linux `master` 二进制和 `dist/` 前端目录，不超过 64 MiB），填写高于当前版本的版本号。
- 构建发布包示例（Linux，需 Go、Node.js）：先执行 `CGO_ENABLED=0 go build -trimpath -o master ./cmd/master` 和 `cd web && npm ci && npm run build`，回到项目根目录执行 `tar -czf panel-release.tar.gz master -C web dist`。
- 升级校验 SHA256、解包格式、ELF 架构，自动创建并验证数据库快照，独立 systemd 任务替换程序及前端。启动与版本检查失败时恢复旧程序和前端；数据库不会自动回退，升级前快照可按需要恢复。旧文件保存在 `.upgrade/` 下。反代须允许发布包上传。
- 升级、迁移与数据库恢复互斥；任务进行中不要重复操作。

## 面板迁移

在「设置 → 面板迁移」选择同架构、在线且拥有公网 IPv4 的 Linux 节点，默认沿用域名并迁移 SSL。支持 `/opt/server-panel` 下由 systemd 管理的 Master，目标机需未安装 Master，面板所需端口空闲且可公网访问。

- 仅迁移 Server Panel：Master、前端、Agent 下载文件、完整数据目录、历史备份、配置、账号和 Token。保留 `/panel-mcp` 与 `/api/v1/mcp`，不迁移其他业务。
- 目标预部署通过 HTTPS 验证后，按页面提示将旧、新域名的 A 记录指向目标机。移除指向其他地址的 AAAA 记录。旧域名保留供离线 Agent 重连；证书须覆盖两个域名。
- 独立 systemd 任务检测 DNS，停止旧 Master，校验并加密传输最终数据库和历史文件，再启动新 Master。新机原生 TLS 监听保留原端口，Agent 自动重连并更新持久化连接配置（标准 Linux/Windows 安装）。最终数据传输期间面板短暂不可用。
- 勾选 SSL 时迁移当前证书及私钥；匹配的常规 acme.sh DNS-01 / 单域名 HTTP-01 配置可独立迁移续期。自定义续期钩子或不支持的方式会提示手工配置。未勾选时填写目标机已有的证书及私钥路径。
- 旧服务在交接时停止并禁用自动启动，旧文件完整保留，不自动关机或删除数据。等待 DNS 超过 24 小时取消；提交接管前失败恢复旧服务，提交结果不明确时保持旧服务停止以避免双主。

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
