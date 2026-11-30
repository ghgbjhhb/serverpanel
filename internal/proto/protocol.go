// Package proto defines the versioned WebSocket/HTTPS protocol between Master and Agent.
// Reuse: Nezha-style agent-report + master-dispatch, gopsutil collection on Agent side.
package proto

import "time"

// FirewallRule 是面板下发的单条防火墙规则（Agent 与 Master 共用）。
// Priority/Comment 为可选字段，零值/空串下不参与序列化，保持向后兼容。
type FirewallRule struct {
	Protocol  string `json:"protocol"`
	PortStart int    `json:"port_start"`
	PortEnd   int    `json:"port_end"`
	Source    string `json:"source"`
	Action    string `json:"action"`
	Enabled   bool   `json:"enabled"`
	Priority  int    `json:"priority,omitempty"`
	Comment   string `json:"comment,omitempty"`
}

const (
	ProtocolVersion = 1
	AgentVersion    = "0.8.11"
)

// Agent -> Master message types.
const (
	MsgRegister     = "register"
	MsgHeartbeat    = "heartbeat"
	MsgMetrics      = "metrics"
	MsgNetworkProbe = "network_probe"
	MsgExecResult   = "exec_result"
	MsgLogChunk     = "log_chunk"
	MsgTerminal     = "terminal"
	// MsgExecChunk 流式命令输出块（share 链接 SSE 实时返回，0.6.0+）：
	// Agent 边跑边发，Done=true 为最后一块（Exit 为进程退出码）。
	MsgExecChunk   = "exec_chunk"
	MsgApplyResult = "apply_result"
	// MsgDockerViewResult carries the read-only container snapshot reply.
	MsgDockerViewResult = "docker_view_result"
	// MsgFileOpResult 文件管理操作回执（0.5.0+，经 trace rendezvous）。
	MsgFileOpResult = "file_op_result"
	// MsgWindowsServiceResult is the receipt for an explicit SCM control request.
	MsgWindowsServiceResult = "windows_service_result"
	// MsgFirewallStatus 是 CmdFirewallInspect 的回执，携带本机防火墙实时快照。
	MsgFirewallStatus = "firewall.status"
	// MsgLogSourcesResult 是 CmdLogSources 的回执，返回本机可用日志源列表。
	MsgLogSourcesResult = "log_sources_result"
	// MsgDockerOpResult 是 CmdDockerOp 的结构化执行回执。
	MsgDockerOpResult = "docker_op_result"
	// MsgServiceControlResult 是 CmdServiceControl（统一 Linux/Windows 服务控制）的回执。
	MsgServiceControlResult = "service_control_result"
	// MsgHostInspectResult 是 CmdHostInspect（监听端口/网卡/内核只读快照）的回执。
	MsgHostInspectResult = "host_inspect_result"
	// MsgPowerOpResult 是 CmdPowerOp（系统重启/关机）的回执。
	MsgPowerOpResult = "power_op_result"
	// MsgNetDialResult 是 CmdNetDial（目标连通性拨测）的回执。
	MsgNetDialResult = "net_dial_result"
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
	// CmdApplyNetworkProbes 更新 Agent 的运营商探测目标。
	CmdApplyNetworkProbes = "apply_network_probes"
	// CmdFileOp 文件管理操作（0.5.0+）：list/read/write/mkdir/rename/delete，
	// 经 trace rendezvous 回传，单文件内容上限 2MB（base64 传输）。
	CmdFileOp = "file_op"
	// CmdWindowsServiceControl operates an explicitly named Windows service.
	CmdWindowsServiceControl = "windows_service_control"
	// CmdExecStream 流式执行一次命令（0.6.0+，share 临时链接用）：
	// 与 CmdExec 同语义（Agent 身份执行，多为 root），区别是 Agent 边跑边按
	// session 回传 MsgExecChunk，Master 以 SSE 实时转给 HTTP 调用方。
	CmdExecStream = "exec_stream"
	// CmdFirewallInspect 请求 Agent 上报本机防火墙实时状态（只读）。
	CmdFirewallInspect = "firewall.inspect"
	// CmdLogSources 请求 Agent 自动发现本机 systemd 服务、/var/log 文件、Docker 容器或 Windows 事件通道。
	CmdLogSources = "log_sources"
	// CmdDockerOp 执行白名单内的结构化 Docker / Compose 操作（不经 shell）。
	CmdDockerOp = "docker_op"
	// CmdServiceControl 统一服务控制（Linux systemd start/stop/restart/enable/disable 或 Windows SCM）。
	CmdServiceControl = "service_control"
	// CmdProbeCerts 请求 Agent 立即重测监控清单中的 TLS 证书到期时间。
	CmdProbeCerts = "probe_certs"
	// CmdHostInspect 请求 Agent 采集本机监听端口、网卡明细与内核信息（只读）。
	CmdHostInspect = "host_inspect"
	// CmdPowerOp 请求 Agent 执行经确认的系统重启或关机。
	CmdPowerOp = "power_op"
	// CmdNetDial 请求 Agent 对指定目标地址执行一次性 TCP 连通性拨测。
	CmdNetDial = "net_dial"
)

// WindowsServiceControlPayload is a confirmed Windows SCM operation.
type WindowsServiceControlPayload struct {
	Name   string `json:"name"`
	Action string `json:"action"`
}

// WindowsServiceControlResult reports whether SCM accepted the request; it
// does not guarantee that the service has reached its target state.
type WindowsServiceControlResult struct {
	Status string `json:"status"`
	Error  string `json:"error,omitempty"`
}

// FileOpPayload 文件管理操作请求（Master -> Agent）。Path/Path2 均须绝对路径。
type FileOpPayload struct {
	Op         string `json:"op"` // list | read | write | mkdir | rename | delete | stat | hash | read_chunk | write_at | chmod | replace
	Path       string `json:"path"`
	Path2      string `json:"path2,omitempty"`       // rename/replace 目标
	ContentB64 string `json:"content_b64,omitempty"` // write/write_at：base64 文件内容
	Offset     int64  `json:"offset,omitempty"`      // read_chunk/write_at 字节偏移
	Length     int    `json:"length,omitempty"`      // read_chunk 读取长度
	Mode       uint32 `json:"mode,omitempty"`        // chmod/write_at 八进制权限（0 表示默认）
}

// FileEntry 目录项。
type FileEntry struct {
	Name       string    `json:"name"`
	Size       int64     `json:"size"`
	Dir        bool      `json:"dir"`
	Mode       string    `json:"mode"`
	ModTime    time.Time `json:"mod_time"`
	IsSymlink  bool      `json:"is_symlink,omitempty"`
	LinkTarget string    `json:"link_target,omitempty"`
}

// FileOpResultPayload 文件操作回执（Agent -> Master，经 trace）。
type FileOpResultPayload struct {
	Status     string      `json:"status"` // ok | fail
	Error      string      `json:"error,omitempty"`
	Entries    []FileEntry `json:"entries,omitempty"`
	ContentB64 string      `json:"content_b64,omitempty"`
	Size       int64       `json:"size,omitempty"`
	Mode       string      `json:"mode,omitempty"`
	ModTime    *time.Time  `json:"mod_time,omitempty"`
	Truncated  bool        `json:"truncated,omitempty"`
	SHA256     string      `json:"sha256,omitempty"`
	Exists     bool        `json:"exists,omitempty"`
	IsDir      bool        `json:"is_dir,omitempty"`
}

// FetchLogsPayload 启动/停止一路日志流。0.3.0 起 Agent 支持：
// journal 源（可选 service 单元白名单）或 file 源（/var/log 白名单），
// follow=true 时持续跟随（journalctl -f / tail -F），false 只拉 backlog。
type FetchLogsPayload struct {
	Session string `json:"session"`
	Op      string `json:"op"`               // start | stop
	Source  string `json:"source,omitempty"` // journal | file | eventlog | docker
	Service string `json:"service,omitempty"`
	Path    string `json:"path,omitempty"`
	Lines   int    `json:"lines,omitempty"`
	Follow  bool   `json:"follow,omitempty"`
	Since   string `json:"since,omitempty"` // journal --since（经严格白名单校验）
	Until   string `json:"until,omitempty"` // journal --until（经严格白名单校验）
}

// LogChunkPayload Agent -> Master 的一块日志；Done=true 表示本会话结束，
// Err 非空表示启动失败/超限终止的原因（对浏览器直显）。
type LogChunkPayload struct {
	Session string `json:"session"`
	Data    string `json:"data,omitempty"`
	Done    bool   `json:"done,omitempty"`
	Err     string `json:"err,omitempty"`
}

// ExecStreamPayload Master -> Agent 的流式执行请求。Op: start | stop。
// Timeout 单次执行秒数：0=默认 30s；Agent 侧钳制到 5..60s。
type ExecStreamPayload struct {
	Session string `json:"session"`
	Op      string `json:"op"`
	Script  string `json:"script,omitempty"`
	Timeout int    `json:"timeout,omitempty"`
}

// ExecChunkPayload Agent -> Master 的一块命令输出；Done=true 为最后一块。
// Seq 数据块全局自增序号（从 1 起，重组/验丢用）；Bytes 已转发字节总数；
// Limit 输出上限字节；Signal 进程被信号杀死时的信号名（unix，如 SIGKILL）；
// DurationMs 整次执行耗时毫秒；Exit 进程退出码（-1=被超时/超限/外部停止杀掉）。
type ExecChunkPayload struct {
	Session    string `json:"session"`
	Data       string `json:"data,omitempty"`
	Seq        int    `json:"seq,omitempty"`
	Done       bool   `json:"done,omitempty"`
	Err        string `json:"err,omitempty"`
	Exit       int    `json:"exit,omitempty"`
	Signal     string `json:"signal,omitempty"`
	Truncated  bool   `json:"truncated,omitempty"`
	Bytes      int    `json:"bytes,omitempty"`
	Limit      int    `json:"limit,omitempty"`
	DurationMs int64  `json:"duration_ms,omitempty"`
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
	Token      string            `json:"token"`
	HostInfo   HostInfo          `json:"host"`
	AgentVer   string            `json:"agent_ver"`
	Features   []string          `json:"features,omitempty"`
	Connection *ConnectionReport `json:"connection,omitempty"`
}

// ConnectionReport is optional for older Agents on protocol v1.
type ConnectionReport struct {
	MasterBase    string     `json:"master_base"`
	Peer          string     `json:"peer"`
	DNS           []string   `json:"dns"`
	Failures      int        `json:"failures"`
	LastError     string     `json:"last_error,omitempty"`
	LastFailureAt *time.Time `json:"last_failure_at,omitempty"`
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
	CPUUsage       float64           `json:"cpu_usage"`
	Load1          float64           `json:"load1"`
	Load5          float64           `json:"load5"`
	Load15         float64           `json:"load15"`
	MemUsed        uint64            `json:"mem_used"`
	MemTotal       uint64            `json:"mem_total"`
	MemAvail       uint64            `json:"mem_avail"`
	SwapUsed       uint64            `json:"swap_used"`
	Disks          []DiskStat        `json:"disks"`
	NetRxBps       uint64            `json:"net_rx_bps"`
	NetTxBps       uint64            `json:"net_tx_bps"`
	NetTotalRx     uint64            `json:"net_total_rx"`
	NetTotalTx     uint64            `json:"net_total_tx"`
	DiskReadBps    uint64            `json:"disk_read_bps"`
	DiskWriteBps   uint64            `json:"disk_write_bps"`
	DiskTotalRead  uint64            `json:"disk_total_read"`
	DiskTotalWrite uint64            `json:"disk_total_write"`
	Procs          []ProcStat        `json:"procs,omitempty"`
	ServiceStatus  map[string]string `json:"services,omitempty"`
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

// CarrierProbeTarget is one ICMP target used to estimate reachability to a carrier network.
type CarrierProbeTarget struct {
	Carrier string `json:"carrier"`
	Address string `json:"address"`
}

// NetworkProbeResult summarizes a burst of ICMP echo requests to one target.
type NetworkProbeResult struct {
	Carrier   string  `json:"carrier"`
	Target    string  `json:"target"`
	Sent      int     `json:"sent"`
	Received  int     `json:"received"`
	LatencyMS float64 `json:"latency_ms"`
	Error     string  `json:"error,omitempty"`
}

// NetworkProbePayload reports a single three-carrier probe cycle.
type NetworkProbePayload struct {
	SampledAt int64                `json:"sampled_at"`
	Results   []NetworkProbeResult `json:"results"`
}

// CarrierProbeTargetsPayload updates the ICMP endpoints Agent samples per carrier.
type CarrierProbeTargetsPayload struct {
	Targets []CarrierProbeTarget `json:"targets"`
}

// FirewallLiveRule 是 Agent 从本机防火墙读取的一条实时规则。
type FirewallLiveRule struct {
	Number   int    `json:"number,omitempty"`
	Action   string `json:"action"`           // allow / deny / reject / limit
	Protocol string `json:"protocol"`         // tcp / udp / icmp / all
	Port     string `json:"port,omitempty"`   // "22", "8000:8100", ""
	Source   string `json:"source,omitempty"` // "any", "1.2.3.4", "10.0.0.0/8"
	Comment  string `json:"comment,omitempty"`
	Managed  bool   `json:"managed,omitempty"` // 是否由本面板管理
	Raw      string `json:"raw,omitempty"`
}

// FirewallInspectResult 是一次防火墙实时巡检的完整快照。
type FirewallInspectResult struct {
	Engine     string             `json:"engine"`                // ufw / firewalld / nftables / iptables / none
	Active     bool               `json:"active"`                // 防火墙是否启用/生效
	DefaultIn  string             `json:"default_in,omitempty"`  // allow / deny / reject / unknown
	DefaultOut string             `json:"default_out,omitempty"` // allow / deny / unknown
	SSHPorts   []int              `json:"ssh_ports,omitempty"`   // 探测到的本机 SSH 监听端口
	Rules      []FirewallLiveRule `json:"rules"`
	Raw        string             `json:"raw,omitempty"` // 截断至最多 16KB 的原始输出，供高级查看
	Error      string             `json:"error,omitempty"`
	ObservedAt string             `json:"observed_at"` // RFC3339
}

// LogSourcesResult 是 Agent 自动发现的日志源清单（只读）。
type LogSourcesResult struct {
	Services   []string `json:"services,omitempty"`
	Files      []string `json:"files,omitempty"`
	Containers []string `json:"containers,omitempty"`
	Channels   []string `json:"channels,omitempty"`
	Error      string   `json:"error,omitempty"`
}

// DockerOpPayload 是白名单内的结构化容器/镜像/网络/卷/Compose 操作请求。
type DockerOpPayload struct {
	Action      string `json:"action"`                 // start|stop|restart|pause|unpause|rm|image_pull|image_rm|image_prune|net_rm|vol_rm|compose_up|compose_down|compose_restart|compose_pull
	Target      string `json:"target,omitempty"`       // 容器 ID/名称、镜像名、网络/卷名或 compose 项目路径
	Force       bool   `json:"force,omitempty"`        // rm -f 等强制开关
	ProjectDir  string `json:"project_dir,omitempty"`  // compose 项目目录（绝对路径）
	ComposeYAML string `json:"compose_yaml,omitempty"` // 可选：写入 docker-compose.yml 后执行
}

// DockerOpResult 是 CmdDockerOp 的执行回执。
type DockerOpResult struct {
	Status string `json:"status"` // ok | fail
	Output string `json:"output,omitempty"`
	Error  string `json:"error,omitempty"`
}

// ServiceControlPayload 是统一服务控制请求（Linux systemd / Windows SCM）。
type ServiceControlPayload struct {
	Name   string `json:"name"`
	Action string `json:"action"` // start|stop|restart|enable|disable|pause|continue
}

// ServiceControlResult 是统一服务控制回执。
type ServiceControlResult struct {
	Status  string `json:"status"`            // ok | fail
	State   string `json:"state,omitempty"`   // active|inactive|failed|paused|pending|unknown
	Enabled string `json:"enabled,omitempty"` // enabled|disabled|static|unknown
	Error   string `json:"error,omitempty"`
}

// HostPortInfo 描述本机一个正在监听的网络端口。
type HostPortInfo struct {
	Protocol string `json:"protocol"` // tcp | tcp6 | udp | udp6
	Addr     string `json:"addr"`
	Port     int    `json:"port"`
	PID      int32  `json:"pid,omitempty"`
	Process  string `json:"process,omitempty"`
}

// HostNICInfo 描述本机一张网卡的地址与状态。
type HostNICInfo struct {
	Name  string   `json:"name"`
	MAC   string   `json:"mac,omitempty"`
	Addrs []string `json:"addrs"`
	Up    bool     `json:"up"`
}

// HostInspectResult 是 CmdHostInspect 的只读主机网络与内核快照。
type HostInspectResult struct {
	Hostname   string         `json:"hostname,omitempty"`
	OS         string         `json:"os,omitempty"`
	Platform   string         `json:"platform,omitempty"`
	Kernel     string         `json:"kernel,omitempty"`
	Arch       string         `json:"arch,omitempty"`
	Ports      []HostPortInfo `json:"ports"`
	NICs       []HostNICInfo  `json:"nics"`
	ObservedAt string         `json:"observed_at"`
	Error      string         `json:"error,omitempty"`
}

// PowerOpPayload 是经显式确认的系统电源操作请求。
type PowerOpPayload struct {
	Action string `json:"action"` // reboot | shutdown
}

// PowerOpResult 是 CmdPowerOp 的回执。
type PowerOpResult struct {
	Status string `json:"status"` // ok | fail
	Error  string `json:"error,omitempty"`
}

// NetDialPayload 是受控目标连通性拨测请求。
type NetDialPayload struct {
	Network   string `json:"network"` // tcp
	Address   string `json:"address"` // host:port
	TimeoutMS int    `json:"timeout_ms,omitempty"`
}

// NetDialResult 是 CmdNetDial 的拨测回执。
type NetDialResult struct {
	OK        bool    `json:"ok"`
	LatencyMS float64 `json:"latency_ms,omitempty"`
	Error     string  `json:"error,omitempty"`
}

// DefaultCarrierProbeTargets returns the IPv4 targets for Shanghai published by
// the icmp_targets project (one region, three probes per carrier).
func DefaultCarrierProbeTargets() []CarrierProbeTarget {
	return []CarrierProbeTarget{
		{Carrier: "telecom", Address: "101.226.94.50"},
		{Carrier: "telecom", Address: "101.226.94.13"},
		{Carrier: "telecom", Address: "101.226.94.15"},
		{Carrier: "unicom", Address: "58.246.163.108"},
		{Carrier: "unicom", Address: "58.246.163.241"},
		{Carrier: "unicom", Address: "58.246.163.246"},
		{Carrier: "mobile", Address: "117.185.117.109"},
		{Carrier: "mobile", Address: "117.185.117.5"},
		{Carrier: "mobile", Address: "117.185.117.250"},
	}
}
