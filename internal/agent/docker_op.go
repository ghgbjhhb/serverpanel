package agent

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/example/server-panel/internal/proto"
	"github.com/gorilla/websocket"
)

const (
	// dockerOpOutputLimit 是单次结构化操作回传的 stdout+stderr 合并上限。
	dockerOpOutputLimit = 256 << 10
	// dockerOpDefaultTimeout 覆盖除 image_pull 之外的全部动作。
	dockerOpDefaultTimeout = 60 * time.Second
	dockerOpPullTimeout    = 180 * time.Second
	// dockerOpComposeMaxBytes 限制可选 compose 文件体积，避免一次请求塞满内存。
	dockerOpComposeMaxBytes = 1 << 20
)

// dockerOpSem 限制并发的结构化 Docker 操作数，防止洪泛 CmdDockerOp
// 起成千 goroutine 各调 docker CLI 把 Agent 拖死。
var dockerOpSem = make(chan struct{}, 4)

var (
	// 容器/网络/卷名：首字符必须是字母或数字，不接受前导 '-'（避免被
	// docker CLI 当成额外选项），且不含空格/shell 元字符。
	dockerObjectNamePattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.-]{0,127}$`)
	// 镜像名：domain(:port)?/path(:tag)?(@sha256:digest)? 的安全子集。
	// 同样以字母数字开头，不含空格/shell 元字符，且拒绝 '..' 与 '//'。
	dockerImageNamePattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.-]*(?::[0-9]+)?(?:/[A-Za-z0-9][A-Za-z0-9_.-]*)*(?::[A-Za-z0-9_][A-Za-z0-9_.-]{0,127})?(?:@sha256:[a-f0-9]{64})?$`)
)

// HandleDockerOp 执行白名单内的结构化 Docker / Compose 操作，并以 traceID
// 回传 proto.MsgDockerOpResult。从不经过 shell，所有参数都是校验过的原子 argv。
func HandleDockerOp(w *wsConn, serverID, traceID string, p proto.DockerOpPayload) {
	reply := func(result proto.DockerOpResult) {
		b, _ := json.Marshal(proto.Envelope{
			Version: "1", Type: proto.MsgDockerOpResult, ServerID: serverID,
			TraceID: traceID, Payload: result,
		})
		_ = w.write(websocket.TextMessage, b)
	}
	select {
	case dockerOpSem <- struct{}{}:
		go func() {
			defer func() { <-dockerOpSem }()
			reply(executeDockerOp(context.Background(), p))
		}()
	default:
		reply(proto.DockerOpResult{Status: "busy", Error: "too many docker operations"})
	}
}

// buildDockerOpArgs 是纯函数：校验全部输入并构造 docker 子命令 argv。
// 返回 (argv, cmd.Dir, timeout, error)；argv 不含可执行的 "docker" 本身。
// 任何无法被严格白名单确认的输入都会被拒绝，因此调用方可以安全地
// exec.CommandContext(ctx, "docker", args...)，无需 shell 拼接。
func buildDockerOpArgs(p proto.DockerOpPayload) ([]string, string, time.Duration, error) {
	switch p.Action {
	case "start", "stop", "restart", "pause", "unpause":
		if !dockerObjectNamePattern.MatchString(p.Target) {
			return nil, "", 0, fmt.Errorf("invalid container target")
		}
		return []string{p.Action, p.Target}, "", dockerOpDefaultTimeout, nil

	case "rm":
		if !dockerObjectNamePattern.MatchString(p.Target) {
			return nil, "", 0, fmt.Errorf("invalid container target")
		}
		args := []string{"rm"}
		if p.Force {
			args = append(args, "-f")
		}
		return append(args, p.Target), "", dockerOpDefaultTimeout, nil

	case "image_pull":
		if !validDockerImageName(p.Target) {
			return nil, "", 0, fmt.Errorf("invalid image target")
		}
		return []string{"pull", p.Target}, "", dockerOpPullTimeout, nil

	case "image_rm":
		if !validDockerImageName(p.Target) {
			return nil, "", 0, fmt.Errorf("invalid image target")
		}
		args := []string{"image", "rm"}
		if p.Force {
			args = append(args, "-f")
		}
		return append(args, p.Target), "", dockerOpDefaultTimeout, nil

	case "image_prune":
		return []string{"image", "prune", "-f"}, "", dockerOpDefaultTimeout, nil

	case "net_rm":
		if !dockerObjectNamePattern.MatchString(p.Target) {
			return nil, "", 0, fmt.Errorf("invalid network target")
		}
		return []string{"network", "rm", p.Target}, "", dockerOpDefaultTimeout, nil

	case "vol_rm":
		if !dockerObjectNamePattern.MatchString(p.Target) {
			return nil, "", 0, fmt.Errorf("invalid volume target")
		}
		return []string{"volume", "rm", p.Target}, "", dockerOpDefaultTimeout, nil

	case "compose_up", "compose_down", "compose_restart", "compose_pull":
		dir, err := cleanDockerProjectDir(p.ProjectDir)
		if err != nil {
			return nil, "", 0, err
		}
		if len(p.ComposeYAML) > dockerOpComposeMaxBytes {
			return nil, "", 0, fmt.Errorf("compose YAML too large")
		}
		if p.ComposeYAML != "" && p.Action != "compose_up" {
			return nil, "", 0, fmt.Errorf("compose_yaml is only accepted by compose_up")
		}
		subcommand := map[string]string{
			"compose_up":      "up",
			"compose_down":    "down",
			"compose_restart": "restart",
			"compose_pull":    "pull",
		}[p.Action]
		args := []string{"compose", subcommand}
		if p.Action == "compose_up" {
			args = append(args, "-d")
		}
		return args, dir, dockerOpDefaultTimeout, nil

	default:
		return nil, "", 0, fmt.Errorf("unsupported docker action")
	}
}

func validDockerImageName(name string) bool {
	if name == "" || len(name) > 255 {
		return false
	}
	if !dockerImageNamePattern.MatchString(name) {
		return false
	}
	// 正则已排除 shell 元字符，这里再堵住路径穿越与畸形的多段分隔符。
	return !strings.Contains(name, "..") && !strings.Contains(name, "//")
}

func cleanDockerProjectDir(dir string) (string, error) {
	isPOSIXAbs := strings.HasPrefix(dir, "/") && !strings.HasPrefix(dir, "//")
	if dir == "" || (!filepath.IsAbs(dir) && !isPOSIXAbs) || strings.ContainsRune(dir, 0) {
		return "", fmt.Errorf("project_dir must be an absolute path")
	}
	if strings.ContainsAny(dir, ";|&$`\n\r'\"<>") {
		return "", fmt.Errorf("project_dir contains forbidden characters")
	}
	for _, part := range strings.FieldsFunc(dir, func(r rune) bool { return r == '/' || r == '\\' }) {
		if part == ".." {
			return "", fmt.Errorf("project_dir must not contain '..'")
		}
	}
	if !filepath.IsAbs(dir) && isPOSIXAbs {
		return path.Clean(dir), nil
	}
	return filepath.Clean(dir), nil
}

// executeDockerOp 真正执行经过 buildDockerOpArgs 校验的命令。
func executeDockerOp(ctx context.Context, p proto.DockerOpPayload) proto.DockerOpResult {
	args, dir, timeout, err := buildDockerOpArgs(p)
	if err != nil {
		return proto.DockerOpResult{Status: "fail", Error: err.Error()}
	}
	if p.ComposeYAML != "" {
		if err := writeDockerComposeFile(dir, p.ComposeYAML); err != nil {
			return proto.DockerOpResult{Status: "fail", Error: "write compose file: " + err.Error()}
		}
	}

	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	// 零 shell：argv 完全来自白名单分支，docker 进程名固定，用户输入不会
	// 被解析为选项或命令片段。
	cmd := exec.CommandContext(ctx, "docker", args...)
	cmd.Dir = dir
	out := &dockerOpWriter{limit: dockerOpOutputLimit}
	cmd.Stdout, cmd.Stderr = out, out
	cmd.WaitDelay = time.Second
	runErr := cmd.Run()

	result := proto.DockerOpResult{Status: "ok", Output: out.result()}
	if runErr != nil {
		result.Status = "fail"
		switch {
		case errors.Is(runErr, exec.ErrNotFound):
			result.Error = "Docker CLI not installed"
		case ctx.Err() != nil:
			result.Error = fmt.Sprintf("docker %s timed out after %s", p.Action, timeout)
		default:
			result.Error = fmt.Sprintf("docker %s failed: %v", p.Action, runErr)
		}
	}
	return result
}

// writeDockerComposeFile 在同目录写临时文件后 rename，保证读者不会看到半截 YAML。
func writeDockerComposeFile(dir, content string) error {
	if err := os.MkdirAll(dir, 0755); err != nil {
		return err
	}
	f, err := os.CreateTemp(dir, ".docker-compose-*.yml")
	if err != nil {
		return err
	}
	tmp := f.Name()
	defer func() { _ = os.Remove(tmp) }()
	if _, err := f.WriteString(content); err != nil {
		_ = f.Close()
		return err
	}
	if err := f.Sync(); err != nil {
		_ = f.Close()
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	return os.Rename(tmp, filepath.Join(dir, "docker-compose.yml"))
}

// dockerOpWriter 合并 stdout/stderr 并就地截断；exec.Cmd 用两个 goroutine
// 同时拷贝两条流，因此写入必须串行化。始终返回 len(p) 以免 exec 报短写。
type dockerOpWriter struct {
	mu       sync.Mutex
	buf      bytes.Buffer
	limit    int
	exceeded bool
}

func (w *dockerOpWriter) Write(p []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	remaining := w.limit - w.buf.Len()
	if remaining > 0 {
		if len(p) > remaining {
			_, _ = w.buf.Write(p[:remaining])
			w.exceeded = true
		} else {
			_, _ = w.buf.Write(p)
		}
	} else if len(p) > 0 {
		w.exceeded = true
	}
	return len(p), nil
}

func (w *dockerOpWriter) result() string {
	w.mu.Lock()
	defer w.mu.Unlock()
	if !w.exceeded {
		return w.buf.String()
	}
	marker := "\n[output truncated at 256KB]"
	if len(marker) > w.limit {
		marker = "\n[truncated]"
	}
	keep := w.limit - len(marker)
	if keep < 0 {
		keep = 0
	}
	b := w.buf.Bytes()
	if len(b) > keep {
		b = b[:keep]
	}
	return string(b) + marker
}
