package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"sync"
	"time"

	"github.com/example/server-panel/internal/proto"
	"github.com/gorilla/websocket"
)

// 流式命令执行（proto 0.6.0，share 临时链接 SSE 用）：会话制，Agent 边跑边回传。
// 安全边界与一次性 exec 对齐：脚本长度上限、并发上限、可配超时（默认 30s，上限 60s）、
// 256KB 总输出上限，超限 kill 进程组。
// stdout/stderr 合并进同一 OS 管道：内核按写入顺序保序（小写原子），AI 侧看到的
// 就是进程真实的交错输出；done.err 只装控制错误（超时/超限/启动失败），stderr
// 内容始终走 data 块。单次执行 one-shot：export/cd 只在本次内有效。
// 环境脱敏后执行：*TOKEN* *SECRET* *PASS* *CRED* *PRIVATE_KEY* 直接剔除，
// 防 `env` 把 Agent 凭证打进 AI 上下文；PATH 保留、HOME=/root、工作目录=/。

const (
	execStreamMaxStreams = 4
	execStreamChunkSize  = 32 << 10
	execStreamSessionMax = 128
	// execStreamTimeoutMin/Max 单次执行秒数范围；Default 缺省 30s。
	execStreamTimeoutMin     = 5
	execStreamTimeoutMax     = 600
	execStreamTimeoutDefault = 30
	// orphanDrainGrace 进程死后排空宽限：孤儿占管道时强制收尾的等待。
	orphanDrainGrace = 2 * time.Second
)

// execStream 指针包装：会话替换时靠指针同一性判断，避免误删新流（同 logs.go）。
type execStream struct{ cancel context.CancelFunc }

var (
	execStreamsMu sync.Mutex
	execStreams   = map[string]*execStream{}
)

func cancelExecStreams() {
	execStreamsMu.Lock()
	old := execStreams
	execStreams = map[string]*execStream{}
	execStreamsMu.Unlock()
	for _, stream := range old {
		stream.cancel()
	}
}

func sendExecChunk(w *wsConn, serverID string, p proto.ExecChunkPayload) {
	b, _ := json.Marshal(proto.Envelope{
		Version: "1", Type: proto.MsgExecChunk, ServerID: serverID,
		Payload: p,
	})
	_ = w.write(websocket.TextMessage, b)
}

// sendExecDone 可靠投递最后一帧：慢客户端背压时 Hub 扇出会丢帧（buffer 满丢最新），
// done 丢了 Master 就干等到 SSE 超时；3×200ms 重发把概率压到可忽略。
func sendExecDone(w *wsConn, serverID string, p proto.ExecChunkPayload) {
	p.Done = true
	for i := 0; i < 3; i++ {
		sendExecChunk(w, serverID, p)
		if i < 2 {
			time.Sleep(200 * time.Millisecond)
		}
	}
}

// HandleExecStream 处理 start/stop；start 异步起流立即返回，不阻塞 WS 读循环。
func HandleExecStream(w *wsConn, serverID string, p proto.ExecStreamPayload) {
	if p.Session == "" || len(p.Session) > execStreamSessionMax || !termSessionAllow.MatchString(p.Session) {
		return
	}
	switch p.Op {
	case "stop":
		execStreamsMu.Lock()
		st, ok := execStreams[p.Session]
		if ok {
			delete(execStreams, p.Session)
		}
		execStreamsMu.Unlock()
		if ok {
			st.cancel()
		}
	case "start":
		go startExecStream(w, serverID, p)
	}
}

// clampStreamTimeout 超时钳制（纯函数）：0/缺省=30s，其余钳到 5..60s。
func clampStreamTimeout(sec int) time.Duration {
	if sec <= 0 {
		sec = execStreamTimeoutDefault
	}
	if sec < execStreamTimeoutMin {
		sec = execStreamTimeoutMin
	}
	if sec > execStreamTimeoutMax {
		sec = execStreamTimeoutMax
	}
	return time.Duration(sec) * time.Second
}

// scrubEnvName 命中即剔除的环境变量名（大小写不敏感子串）。
var scrubEnvKeys = []string{"TOKEN", "SECRET", "PASS", "CRED", "PRIVATE_KEY"}

// scrubExecEnv share 执行环境脱敏（纯函数）：Agent 自带 AGENT_TOKEN 等凭证绝不能
// 进 AI 可见输出；PATH 原样保留（不断 /opt 等工具链），HOME/TERM/LANG 补齐。
func scrubExecEnv() []string {
	out := make([]string, 0, 32)
	has := map[string]bool{}
	for _, kv := range os.Environ() {
		name := kv
		if i := strings.IndexByte(kv, '='); i >= 0 {
			name = kv[:i]
		}
		up := strings.ToUpper(name)
		drop := false
		for _, pat := range scrubEnvKeys {
			if strings.Contains(up, pat) {
				drop = true
				break
			}
		}
		if drop {
			continue
		}
		out = append(out, kv)
		has[up] = true
	}
	add := func(kv string) {
		name := kv[:strings.IndexByte(kv, '=')]
		if !has[strings.ToUpper(name)] {
			out = append(out, kv)
		}
	}
	add("PATH=/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin")
	add("HOME=/root")
	add("TERM=xterm-256color")
	add("LANG=C.UTF-8")
	return out
}

func startExecStream(w *wsConn, serverID string, p proto.ExecStreamPayload) {
	// 会话幂等：同 session 重复 start 先停旧流。
	execStreamsMu.Lock()
	if old, ok := execStreams[p.Session]; ok {
		old.cancel()
		delete(execStreams, p.Session)
	}
	if len(execStreams) >= execStreamMaxStreams {
		execStreamsMu.Unlock()
		sendExecChunk(w, serverID, proto.ExecChunkPayload{Session: p.Session, Done: true, Exit: -1, Err: "too many concurrent exec streams"})
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	st := &execStream{cancel: cancel}
	execStreams[p.Session] = st
	execStreamsMu.Unlock()

	release := func() {
		execStreamsMu.Lock()
		if cur, ok := execStreams[p.Session]; ok && cur == st {
			delete(execStreams, p.Session)
		}
		execStreamsMu.Unlock()
		cancel()
	}

	if len(p.Script) == 0 || len(p.Script) > execMaxScript {
		release()
		sendExecChunk(w, serverID, proto.ExecChunkPayload{Session: p.Session, Done: true, Exit: -1, Err: "script length invalid"})
		return
	}
	select {
	case execSem <- struct{}{}:
		// 手动释放：defer 会把 done 重发的 400ms 也算进占用，串行下累积占满；
		// 所有返回路径在 sendExecDone 之前显式 freeSem。
	default:
		release()
		sendExecDone(w, serverID, proto.ExecChunkPayload{Session: p.Session, Exit: -1, Err: "too many concurrent exec"})
		return
	}
	freeSem := func() {
		select {
		case <-execSem:
		default:
		}
	}

	// 超时可配（默认 30s，钳制 5..60s），stop 可提前取消。
	timeout := clampStreamTimeout(p.Timeout)
	ctx, cancelTimeout := context.WithTimeout(ctx, timeout)
	defer cancelTimeout()
	t0 := time.Now()

	cmd, cleanup, err := buildExecCommand(ctx, p.Script)
	if err != nil {
		release()
		freeSem()
		sendExecDone(w, serverID, proto.ExecChunkPayload{Session: p.Session, Exit: -1, Err: "exec preparation failed: " + err.Error()})
		return
	}
	defer cleanup()
	setExecPgid(cmd)
	// 单 OS 管道合流：stdout/stderr 同写一端，内核按写入顺序保序；
	// 自建 StdoutPipe 双路+双 goroutine 的方案跨流看调度，echo out/err 交错会乱序。
	pr, pw, err := os.Pipe()
	if err != nil {
		release()
		freeSem()
		sendExecDone(w, serverID, proto.ExecChunkPayload{Session: p.Session, Exit: -1, Err: "exec pipe failed"})
		return
	}
	cmd.Stdout, cmd.Stderr = pw, pw
	cmd.Env = scrubExecEnv()
	cmd.Cancel = func() error { killExecGroup(cmd); return nil }
	if runtime.GOOS != "windows" {
		cmd.Dir = "/"
	} else if root := os.Getenv("SystemRoot"); root != "" {
		cmd.Dir = root
	}
	if err := cmd.Start(); err != nil {
		pr.Close()
		pw.Close()
		release()
		freeSem()
		sendExecDone(w, serverID, proto.ExecChunkPayload{Session: p.Session, Exit: -1, Err: "exec start failed: " + err.Error()})
		return
	}
	// 取消/超时时终止进程树；若孤儿继承管道，读端仍受宽限期约束。
	// waitCh 传 Wait 结果（主流程消费），waitDone 只做死亡通知（watchdog 消费）：
	// 两者分离，一个值绝不能有两个 consumer。
	waitCh := make(chan error, 1)
	waitDone := make(chan struct{})
	go func() {
		waitCh <- cmd.Wait()
		pw.Close()
		close(waitDone)
	}()
	// 孤儿宽限：进程已死 2s 后仍不到 EOF（孙进程占着管道），强制关读端收尾，
	// 避免无止境等一个与本次执行无关的孤儿。正常 EOF 毫秒级到，此处无感。
	// pr.Close 并发安全（重复关返回错误忽略）；读端报错即 break。
	go func() {
		<-waitDone
		time.Sleep(orphanDrainGrace)
		pr.Close()
	}()

	var seq int
	window := &outputWindow{}
	buf := make([]byte, execStreamChunkSize)
	for {
		n, rerr := pr.Read(buf)
		if n > 0 {
			before := len(window.head)
			_, _ = window.Write(buf[:n])
			if len(window.head) > before {
				seq++
				sendExecChunk(w, serverID, proto.ExecChunkPayload{Session: p.Session, Seq: seq, Data: string(window.head[before:])})
			}
		}
		if rerr != nil {
			break
		}
	}
	truncated := window.total > execMaxOut
	if truncated && len(window.tail) > 0 {
		seq++
		marker := fmt.Sprintf("\n\n... [TRUNCATED: omitted %d bytes between first %dKB and last %dKB] ...\n\n", window.total-execMaxOut, execHeadBytes>>10, execTailBytes>>10)
		sendExecChunk(w, serverID, proto.ExecChunkPayload{Session: p.Session, Seq: seq, Data: marker})
	}
	for offset := 0; offset < len(window.tail); offset += execStreamChunkSize {
		seq++
		end := min(offset+execStreamChunkSize, len(window.tail))
		sendExecChunk(w, serverID, proto.ExecChunkPayload{Session: p.Session, Seq: seq, Data: string(window.tail[offset:end])})
	}
	pr.Close()
	waitErr := <-waitCh
	// 取样再 release：release 会 cancel 父 ctx，之后 ctx.Err 必为 Canceled，
	// 无法再区分外部 stop / 超时 / 正常结束 / 自为截断取消。
	cancelled := ctx.Err()
	release()
	freeSem() // 重发 done 的 400ms 不占并发槽
	if cancelled == context.Canceled {
		return // 外部 stop：Master 侧已无人订阅，静默收场
	}
	exit := 0
	errMsg := ""
	if truncated {
		errMsg = fmt.Sprintf("output truncated to first %dKB and last %dKB", execHeadBytes>>10, execTailBytes>>10)
	}
	signal := ""
	if waitErr != nil {
		if ee, ok := waitErr.(*exec.ExitError); ok {
			exit = ee.ExitCode()
			signal = execSignal(ee)
		} else {
			exit = -1
		}
		if cancelled == context.DeadlineExceeded {
			exit = -1
			if errMsg != "" {
				errMsg += "; "
			}
			errMsg += "timeout " + timeout.String()
			if signal == "" {
				signal = "SIGKILL"
			}
		}
	}
	sendExecDone(w, serverID, proto.ExecChunkPayload{
		Session: p.Session, Exit: exit, Signal: signal, Err: errMsg,
		Truncated: truncated, Bytes: window.total, Limit: execMaxOut,
		DurationMs: time.Since(t0).Milliseconds(),
	})
}
