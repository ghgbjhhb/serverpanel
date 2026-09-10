package agent

import (
	"encoding/json"
	"log"
	"net/url"
	"time"

	"github.com/example/server-panel/internal/proto"
	"github.com/gorilla/websocket"
)

// Config Agent 配置（install-agent.sh 落盘）。
type Config struct {
	Master   string
	Token    string
	ServerID string
	Interval time.Duration
}

// Agent 长连接客户端：注册 -> 心跳/指标循环 -> 接收下行命令。
type Agent struct {
	cfg Config
}

func New(cfg Config) *Agent {
	if cfg.Interval == 0 {
		cfg.Interval = 15 * time.Second
	}
	return &Agent{cfg: cfg}
}

// Run 带退避重连的主循环。
func (a *Agent) Run() {
	backoff := 3 * time.Second
	for {
		if err := a.once(); err != nil {
			log.Printf("agent: connection error: %v (retry in %s)", err, backoff)
			time.Sleep(backoff)
			if backoff < time.Minute {
				backoff *= 2
			}
			continue
		}
		backoff = 3 * time.Second
	}
}

func (a *Agent) dial() (*websocket.Conn, error) {
	u, err := url.Parse(a.cfg.Master)
	if err != nil {
		return nil, err
	}
	scheme := "ws"
	if u.Scheme == "https" {
		scheme = "wss"
	}
	wsURL := scheme + "://" + u.Host + "/ws/agent?token=" + url.QueryEscape(a.cfg.Token) + "&server_id=" + url.QueryEscape(a.cfg.ServerID)
	c, _, err := websocket.DefaultDialer.Dial(wsURL, nil)
	return c, err
}

func (a *Agent) once() error {
	conn, err := a.dial()
	if err != nil {
		return err
	}
	defer conn.Close()

	hi := HostInfo()
	FillIPs(&hi)
	reg, _ := json.Marshal(proto.Envelope{
		Version: "1", Type: proto.MsgRegister, ServerID: a.cfg.ServerID,
		Payload: proto.RegisterPayload{Token: a.cfg.Token, HostInfo: hi, AgentVer: proto.AgentVersion},
	})
	_ = conn.SetWriteDeadline(time.Now().Add(10 * time.Second))
	if err := conn.WriteMessage(websocket.TextMessage, reg); err != nil {
		return err
	}

	// 下行命令读取循环。
	go a.readLoop(conn)

	tick := time.NewTicker(a.cfg.Interval)
	defer tick.Stop()
	hb := time.NewTicker(30 * time.Second)
	defer hb.Stop()
	for {
		select {
		case <-tick.C:
			m := Sample()
			b, _ := json.Marshal(proto.Envelope{Version: "1", Type: proto.MsgMetrics, ServerID: a.cfg.ServerID, Payload: m})
			_ = conn.SetWriteDeadline(time.Now().Add(10 * time.Second))
			if err := conn.WriteMessage(websocket.TextMessage, b); err != nil {
				return err
			}
		case <-hb.C:
			b, _ := json.Marshal(proto.Envelope{Version: "1", Type: proto.MsgHeartbeat, ServerID: a.cfg.ServerID})
			_ = conn.SetWriteDeadline(time.Now().Add(10 * time.Second))
			if err := conn.WriteMessage(websocket.TextMessage, b); err != nil {
				return err
			}
		}
	}
}

// rawIn 下行外层。
type rawIn struct {
	Type    string          `json:"type"`
	Payload json.RawMessage `json:"payload"`
}

func (a *Agent) readLoop(conn *websocket.Conn) {
	for {
		_, msg, err := conn.ReadMessage()
		if err != nil {
			return
		}
		var env rawIn
		if err := json.Unmarshal(msg, &env); err != nil {
			continue
		}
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
			HandleTerminal(conn, a.cfg.ServerID, p.Session, p.Op, p.Data, p.Cols, p.Rows)
		case proto.CmdApplyFW:
			var p struct {
				Rules []FirewallRule `json:"rules"`
			}
			_ = json.Unmarshal(env.Payload, &p)
			_ = ApplyFirewall(p.Rules)
		case proto.CmdApplyRealm:
			var p struct {
				TOML string `json:"toml"`
			}
			_ = json.Unmarshal(env.Payload, &p)
			_ = ApplyRealm(p.TOML)
		case proto.CmdExec:
			var p struct {
				TraceID string `json:"trace_id"`
				Script  string `json:"script"`
			}
			_ = json.Unmarshal(env.Payload, &p)
			go RunExec(conn, a.cfg.ServerID, p.TraceID, p.Script)
		}
	}
}
