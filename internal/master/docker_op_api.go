package master

import (
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/example/server-panel/internal/proto"
	"github.com/gin-gonic/gin"
)

const (
	dockerOpWait     = 25 * time.Second
	dockerOpPullWait = 90 * time.Second
)

// dockerOpActions 结构化 Docker/Compose 白名单动作（不经 shell），与 Agent 侧一致。
var dockerOpActions = map[string]bool{
	"start": true, "stop": true, "restart": true, "pause": true, "unpause": true, "rm": true,
	"image_pull": true, "image_rm": true, "image_prune": true, "net_rm": true, "vol_rm": true,
	"compose_up": true, "compose_down": true, "compose_restart": true, "compose_pull": true,
}

// handleDockerOp 执行白名单内的结构化容器操作，强制二次确认。
// 返回 Agent 的 DockerOpResult 原样字段；超时不猜测最终状态。
func (a *App) handleDockerOp(c *gin.Context) {
	var req struct {
		Action      string `json:"action"`
		Target      string `json:"target"`
		Force       bool   `json:"force"`
		ProjectDir  string `json:"project_dir"`
		ComposeYAML string `json:"compose_yaml"`
		Confirm     bool   `json:"confirm"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid request"})
		return
	}
	if !req.Confirm {
		c.JSON(http.StatusBadRequest, gin.H{"error": "explicit confirmation required", "code": "confirmation_required"})
		return
	}
	action := strings.ToLower(strings.TrimSpace(req.Action))
	if !dockerOpActions[action] {
		c.JSON(http.StatusBadRequest, gin.H{"error": "action not allowed"})
		return
	}
	serverID := c.Param("id")
	c.Set("docker_op_detail", action+" "+req.Target)
	if _, ok := a.capabilityOf(serverID); !ok {
		c.JSON(http.StatusNotFound, gin.H{"error": "server not found"})
		return
	}
	payload := map[string]any{
		"action":       action,
		"target":       req.Target,
		"force":        req.Force,
		"project_dir":  req.ProjectDir,
		"compose_yaml": req.ComposeYAML,
	}
	trace, err := a.Hub.SendTrace(serverID, proto.CmdDockerOp, payload)
	switch {
	case errors.Is(err, errUnsupported):
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error(), "code": "unsupported"})
		return
	case errors.Is(err, errOffline):
		c.JSON(http.StatusBadGateway, gin.H{"error": "agent offline"})
		return
	case errors.Is(err, errPendingFull):
		c.JSON(http.StatusTooManyRequests, gin.H{"error": "too many pending commands"})
		return
	case err != nil:
		c.JSON(http.StatusBadGateway, gin.H{"error": "could not send request"})
		return
	}
	defer a.Hub.Forget(trace)
	wait := dockerOpWait
	if action == "image_pull" || action == "compose_pull" {
		wait = dockerOpPullWait
	}
	raw, ok := a.Hub.Wait(trace, wait)
	if !ok {
		c.JSON(http.StatusAccepted, gin.H{"trace": trace, "status": "pending"})
		return
	}
	var result proto.DockerOpResult
	if err := json.Unmarshal(raw, &result); err != nil {
		c.JSON(http.StatusBadGateway, gin.H{"error": "malformed agent response"})
		return
	}
	c.JSON(http.StatusOK, result)
}
