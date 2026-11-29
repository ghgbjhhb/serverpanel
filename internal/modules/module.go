// Package modules defines the pluggable module interface.
// New features implement Module and register; main router stays untouched.
package modules

import (
	"net/http"
	"sort"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
)

// CheckServerCapability is supplied by Master and must allow supported offline
// and legacy agents. A nil callback preserves standalone module behavior.
var CheckServerCapability func(serverID, feature string) (bool, error)

// RequireServerCapability checks before saving configuration or requesting a push.
func RequireServerCapability(c *gin.Context, serverID, feature string) bool {
	if serverID == "" || CheckServerCapability == nil {
		return true
	}
	allowed, err := CheckServerCapability(serverID, feature)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to check agent capability"})
		return false
	}
	if !allowed {
		c.JSON(http.StatusBadRequest, gin.H{"error": "agent does not support " + feature, "code": "unsupported"})
		return false
	}
	return true
}

// Module is a pluggable business module.
type Module interface {
	Name() string
	RegisterRoutes(rg *gin.RouterGroup)
}

// ServerSyncer 是可选生命周期接口：Agent（重）连接后把该模块的配置推送给机器。
// 未实现该接口的模块不会被 Master 的 pushAgentConfig 调用。
type ServerSyncer interface {
	PushServer(serverID string) error
}

// ServerCleaner 是可选生命周期接口：删除机器时在同一事务内清理模块自己的数据。
// 未实现该接口的模块不参与删除清理。
type ServerCleaner interface {
	DeleteServerData(tx *gorm.DB, serverID string) error
}

var registry = map[string]Module{}

// Register adds a module (idempotent: same name replaces, keeps tests safe).
func Register(m Module) {
	registry[m.Name()] = m
}

// All returns registered modules, sorted by name for deterministic behavior.
func All() []Module {
	out := make([]Module, 0, len(registry))
	for _, m := range registry {
		out = append(out, m)
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Name() < out[j].Name() })
	return out
}

// Reset clears the registry (tests only).
func Reset() {
	registry = map[string]Module{}
}
