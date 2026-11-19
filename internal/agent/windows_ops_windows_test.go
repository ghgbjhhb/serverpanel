//go:build windows

package agent

import (
	"context"
	"encoding/xml"
	"errors"
	"strings"
	"testing"
	"time"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/svc"
)

func TestWindowsEventQueryValidation(t *testing.T) {
	q, err := validateWindowsEventQuery(WindowsEventQuery{Channel: "system", Lines: 5001})
	if err != nil || q.Channel != "System" || q.Lines != 200 {
		t.Fatalf("query=%+v err=%v", q, err)
	}
	for _, q := range []WindowsEventQuery{{Channel: "System;whoami"}, {Channel: "System", Follow: true}} {
		if _, err := validateWindowsEventQuery(q); err == nil {
			t.Fatalf("accepted %+v", q)
		}
	}
}

func TestWindowsFirewallRuleIdentityAndValidation(t *testing.T) {
	r := FirewallRule{Protocol: "tcp/udp", PortStart: 80, PortEnd: 81, Source: "192.0.2.27/24", Action: "allow", Enabled: true}
	a, err := windowsFirewallSpecs(r)
	if err != nil {
		t.Fatal(err)
	}
	if len(a) != 2 || a[0].Name == a[1].Name || a[0].Source != "192.0.2.0/24" {
		t.Fatalf("unexpected specs: %+v", a)
	}
	r.Enabled = false
	b, err := windowsFirewallSpecs(r)
	if err != nil || a[0].Name != b[0].Name || a[1].Name != b[1].Name {
		t.Fatalf("identity changed: %+v %v", b, err)
	}
	r.Source = "any; Remove-NetFirewallRule *"
	if _, err := windowsFirewallSpecs(r); err == nil {
		t.Fatal("accepted injected source")
	}
	r.Source = "any"
	r.PortStart = 0
	if _, err := windowsFirewallSpecs(r); err == nil {
		t.Fatal("accepted invalid port")
	}
	if err := ChangeWindowsFirewallRule(context.Background(), r, false); err == nil || !strings.Contains(err.Error(), "confirmation") {
		t.Fatalf("confirmation error: %v", err)
	}
}

func TestWindowsServiceCommandAndStates(t *testing.T) {
	cases := []struct {
		action          string
		access, control uint32
	}{
		{"start", windows.SERVICE_START, 0},
		{"stop", windows.SERVICE_STOP, windows.SERVICE_CONTROL_STOP},
		{"pause", windows.SERVICE_PAUSE_CONTINUE, windows.SERVICE_CONTROL_PAUSE},
		{"continue", windows.SERVICE_PAUSE_CONTINUE, windows.SERVICE_CONTROL_CONTINUE},
	}
	for _, c := range cases {
		a, op, err := windowsServiceCommand(c.action)
		if err != nil || a != c.access || op != c.control {
			t.Fatalf("%s: %d %d %v", c.action, a, op, err)
		}
	}
	if _, _, err := windowsServiceCommand("restart"); err == nil {
		t.Fatal("accepted unsupported action")
	}
	for state, want := range map[svc.State]string{svc.Running: "active", svc.Stopped: "inactive", svc.StartPending: "unknown", svc.Paused: "unknown"} {
		if got := windowsServiceState(uint32(state)); got != want {
			t.Fatalf("state %d: %s", state, got)
		}
	}
}

func TestWindowsRestartServiceMock(t *testing.T) {
	for _, tc := range []struct {
		name      string
		states    []svc.State
		wantStops int
	}{
		{"running", []svc.State{svc.Running, svc.Running, svc.StopPending, svc.Stopped}, 1},
		{"already stopped", []svc.State{svc.Stopped}, 0},
		{"stopping", []svc.State{svc.StopPending, svc.Stopped}, 0},
		{"starting", []svc.State{svc.StartPending, svc.Running, svc.Stopped}, 1},
		{"paused", []svc.State{svc.Paused, svc.Stopped}, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			i, stops, starts := 0, 0, 0
			query := func() (svc.State, error) {
				if i >= len(tc.states) {
					t.Fatal("unexpected extra query")
				}
				state := tc.states[i]
				i++
				return state, nil
			}
			err := restartWindowsService(context.Background(), query, func() error { stops++; return nil }, func() error { starts++; return nil }, func(context.Context) error { return nil })
			if err != nil || stops != tc.wantStops || starts != 1 {
				t.Fatalf("stops=%d starts=%d err=%v", stops, starts, err)
			}
		})
	}
}

func TestWindowsRestartServiceFailuresMock(t *testing.T) {
	failure := errors.New("test failure")
	noop := func() error { return nil }
	wait := func(context.Context) error { return nil }
	for _, tc := range []struct {
		name        string
		query       func() (svc.State, error)
		stop, start func() error
		wait        func(context.Context) error
	}{
		{"query", func() (svc.State, error) { return 0, failure }, noop, noop, wait},
		{"stop", func() (svc.State, error) { return svc.Running, nil }, func() error { return failure }, noop, wait},
		{"start", func() (svc.State, error) { return svc.Stopped, nil }, noop, func() error { return failure }, wait},
		{"wait", func() (svc.State, error) { return svc.StopPending, nil }, noop, noop, func(context.Context) error { return failure }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if err := restartWindowsService(context.Background(), tc.query, tc.stop, tc.start, tc.wait); !errors.Is(err, failure) {
				t.Fatalf("err=%v", err)
			}
		})
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	called := false
	err := restartWindowsService(ctx, func() (svc.State, error) { called = true; return svc.Stopped, nil }, noop, noop, wait)
	if !errors.Is(err, context.Canceled) || called {
		t.Fatalf("err=%v called=%v", err, called)
	}
}

func TestWindowsServicesNativeReadOnly(t *testing.T) {
	got, err := QueryWindowsServices([]string{"EventLog", "server-panel-service-that-does-not-exist"})
	if err != nil {
		t.Fatal(err)
	}
	if got["EventLog"].Error != "" {
		t.Skipf("query not permitted: %s", got["EventLog"].Error)
	}
	if s := got["EventLog"].Status; s != "active" && s != "inactive" && s != "unknown" {
		t.Fatalf("unexpected status: %q", s)
	}
	if got["server-panel-service-that-does-not-exist"].Status != "unknown" || got["server-panel-service-that-does-not-exist"].Error == "" {
		t.Fatal("missing service should report unknown with an error")
	}
	if err := ControlWindowsService("EventLog", "invalid"); err == nil {
		t.Fatal("accepted invalid action")
	}
}

func TestWindowsEventLogNativeReadOnly(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	snapshot, err := QueryWindowsEvents(ctx, WindowsEventQuery{Channel: "System", Lines: 2})
	if err != nil {
		if errors.Is(err, context.DeadlineExceeded) {
			t.Fatal(err)
		}
		t.Skipf("system event log unavailable: %v", err)
	}
	var root struct {
		XMLName xml.Name `xml:"Events"`
	}
	if err := xml.Unmarshal([]byte(snapshot.XML), &root); err != nil {
		t.Fatalf("invalid XML: %v", err)
	}
}
