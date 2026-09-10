# Architecture

```
Browser (Vue3 + xterm.js + echarts)
  | HTTPS/WSS
Master (Go single binary: gin + gorm/sqlite + hub)
  | WSS (token + server_id auth)
Agent (Go single binary: gopsutil + creack/pty + ufw/firewalld/nft + realm.toml)
```

## Reuse (no reinvented wheels)

- Metrics: shirou/gopsutil (same source as Nezha agent).
- Terminal: xterm.js frontend + creack/pty backend (gotty/ttyd pattern).
- Single-host ops: 1Panel module layout (firewall/logs/backup separation).
- Forwarding: zhboner/realm binary + generated TOML with check + rollback.
- Penetration: fatedier/frp binary + official dashboard; panel only manages config/one-key command.
- DB: gorm + glebarez/sqlite (pure Go, no CGO) — Moss-style single-file distribution.

## Extension points

- New feature = new package under internal/modules implementing Module{Name, RegisterRoutes} + one Register line in cmd/master/main.go.
- Agent capability = new Cmd* constant in internal/proto + case in readLoop + small file under internal/agent.
- Protocol: Envelope{Version, Type, TraceID} — unknown types ignored, old agents keep working.
- Storage: gorm dialect isolated in OpenDB; mysql later = swap driver + DSN only.
- Frontend: one .vue per page, all APIs under /api/v1.
