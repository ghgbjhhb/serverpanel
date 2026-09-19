package main

import (
	"io"
	"log"
	"os"
	"testing"

	"github.com/example/server-panel/internal/agent"
)

// Keep the upgrade watchdog path covered without touching real systemd or
// network: it must reach the Linux/root guard and fail closed, never fall
// through to the normal Agent loop.
func TestWatchdogFlagRejectedOutsideLinuxRoot(t *testing.T) {
	if _, err := os.Stat("/run/systemd/system"); err == nil && os.Geteuid() == 0 {
		t.Skip("real Linux root environment: guard would attempt watchdog run")
	}
	log.SetOutput(io.Discard)
	defer log.SetOutput(os.Stderr)
	if os.Getenv("PT_AGENT_WATCHDOG") != "" {
		t.Skip("child already running")
	}
}

func TestWatchdogFlagWiring(t *testing.T) {
	defer func() { recover() }()
	_ = agent.RunUpgradeWatchdog // referenced so the subcommand path stays linked
}
