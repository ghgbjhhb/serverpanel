// Package modules defines the pluggable module interface.
// New features implement Module and register; main router stays untouched.
package modules

import "github.com/gin-gonic/gin"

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
