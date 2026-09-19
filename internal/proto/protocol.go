// Package proto defines the versioned WebSocket/HTTPS protocol between Master and Agent.
// Reuse: Nezha-style agent-report + master-dispatch, gopsutil collection on Agent side.
package proto

const (
	ProtocolVersion = 1
	AgentVersion    = "0.4.0"
)

// Agent -> Master message types.
const (
	MsgRegister   = "register"
	MsgHeartbeat  = "heartbeat"
	MsgMetrics    = "metrics"
	MsgExecResult = "exec_result"
	MsgLogChunk   = "log_chunk"
	MsgTerminal   = "terminal"
	MsgApplyResult = "apply_result"
	// MsgDockerViewResult carries the read-only container snapshot reply.
	MsgDockerViewResult = "docker_view_result"
)

// Master -> Agent command types.
const (
	CmdExec       = "exec"
	CmdTerminal   = "terminal"
	CmdApplyFW    = "apply_firewall"
	CmdApplyRealm = "apply_realm"
	CmdApplyFRP   = "apply_frp"
	CmdFetchLogs  = "fetch_logs"
	CmdRestart    = "restart_agent"
	CmdUpgrade    = "upgrade_agent"
	// CmdDockerView asks the Agent for a read-only container snapshot.
	CmdDockerView = "docker_view"
	// CmdApplyServices 下发该机要盯的 systemd 服务清单（0.4.0+）；
	// 空清单表示恢复内置默认列表。
	CmdApplyServices = "apply_services"
	// CmdApplyCerts 下发该机要探测到期时间的站点证书域名清单（0.4.0+）。
	CmdApplyCerts = "apply_certs"
)

// FetchLogsPayload 启动/停止一路日志流。0.3.0 起 Agent 支持：
// journal 源（可选 service 单元白名单）或 file 源（/var/log 白名单），
// follow=true 时持续跟随（journalctl -f / tail -F），false 只拉 backlog。
type FetchLogsPayload struct {
	Session string `json:"session"`
	Op      string `json:"op"` // start | stop
	Source  string `json:"source,omitempty"` // journal | file
	Service string `json:"service,omitempty"`
	Path    string `json:"path,omitempty"`
	Lines   int    `json:"lines,omitempty"`
	Follow  bool   `json:"follow,omitempty"`
}

// LogChunkPayload Agent -> Master 的一块日志；Done=true 表示本会话结束，
// Err 非空表示启动失败/超限终止的原因（对浏览器直显）。
type LogChunkPayload struct {
	Session string `json:"session"`
	Data    string `json:"data,omitempty"`
	Done    bool   `json:"done,omitempty"`
	Err     string `json:"err,omitempty"`
}

// Envelope is the common frame; unknown types are ignored for forward compat.
type Envelope struct {
	Version  string `json:"v"`
	Type     string `json:"type"`
	ServerID string `json:"server_id,omitempty"`
	TraceID  string `json:"trace_id,omitempty"`
	Payload  any    `json:"payload,omitempty"`
}

// RegisterPayload is sent by Agent on first connect.
type RegisterPayload struct {
	Token    string   `json:"token"`
	HostInfo HostInfo `json:"host"`
	AgentVer string   `json:"agent_ver"`
}

// HostInfo static host facts.
type HostInfo struct {
	Hostname  string `json:"hostname"`
	OS        string `json:"os"`
	Platform  string `json:"platform"`
	Kernel    string `json:"kernel"`
	Arch      string `json:"arch"`
	CPUModel  string `json:"cpu_model"`
	CPUCores  int    `json:"cpu_cores"`
	MemTotal  uint64 `json:"mem_total"`
	SwapTotal uint64 `json:"swap_total"`
	IPv4      string `json:"ipv4"`
	IPv6      string `json:"ipv6"`
	BootTime  uint64 `json:"boot_time"`
}

// MetricsPayload periodic sample (default 15s, configurable).
type MetricsPayload struct {
	CPUUsage      float64           `json:"cpu_usage"`
	Load1         float64           `json:"load1"`
	Load5         float64           `json:"load5"`
	Load15        float64           `json:"load15"`
	MemUsed       uint64            `json:"mem_used"`
	MemTotal      uint64            `json:"mem_total"`
	MemAvail      uint64            `json:"mem_avail"`
	SwapUsed      uint64            `json:"swap_used"`
	Disks         []DiskStat        `json:"disks"`
	NetRxBps      uint64            `json:"net_rx_bps"`
	NetTxBps      uint64            `json:"net_tx_bps"`
	NetTotalRx    uint64            `json:"net_total_rx"`
	NetTotalTx    uint64            `json:"net_total_tx"`
	Procs         []ProcStat        `json:"procs,omitempty"`
	ServiceStatus map[string]string `json:"services,omitempty"`
	// CertExpiry 站点证书剩余天数（domain -> days；-1 表示探测失败），0.4.0+。
	CertExpiry map[string]int `json:"cert_expiry,omitempty"`
	Timestamp  int64          `json:"ts"`
}

// DiskStat per mountpoint.
type DiskStat struct {
	Path   string  `json:"path"`
	FSType string  `json:"fstype"`
	Total  uint64  `json:"total"`
	Used   uint64  `json:"used"`
	Free   uint64  `json:"free"`
	Usage  float64 `json:"usage"`
}

// ProcStat process snapshot (Top N truncated by sender).
type ProcStat struct {
	PID  int32   `json:"pid"`
	User string  `json:"user"`
	Name string  `json:"name"`
	Cmd  string  `json:"cmd"`
	CPU  float64 `json:"cpu"`
	Mem  float32 `json:"mem"`
}
