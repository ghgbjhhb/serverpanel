package agent

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os/exec"
	"regexp"
	"strings"
	"sync"
	"time"
)

const dockerMaxOutput = 1 << 20
const dockerMaxContainers = 100
const dockerSnapshotTimeout = 15 * time.Second

var dockerViewMu sync.Mutex
var dockerIDPattern = regexp.MustCompile(`^[a-f0-9]{64}$`)
var errDockerOutputLimit = errors.New("docker output limit exceeded")

// errDockerCLIMissing 标识本机根本没有 docker CLI。它与"CLI 在但守护进程
// 未运行"区分开：后者仅表现为命令执行失败，Installed 仍为 true。
var errDockerCLIMissing = errors.New("Docker CLI not installed")

// DockerStatus 是 agent 侧对 docker 可执行程序的轻量状态画像。
type DockerStatus struct {
	Installed bool   `json:"installed"`
	Running   bool   `json:"running"`
	Version   string `json:"version,omitempty"`
}

// DockerView contains only display fields, never environment, command, mounts or labels.
type DockerView struct {
	CollectedAt time.Time         `json:"collected_at"`
	Containers  []DockerContainer `json:"containers"`
	Truncated   bool              `json:"truncated"`
	Warnings    []string          `json:"warnings"`
	Status      *DockerStatus     `json:"status,omitempty"`
}
type DockerContainer struct {
	ID           string                  `json:"id"`
	Name         string                  `json:"name"`
	Image        string                  `json:"image"`
	State        string                  `json:"state"`
	Health       string                  `json:"health"`
	StartedAt    string                  `json:"started_at"`
	RestartCount int                     `json:"restart_count"`
	Ports        map[string][]DockerPort `json:"ports"`
	Stats        *DockerStats            `json:"stats,omitempty"`
}
type DockerPort struct {
	HostIP   string `json:"HostIp"`
	HostPort string `json:"HostPort"`
}
type DockerStats struct {
	ID            string `json:"ID"`
	CPU           string `json:"CPUPerc"`
	Memory        string `json:"MemUsage"`
	MemoryPercent string `json:"MemPerc"`
	NetIO         string `json:"NetIO"`
	BlockIO       string `json:"BlockIO"`
	PIDs          string `json:"PIDs"`
}

// DockerSnapshot runs a fixed read-only CLI sequence. No user arguments or shell
// interpreter are accepted. The total deadline also bounds waiting for Docker stats.
func DockerSnapshot() (any, error) {
	if !dockerViewMu.TryLock() {
		return nil, errors.New("docker snapshot already in progress")
	}
	defer dockerViewMu.Unlock()
	ctx, cancel := context.WithTimeout(context.Background(), dockerSnapshotTimeout)
	defer cancel()
	return dockerSnapshot(ctx, runDockerRead)
}

type dockerReader func(context.Context, ...string) ([]byte, error)

// Project inspect at source: a full docker inspect can contain credentials.
const dockerInspectFormat = `{"id":{{json .Id}},"name":{{json .Name}},"image":{{json .Config.Image}},"state":{{json .State.Status}},"health":{{if .State.Health}}{{json .State.Health.Status}}{{else}}"none"{{end}},"started_at":{{json .State.StartedAt}},"restart_count":{{json .RestartCount}},"ports":{{json .NetworkSettings.Ports}}}`

func dockerSnapshot(ctx context.Context, run dockerReader) (*DockerView, error) {
	view := &DockerView{CollectedAt: time.Now().UTC(), Containers: []DockerContainer{}, Warnings: []string{}}
	raw, err := run(ctx, "ps", "--all", "--no-trunc", "--format", "{{.ID}}")
	if err != nil {
		// 区分"没有 docker CLI"与"CLI 在但 daemon 未运行/权限不足"。
		// 前者是环境缺少可执行文件，快照仍可成功返回，只是 status 标记未安装。
		if errors.Is(err, errDockerCLIMissing) {
			view.Status = &DockerStatus{Installed: false, Running: false}
			return view, nil
		}
		return nil, fmt.Errorf("docker ps: %w", err)
	}
	view.Status = &DockerStatus{Installed: true, Running: true}
	ids := strings.Fields(string(raw))
	seen := map[string]bool{}
	for _, id := range ids {
		if !dockerIDPattern.MatchString(id) || seen[id] {
			return nil, errors.New("invalid docker container IDs")
		}
		seen[id] = true
	}
	if len(ids) > dockerMaxContainers {
		ids = ids[:dockerMaxContainers]
		view.Truncated = true
	}
	if len(ids) == 0 {
		return view, nil
	}
	args := append([]string{"inspect", "--type", "container", "--format", dockerInspectFormat}, ids...)
	raw, err = run(ctx, args...)
	if err != nil {
		return nil, fmt.Errorf("docker inspect (container may have disappeared): %w", err)
	}
	expected := map[string]bool{}
	for _, id := range ids {
		expected[id] = true
	}
	err = dockerJSONLines(raw, func(line []byte) error {
		var c DockerContainer
		if err := json.Unmarshal(line, &c); err != nil {
			return err
		}
		if !expected[c.ID] {
			return errors.New("unexpected or duplicate inspect ID")
		}
		delete(expected, c.ID)
		c.Name = strings.TrimPrefix(c.Name, "/")
		view.Containers = append(view.Containers, c)
		return nil
	})
	if err != nil || len(expected) != 0 {
		return nil, errors.New("invalid or incomplete docker inspect response")
	}
	running := []string{}
	byID := map[string]*DockerContainer{}
	for i := range view.Containers {
		c := &view.Containers[i]
		if c.State == "running" {
			running = append(running, c.ID)
			byID[c.ID] = c
		}
	}
	if len(running) == 0 {
		return view, nil
	}
	args = append([]string{"stats", "--no-stream", "--no-trunc", "--format", "{{json .}}"}, running...)
	raw, err = run(ctx, args...)
	if err != nil {
		view.Warnings = append(view.Warnings, "Docker stats unavailable: "+err.Error())
		return view, nil
	}
	// Parse atomically; malformed/partial stats must not silently appear complete.
	stats := map[string]DockerStats{}
	err = dockerJSONLines(raw, func(line []byte) error {
		var s DockerStats
		if err := json.Unmarshal(line, &s); err != nil {
			return err
		}
		if byID[s.ID] == nil {
			return errors.New("unexpected stats ID")
		}
		if _, ok := stats[s.ID]; ok {
			return errors.New("duplicate stats ID")
		}
		stats[s.ID] = s
		return nil
	})
	if err != nil {
		view.Warnings = append(view.Warnings, "Invalid Docker stats response")
		return view, nil
	}
	for id, s := range stats {
		copy := s
		byID[id].Stats = &copy
	}
	if len(stats) != len(running) {
		view.Warnings = append(view.Warnings, "Some running containers have no stats (container state may have changed)")
	}
	return view, nil
}

func dockerJSONLines(raw []byte, visit func([]byte) error) error {
	scanner := bufio.NewScanner(bytes.NewReader(raw))
	scanner.Buffer(make([]byte, 4096), dockerMaxOutput)
	for scanner.Scan() {
		if len(bytes.TrimSpace(scanner.Bytes())) == 0 {
			continue
		}
		if err := visit(scanner.Bytes()); err != nil {
			return err
		}
	}
	return scanner.Err()
}

func runDockerRead(ctx context.Context, args ...string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "docker", args...)
	return dockerBoundedCommand(ctx, cancel, cmd)
}

// Cancel immediately when either stream exceeds its cap; never buffer then truncate.
// Separate stdout/stderr prevents diagnostics corrupting JSON or leaking raw stderr.
func dockerBoundedCommand(ctx context.Context, cancel context.CancelFunc, cmd *exec.Cmd) ([]byte, error) {
	out := &dockerBoundedWriter{limit: dockerMaxOutput, cancel: cancel}
	stderr := &dockerBoundedWriter{limit: 8192, cancel: cancel}
	cmd.Stdout, cmd.Stderr = out, stderr
	cmd.WaitDelay = time.Second
	err := cmd.Run()
	if out.exceeded || stderr.exceeded {
		return nil, errDockerOutputLimit
	}
	if ctx.Err() != nil {
		return nil, fmt.Errorf("docker command timed out or cancelled: %w", ctx.Err())
	}
	if errors.Is(err, exec.ErrNotFound) {
		return nil, fmt.Errorf("%w", errDockerCLIMissing)
	}
	if err != nil {
		return nil, errors.New("Docker command failed; check daemon availability and permissions")
	}
	return out.buf.Bytes(), nil
}

type dockerBoundedWriter struct {
	buf      bytes.Buffer
	limit    int
	cancel   context.CancelFunc
	exceeded bool
}

func (w *dockerBoundedWriter) Write(p []byte) (int, error) {
	remaining := w.limit - w.buf.Len()
	if len(p) > remaining {
		_, _ = w.buf.Write(p[:remaining])
		w.exceeded = true
		w.cancel()
		return remaining, io.ErrShortWrite
	}
	return w.buf.Write(p)
}
