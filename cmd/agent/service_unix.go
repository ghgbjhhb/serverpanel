//go:build !windows

package main

import "github.com/example/server-panel/internal/agent"

func runAgent(a *agent.Agent) error { a.Run(); return nil }
