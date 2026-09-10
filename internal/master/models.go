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
	CreatedAt    time.Time  `json:"created_at"`
	UpdatedAt    time.Time  `json:"updated_at"`
}

type Server struct {
	ID              string          `gorm:"primaryKey;size:36" json:"id"`
	Name            string          `gorm:"size:128" json:"name"`
	Hostname        string          `gorm:"size:128" json:"hostname"`
	IPv4            string          `gorm:"size:64" json:"ipv4"`
	IPv6            string          `gorm:"size:128" json:"ipv6"`
	OS              string          `gorm:"size:64" json:"os"`
	Arch            string          `gorm:"size:32" json:"arch"`
	AgentVersion    string          `gorm:"size:32" json:"agent_version"`
	CPUModel        string          `gorm:"size:128" json:"cpu_model"`
	CPUCores        int             `json:"cpu_cores"`
	MemTotal        uint64          `json:"mem_total"`
	BootTime        uint64          `json:"boot_time"`
	Status          string          `gorm:"size:16;default:offline" json:"status"`
	LastMetrics     string          `gorm:"type:text" json:"-"`
	LastMetricsView json.RawMessage `gorm:"-" json:"last_metrics,omitempty"`
	LastHeartbeat   *time.Time      `json:"last_heartbeat"`
	CreatedAt       time.Time       `json:"created_at"`
	UpdatedAt       time.Time       `json:"updated_at"`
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
	ServerID    string    `gorm:"index;size:36" json:"server_id"`
	CPUUsage    float64   `json:"cpu_usage"`
	MemoryUsage float64   `json:"memory_usage"`
	DiskUsage   float64   `json:"disk_usage"`
	NetworkRx   uint64    `json:"network_rx"`
	NetworkTx   uint64    `json:"network_tx"`
	Load1       float64   `json:"load1"`
	Load5       float64   `json:"load5"`
	Load15      float64   `json:"load15"`
	CreatedAt   time.Time `gorm:"index" json:"created_at"`
}

type FirewallRule struct {
	ID        uint      `gorm:"primaryKey" json:"id"`
	ServerID  string    `gorm:"index;size:36" json:"server_id"`
	Protocol  string    `gorm:"size:16" json:"protocol"`
	PortStart int       `json:"port_start"`
	PortEnd   int       `json:"port_end"`
	Source    string    `gorm:"size:64" json:"source"`
	Action    string    `gorm:"size:16" json:"action"`
	Comment   string    `gorm:"size:255" json:"comment"`
	Enabled   bool      `json:"enabled"`
	CreatedAt time.Time `json:"created_at"`
}

type RealmRule struct {
	ID         uint      `gorm:"primaryKey" json:"id"`
	ServerID   string    `gorm:"index;size:36" json:"server_id"`
	Name       string    `gorm:"size:128" json:"name"`
	Protocol   string    `gorm:"size:16" json:"protocol"`
	ListenAddr string    `gorm:"size:128" json:"listen_addr"`
	RemoteAddr string    `gorm:"size:128" json:"remote_addr"`
	Enabled    bool      `json:"enabled"`
	Status     string    `gorm:"size:32" json:"status"`
	CreatedAt  time.Time `json:"created_at"`
	UpdatedAt  time.Time `json:"updated_at"`
}

type FRPServer struct {
	ID        uint      `gorm:"primaryKey" json:"id"`
	ServerID  string    `gorm:"index;size:36" json:"server_id"`
	Name      string    `gorm:"size:128" json:"name"`
	Domain    string    `gorm:"size:255" json:"domain"`
	Port      int       `json:"port"`
	TokenHash string    `gorm:"size:128" json:"-"`
	Status    string    `gorm:"size:32" json:"status"`
	CreatedAt time.Time `json:"created_at"`
}

type FRPClient struct {
	ID            uint       `gorm:"primaryKey" json:"id"`
	Name          string     `gorm:"size:128" json:"name"`
	TokenHash     string     `gorm:"size:128" json:"-"`
	ServerID      string     `gorm:"size:36" json:"server_id"`
	ClientID      string     `gorm:"size:64" json:"client_id"`
	Status        string     `gorm:"size:32" json:"status"`
	LastHeartbeat *time.Time `json:"last_heartbeat"`
	CreatedAt     time.Time  `json:"created_at"`
}

type FRPProxy struct {
	ID         uint      `gorm:"primaryKey" json:"id"`
	ClientID   string    `gorm:"index;size:64" json:"client_id"`
	Name       string    `gorm:"size:128" json:"name"`
	Type       string    `gorm:"size:16" json:"type"`
	LocalHost  string    `gorm:"size:128" json:"local_host"`
	LocalPort  int       `json:"local_port"`
	RemotePort int       `json:"remote_port"`
	Subdomain  string    `gorm:"size:128" json:"subdomain"`
	PublicURL  string    `gorm:"size:255" json:"public_url"`
	Status     string    `gorm:"size:32" json:"status"`
	CreatedAt  time.Time `json:"created_at"`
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

// AllModels is the single place to add new module models.
func AllModels() []any {
	return []any{
		&User{}, &Server{}, &AgentToken{}, &ServerMetric{},
		&FirewallRule{}, &RealmRule{}, &FRPServer{}, &FRPClient{},
		&FRPProxy{}, &AuditLog{}, &Backup{},
	}
}
