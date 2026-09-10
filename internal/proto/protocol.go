// Package proto defines the versioned WebSocket/HTTPS protocol between Master and Agent.
// Reuse: Nezha-style agent-report + master-dispatch, gopsutil collection on Agent side.
package proto

const (
	ProtocolVersion = 1
	AgentVersion    = "0.1.0"
)

// Agent -> Master message types.
const (
	MsgRegister   = "register"
	MsgHeartbeat  = "heartbeat"
	MsgMetrics    = "metrics"
	MsgExecResult = "exec_result"
	MsgLogChunk   = "log_chunk"
	MsgTerminal   = "terminal"
)

// Master -> Agent command types.
const (
	CmdExec       = "exec"
	CmdTerminal   = "terminal"
	CmdApplyFW    = "apply_firewall"
	CmdApplyRealm = "apply_realm"
	CmdFetchLogs  = "fetch_logs"
	CmdRestart    = "restart_agent"
)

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
	Timestamp     int64             `json:"ts"`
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
