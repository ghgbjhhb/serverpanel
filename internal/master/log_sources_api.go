package master

import (
	"encoding/json"
	"errors"
	"net/http"
	"time"

	"github.com/example/server-panel/internal/proto"
	"github.com/gin-gonic/gin"
)

const logSourcesWait = 12 * time.Second

// handleLogSources 向 Agent 请求本机日志源清单（只读发现）。
// 旧 Agent 不支持 log_sources.v1 时优雅降级为 {"supported":false}，不报错。
func (a *App) handleLogSources(c *gin.Context) {
	serverID := c.Param("id")
	if _, ok := a.capabilityOf(serverID); !ok {
		c.JSON(http.StatusNotFound, gin.H{"error": "server not found"})
		return
	}
	trace, err := a.Hub.SendTrace(serverID, proto.CmdLogSources, map[string]any{})
	switch {
	case errors.Is(err, errUnsupported):
		c.JSON(http.StatusOK, gin.H{"supported": false})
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
	raw, ok := a.Hub.Wait(trace, logSourcesWait)
	if !ok {
		c.JSON(http.StatusOK, gin.H{"supported": true, "status": "pending", "trace": trace})
		return
	}
	var result proto.LogSourcesResult
	if err := json.Unmarshal(raw, &result); err != nil {
		c.JSON(http.StatusBadGateway, gin.H{"error": "malformed agent response"})
		return
	}
	resp := gin.H{"supported": true}
	b, _ := json.Marshal(result)
	_ = json.Unmarshal(b, &resp)
	c.JSON(http.StatusOK, resp)
}
