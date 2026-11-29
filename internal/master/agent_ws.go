package master

import (
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/example/server-panel/internal/proto"
	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/gorilla/websocket"
)

func checkWSOrigin(r *http.Request) bool {
	o := r.Header.Get("Origin")
	if o == "" {
		return true // Agent dialer has no Origin
	}
	u, err := url.Parse(o)
	if err != nil {
		return false
	}
	return strings.EqualFold(u.Host, r.Host)
}

var upgrader = websocket.Upgrader{CheckOrigin: checkWSOrigin}

// rawEnvelope parsed in two passes so unknown types never break the long conn.
type rawEnvelope struct {
	Version  string          `json:"v"`
	Type     string          `json:"type"`
	ServerID string          `json:"server_id"`
	TraceID  string          `json:"trace_id"`
	Payload  json.RawMessage `json:"payload"`
}

// agentConnectionIP resolves forwarding headers only when the immediate peer is
// a configured trusted proxy. Gin then walks the forwarded chain from right to
// left, preventing an untrusted client from supplying a fake earlier address.
func agentConnectionIP(c *gin.Context, trustedProxies []string) string {
	peer, _, err := net.SplitHostPort(c.Request.RemoteAddr)
	if err != nil {
		peer = c.Request.RemoteAddr
	}
	if trustedRemoteIP(c.Request, trustedProxies) {
		return c.ClientIP()
	}
	return peer
}

// handleAgentWS Agent long-conn entry: query token + server_id auth.
func (a *App) handleAgentWS(c *gin.Context) {
	token := c.Query("token")
	if token == "" {
		token = c.GetHeader("X-Agent-Token")
	}
	serverID := c.Query("server_id")
	if token == "" || serverID == "" {
		c.AbortWithStatus(http.StatusUnauthorized)
		return
	}
	var toks []AgentToken
	a.DB.Where("server_id = ? AND revoked_at IS NULL", serverID).Find(&toks)
	ok := false
	for _, t := range toks {
		if t.ExpiresAt != nil && time.Now().After(*t.ExpiresAt) {
			continue
		}
		if CheckToken(token, t.TokenHash) {
			ok = true
			break
		}
	}
	if !ok {
		c.AbortWithStatus(http.StatusUnauthorized)
		return
	}
	conn, err := upgrader.Upgrade(c.Writer, c.Request, nil)
	if err != nil {
		return
	}
	a.Hub.Attach(serverID, conn)
	now := time.Now()
	a.recordAgentConnected(serverID, agentConnectionIP(c, a.Cfg.TrustedProxies), c.Request.Host, now)
	disconnectReason := "connection ended"
	defer func() {
		a.recordAgentDisconnected(serverID, now, disconnectReason)
		a.agentGone(serverID, conn)
		conn.Close()
	}()
	// 上线状态是高并发热点：重连风暴下多个 Agent 同时写同一库，
	// 单条 UPDATE 也可能撞 SQLITE_BUSY，静默失败会让面板长期显示离线。
	if err := retrySQLiteWrite(func() error {
		return a.DB.Model(&Server{}).Where("id = ?", serverID).Updates(map[string]any{
			"status": "online", "last_heartbeat": &now,
		}).Error
	}); err != nil {
		logHub("agent online status: " + err.Error())
	}

	conn.SetReadLimit(8 << 20)
	extend := func() {
		_ = conn.SetReadDeadline(time.Now().Add(90 * time.Second))
	}
	extend()
	conn.SetPongHandler(func(string) error { extend(); return nil })
	conn.SetPingHandler(func(appData string) error {
		extend()
		a.Hub.Touch(serverID)
		ac, ok := a.Hub.Get(serverID)
		if !ok {
			return nil
		}
		ac.mu.Lock()
		defer ac.mu.Unlock()
		return ac.Conn.WriteControl(websocket.PongMessage, []byte(appData), time.Now().Add(10*time.Second))
	})
	for {
		_, msg, err := conn.ReadMessage()
		if err != nil {
			var closeErr *websocket.CloseError
			var netErr net.Error
			switch {
			case errors.As(err, &closeErr):
				disconnectReason = fmt.Sprintf("WebSocket close %d", closeErr.Code)
			case errors.As(err, &netErr) && netErr.Timeout():
				disconnectReason = "read timeout"
			default:
				disconnectReason = "transport disconnected"
			}
			return
		}
		extend()
		a.Hub.Touch(serverID)
		var env rawEnvelope
		if err := json.Unmarshal(msg, &env); err != nil {
			continue
		}
		switch env.Type {
		case proto.MsgRegister:
			var rp proto.RegisterPayload
			if err := json.Unmarshal(env.Payload, &rp); err != nil {
				continue
			}
			if ac, ok := a.Hub.Get(serverID); ok && ac.Conn == conn {
				ac.mu.Lock()
				ac.features = make(map[string]bool, len(rp.Features))
				ac.awaitingRegister = false
				ac.osName = strings.ToLower(strings.TrimSpace(rp.HostInfo.OS))
				for _, feature := range rp.Features {
					ac.features[feature] = true
				}
				ac.mu.Unlock()
			}
			peer := agentConnectionIP(c, a.Cfg.TrustedProxies)
			v4, v6 := proto.HostPublicIPs(rp.HostInfo.IPv4, rp.HostInfo.IPv6, peer)
			// 服务端收敛长度/字符集，避免被控 Agent 撑爆列/污染展示。
			hostname := truncateRunes(rp.HostInfo.Hostname, 128)
			cpuModel := truncateRunes(rp.HostInfo.CPUModel, 256)
			osName := truncateRunes(rp.HostInfo.OS+" "+rp.HostInfo.Platform, 128)
			arch := truncateRunes(rp.HostInfo.Arch, 32)
			featuresJSON, _ := json.Marshal(rp.Features)
			if err := retrySQLiteWrite(func() error {
				return a.DB.Model(&Server{}).Where("id = ?", serverID).Updates(map[string]any{
					"agent_features": string(featuresJSON),
					"hostname":       hostname,
					"os":             osName,
					"arch":           arch,
					"agent_version":  truncateRunes(rp.AgentVer, 64),
					"cpu_model":      cpuModel, "cpu_cores": rp.HostInfo.CPUCores,
					"mem_total": rp.HostInfo.MemTotal, "boot_time": rp.HostInfo.BootTime,
					"ipv4":   v4,
					"ipv6":   v6,
					"status": "online",
				}).Error
			}); err != nil {
				logHub("agent register status: " + err.Error())
			}
			a.recordAgentReport(serverID, now, rp.Connection)
			a.schedulePush(serverID)
			a.scheduleAgentMigration(serverID, osName)
			if !versionOlderThan(rp.AgentVer, proto.AgentVersion) {
				a.resolveAlertSub(serverID, "apply", "upgrade")
			}
			// 版本漂移即推升级包（节流+开关见 auto_upgrade.go）：master 重启断连后
			// 全员重连即全量覆盖，是自动升级的主触发路径。
			a.maybeAutoUpgrade(c, serverID, rp)
		case proto.MsgHeartbeat:
			a.Hub.Touch(serverID)
			a.resolveAlert(serverID, "offline")
		case proto.MsgMetrics:
			var m proto.MetricsPayload
			if err := json.Unmarshal(env.Payload, &m); err != nil {
				continue
			}
			a.Hub.Touch(serverID)
			// 读循环只做内存更新：落库 + 告警走后台队列，避免 DB 阻塞长连接。
			a.Hub.SetLive(serverID, env.Payload)
			a.enqueueMetrics(metricsJob{serverID: serverID, raw: env.Payload, m: m, at: time.Now()})
		case proto.MsgNetworkProbe:
			var p proto.NetworkProbePayload
			if err := json.Unmarshal(env.Payload, &p); err != nil {
				continue
			}
			a.Hub.Touch(serverID)
			a.enqueueNetworkProbe(networkProbeJob{serverID: serverID, payload: p})
		case proto.MsgApplyResult:
			var p struct {
				Kind    string `json:"kind"`
				Status  string `json:"status"`
				Message string `json:"message"`
			}
			if err := json.Unmarshal(env.Payload, &p); err != nil {
				continue
			}
			// kind 标准化：大小写/空白不拆分同一模块的回执；空 kind 归到 general。
			kind := strings.ToLower(strings.TrimSpace(p.Kind))
			if kind == "" {
				kind = "general"
			}
			msg := p.Kind + " " + p.Status
			if p.Message != "" {
				msg += ": " + p.Message
			}
			if len(msg) > 250 {
				msg = msg[:250]
			}
			status := p.Status
			// 幂等特判：已是最新二进制属于就绪态，记录为 ok 并消警。
			if kind == "upgrade" && strings.Contains(strings.ToLower(p.Message), "already running requested binary") {
				status = "ok"
				msg = "upgrade ok (already current)"
				a.resolveAlertSub(serverID, "apply", "upgrade")
			}
			record := ApplyRecord{Status: status, Message: p.Message, UpdatedAt: time.Now().UTC().Format(time.RFC3339)}
			if err := retrySQLiteWrite(func() error {
				var s Server
				if err := a.DB.Select("last_apply_by_kind").Where("id = ?", serverID).First(&s).Error; err == nil {
					records := map[string]ApplyRecord{}
					if s.LastApplyByKindJSON != "" {
						_ = json.Unmarshal([]byte(s.LastApplyByKindJSON), &records)
					}
					records[kind] = record
					if encoded, err := json.Marshal(records); err == nil {
						return a.DB.Model(&Server{}).Where("id = ?", serverID).Updates(map[string]any{
							"last_apply":         msg,
							"last_apply_by_kind": string(encoded),
						}).Error
					}
				}
				return a.DB.Model(&Server{}).Where("id = ?", serverID).Update("last_apply", msg).Error
			}); err != nil {
				logHub("agent apply result: " + err.Error())
			}

			// 运维故障闭环：升级/防火墙/转发/监控等指令执行失败，必须正式进入告警引擎
			if strings.EqualFold(status, "fail") || strings.EqualFold(status, "error") {
				alertMsg := fmt.Sprintf("下发失败(%s): %s", kind, p.Message)
				if len(alertMsg) > 250 {
					alertMsg = alertMsg[:250]
				}
				a.fireAlertSub(serverID, "apply", kind, alertMsg, 0)
			} else if strings.EqualFold(status, "ok") {
				a.resolveAlertSub(serverID, "apply", kind)
			}
		case proto.MsgExecResult:
			a.Hub.Resolve(env.TraceID, env.Payload)
		case proto.MsgDockerViewResult:
			a.Hub.Resolve(env.TraceID, env.Payload)
		case proto.MsgFileOpResult:
			a.Hub.Resolve(env.TraceID, env.Payload)
		case proto.MsgWindowsServiceResult:
			a.Hub.Resolve(env.TraceID, env.Payload)
		case proto.MsgFirewallStatus:
			a.Hub.Resolve(env.TraceID, env.Payload)
		case proto.MsgLogSourcesResult:
			a.Hub.Resolve(env.TraceID, env.Payload)
		case proto.MsgDockerOpResult:
			a.Hub.Resolve(env.TraceID, env.Payload)
		case proto.MsgServiceControlResult:
			a.Hub.Resolve(env.TraceID, env.Payload)
		case proto.MsgHostInspectResult:
			a.Hub.Resolve(env.TraceID, env.Payload)
		case proto.MsgPowerOpResult:
			a.Hub.Resolve(env.TraceID, env.Payload)
		case proto.MsgNetDialResult:
			a.Hub.Resolve(env.TraceID, env.Payload)
		case proto.MsgTerminal:
			var p struct {
				Session string `json:"session"`
				Data    string `json:"data"`
			}
			if err := json.Unmarshal(env.Payload, &p); err != nil {
				continue
			}
			a.Hub.PublishTerminal(p.Session, []byte(p.Data))
		case proto.MsgLogChunk:
			// 整包透传给订阅者（data/done/err 结构由浏览器解析）。
			var p proto.LogChunkPayload
			if err := json.Unmarshal(env.Payload, &p); err != nil || p.Session == "" {
				continue
			}
			a.Hub.PublishLogs(p.Session, env.Payload)
		case proto.MsgExecChunk:
			// 流式命令输出整包透传给 SSE 订阅者（share 临时链接）。
			var p proto.ExecChunkPayload
			if err := json.Unmarshal(env.Payload, &p); err != nil || p.Session == "" {
				continue
			}
			a.Hub.PublishExec(p.Session, env.Payload)
		}
	}
}

// handleBrowserTerminal browser terminal WS: Master relays, never stores SSH creds.
var termSessionPattern = regexp.MustCompile(`^[A-Za-z0-9_.:-]{1,128}$`)

func (a *App) handleBrowserTerminal(c *gin.Context) {
	serverID := c.Param("serverID")
	var s Server
	if err := a.DB.Where("id = ?", serverID).First(&s).Error; err != nil {
		c.AbortWithStatus(http.StatusNotFound)
		return
	}
	if !a.capabilitiesForServer(s)["terminal"] {
		c.JSON(http.StatusBadRequest, gin.H{"error": "agent does not support terminal", "code": "unsupported"})
		return
	}
	session := c.Query("session")
	if session == "" {
		// 每条浏览器连接默认唯一会话：共享 session=共享 PTY，一端关闭会杀掉
		// 对端的 shell；默认值绝不复用，显式传相同 session 才是协作共享语义。
		session = serverID + "-" + uuid.NewString()[:8]
	}
	if !termSessionPattern.MatchString(session) {
		c.AbortWithStatus(http.StatusBadRequest)
		return
	}
	// 会话归属绑定：session 必须以 serverID 为前缀，防止跨机订阅/注入他人会话。
	if !strings.HasPrefix(session, serverID+"-") {
		session = serverID + "-" + session
		if len(session) > 128 || !termSessionPattern.MatchString(session) {
			c.AbortWithStatus(http.StatusBadRequest)
			return
		}
	}
	bconn, err := upgrader.Upgrade(c.Writer, c.Request, nil)
	if err != nil {
		return
	}
	defer bconn.Close()
	a.logTerminal(c, serverID, session, "terminal open")
	defer a.logTerminal(c, serverID, session, "terminal close")

	ch, unsub := a.Hub.SubscribeTerminal(session)
	if err := a.Hub.Send(serverID, proto.CmdTerminal, map[string]any{"session": session, "op": "open"}); err != nil {
		unsub()
		_ = bconn.WriteMessage(websocket.TextMessage, []byte(`{"error":"agent unavailable or terminal unsupported"}`))
		return
	}
	defer func() {
		unsub()
		// 只有最后一个订阅者退出才向 Agent 发 close：多端共用显式会话时
		// 单端关闭不应杀掉他人正在用的 PTY。
		if a.Hub.TerminalSubCount(session) == 0 {
			_ = a.Hub.Send(serverID, proto.CmdTerminal, map[string]any{"session": session, "op": "close"})
		}
	}()

	// 读写双向联动退出：任一方向结束即关闭对端，避免读协程泄漏。
	done := make(chan struct{})
	var doneOnce sync.Once
	closeDone := func() { doneOnce.Do(func() { close(done) }) }
	defer closeDone()
	go func() {
		defer closeDone()
		for {
			_, msg, err := bconn.ReadMessage()
			if err != nil {
				return
			}
			var ctrl struct {
				Op   string `json:"op"`
				Data string `json:"data"`
				Cols int    `json:"cols"`
				Rows int    `json:"rows"`
			}
			if json.Unmarshal(msg, &ctrl) == nil && ctrl.Op != "" {
				p := map[string]any{"session": session, "op": ctrl.Op}
				switch ctrl.Op {
				case "input":
					p["data"] = ctrl.Data
				case "resize":
					p["cols"], p["rows"] = ctrl.Cols, ctrl.Rows
				default:
					continue
				}
				_ = a.Hub.Send(serverID, proto.CmdTerminal, p)
				continue
			}
			_ = a.Hub.Send(serverID, proto.CmdTerminal, map[string]any{"session": session, "op": "input", "data": string(msg)})
		}
	}()
	for data := range ch {
		select {
		case <-done:
			return
		default:
		}
		_ = bconn.SetWriteDeadline(time.Now().Add(10 * time.Second))
		if err := bconn.WriteMessage(websocket.TextMessage, data); err != nil {
			return
		}
	}
}

// agentGone drops this conn; only marks DB offline if no replacement attached.
// 离线告警延迟 OfflineAfter 再判：给闪断一个自愈窗口——跨国链路抖断 30s 内
// 就会重连，立即 fire 只会制造告警噪音（历史痛点：2 天 33 条）。
func (a *App) agentGone(serverID string, c *websocket.Conn) {
	a.Hub.Detach(serverID, c)
	a.Hub.NotifyLogsOffline(serverID)
	if _, ok := a.Hub.Get(serverID); ok {
		return
	}
	if err := retrySQLiteWrite(func() error {
		return a.DB.Model(&Server{}).Where("id = ?", serverID).Updates(map[string]any{"status": "offline"}).Error
	}); err != nil {
		logHub("agent offline status: " + err.Error())
	}
	offline := a.Cfg.OfflineAfter
	if offline <= 0 {
		offline = 60 * time.Second
	}
	time.AfterFunc(offline, func() {
		if _, ok := a.Hub.Get(serverID); ok {
			return // 已自愈重连，不发告警
		}
		a.fireAlert(serverID, "offline", "Agent 离线", 0)
	})
}

// logsPathAllow 流式日志文件白名单：/var/log 前缀 + 禁穿越 + 文件名字符集。
// 不要求 .log/.txt 后缀——/var/log/syslog、messages 是主流来源，
// 旧 exec 通道的后缀强制是日志页"不完整"的根因之一，这里对齐 Agent 侧语义。
func logsPathAllow(p string) bool {
	if p == "" || len(p) > 256 || strings.Contains(p, "..") {
		return false
	}
	if !strings.HasPrefix(p, "/var/log/") || p == "/var/log/" {
		return false
	}
	base := p[strings.LastIndex(p, "/")+1:]
	return base != "" && logServiceAllow.MatchString(base)
}

// validLogTimeBound 校验日志时间边界：允许空（未指定），非空时长度<=64 且不含 shell 注入字符。
func validLogTimeBound(v string) bool {
	if len(v) > 64 {
		return false
	}
	return !strings.ContainsAny(v, ";|&$\n\r")
}

// logsNameAllow 与 Agent 侧同构：systemd 单元名 / Docker 容器名 / 日志文件名字符集。
// docker 日志源复用它校验 service（容器名/ID）非空且合法。
var logsNameAllow = regexp.MustCompile(`^[A-Za-z0-9_.@:-]{1,128}$`)

// validateLogsStart Master 侧启动参数校验（Agent 侧会再验一次）：
// 服务名复用 exec 日志快捷通道的 logServiceAllow，文件走 logsPathAllow。
func validateLogsStart(source, service, path string) error {
	switch source {
	case "journal":
		if service != "" && !logServiceAllow.MatchString(service) {
			return errors.New("invalid service name")
		}
	case "docker":
		if service == "" || !logsNameAllow.MatchString(service) {
			return errors.New("invalid docker container name")
		}
	case "file":
		if !logsPathAllow(path) {
			return errors.New("path must be a file under /var/log/")
		}
	case "eventlog":
		if service != "Application" && service != "System" && service != "Security" {
			return errors.New("event log channel must be Application, System, or Security")
		}
		if path != "" {
			return errors.New("event log path must be empty")
		}
	default:
		return errors.New("source must be journal, file, docker, or eventlog")
	}
	return nil
}

// handleBrowserLogsWS 浏览器实时日志 WS：Master 中继 Agent 流式日志（proto 0.3.0+）。
// 浏览器发 {op:"start", source, service, path, lines, follow} / {op:"stop"}，
// 收到的是 Agent LogChunkPayload 原样 JSON（{session,data,done,err}）。
func (a *App) handleBrowserLogsWS(c *gin.Context) {
	serverID := c.Param("serverID")
	var s Server
	if err := a.DB.Where("id = ?", serverID).First(&s).Error; err != nil {
		c.AbortWithStatus(http.StatusNotFound)
		return
	}
	capabilities := a.capabilitiesForServer(s)
	if !capabilities["log_stream"] && !capabilities["logs.eventlog.snapshot.v1"] {
		c.JSON(http.StatusBadRequest, gin.H{"error": "agent does not support logs", "code": "unsupported"})
		return
	}
	session := c.Query("session")
	if session == "" {
		session = serverID + "-" + uuid.NewString()[:8]
	}
	if !termSessionPattern.MatchString(session) {
		c.AbortWithStatus(http.StatusBadRequest)
		return
	}
	// 会话归属绑定：session 必须以 serverID 为前缀，防跨机订阅/注入。
	if !strings.HasPrefix(session, serverID+"-") {
		session = serverID + "-" + session
		if len(session) > 128 || !termSessionPattern.MatchString(session) {
			c.AbortWithStatus(http.StatusBadRequest)
			return
		}
	}
	bconn, err := upgrader.Upgrade(c.Writer, c.Request, nil)
	if err != nil {
		return
	}
	defer bconn.Close()
	a.logTerminal(c, serverID, session, "logs open")
	defer a.logTerminal(c, serverID, session, "logs close")

	ch, unsub := a.Hub.SubscribeLogs(session)
	defer func() {
		unsub()
		// 最后一个订阅者退出才让 Agent 停流；多端共用显式会话同理。
		if a.Hub.LogSubCount(session) == 0 {
			_ = a.Hub.Send(serverID, proto.CmdFetchLogs, map[string]any{"session": session, "op": "stop"})
		}
	}()

	done := make(chan struct{})
	var doneOnce sync.Once
	closeDone := func() { doneOnce.Do(func() { close(done) }) }
	defer closeDone()

	// 校验错误不能从读协程直写 bconn（gorilla 单写者约束），
	// 统一走 errCh 由主循环写。
	errCh := make(chan []byte, 8)
	pushErr := func(errMsg string) {
		if b, err := json.Marshal(proto.LogChunkPayload{Session: session, Done: true, Err: errMsg}); err == nil {
			select {
			case errCh <- b:
			default:
			}
		}
	}
	go func() {
		defer closeDone()
		for {
			_, msg, err := bconn.ReadMessage()
			if err != nil {
				return
			}
			var in struct {
				Op      string `json:"op"`
				Source  string `json:"source"`
				Service string `json:"service"`
				Path    string `json:"path"`
				Lines   int    `json:"lines"`
				Follow  bool   `json:"follow"`
				Since   string `json:"since"`
				Until   string `json:"until"`
			}
			if json.Unmarshal(msg, &in) != nil {
				continue
			}
			switch in.Op {
			case "stop":
				_ = a.Hub.Send(serverID, proto.CmdFetchLogs, map[string]any{"session": session, "op": "stop"})
			case "start":
				if in.Lines <= 0 || in.Lines > 5000 {
					in.Lines = 500
				}
				if err := validateLogsStart(in.Source, in.Service, in.Path); err != nil {
					pushErr(err.Error())
					continue
				}
				if in.Source == "eventlog" && in.Follow {
					pushErr("event log follow is not supported")
					continue
				}
				// since/until 仅透传给 Agent 侧的 journal --since/--until，
				// Agent 会再做一次严格白名单校验；此处服务端先拦一道注入字符。
				badTime := false
				for label, v := range map[string]string{"since": in.Since, "until": in.Until} {
					if !validLogTimeBound(v) {
						pushErr("invalid " + label + " value")
						badTime = true
						break
					}
				}
				if badTime {
					continue
				}
				payload := map[string]any{
					"session": session, "op": "start", "source": in.Source,
					"service": in.Service, "path": in.Path, "lines": in.Lines, "follow": in.Follow,
				}
				if in.Since != "" {
					payload["since"] = in.Since
				}
				if in.Until != "" {
					payload["until"] = in.Until
				}
				if err := a.Hub.Send(serverID, proto.CmdFetchLogs, payload); err == errOffline {
					pushErr("agent offline")
				} else if err != nil {
					pushErr(err.Error())
				}
			}
		}
	}()
	write := func(data []byte) bool {
		_ = bconn.SetWriteDeadline(time.Now().Add(10 * time.Second))
		return bconn.WriteMessage(websocket.TextMessage, data) == nil
	}
	for {
		select {
		case <-done:
			return
		case data := <-ch:
			if !write(data) {
				return
			}
		case data := <-errCh:
			if !write(data) {
				return
			}
		}
	}
}

// truncateRunes 按 rune 截断，避免超长/恶意字符串撑爆列。
func truncateRunes(s string, max int) string {
	if max <= 0 {
		return ""
	}
	r := []rune(s)
	if len(r) <= max {
		return s
	}
	return string(r[:max])
}
