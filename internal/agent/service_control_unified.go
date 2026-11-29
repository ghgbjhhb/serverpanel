package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"os/exec"
	"regexp"
	"runtime"
	"strings"
	"time"

	"github.com/example/server-panel/internal/proto"
	"github.com/gorilla/websocket"
)

// 统一服务控制（二期）：Linux 走 systemctl，Windows 走 SCM。
// 服务名与动作均经严格白名单校验，不经过任何 shell 解释。

var unifiedServiceNameRE = regexp.MustCompile(`^[A-Za-z0-9_.@:-]{1,128}$`)

const unifiedServiceTimeout = 15 * time.Second

// unifiedLinuxActions / unifiedWindowsActions 为各平台允许的动作白名单。
var unifiedLinuxActions = map[string]bool{
	"start": true, "stop": true, "restart": true, "enable": true, "disable": true,
}
var unifiedWindowsActions = map[string]bool{
	"start": true, "stop": true, "restart": true, "pause": true, "continue": true,
}

// validateUnifiedServiceOp 是纯函数：按平台校验服务名与动作，不触碰系统状态。
// 服务名限定 ^[A-Za-z0-9_.@:-]{1,128}$（systemd 单元名/SCM 键名的安全子集），
// 动作限定平台白名单。未知 GOOS 一律拒绝。
func validateUnifiedServiceOp(goos, name, action string) error {
	if !unifiedServiceNameRE.MatchString(name) {
		return fmt.Errorf("invalid service name %q", name)
	}
	switch goos {
	case "linux":
		if !unifiedLinuxActions[action] {
			return fmt.Errorf("unsupported linux service action %q", action)
		}
	case "windows":
		if !unifiedWindowsActions[action] {
			return fmt.Errorf("unsupported windows service action %q", action)
		}
	default:
		return fmt.Errorf("unsupported platform %q for service control", goos)
	}
	return nil
}

// HandleUnifiedServiceControl 执行一条统一服务控制请求并回传结构化结果。
// 校验失败同样回执 fail（Status=fail + Error），不静默丢弃，便于面板定位。
func HandleUnifiedServiceControl(w *wsConn, serverID, traceID string, p proto.ServiceControlPayload) {
	reply := func(r proto.ServiceControlResult) {
		b, _ := json.Marshal(proto.Envelope{
			Version: "1", Type: proto.MsgServiceControlResult, ServerID: serverID,
			TraceID: traceID, Payload: r,
		})
		_ = w.write(websocket.TextMessage, b)
	}

	goos := runtime.GOOS
	if err := validateUnifiedServiceOp(goos, p.Name, p.Action); err != nil {
		reply(proto.ServiceControlResult{Status: "fail", Error: err.Error()})
		return
	}

	switch goos {
	case "linux":
		reply(handleUnifiedLinuxService(p))
	case "windows":
		reply(handleUnifiedWindowsService(p))
	default:
		reply(proto.ServiceControlResult{Status: "fail", Error: "unsupported platform"})
	}
}

// handleUnifiedLinuxService 直接调用 systemctl（exec.CommandContext，15s 超时，
// 不经 shell），动作完成后附带 is-active / is-enabled 快照。
func handleUnifiedLinuxService(p proto.ServiceControlPayload) proto.ServiceControlResult {
	actCtx, cancel := context.WithTimeout(context.Background(), unifiedServiceTimeout)
	defer cancel()

	out, err := exec.CommandContext(actCtx, "systemctl", p.Action, p.Name).CombinedOutput()
	if err != nil {
		msg := strings.TrimSpace(string(out))
		if actCtx.Err() != nil {
			msg = "systemctl timed out"
		}
		if msg == "" {
			msg = err.Error()
		}
		return proto.ServiceControlResult{Status: "fail", Error: msg}
	}

	// 状态查询用独立短超时，避免动作本身耗时占满 15s 后查询必然超时。
	qCtx, qcancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer qcancel()
	r := proto.ServiceControlResult{Status: "ok"}
	if b, e := exec.CommandContext(qCtx, "systemctl", "is-active", p.Name).Output(); e == nil {
		r.State = strings.TrimSpace(string(b))
	} else {
		r.State = "unknown"
	}
	if b, e := exec.CommandContext(qCtx, "systemctl", "is-enabled", p.Name).Output(); e == nil {
		r.Enabled = strings.TrimSpace(string(b))
	} else {
		r.Enabled = "unknown"
	}
	if r.State == "" {
		r.State = "unknown"
	}
	if r.Enabled == "" {
		r.Enabled = "unknown"
	}
	return r
}

// handleUnifiedWindowsService 复用既有 SCM 控制/查询实现；restart 走专用
// RestartWindowsService（stop -> 等待 -> start），其余动作走 ControlWindowsService。
func handleUnifiedWindowsService(p proto.ServiceControlPayload) proto.ServiceControlResult {
	var err error
	if p.Action == "restart" {
		// RestartWindowsService 内部含 stop 等待，自带 30s 上限；
		// 外层给 45s，避免被 15s 提前截断。
		ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
		defer cancel()
		err = RestartWindowsService(ctx, p.Name)
	} else {
		err = ControlWindowsService(p.Name, p.Action)
	}
	if err != nil {
		return proto.ServiceControlResult{Status: "fail", Error: err.Error()}
	}

	r := proto.ServiceControlResult{Status: "ok", State: "unknown"}
	if states, qerr := QueryWindowsServices([]string{p.Name}); qerr == nil {
		if st, ok := states[p.Name]; ok && st.Status != "" {
			r.State = st.Status
		}
	}
	return r
}
