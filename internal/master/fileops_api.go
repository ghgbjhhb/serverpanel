package master

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"time"

	"github.com/example/server-panel/internal/proto"
	"github.com/gin-gonic/gin"
)

// 文件管理 API：全部经 CmdFileOp 下发 Agent 执行（纯 os 调用，无 shell），
// 结果走 trace rendezvous。写操作由 auditMiddleware 自动记审计。
// 单文件内容上限 2MB：与 Agent 侧 fileMaxContent 对齐，配置文件场景足够，
// 大文件请走终端/下载通道，避免撑爆 WS 帧。

const fileOpWait = 60 * time.Second

func (a *App) fileOpCall(c *gin.Context, p proto.FileOpPayload) (*proto.FileOpResultPayload, bool) {
	serverID := c.Param("id")
	if _, ok := a.capabilityOf(serverID); !ok {
		c.JSON(http.StatusNotFound, gin.H{"error": "server not found"})
		return nil, false
	}
	if !a.hasCapability(serverID, "files") {
		c.JSON(http.StatusBadRequest, gin.H{"error": "agent 0.5.0+ required for file manager; upgrade the agent", "code": "unsupported"})
		return nil, false
	}
	trace, err := a.Hub.SendTrace(serverID, proto.CmdFileOp, map[string]any{
		"op": p.Op, "path": p.Path, "path2": p.Path2, "content_b64": p.ContentB64,
	})
	if errors.Is(err, errUnsupported) {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error(), "code": "unsupported"})
		return nil, false
	}
	if err == errOffline {
		c.JSON(http.StatusBadGateway, gin.H{"error": "agent offline"})
		return nil, false
	}
	if err == errPendingFull {
		c.JSON(http.StatusTooManyRequests, gin.H{"error": "too many pending commands"})
		return nil, false
	}
	if err != nil {
		c.JSON(500, gin.H{"error": "send fail"})
		return nil, false
	}
	defer a.Hub.Forget(trace)
	raw, ok := a.Hub.Wait(trace, fileOpWait)
	if !ok {
		c.JSON(http.StatusAccepted, gin.H{"trace": trace, "status": "pending"})
		return nil, false
	}
	var res proto.FileOpResultPayload
	if err := json.Unmarshal(raw, &res); err != nil {
		c.JSON(http.StatusBadGateway, gin.H{"error": "malformed agent response"})
		return nil, false
	}
	return &res, true
}

// fileOpRespond 统一回包：fail 转 400（带 Agent 原因）。
func fileOpRespond(c *gin.Context, res *proto.FileOpResultPayload) {
	if res.Status != "ok" {
		c.JSON(http.StatusBadRequest, gin.H{"error": res.Error})
		return
	}
	c.JSON(http.StatusOK, res)
}

func (a *App) handleFileList(c *gin.Context) {
	res, ok := a.fileOpCall(c, proto.FileOpPayload{Op: "list", Path: c.Query("path")})
	if !ok {
		return
	}
	fileOpRespond(c, res)
}

func (a *App) handleFileRead(c *gin.Context) {
	res, ok := a.fileOpCall(c, proto.FileOpPayload{Op: "read", Path: c.Query("path")})
	if !ok {
		return
	}
	if res.Status == "ok" {
		// 内容原样 base64 回传，前端按需解码（文本预览或二进制下载）。
		if _, err := base64.StdEncoding.DecodeString(res.ContentB64); err != nil {
			c.JSON(http.StatusBadGateway, gin.H{"error": "corrupt content from agent"})
			return
		}
	}
	fileOpRespond(c, res)
}

func (a *App) handleFileWrite(c *gin.Context) {
	var in struct {
		Path       string `json:"path"`
		ContentB64 string `json:"content_b64"`
	}
	if err := c.ShouldBindJSON(&in); err != nil || in.Path == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "path and content required"})
		return
	}
	// 2MB 解码后上限的双保险（Agent 侧还有一道）。
	if dec, err := base64.StdEncoding.DecodeString(in.ContentB64); err != nil || len(dec) > 2<<20 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "content missing, invalid, or exceeds 2MB"})
		return
	}
	res, ok := a.fileOpCall(c, proto.FileOpPayload{Op: "write", Path: in.Path, ContentB64: in.ContentB64})
	if !ok {
		return
	}
	fileOpRespond(c, res)
}

func (a *App) handleFileMkdir(c *gin.Context) {
	var in struct {
		Path string `json:"path"`
	}
	if err := c.ShouldBindJSON(&in); err != nil || in.Path == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "path required"})
		return
	}
	res, ok := a.fileOpCall(c, proto.FileOpPayload{Op: "mkdir", Path: in.Path})
	if !ok {
		return
	}
	fileOpRespond(c, res)
}

func (a *App) handleFileRename(c *gin.Context) {
	var in struct {
		From string `json:"from"`
		To   string `json:"to"`
	}
	if err := c.ShouldBindJSON(&in); err != nil || in.From == "" || in.To == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "from/to required"})
		return
	}
	res, ok := a.fileOpCall(c, proto.FileOpPayload{Op: "rename", Path: in.From, Path2: in.To})
	if !ok {
		return
	}
	fileOpRespond(c, res)
}

func (a *App) handleFileDelete(c *gin.Context) {
	var in struct {
		Path    string `json:"path"`
		Confirm bool   `json:"confirm"`
	}
	if c.Request.ContentLength > 0 {
		_ = c.ShouldBindJSON(&in)
	}
	if !in.Confirm && c.Query("confirm") != "true" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "explicit confirmation required", "code": "confirmation_required"})
		return
	}
	res, ok := a.fileOpCall(c, proto.FileOpPayload{Op: "delete", Path: in.Path})
	if !ok {
		return
	}
	fileOpRespond(c, res)
}
