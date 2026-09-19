package agent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"reflect"
	"strings"
	"testing"
	"time"
)

const dockerTestID = "1111111111111111111111111111111111111111111111111111111111111111"
const dockerTestInspect = `{"id":"` + dockerTestID + `","name":"/web","image":"nginx","state":"running","health":"healthy","restart_count":2,"ports":{"80/tcp":[{"HostIp":"0.0.0.0","HostPort":"8080"}]}}`
const dockerTestStats = `{"ID":"` + dockerTestID + `","CPUPerc":"0.15%","MemUsage":"12MiB / 1GiB","MemPerc":"1.17%","NetIO":"1kB / 2kB","BlockIO":"0B / 0B","PIDs":"3"}`

func TestDockerSnapshot(t *testing.T) {
	calls := [][]string{}
	run := func(_ context.Context, args ...string) ([]byte, error) {
		calls = append(calls, args)
		switch args[0] {
		case "ps":
			return []byte(dockerTestID), nil
		case "inspect":
			return []byte(dockerTestInspect), nil
		case "stats":
			return []byte(dockerTestStats), nil
		default:
			t.Fatalf("unexpected command %v", args)
			return nil, nil
		}
	}
	v, err := dockerSnapshot(context.Background(), run)
	if err != nil {
		t.Fatal(err)
	}
	if len(v.Containers) != 1 || v.Containers[0].Name != "web" || v.Containers[0].Stats.CPU != "0.15%" || v.Containers[0].Ports["80/tcp"][0].HostPort != "8080" {
		t.Fatalf("bad view %+v", v)
	}
	want := [][]string{{"ps", "--all", "--no-trunc", "--format", "{{.ID}}"}, {"inspect", "--type", "container", "--format", dockerInspectFormat, dockerTestID}, {"stats", "--no-stream", "--no-trunc", "--format", "{{json .}}", dockerTestID}}
	if !reflect.DeepEqual(calls, want) {
		t.Fatalf("commands %v", calls)
	}
	for _, field := range []string{".Env", ".Cmd", ".Mounts", ".Labels"} {
		if strings.Contains(dockerInspectFormat, field) {
			t.Fatal("inspect exposes sensitive fields")
		}
	}
	raw, _ := json.Marshal(v)
	if !strings.Contains(string(raw), `"collected_at"`) {
		t.Fatal("missing timestamp")
	}
}

func TestDockerSnapshotFailures(t *testing.T) {
	for _, tt := range []struct {
		name, ps, inspect, stats string
		fail                     string
		fatal, warn              bool
	}{
		{name: "empty"},
		{name: "invalid id", ps: ";whoami", fatal: true},
		{name: "duplicate id", ps: dockerTestID + "\n" + dockerTestID, fatal: true},
		{name: "missing CLI", fail: "ps", fatal: true},
		{name: "vanished", ps: dockerTestID, fail: "inspect", fatal: true},
		{name: "missing inspect", ps: dockerTestID, fatal: true},
		{name: "malformed inspect", ps: dockerTestID, inspect: "{", fatal: true},
		{name: "wrong id", ps: dockerTestID, inspect: `{"id":"other"}`, fatal: true},
		{name: "stats timeout", ps: dockerTestID, inspect: dockerTestInspect, fail: "stats", warn: true},
		{name: "malformed stats", ps: dockerTestID, inspect: dockerTestInspect, stats: "{", warn: true},
		{name: "missing stats", ps: dockerTestID, inspect: dockerTestInspect, warn: true},
		{name: "wrong stats id", ps: dockerTestID, inspect: dockerTestInspect, stats: `{"ID":"other"}`, warn: true},
		{name: "duplicate stats", ps: dockerTestID, inspect: dockerTestInspect, stats: dockerTestStats + "\n" + dockerTestStats, warn: true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			calls := 0
			run := func(_ context.Context, args ...string) ([]byte, error) {
				calls++
				if args[0] == tt.fail {
					return nil, errors.New("unavailable")
				}
				return []byte(map[string]string{"ps": tt.ps, "inspect": tt.inspect, "stats": tt.stats}[args[0]]), nil
			}
			v, err := dockerSnapshot(context.Background(), run)
			if (err != nil) != tt.fatal {
				t.Fatalf("err=%v", err)
			}
			if !tt.fatal && (len(v.Warnings) > 0) != tt.warn {
				t.Fatalf("warnings=%v", v.Warnings)
			}
			if tt.name == "empty" && (calls != 1 || len(v.Containers) != 0) {
				t.Fatal("empty host invoked extra commands")
			}
		})
	}
}

func TestDockerSnapshotFleetCap(t *testing.T) {
	ids, lines := []string{}, []string{}
	for i := 0; i < dockerMaxContainers+10; i++ {
		id := fmt.Sprintf("%064x", i)
		ids = append(ids, id)
		if i < dockerMaxContainers {
			lines = append(lines, `{"id":"`+id+`","state":"exited"}`)
		}
	}
	run := func(_ context.Context, args ...string) ([]byte, error) {
		if args[0] == "ps" {
			return []byte(strings.Join(ids, "\n")), nil
		}
		if args[0] != "inspect" || len(args) != 5+dockerMaxContainers {
			t.Fatalf("unexpected args %v", args)
		}
		return []byte(strings.Join(lines, "\n")), nil
	}
	v, err := dockerSnapshot(context.Background(), run)
	if err != nil || !v.Truncated || len(v.Containers) != dockerMaxContainers {
		t.Fatalf("view=%+v err=%v", v, err)
	}
}

// A helper child process tests real exec cancellation and bounded pipe copying,
// without requiring Docker or executing any shell.
func TestDockerCommandHelper(t *testing.T) {
	mode := os.Getenv("DOCKER_VIEW_TEST_CHILD")
	if mode == "" {
		return
	}
	switch mode {
	case "sleep":
		time.Sleep(20 * time.Second)
	case "stdout":
		_, _ = os.Stdout.Write([]byte(strings.Repeat("x", dockerMaxOutput+65536)))
	case "stderr":
		_, _ = os.Stderr.Write([]byte(strings.Repeat("x", 16384)))
	case "ok":
		fmt.Fprint(os.Stdout, "ok")
	}
	os.Exit(0)
}
func TestDockerBoundedCommand(t *testing.T) {
	for _, mode := range []string{"ok", "sleep", "stdout", "stderr"} {
		t.Run(mode, func(t *testing.T) {
			timeout := 5 * time.Second
			if mode == "sleep" {
				timeout = 100 * time.Millisecond
			}
			ctx, cancel := context.WithTimeout(context.Background(), timeout)
			defer cancel()
			cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestDockerCommandHelper$")
			cmd.Env = append(os.Environ(), "DOCKER_VIEW_TEST_CHILD="+mode)
			start := time.Now()
			out, err := dockerBoundedCommand(ctx, cancel, cmd)
			if mode == "ok" {
				if err != nil || string(out) != "ok" {
					t.Fatalf("%q %v", out, err)
				}
				return
			}
			if err == nil || out != nil {
				t.Fatalf("expected bounded failure: %q %v", out, err)
			}
			if mode == "sleep" && (!errors.Is(err, context.DeadlineExceeded) || time.Since(start) > 3*time.Second) {
				t.Fatalf("timeout failed: %v", err)
			}
			if mode != "sleep" && !errors.Is(err, errDockerOutputLimit) {
				t.Fatalf("cap failed: %v", err)
			}
		})
	}
}
func TestDockerBoundedWriter(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	w := &dockerBoundedWriter{limit: 4, cancel: cancel}
	if _, err := w.Write([]byte("1234")); err != nil {
		t.Fatal(err)
	}
	if _, err := w.Write([]byte("5678")); err == nil || w.buf.Len() != 4 || !w.exceeded || ctx.Err() == nil {
		t.Fatal("cap not enforced")
	}
}
