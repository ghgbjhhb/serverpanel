package master

import (
	"encoding/json"
	"time"
)

// Models mirror spec section 38. Tokens/passwords stored hashed only.
type User struct {
	ID           uint       `gorm:"primaryKey" json:"id"`
	Username     string     `gorm:"uniqueIndex;size:64" json:"username"`
	PasswordHash string     `gorm:"size:255" json:"-"`
	Status       string     `gorm:"size:16;default:active" json:"status"`
	LastLogin    *time.Time `json:"last_login"`
	MustChange   bool       `json:"must_change"`
	TokenVersion uint       `gorm:"not null;default:0" json:"-"`
	MFAEnabled   bool       `gorm:"not null;default:false" json:"mfa_enabled"`
	MFASecret    string     `json:"-"`
	MFAPending   string     `json:"-"`
	MFAPendingAt *time.Time `json:"-"`
	MFALastStep  int64      `gorm:"not null;default:0" json:"-"`
	CreatedAt    time.Time  `json:"created_at"`
	UpdatedAt    time.Time  `json:"updated_at"`
}

// ApplyRecord 分模块下发回执：每个 kind 独立保存状态/消息/更新时间，
// 避免单列 last_apply 被后到的模块回执互相覆盖。
type ApplyRecord struct {
	Status    string `json:"status"`
	Message   string `json:"message"`
	UpdatedAt string `json:"updated_at"`
}

type Server struct {
	ID                  string                 `gorm:"primaryKey;size:36" json:"id"`
	Name                string                 `gorm:"size:128" json:"name"`
	Hostname            string                 `gorm:"size:128" json:"hostname"`
	IPv4                string                 `gorm:"size:64" json:"ipv4"`
	IPv6                string                 `gorm:"size:128" json:"ipv6"`
	OS                  string                 `gorm:"size:64" json:"os"`
	Arch                string                 `gorm:"size:32" json:"arch"`
	AgentVersion        string                 `gorm:"size:32" json:"agent_version"`
	AgentFeatures       string                 `gorm:"type:text" json:"-"`
	CPUModel            string                 `gorm:"size:128" json:"cpu_model"`
	CPUCores            int                    `json:"cpu_cores"`
	MemTotal            uint64                 `json:"mem_total"`
	BootTime            uint64                 `json:"boot_time"`
	Status              string                 `gorm:"size:16;default:offline" json:"status"`
	Group               string                 `gorm:"column:group_name;size:64" json:"group"`
	Tags                []string               `gorm:"serializer:json;type:text" json:"tags"`
	Note                string                 `gorm:"size:255" json:"note"`
	LastApply           string                 `gorm:"size:255" json:"last_apply"`
	LastApplyByKindJSON string                 `gorm:"column:last_apply_by_kind;type:text" json:"-"`
	LastApplyByKind     map[string]ApplyRecord `gorm:"-" json:"last_apply_by_kind,omitempty"`
	LastMetrics         string                 `gorm:"type:text" json:"-"`
	LastMetricsView     json.RawMessage        `gorm:"-" json:"last_metrics,omitempty"`
	// Capabilities 运行时能力标记（不入库）：前端据此选择流式或回退通道。
	Capabilities map[string]bool `gorm:"-" json:"capabilities,omitempty"`
	// Probes 最近三网探测摘要（不入库）：前端总览卡片/状态大屏直显
	Probes map[string]ProbeSummary `gorm:"-" json:"probes,omitempty"`
	// 流量限额与预警保护（0 表示不限额，AlertPct 缺省 80%）
	TrafficLimitGB  float64 `gorm:"default:0" json:"traffic_limit_gb"`
	TrafficAlertPct int     `gorm:"default:80" json:"traffic_alert_pct"`
	// 计费周期与口径：重置日 1-31（<=0 按 1），模式 rx_tx/tx/max，校准偏移 >=0（GB）。
	TrafficResetDay    int        `gorm:"default:1" json:"traffic_reset_day"`
	TrafficBillingMode string     `gorm:"size:16;default:rx_tx" json:"traffic_billing_mode"`
	TrafficOffsetGB    float64    `gorm:"default:0" json:"traffic_offset_gb"`
	LastHeartbeat      *time.Time `json:"last_heartbeat"`
	CreatedAt          time.Time  `json:"created_at"`
	UpdatedAt          time.Time  `json:"updated_at"`
}

type ProbeSummary struct {
	LatencyMS   float64 `json:"latency_ms"`
	LossPercent float64 `json:"loss_percent"`
}

type AgentToken struct {
	ID        uint       `gorm:"primaryKey" json:"id"`
	ServerID  string     `gorm:"index;size:36" json:"server_id"`
	TokenHash string     `gorm:"size:128" json:"-"`
	ExpiresAt *time.Time `json:"expires_at"`
	RevokedAt *time.Time `json:"revoked_at"`
	CreatedAt time.Time  `json:"created_at"`
}

type ServerMetric struct {
	ID          uint      `gorm:"primaryKey" json:"id"`
	ServerID    string    `gorm:"size:36;index:idx_metrics_sid_ts,priority:1" json:"server_id"`
	CPUUsage    float64   `json:"cpu_usage"`
	MemoryUsage float64   `json:"memory_usage"`
	DiskUsage   float64   `json:"disk_usage"`
	NetworkRx   uint64    `json:"network_rx"`
	NetworkTx   uint64    `json:"network_tx"`
	DiskRead    uint64    `json:"disk_read"`
	DiskWrite   uint64    `json:"disk_write"`
	Load1       float64   `json:"load1"`
	Load5       float64   `json:"load5"`
	Load15      float64   `json:"load15"`
	CreatedAt   time.Time `gorm:"index:idx_metrics_sid_ts,priority:2;index" json:"created_at"`
}

// NetworkProbeSample stores one ICMP burst per server and carrier.
type NetworkProbeSample struct {
	ID        uint      `gorm:"primaryKey" json:"id"`
	ServerID  string    `gorm:"size:36;uniqueIndex:idx_probe_sid_carrier_at,priority:1;index:idx_probe_sid_at,priority:1" json:"server_id"`
	Carrier   string    `gorm:"size:16;uniqueIndex:idx_probe_sid_carrier_at,priority:2" json:"carrier"`
	Target    string    `gorm:"size:255" json:"target"`
	Sent      int       `json:"sent"`
	Received  int       `json:"received"`
	LatencyMS float64   `json:"latency_ms"`
	Error     string    `gorm:"size:255" json:"error"`
	SampledAt time.Time `gorm:"uniqueIndex:idx_probe_sid_carrier_at,priority:3;index:idx_probe_sid_at,priority:2;index:idx_probe_sampled_at" json:"sampled_at"`
}

type AuditLog struct {
	ID        uint      `gorm:"primaryKey" json:"id"`
	UserID    uint      `gorm:"index" json:"user_id"`
	ServerID  string    `gorm:"index;size:36" json:"server_id"`
	Action    string    `gorm:"size:64" json:"action"`
	Target    string    `gorm:"size:255" json:"target"`
	IP        string    `gorm:"size:64" json:"ip"`
	Status    string    `gorm:"size:16" json:"status"`
	Detail    string    `gorm:"type:text" json:"detail"`
	CreatedAt time.Time `gorm:"index" json:"created_at"`
}

type Backup struct {
	ID        uint      `gorm:"primaryKey" json:"id"`
	Filename  string    `gorm:"size:255" json:"filename"`
	Version   string    `gorm:"size:32" json:"version"`
	Size      int64     `json:"size"`
	CreatedAt time.Time `json:"created_at"`
}

type Settings struct {
	ID         uint    `gorm:"primaryKey" json:"id"`
	CPUWarn    float64 `json:"cpu_warn"`
	MemWarn    float64 `json:"mem_warn"`
	DiskWarn   float64 `json:"disk_warn"`
	OfflineSec int     `json:"offline_sec"`
	// AlertStreak 告警去抖：连续 N 次采样超限才触发、连续 N 次恢复才解除（1-10，默认 2）。
	AlertStreak int `json:"alert_streak"`
	// CertWarnDays 站点证书到期告警阈值（天，默认 30；0.4.0+）。
	CertWarnDays int `json:"cert_warn_days"`
	// MuteUntil 维护静默窗口：此前不触发新告警（恢复判定不受影响）。
	MuteUntil  *time.Time `json:"mute_until"`
	WebhookURL string     `gorm:"size:512" json:"webhook_url"`
	FrpsAddr   string     `gorm:"size:255" json:"frps_addr"`
	FrpsToken  string     `gorm:"size:255" json:"frps_token"`
	// Timezone 全局显示时区（IANA，如 Asia/Shanghai），默认上海；只影响展示层时间换算。
	Timezone     string `gorm:"size:64" json:"timezone"`
	ProbeTelecom string `gorm:"size:255" json:"probe_telecom"`
	ProbeUnicom  string `gorm:"size:255" json:"probe_unicom"`
	ProbeMobile  string `gorm:"size:255" json:"probe_mobile"`
	// 邮件通知（SMTP）：密码只存库不回显；LoginNotify 开启后登录成功即发邮件。
	SmtpHost    string `gorm:"size:255" json:"smtp_host"`
	SmtpPort    int    `json:"smtp_port"`
	SmtpUser    string `gorm:"size:255" json:"smtp_user"`
	SmtpPass    string `gorm:"size:255" json:"smtp_pass"`
	SmtpFrom    string `gorm:"size:255" json:"smtp_from"`
	NotifyMail  string `gorm:"size:255" json:"notify_mail"`
	LoginNotify bool   `json:"login_notify"`
}

type AlertEvent struct {
	ID       uint   `gorm:"primaryKey" json:"id"`
	ServerID string `gorm:"index;size:36" json:"server_id"`
	Kind     string `gorm:"size:16;index" json:"kind"`
	// Sub 同类告警的子键（服务告警=服务名），实现同名多实例独立去重/恢复。
	// 回显给前端用于按子键重试升级等；灾备版本号等敏感信息不在此字段。
	Sub        string     `gorm:"size:128" json:"sub,omitempty"`
	Message    string     `gorm:"size:255" json:"message"`
	Value      float64    `json:"value"`
	Status     string     `gorm:"size:16;index" json:"status"`
	CreatedAt  time.Time  `json:"created_at"`
	UpdatedAt  time.Time  `gorm:"autoUpdateTime:false" json:"updated_at"`
	ResolvedAt *time.Time `json:"resolved_at"`
}

// AlertStreak 告警去抖计数持久化（key = serverID|kind）：Master 重启后
// 去抖窗口不归零，持续超限的指标不会因重启白等 N 个周期才告警。
type AlertStreak struct {
	Key string `gorm:"primaryKey;size:160"`
	N   int
}

// AllModels is the single place to add new module models.
func AllModels() []any {
	return []any{
		&User{}, &MFARecoveryCode{}, &Server{}, &AgentToken{}, &ServerMetric{},
		&AuditLog{}, &Backup{}, &Settings{}, &AlertEvent{}, &AlertStreak{},
		&ShareLink{}, &MCPLink{}, &NetworkProbeSample{}, &TaskRecord{}, &AgentConnectionRecord{}, &AutomationRule{}, &VPSAsset{},
	}
}
