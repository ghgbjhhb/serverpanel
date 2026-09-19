# Architecture

```
Browser (Vue3 + Element Plus + echarts + xterm.js)
  | HTTPS/WSS, /api/v1 (JWT Bearer) + /ws/terminal/:serverID
Master (Go single binary: gin + gorm/sqlite + Hub)
  | WSS /ws/agent (AgentToken sha256, query or X-Agent-Token header)
Agent (Go single binary: gopsutil + creack/pty + ufw/firewalld/nft + realm.toml + frpc)
```

## 时序：指标上报

```
Agent tick(15s) --MsgMetrics--> Master handleAgentWS
  -> Hub.SetLive (内存快照) + metricsCh 入队
  -> metricsLoop 后台串行：ServerMetric 落库 + Server.last_metrics + evalMetricsAlerts
```

## 时序：exec 下发

```
Browser POST /servers/:id/exec --Hub.SendTrace--> Agent CmdExec --MsgExecResult-->
  Hub.Resolve(trace) ; Browser GET /servers/:id/exec/:trace --Hub.Wait(3s)--> 200/202
pending 槽上限 1024，超限 429；保留 10min，后台每分钟回收。
```

## DB schema（models.go / AllModels）

- User（admin 单用户，bcrypt）
- Server（last_metrics TEXT 快照；last_apply 下发回执）
- AgentToken（sha256 存库，1 年有效期，可撤销）
- ServerMetric（idx_sid_ts 索引，默认保留 7d）
- AuditLog（action 精确匹配 + 分页；detail 记 exec sha/下发 kind）
- Backup（VACUUM INTO 快照，恢复前自动再备一份）
- Settings（全局阈值；frps_token 脱敏回显）
- AlertEvent（cpu/mem/disk/offline，firing 去重）
- firewall_rules / realm_rules / frp_proxies（模块表）

## Reuse (no reinvented wheels)

- Metrics: shirou/gopsutil (same source as Nezha agent).
- Terminal: xterm.js frontend + creack/pty backend (gotty/ttyd pattern).
- Single-host ops: 1Panel module layout (firewall/logs/backup separation).
- Forwarding: zhboner/realm binary + generated TOML with check + rollback.
- Penetration: fatedier/frp binary + official dashboard; panel only manages config/one-key command.
- DB: gorm + glebarez/sqlite (pure Go, no CGO) — Moss-style single-file distribution.

## 环境 / 端口 / 目录

- Master 参数：--listen（LISTEN，:8080）、--data（DATA_DIR，./data）、
  --secret（JWT_SECRET 必填）、--public-base（PUBLIC_BASE，防 Host 投毒）、
  --tls-addr/cert/key（TLS_ADDR/CERT/KEY，空则禁用 TLS）。
- 健康检查：GET /healthz（存活）；GET /readyz（DB ping 深度检查）。
- 版本：GET /api/v1/version（master/agent/protocol 三版本）。
- 数据目录：panel.db + backups/ 快照。

## Extension points

- New feature = new package under internal/modules implementing Module{Name, RegisterRoutes} + one Register line in cmd/master/main.go.
- Agent capability = new Cmd* constant in internal/proto + case in readLoop + small file under internal/agent.
- Protocol: Envelope{Version, Type, TraceID} — unknown types ignored, old agents keep working.
- Storage: gorm dialect isolated in OpenDB; mysql later = swap driver + DSN only.
- Frontend: one .vue per page, all APIs under /api/v1; 共享类型 types.ts，共享数据 composables/useServers。
