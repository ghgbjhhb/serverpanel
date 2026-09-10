package master

import "time"

// Config master 配置，环境变量覆盖文件，保持 12-factor。
type Config struct {
	ListenAddr   string
	DataDir      string
	JWTSecret    string
	TokenTTL     time.Duration
	AuditKeep    time.Duration
	MetricKeep   time.Duration
	OfflineAfter time.Duration
}

func DefaultConfig() Config {
	return Config{
		ListenAddr:   ":8080",
		DataDir:      "./data",
		TokenTTL:     12 * time.Hour,
		AuditKeep:    90 * 24 * time.Hour,
		MetricKeep:   7 * 24 * time.Hour,
		OfflineAfter: 60 * time.Second,
	}
}
