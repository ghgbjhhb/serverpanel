package agent

import (
	"encoding/json"
	"errors"
	"log"
	"math/rand"
	"net/url"
	"os"
	"sync/atomic"
	"time"

	"github.com/example/server-panel/internal/proto"
	"github.com/gorilla/websocket"
)

// Config Agent config (written by install-agent.sh).
type Config struct {
	Master   string
	Token    string
	ServerID string
	Interval time.Duration
}

var errConnLost = errors.New("connection lost")

// Agent persistent client: register -> heartbeat/metrics loop -> commands.
type Agent struct {
	cfg Config
}

func New(cfg Config) *Agent {
	if cfg.Interval == 0 {
		cfg.Interval = 15 * time.Second
	}
	return &Agent{cfg: cfg}
}

// Run main loop with backoff reconnect.
// 退避带 ±50% 抖动：Master 重启后所有 Agent 不会同一秒窗口集中回连。
func (a *Agent) Run() {
	backoff := 3 * time.Second
	for {
		if err := a.once(); err != nil {
			wait := backoff/2 + time.Duration(rand.Int63n(int64(backoff)+1))
			log.Printf("agent: connection error: %v (retry in %s)", err, wait.Round(time.Millisecond))
			time.Sleep(wait)
			if backoff < 20*time.Second {
				backoff *= 2
			}
			continue
		}
		backoff = 3 * time.Second
	}
}

// dialer 拨号带握手超时：对端半死时快速失败，不再无限等待。
var dialer = websocket.Dialer{HandshakeTimeout: 10 * time.Second}

func (a *Agent) dial() (*websocket.Conn, error) {
	u, err := url.Parse(a.cfg.Master)
	if err != nil {
		return nil, err
	}
	scheme := "ws"
	if u.Scheme == "https" {
		scheme = "wss"
	}
	// Token 只走 header，不进 URL：避免反代/访问日志落盘明文凭证。
	// 服务端同时兼容 query（agent_ws.go），供旧版本滚动升级。
	wsURL := scheme + "://" + u.Host + "/ws/agent?server_id=" + url.QueryEscape(a.cfg.ServerID)
	header := map[string][]string{"X-Agent-Token": {a.cfg.Token}}
	c, _, err := dialer.Dial(wsURL, header)
	return c, err
}

func (a *Agent) once() error {
	conn, err := a.dial()
	if err != nil {
		return err
	}
	defer conn.Close()
	w := newWS(conn)

	hi := HostInfo()
	FillIPs(&hi)
	reg, _ := json.Marshal(proto.Envelope{
		Version: "1", Type: proto.MsgRegister, ServerID: a.cfg.ServerID,
		Payload: proto.RegisterPayload{Token: a.cfg.Token, HostInfo: hi, AgentVer: proto.AgentVersion},
	})
	if err := w.write(websocket.TextMessage, reg); err != nil {
		return err
	}

	connectedAt := time.Now()
	var receivedPong atomic.Bool
	healthMarked := false
	_ = conn.SetReadDeadline(time.Now().Add(60 * time.Second))
	conn.SetPongHandler(func(string) error {
		receivedPong.Store(true)
		_ = conn.SetReadDeadline(time.Now().Add(60 * time.Second))
		return nil
	})

	dead := make(chan struct{})
	go a.readLoop(w, dead)

	tick := time.NewTicker(a.cfg.Interval)
	defer tick.Stop()
	hb := time.NewTicker(30 * time.Second)
	defer hb.Stop()
	ping := time.NewTicker(20 * time.Second)
	defer ping.Stop()

	var sampling atomic.Bool
	for {
		select {
		case <-dead:
			return errConnLost
		case <-tick.C:
			if !sampling.CompareAndSwap(false, true) {
				continue
			}
			go func() {
				defer sampling.Store(false)
				m := Sample()
				b, _ := json.Marshal(proto.Envelope{Version: "1", Type: proto.MsgMetrics, ServerID: a.cfg.ServerID, Payload: m})
				if err := w.write(websocket.TextMessage, b); err != nil {
					_ = conn.Close()
				}
			}()
		case <-hb.C:
			b, _ := json.Marshal(proto.Envelope{Version: "1", Type: proto.MsgHeartbeat, ServerID: a.cfg.ServerID})
			if err := w.write(websocket.TextMessage, b); err != nil {
				return err
			}
			// A dial/register write alone is not a health acknowledgement.
			if !healthMarked && UpgradeTransportAllowed(a.cfg.Master) && receivedPong.Load() && time.Since(connectedAt) >= 30*time.Second {
				if err := MarkUpgradeHealthy(); err != nil {
					log.Printf("agent: upgrade health acknowledgement: %v", err)
				} else {
					healthMarked = true
				}
			}
		case <-ping.C:
			if err := w.write(websocket.PingMessage, nil); err != nil {
				return err
			}
		}
	}
}

type rawIn struct {
	Type    string          `json:"type"`
	TraceID string          `json:"trace_id"`
	Payload json.RawMessage `json:"payload"`
}

func (a *Agent) readLoop(w *wsConn, dead chan struct{}) {
	defer close(dead)
	// 4MB：write 操作携带 base64 后的文件内容（2MB 原文 ≈ 2.7MB 编码）。
	w.c.SetReadLimit(4 << 20)
	for {
		_, msg, err := w.c.ReadMessage()
		if err != nil {
			return
		}
		var env rawIn
		if err := json.Unmarshal(msg, &env); err != nil {
			continue
		}
		log.Printf("agent: downlink %s (%d bytes)", env.Type, len(msg))
		switch env.Type {
		case proto.CmdTerminal:
			var p struct {
				Session string `json:"session"`
				Op      string `json:"op"`
				Data    string `json:"data"`
				Cols    int    `json:"cols"`
				Rows    int    `json:"rows"`
			}
			_ = json.Unmarshal(env.Payload, &p)
			HandleTerminal(w, a.cfg.ServerID, p.Session, p.Op, p.Data, p.Cols, p.Rows)
		case proto.CmdApplyFW:
			var p struct {
				Rules []FirewallRule `json:"rules"`
			}
			_ = json.Unmarshal(env.Payload, &p)
			replyApply(w, a.cfg.ServerID, "firewall", ApplyFirewall(p.Rules))
		case proto.CmdApplyRealm:
			var p struct {
				TOML string `json:"toml"`
			}
			_ = json.Unmarshal(env.Payload, &p)
			replyApply(w, a.cfg.ServerID, "realm", ApplyRealm(p.TOML))
		case proto.CmdApplyFRP:
			var p struct {
				TOML string `json:"toml"`
			}
			_ = json.Unmarshal(env.Payload, &p)
			replyApply(w, a.cfg.ServerID, "frp", ApplyFRP(p.TOML))
		case proto.CmdUpgrade:
			var p struct {
				URL    string `json:"url"`
				SHA256 string `json:"sha256"`
			}
			err := json.Unmarshal(env.Payload, &p)
			if err == nil && !UpgradeTransportAllowed(a.cfg.Master) {
				err = errors.New("upgrade requires authenticated HTTPS Master")
			}
			if err == nil {
				err = ApplyUpgrade(p.URL, p.SHA256)
			}
			replyApply(w, a.cfg.ServerID, "upgrade", err)
			if err == nil {
				go func() {
					time.Sleep(500 * time.Millisecond)
					os.Exit(0)
				}()
			}
		case proto.CmdRestart:
			go func() {
				time.Sleep(500 * time.Millisecond)
				os.Exit(0)
			}()
		case proto.CmdExec:
			var p struct {
				TraceID string `json:"trace_id"`
				Script  string `json:"script"`
			}
			_ = json.Unmarshal(env.Payload, &p)
			go RunExec(w, a.cfg.ServerID, p.TraceID, p.Script)
		case proto.CmdFetchLogs:
			var p proto.FetchLogsPayload
			_ = json.Unmarshal(env.Payload, &p)
			// 流式日志：start 异步起流、stop 停流，都不阻塞读循环。
			HandleLogs(w, a.cfg.ServerID, p)
		case proto.CmdDockerView:
			var p struct {
				TraceID string `json:"trace_id"`
			}
			_ = json.Unmarshal(env.Payload, &p)
			go func() {
				snap, err := DockerSnapshot()
				payload := map[string]any{}
				if err != nil {
					payload["status"], payload["error"] = "fail", err.Error()
				} else {
					payload["status"], payload["snapshot"] = "ok", snap
				}
				b, _ := json.Marshal(proto.Envelope{
					Version: "1", Type: proto.MsgDockerViewResult, ServerID: a.cfg.ServerID,
					TraceID: p.TraceID, Payload: payload,
				})
				_ = w.write(websocket.TextMessage, b)
			}()
		case proto.CmdApplyServices:
			var p struct {
				Services []string `json:"services"`
			}
			_ = json.Unmarshal(env.Payload, &p)
			SetWatchlist(p.Services)
		case proto.CmdApplyCerts:
			var p struct {
				Domains []string `json:"domains"`
			}
			_ = json.Unmarshal(env.Payload, &p)
			SetCertDomains(p.Domains)
		case proto.CmdFileOp:
			var p proto.FileOpPayload
			_ = json.Unmarshal(env.Payload, &p)
			go HandleFileOp(w, a.cfg.ServerID, env.TraceID, p)
		}
	}
}
