package master

import (
	"encoding/json"
	"net/http"
	"time"

	"github.com/example/server-panel/internal/proto"
	"github.com/gin-gonic/gin"
	"github.com/gorilla/websocket"
)

var upgrader = websocket.Upgrader{CheckOrigin: func(r *http.Request) bool { return true }}

// rawEnvelope parsed in two passes so unknown types never break the long conn.
type rawEnvelope struct {
	Version  string          `json:"v"`
	Type     string          `json:"type"`
	ServerID string          `json:"server_id"`
	TraceID  string          `json:"trace_id"`
	Payload  json.RawMessage `json:"payload"`
}

// handleAgentWS Agent long-conn entry: query token + server_id auth.
func (a *App) handleAgentWS(c *gin.Context) {
	token := c.Query("token")
	serverID := c.Query("server_id")
	if token == "" || serverID == "" {
		c.AbortWithStatus(http.StatusUnauthorized)
		return
	}
	var toks []AgentToken
	a.DB.Where("server_id = ? AND revoked_at IS NULL", serverID).Find(&toks)
	ok := false
	for _, t := range toks {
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
	defer func() {
		a.Hub.Detach(serverID, conn)
		conn.Close()
		a.DB.Model(&Server{}).Where("id = ?", serverID).Updates(map[string]any{"status": "offline"})
	}()

	now := time.Now()
	a.DB.Model(&Server{}).Where("id = ?", serverID).Updates(map[string]any{
		"status": "online", "last_heartbeat": &now,
	})

	conn.SetReadLimit(4 << 20)
	_ = conn.SetReadDeadline(time.Now().Add(90 * time.Second))
	conn.SetPongHandler(func(string) error {
		_ = conn.SetReadDeadline(time.Now().Add(90 * time.Second))
		return nil
	})
	for {
		_, msg, err := conn.ReadMessage()
		if err != nil {
			return
		}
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
			a.DB.Model(&Server{}).Where("id = ?", serverID).Updates(map[string]any{
				"hostname":      rp.HostInfo.Hostname,
				"os":            rp.HostInfo.OS + " " + rp.HostInfo.Platform,
				"arch":          rp.HostInfo.Arch,
				"agent_version": rp.AgentVer,
				"cpu_model":     rp.HostInfo.CPUModel, "cpu_cores": rp.HostInfo.CPUCores,
				"mem_total": rp.HostInfo.MemTotal, "boot_time": rp.HostInfo.BootTime,
				"ipv4":   rp.HostInfo.IPv4,
				"ipv6":   rp.HostInfo.IPv6,
				"status": "online",
			})
		case proto.MsgHeartbeat:
			a.Hub.Touch(serverID)
			now := time.Now()
			a.DB.Model(&Server{}).Where("id = ?", serverID).Updates(map[string]any{
				"status": "online", "last_heartbeat": &now,
			})
		case proto.MsgMetrics:
			var m proto.MetricsPayload
			if err := json.Unmarshal(env.Payload, &m); err != nil {
				continue
			}
			a.Hub.Touch(serverID)
			memUsage := 0.0
			if m.MemTotal > 0 {
				memUsage = float64(m.MemUsed) / float64(m.MemTotal) * 100
			}
			diskUsage := 0.0
			if len(m.Disks) > 0 {
				diskUsage = m.Disks[0].Usage
			}
			a.DB.Create(&ServerMetric{
				ServerID: serverID, CPUUsage: m.CPUUsage,
				MemoryUsage: memUsage, DiskUsage: diskUsage,
				NetworkRx: m.NetTotalRx, NetworkTx: m.NetTotalTx,
				Load1: m.Load1, Load5: m.Load5, Load15: m.Load15,
				CreatedAt: time.Now(),
			})
			// Latest full snapshot for the detail page (procs/disks/netspeed).
			a.DB.Model(&Server{}).Where("id = ?", serverID).Update("last_metrics", string(env.Payload))
		case proto.MsgExecResult:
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
		}
	}
}

// handleBrowserTerminal browser terminal WS: Master relays, never stores SSH creds.
func (a *App) handleBrowserTerminal(c *gin.Context) {
	serverID := c.Param("serverID")
	session := c.Query("session")
	if session == "" {
		session = serverID + "-default"
	}
	bconn, err := upgrader.Upgrade(c.Writer, c.Request, nil)
	if err != nil {
		return
	}
	defer bconn.Close()
	a.logTerminal(c, serverID, session, "terminal open")
	defer a.logTerminal(c, serverID, session, "terminal close")

	_ = a.Hub.Send(serverID, proto.CmdTerminal, map[string]any{"session": session, "op": "open"})

	ch, unsub := a.Hub.SubscribeTerminal(session)
	defer unsub()
	defer func() { _ = a.Hub.Send(serverID, proto.CmdTerminal, map[string]any{"session": session, "op": "close"}) }()

	go func() {
		for {
			_, msg, err := bconn.ReadMessage()
			if err != nil {
				return
			}
			_ = a.Hub.Send(serverID, proto.CmdTerminal, map[string]any{"session": session, "op": "input", "data": string(msg)})
		}
	}()
	for data := range ch {
		_ = bconn.SetWriteDeadline(time.Now().Add(10 * time.Second))
		if err := bconn.WriteMessage(websocket.TextMessage, data); err != nil {
			return
		}
	}
}
