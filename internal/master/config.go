package master

import "time"

// Config master 配置，环境变量覆盖文件，保持 12-factor。
type Config struct {
	ListenAddr                             string
	DataDir                                string
	TLSAddr, TLSExtraAddr, TLSCert, TLSKey string
	MigrationAgentBase                     string
	JWTSecret                              string
	PublicBase                             string
	// MCPPublicBase 面板生成 MCP 链接 URL 用的对外前缀（如 https://panel.example.com/panel-mcp），
	// 空则回退 PublicBase + /api/v1/mcp。当 MCP 经 nginx 映射到标准 443 时应配置此项。
	MCPPublicBase string
	// TrustedProxies 允许提供 X-Forwarded-* 头的反代 CIDR/白名单；
	// 为空则不信任任何代理头，ClientIP 退化为直连地址（防伪造限流/审计）。
	TrustedProxies []string
	// CORSOrigins 允许跨域的前端源（如 https://panel.example.com），
	// 为空则不开启 CORS（默认同源部署不受影响）。
	CORSOrigins []string
	// BuildVersion 构建注入的版本号（git describe），/version 对外暴露。
	BuildVersion string
	TokenTTL     time.Duration
	AuditKeep    time.Duration
	MetricKeep   time.Duration
	OfflineAfter time.Duration
	// PendingMax rendezvous 回执槽上限，超限拒绝新下发并 429。
	PendingMax int
	// PendingTTL 回执槽保留时长。
	PendingTTL time.Duration
	// PendingReap 回执槽后台回收间隔。
	PendingReap time.Duration
	// MetricsQueue metrics 异步落库队列长度，满则丢弃最旧。
	MetricsQueue int
	// LoginIPLimit 登录按 IP 限流（次/分钟）。
	LoginIPLimit int
	// LoginUserLimit 登录按账号限流（次/分钟）。
	LoginUserLimit int
	// APILimit 面板 API 按 IP 限流（次/分钟）。
	APILimit int
	// AutoUpgrade Agent 自动升级：register 时版本低于 Master 即自动推包
	//（节流 1 小时/台）。--auto-upgrade / AUTO_UPGRADE 可关，手动口不受影响。
	AutoUpgrade bool
}

func DefaultConfig() Config {
	return Config{
		ListenAddr:     ":8080",
		DataDir:        "./data",
		TokenTTL:       4 * time.Hour,
		AuditKeep:      90 * 24 * time.Hour,
		MetricKeep:     7 * 24 * time.Hour,
		OfflineAfter:   60 * time.Second,
		PendingMax:     1024,
		PendingTTL:     10 * time.Minute,
		PendingReap:    time.Minute,
		MetricsQueue:   4096,
		LoginIPLimit:   10,
		LoginUserLimit: 20,
		APILimit:       600,
		AutoUpgrade:    true,
	}
}
