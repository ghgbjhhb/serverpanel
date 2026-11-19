// Package modules defines the pluggable module interface.
// New features implement Module and register; main router stays untouched.
package modules

import (
	"net/http"

	"github.com/gin-gonic/gin"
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

var registry = map[string]Module{}

// Register adds a module (idempotent: same name replaces, keeps tests safe).
func Register(m Module) {
	registry[m.Name()] = m
}

// All returns registered modules.
func All() []Module {
	out := make([]Module, 0, len(registry))
	for _, m := range registry {
		out = append(out, m)
	}
	return out
}

// Reset clears the registry (tests only).
func Reset() {
	registry = map[string]Module{}
}
