package master

import (
	"encoding/json"
	"errors"
	"testing"

	"github.com/example/server-panel/internal/proto"
)

func TestEventLogSourceAndCapability(t *testing.T) {
	for _, channel := range []string{"Application", "System", "Security"} {
		if err := validateLogsStart("eventlog", channel, ""); err != nil {
			t.Fatalf("channel %s: %v", channel, err)
		}
	}
	for _, args := range [][2]string{{"Other", ""}, {"System", "/var/log/syslog"}} {
		if err := validateLogsStart("eventlog", args[0], args[1]); err == nil {
			t.Fatalf("unexpectedly accepted channel=%q path=%q", args[0], args[1])
		}
	}
	windows := &AgentConn{features: map[string]bool{capabilitySet: true, "logs.eventlog.snapshot.v1": true}}
	linux := &AgentConn{features: map[string]bool{capabilitySet: true, "logs.systemd.v1": true}}
	legacy := &AgentConn{features: map[string]bool{}}
	if err := windows.commandAllowedLocked(proto.CmdFetchLogs); err != nil {
		t.Fatal(err)
	}
	message := func(op, source string, follow bool) []byte {
		b, err := json.Marshal(proto.Envelope{Payload: map[string]any{"op": op, "source": source, "follow": follow}})
		if err != nil {
			t.Fatal(err)
		}
		return b
	}
	for _, tc := range []struct {
		name            string
		ac              *AgentConn
		op, source      string
		follow, allowed bool
	}{
		{"windows eventlog", windows, "start", "eventlog", false, true},
		{"windows follow rejected", windows, "start", "eventlog", true, false},
		{"windows journal rejected", windows, "start", "journal", false, false},
		{"linux eventlog rejected", linux, "start", "eventlog", false, false},
		{"legacy eventlog rejected", legacy, "start", "eventlog", false, false},
		{"legacy journal", legacy, "start", "journal", true, true},
		{"windows stop", windows, "stop", "", false, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			err := tc.ac.logCommandAllowedLocked(message(tc.op, tc.source, tc.follow))
			if tc.allowed && err != nil {
				t.Fatal(err)
			}
			if !tc.allowed && !errors.Is(err, errUnsupported) {
				t.Fatalf("expected unsupported, got %v", err)
			}
		})
	}
}
