package agent

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"

	"regexp"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/example/server-panel/internal/proto"
	"github.com/gorilla/websocket"
)

// 日志流（proto 0.3.0）：会话制流式采集，Master 中继到浏览器。
// 安全边界与 exec 日志快捷通道一致：journal 单元名正则白名单、
// 文件路径限 /var/log 常规文件且 Lstat 禁符号链接，命令不接受任何拼接输入。

const (
	logsMaxStreams     = 4                // 并发流上限：洪泛 start 直接拒绝
	logsFollowTimeout  = 10 * time.Minute // follow 单会话最长存活
	logsBacklogMax     = 2 << 20          // 非 follow 总输出上限 2MB
	logsFollowTotalMax = 50 << 20         // follow 累计输出上限 50MB（防失控刷屏）
	logsChunkSize      = 32 << 10         // 单 chunk 目标 32KB，flush 阈值
	logsMaxSession     = 128
)

// logsNameAllow 与 Master 侧白名单同构：systemd 单元名 / 日志文件名字符集。
var logsNameAllow = regexp.MustCompile(`^[A-Za-z0-9_.@:-]{1,128}$`)

// logStream 指针包装：会话替换时靠指针同一性判断"是不是自己"，避免误删新流。
type logStream struct{ cancel context.CancelFunc }

var (
	logsStreamsMu sync.Mutex
	logsStreams   = map[string]*logStream{}
)

// ValidateLogsSource 双端共用的输入校验。路径按 POSIX 字符串语义判断
// （Agent 目标平台是 Linux；Windows 构建下 /var/log 前缀天然不匹配，文件源即关闭）。
func ValidateLogsSource(source, service, path string) error {
	switch source {
	case "journal":
		if service != "" && !logsNameAllow.MatchString(service) {
			return errors.New("invalid service name")
		}
	case "file":
		if path == "" || len(path) > 256 || strings.Contains(path, "..") {
			return errors.New("path must be a file under /var/log/")
		}
		if !strings.HasPrefix(path, "/var/log/") || path == "/var/log/" {
			return errors.New("path must be a file under /var/log/")
		}
		base := path[strings.LastIndex(path, "/")+1:]
		if base == "" || !logsNameAllow.MatchString(base) {
			return errors.New("invalid log file name")
		}
	case "eventlog":
		_, err := validateWindowsEventQuery(WindowsEventQuery{Channel: service})
		return err
	default:
		return errors.New("source must be journal, file, or eventlog")
	}
	return nil
}

// buildLogsCmd 产出采集命令（纯函数，可单测）；follow 用 journalctl -f / tail -F，
// stdbuf 行缓冲让实时跟随不被 stdio 块缓冲拖慢（缺失则退化为原命令）。
func buildLogsCmd(source, service, path string, lines int, follow bool) *exec.Cmd {
	if lines <= 0 {
		lines = 200
	}
	var name string
	var args []string
	if source == "journal" {
		name, args = "journalctl", []string{"-n", fmt.Sprint(lines), "--no-pager"}
		if service != "" {
			args = append(args, "-u", service)
		}
		if follow {
			args = append(args, "-f")
		}
	} else {
		name, args = "tail", []string{"-n", fmt.Sprint(lines)}
		if follow {
			// -F：轮转后自动跟新文件，比 -f 更适合常驻。
			args = append(args, "-F")
		}
		args = append(args, path)
	}
	if stdbuf, err := exec.LookPath("stdbuf"); err == nil {
		return exec.Command(stdbuf, append([]string{"-oL", name}, args...)...)
	}
	return exec.Command(name, args...)
}

func sendLogChunk(w *wsConn, serverID, session, data, errMsg string, done bool) {
	b, _ := json.Marshal(proto.Envelope{
		Version: "1", Type: proto.MsgLogChunk, ServerID: serverID,
		Payload: proto.LogChunkPayload{Session: session, Data: data, Done: done, Err: errMsg},
	})
	_ = w.write(websocket.TextMessage, b)
}

// HandleLogs 处理 start/stop；start 异步起流立即返回，不阻塞 WS 读循环。
func HandleLogs(w *wsConn, serverID string, p proto.FetchLogsPayload) {
	if p.Session == "" || len(p.Session) > logsMaxSession || !logsNameAllow.MatchString(p.Session) {
		return
	}
	switch p.Op {
	case "stop":
		logsStreamsMu.Lock()
		st, ok := logsStreams[p.Session]
		if ok {
			delete(logsStreams, p.Session)
		}
		logsStreamsMu.Unlock()
		if ok {
			st.cancel()
		}
	case "start":
		go startLogStream(w, serverID, p)
	}
}

func startLogStream(w *wsConn, serverID string, p proto.FetchLogsPayload) {
	// 会话幂等：同 session 重复 start 先停旧流，避免双进程同写。
	logsStreamsMu.Lock()
	if old, ok := logsStreams[p.Session]; ok {
		old.cancel()
		delete(logsStreams, p.Session)
	}
	if len(logsStreams) >= logsMaxStreams {
		logsStreamsMu.Unlock()
		sendLogChunk(w, serverID, p.Session, "", "too many concurrent log streams", true)
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	st := &logStream{cancel: cancel}
	logsStreams[p.Session] = st
	logsStreamsMu.Unlock()

	var stopOnce sync.Once
	stop := func(errMsg string) {
		stopOnce.Do(func() {
			logsStreamsMu.Lock()
			if cur, ok := logsStreams[p.Session]; ok && cur == st {
				delete(logsStreams, p.Session)
			}
			logsStreamsMu.Unlock()
			cancel()
			sendLogChunk(w, serverID, p.Session, "", errMsg, true)
		})
	}
	defer func() { stop("") }()

	if p.Lines <= 0 || p.Lines > 5000 {
		p.Lines = 200
	}
	if err := ValidateLogsSource(p.Source, p.Service, p.Path); err != nil {
		stop(err.Error())
		return
	}
	if p.Source == "eventlog" {
		snapshot, err := QueryWindowsEvents(ctx, WindowsEventQuery{Channel: p.Service, Lines: p.Lines, Follow: p.Follow})
		if err != nil {
			stop(err.Error())
			return
		}
		for text := snapshot.XML; len(text) > 0; {
			if ctx.Err() != nil {
				return
			}
			end := len(text)
			if end > logsChunkSize {
				end = logsChunkSize
				for end > 0 && !utf8.RuneStart(text[end]) {
					end--
				}
			}
			sendLogChunk(w, serverID, p.Session, text[:end], "", false)
			text = text[end:]
		}
		return
	}
	if p.Source == "file" {
		// Lstat 兜底：拒绝符号链接与非常规文件（对齐 exec 路径的 symlink 逃逸防护）。
		if st, err := os.Lstat(p.Path); err != nil || !st.Mode().IsRegular() {
			stop("log file unavailable")
			return
		}
	}

	cmd := buildLogsCmd(p.Source, p.Service, p.Path, p.Lines, p.Follow)
	setExecPgid(cmd)
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		stop("log pipe failed")
		return
	}
	if err := cmd.Start(); err != nil {
		stop("log command start failed: " + err.Error())
		return
	}
	// ctx 取消时杀整组：stdbuf 包着 journalctl/tail，杀组避免残留子进程。
	go func() {
		<-ctx.Done()
		killExecGroup(cmd)
	}()

	total := 0
	limit := logsBacklogMax
	if p.Follow {
		limit = logsFollowTotalMax
	}
	deadline := time.Now().Add(logsFollowTimeout)
	reader := bufio.NewReader(stdout)
	pending := make([]byte, 0, logsChunkSize)
	flush := func() {
		if len(pending) == 0 {
			return
		}
		sendLogChunk(w, serverID, p.Session, string(pending), "", false)
		total += len(pending)
		pending = pending[:0]
	}
	for {
		if ctx.Err() != nil {
			return // stop/会话替换：静默收场，done 由新流或 stop 发起方负责
		}
		if total >= limit {
			flush()
			stop("log stream output limit reached")
			return
		}
		if p.Follow && time.Now().After(deadline) {
			flush()
			stop("log follow timeout")
			return
		}
		chunk := make([]byte, logsChunkSize)
		n, rerr := reader.Read(chunk)
		if n > 0 {
			pending = append(pending, chunk[:n]...)
			if len(pending) >= logsChunkSize {
				flush()
			}
		}
		if rerr != nil {
			if ctx.Err() != nil {
				return
			}
			flush()
			break // EOF 或读错误：等待 Wait 收尾
		}
	}
	waitErr := cmd.Wait()
	if ctx.Err() != nil {
		return
	}
	// 命令即失败且毫无输出：把原因带回浏览器（如 journalctl 无该单元/无权限）。
	if waitErr != nil && total == 0 {
		stop("log command failed: " + waitErr.Error())
	}
}
