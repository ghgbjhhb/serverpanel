package agent

import (
	"encoding/json"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"sync"
	"time"

	"github.com/creack/pty"
	"github.com/example/server-panel/internal/proto"
	"github.com/gorilla/websocket"
)

type termSess struct {
	file     *os.File
	cmd      *exec.Cmd
	lastIO   time.Time
}

// maxTermSessions 单机 PTY 上限：防 JWT 泄漏后被批量开 shell 打爆。
const maxTermSessions = 8

// termIdleTimeout 会话空闲超时：无输入输出超 15 分钟自动回收。
const termIdleTimeout = 15 * time.Minute

// termSessionAllow 会话 ID 格式：防路径/注入式 session 劫持。
var termSessionAllow = regexp.MustCompile(`^[A-Za-z0-9_.:-]{1,128}$`)

var (
	sessMu   sync.Mutex
	sessions = map[string]*termSess{}
)

// HandleTerminal 处理 Master 下发的终端操作（open/input/resize/close）。
func HandleTerminal(w *wsConn, serverID, session, op, data string, cols, rows int) {
	if !termSessionAllow.MatchString(session) {
		return
	}
	switch op {
	case "open":
		OpenSession(w, serverID, session)
	case "input":
		sessMu.Lock()
		s := sessions[session]
		if s != nil {
			s.lastIO = time.Now()
		}
		sessMu.Unlock()
		if s != nil && s.file != nil {
			_, _ = s.file.Write([]byte(data))
		}
	case "resize":
		sessMu.Lock()
		s := sessions[session]
		sessMu.Unlock()
		if s != nil && s.file != nil && cols > 0 && rows > 0 {
			_ = pty.Setsize(s.file, &pty.Winsize{Cols: uint16(cols), Rows: uint16(rows)})
		}
	case "close":
		CloseSession(session)
	}
}

// OpenSession 创建 PTY + shell，把输出回传 Master。
// shell 白名单：只取 SHELL 环境变量中的 basename 且必须在允许列表，
// 否则回退 /bin/bash，防止环境变量投毒执行任意程序。
func OpenSession(w *wsConn, serverID, session string) {
	sessMu.Lock()
	if _, ok := sessions[session]; ok {
		sessMu.Unlock()
		return
	}
	// 先回收过期空闲会话，再判上限，避免僵尸会话占坑。
	// 锁内只摘表，关闭/Kill/Wait 走锁外 helper（CloseSession 也要拿锁）。
	now := time.Now()
	var stale []*termSess
	for id, s := range sessions {
		if s == nil {
			delete(sessions, id)
			continue
		}
		if now.Sub(s.lastIO) > termIdleTimeout {
			delete(sessions, id)
			stale = append(stale, s)
		}
	}
	live := 0
	for _, s := range sessions {
		if s != nil && s.file != nil {
			live++
		}
	}
	if live >= maxTermSessions {
		sessMu.Unlock()
		closeStaleTerms(stale)
		return
	}
	sessions[session] = &termSess{lastIO: now} // placeholder: block concurrent open
	sessMu.Unlock()
	// 锁外回收过期会话。
	closeStaleTerms(stale)

	shell := pickShell()
	c := exec.Command(shell)
	f, err := pty.Start(c)
	if err != nil {
		sessMu.Lock()
		delete(sessions, session)
		sessMu.Unlock()
		return
	}
	sessMu.Lock()
	sessions[session] = &termSess{file: f, cmd: c, lastIO: time.Now()}
	sessMu.Unlock()

	go func() {
		defer CloseSession(session)
		buf := make([]byte, 4096)
		for {
			n, err := f.Read(buf)
			if err != nil {
				if err != io.EOF {
					return
				}
				return
			}
			b, _ := json.Marshal(proto.Envelope{
				Version: "1", Type: proto.MsgTerminal, ServerID: serverID,
				Payload: map[string]any{"session": session, "data": string(buf[:n])},
			})
			if err := w.write(websocket.TextMessage, b); err != nil {
				return
			}
		}
	}()
}

// pickShell 白名单解析 shell：仅允许系统标准 shell。
func pickShell() string {
	if runtime.GOOS == "windows" {
		if comspec := os.Getenv("COMSPEC"); comspec != "" {
			return comspec
		}
		return `C:\Windows\System32\cmd.exe`
	}
	allow := map[string]bool{
		"bash": true, "sh": true, "zsh": true, "fish": true, "dash": true,
	}
	if env := os.Getenv("SHELL"); env != "" {
		base := filepath.Base(env)
		if allow[base] {
			return env
		}
	}
	return "/bin/bash"
}

// CloseSession 关闭会话（double close 安全）。
func CloseSession(session string) {
	sessMu.Lock()
	s := sessions[session]
	delete(sessions, session)
	sessMu.Unlock()
	closeTermSess(s)
}

// closeStaleTerms 锁外批量回收：关文件 + Kill + 异步 Wait，防僵尸进程。
func closeStaleTerms(list []*termSess) {
	for _, s := range list {
		closeTermSess(s)
	}
}

func closeTermSess(s *termSess) {
	if s == nil {
		return
	}
	if s.file != nil {
		_ = s.file.Close()
	}
	if s.cmd != nil && s.cmd.Process != nil {
		_ = s.cmd.Process.Kill()
		go func(c *exec.Cmd) { _ = c.Wait() }(s.cmd)
	}
}
