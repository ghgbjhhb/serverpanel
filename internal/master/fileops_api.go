package master

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/example/server-panel/internal/proto"
	"github.com/gin-gonic/gin"
)

// 文件管理 API：全部经 CmdFileOp 下发 Agent 执行（纯 os 调用，无 shell），
// 结果走 trace rendezvous。写操作由 auditMiddleware 自动记审计。
// 单文件内容上限 2MB：与 Agent 侧 fileMaxContent 对齐，配置文件场景足够，
// 大文件请走终端/下载通道，避免撑爆 WS 帧。

const fileOpWait = 60 * time.Second

// 分块上限 4 MiB：Agent 侧 read_chunk/write_at 上限为 5 MiB，
// 留 1 MiB 余量给 base64 编码开销与 WS 帧头。
const (
	fileChunkMaxBytes      = 4 << 20
	fileChunkDefaultLength = 1 << 20
)

// 3 位八进制权限，允许可选前导 0："0644" / "755" / "0755"。
var octalModePattern = regexp.MustCompile(`^0?[0-7]{3}$`)

func parseOctalModeString(s string) (uint32, error) {
	if !octalModePattern.MatchString(s) {
		return 0, errors.New("mode must be a 3-4 digit octal string")
	}
	v, err := strconv.ParseUint(s, 8, 32)
	if err != nil || v > 0777 {
		return 0, errors.New("invalid mode")
	}
	return uint32(v), nil
}

// parseWriteMode 解析 write_at 的可选 mode：八进制字符串或十进制数字。
func parseWriteMode(raw json.RawMessage) (uint32, error) {
	if len(raw) == 0 || string(raw) == "null" {
		return 0, nil
	}
	if raw[0] == '"' {
		var s string
		if err := json.Unmarshal(raw, &s); err != nil {
			return 0, errors.New("invalid mode")
		}
		return parseOctalModeString(s)
	}
	var n uint32
	if err := json.Unmarshal(raw, &n); err != nil || n > 0777 {
		return 0, errors.New("mode must be 0..0777")
	}
	return n, nil
}

// fileOpPayload 把完整 FileOpPayload 展开为下发 map（保留 omitempty 语义），
// 避免旧版只传 op/path/path2/content_b64 而丢失 offset/length/mode。
func fileOpPayload(p proto.FileOpPayload) map[string]any {
	m := map[string]any{"op": p.Op, "path": p.Path}
	if p.Path2 != "" {
		m["path2"] = p.Path2
	}
	if p.ContentB64 != "" {
		m["content_b64"] = p.ContentB64
	}
	if p.Offset != 0 {
		m["offset"] = p.Offset
	}
	if p.Length != 0 {
		m["length"] = p.Length
	}
	if p.Mode != 0 {
		m["mode"] = p.Mode
	}
	return m
}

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
	trace, err := a.Hub.SendTrace(serverID, proto.CmdFileOp, fileOpPayload(p))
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

// handleFileChunkRead 读取文件分块：offset >= 0，length 1..4 MiB（缺省 1 MiB）。
func (a *App) handleFileChunkRead(c *gin.Context) {
	path := c.Query("path")
	if path == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "path required"})
		return
	}
	offset := int64(0)
	if raw := c.Query("offset"); raw != "" {
		v, err := strconv.ParseInt(raw, 10, 64)
		if err != nil || v < 0 {
			c.JSON(http.StatusBadRequest, gin.H{"error": "offset must be >= 0"})
			return
		}
		offset = v
	}
	length := fileChunkDefaultLength
	if raw := c.Query("length"); raw != "" {
		v, err := strconv.Atoi(raw)
		if err != nil || v < 1 || v > fileChunkMaxBytes {
			c.JSON(http.StatusBadRequest, gin.H{"error": "length must be 1..4194304"})
			return
		}
		length = v
	}
	res, ok := a.fileOpCall(c, proto.FileOpPayload{Op: "read_chunk", Path: path, Offset: offset, Length: length})
	if !ok {
		return
	}
	if res.Status == "ok" {
		if _, err := base64.StdEncoding.DecodeString(res.ContentB64); err != nil {
			c.JSON(http.StatusBadGateway, gin.H{"error": "corrupt content from agent"})
			return
		}
	}
	fileOpRespond(c, res)
}

// handleFileChunkWrite 在指定偏移写入分块：解码后 <= 4 MiB，offset >= 0。
func (a *App) handleFileChunkWrite(c *gin.Context) {
	var in struct {
		Path       string          `json:"path"`
		Offset     int64           `json:"offset"`
		ContentB64 string          `json:"content_b64"`
		Mode       json.RawMessage `json:"mode,omitempty"`
	}
	if err := c.ShouldBindJSON(&in); err != nil || in.Path == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "path and content required"})
		return
	}
	if in.Offset < 0 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "offset must be >= 0"})
		return
	}
	dec, err := base64.StdEncoding.DecodeString(in.ContentB64)
	if err != nil || len(dec) > fileChunkMaxBytes {
		c.JSON(http.StatusBadRequest, gin.H{"error": "content missing, invalid, or exceeds 4MB"})
		return
	}
	mode, err := parseWriteMode(in.Mode)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	res, ok := a.fileOpCall(c, proto.FileOpPayload{Op: "write_at", Path: in.Path, Offset: in.Offset, ContentB64: in.ContentB64, Mode: mode})
	if !ok {
		return
	}
	fileOpRespond(c, res)
}

// handleFileChmod 修改权限：mode 必须为 3-4 位八进制字符串。
func (a *App) handleFileChmod(c *gin.Context) {
	var in struct {
		Path string          `json:"path"`
		Mode json.RawMessage `json:"mode"`
	}
	if err := c.ShouldBindJSON(&in); err != nil || in.Path == "" || len(in.Mode) == 0 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "path and mode required"})
		return
	}
	if in.Mode[0] != '"' {
		c.JSON(http.StatusBadRequest, gin.H{"error": "mode must be a 3-4 digit octal string"})
		return
	}
	var modeStr string
	if err := json.Unmarshal(in.Mode, &modeStr); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid mode"})
		return
	}
	mode, err := parseOctalModeString(modeStr)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	res, ok := a.fileOpCall(c, proto.FileOpPayload{Op: "chmod", Path: in.Path, Mode: mode})
	if !ok {
		return
	}
	fileOpRespond(c, res)
}

// handleFileStat 读取文件元数据。
func (a *App) handleFileStat(c *gin.Context) {
	var in struct {
		Path string `json:"path"`
	}
	if err := c.ShouldBindJSON(&in); err != nil || in.Path == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "path required"})
		return
	}
	res, ok := a.fileOpCall(c, proto.FileOpPayload{Op: "stat", Path: in.Path})
	if !ok {
		return
	}
	fileOpRespond(c, res)
}

// handleFileHash 计算文件 SHA256。
func (a *App) handleFileHash(c *gin.Context) {
	var in struct {
		Path string `json:"path"`
	}
	if err := c.ShouldBindJSON(&in); err != nil || in.Path == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "path required"})
		return
	}
	res, ok := a.fileOpCall(c, proto.FileOpPayload{Op: "hash", Path: in.Path})
	if !ok {
		return
	}
	fileOpRespond(c, res)
}

// handleFileCopy 复制文件/目录：src -> dst。
func (a *App) handleFileCopy(c *gin.Context) {
	var in struct {
		Src string `json:"src"`
		Dst string `json:"dst"`
	}
	if err := c.ShouldBindJSON(&in); err != nil || in.Src == "" || in.Dst == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "src and dst required"})
		return
	}
	res, ok := a.fileOpCall(c, proto.FileOpPayload{Op: "copy", Path: in.Src, Path2: in.Dst})
	if !ok {
		return
	}
	fileOpRespond(c, res)
}

// handleFileMove 移动文件/目录：src -> dst。
func (a *App) handleFileMove(c *gin.Context) {
	var in struct {
		Src string `json:"src"`
		Dst string `json:"dst"`
	}
	if err := c.ShouldBindJSON(&in); err != nil || in.Src == "" || in.Dst == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "src and dst required"})
		return
	}
	res, ok := a.fileOpCall(c, proto.FileOpPayload{Op: "move", Path: in.Src, Path2: in.Dst})
	if !ok {
		return
	}
	fileOpRespond(c, res)
}

// handleFileArchive 打包：src 单路径或 srcs 多路径（以 \n 拼接后置于 Path）。
func (a *App) handleFileArchive(c *gin.Context) {
	var in struct {
		Src  string   `json:"src"`
		Srcs []string `json:"srcs"`
		Dst  string   `json:"dst"`
	}
	if err := c.ShouldBindJSON(&in); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "bad request"})
		return
	}
	src := in.Src
	if len(in.Srcs) > 0 {
		src = strings.Join(in.Srcs, "\n")
	}
	if src == "" || in.Dst == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "src/srcs and dst required"})
		return
	}
	res, ok := a.fileOpCall(c, proto.FileOpPayload{Op: "archive", Path: src, Path2: in.Dst})
	if !ok {
		return
	}
	fileOpRespond(c, res)
}

// handleFileExtract 解包：src 归档 -> dst 目录。
func (a *App) handleFileExtract(c *gin.Context) {
	var in struct {
		Src string `json:"src"`
		Dst string `json:"dst"`
	}
	if err := c.ShouldBindJSON(&in); err != nil || in.Src == "" || in.Dst == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "src and dst required"})
		return
	}
	res, ok := a.fileOpCall(c, proto.FileOpPayload{Op: "extract", Path: in.Src, Path2: in.Dst})
	if !ok {
		return
	}
	fileOpRespond(c, res)
}

// handleFileReplace 将临时文件原子替换到目标路径（分块上传落盘收尾）。
func (a *App) handleFileReplace(c *gin.Context) {
	var in struct {
		Src string `json:"src"`
		Dst string `json:"dst"`
	}
	if err := c.ShouldBindJSON(&in); err != nil || in.Src == "" || in.Dst == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "src and dst required"})
		return
	}
	res, ok := a.fileOpCall(c, proto.FileOpPayload{Op: "replace", Path: in.Src, Path2: in.Dst})
	if !ok {
		return
	}
	fileOpRespond(c, res)
}
