package master

import (
	"context"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
)

// windowsJobDirFor 计算 Windows 作业状态/日志目录：优先 Master 数据目录
// （Windows 上没有 /tmp），未配置时回退到系统临时目录。
func windowsJobDirFor(dataDir string) string {
	if dir := strings.TrimSpace(dataDir); dir != "" {
		return filepath.Join(dir, "mcp-windows-jobs")
	}
	return filepath.Join(os.TempDir(), "panel-mcp-windows-jobs")
}

func (a *App) windowsJobDir() string {
	if a == nil {
		return windowsJobDirFor("")
	}
	return windowsJobDirFor(a.Cfg.DataDir)
}

func (a *App) startWindowsMCPJob(serverID, script string, timeout int) (string, error) {
	if timeout == 0 {
		timeout = 600
	}
	id := uuid.NewString()
	dir := a.windowsJobDir()
	if err := os.MkdirAll(dir, 0700); err != nil {
		return "", err
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return "", err
	}
	for _, entry := range entries {
		if info, err := entry.Info(); err == nil && time.Since(info.ModTime()) > 7*24*time.Hour {
			_ = os.Remove(filepath.Join(dir, entry.Name()))
		}
	}
	file := filepath.Join(dir, id+".json")
	logFile, err := os.OpenFile(filepath.Join(dir, id+".log"), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return "", err
	}
	if err := os.WriteFile(file, []byte("null"), 0600); err != nil {
		logFile.Close()
		_ = os.Remove(logFile.Name())
		return "", err
	}
	jobID := "windows." + id
	a.recordTask(jobID, "command", serverID)
	go func() {
		result := a.runMCPCommandStream(context.Background(), serverID, script, timeout, true, func(chunk string) {
			if _, err := logFile.WriteString(chunk); err != nil {
				logHub("Windows job log: " + err.Error())
			}
		})
		if result.Err != "" {
			if _, err := logFile.WriteString("\n" + result.Err); err != nil {
				logHub("Windows job log: " + err.Error())
			}
		}
		if err := logFile.Close(); err != nil {
			logHub("Windows job log: " + err.Error())
		}
		a.updateTask(jobID, gin.H{"state": "completed", "exit": result.Exit, "output": result.Output + "\n" + result.Err})
		data, err := json.Marshal(result)
		if err != nil {
			logHub("windows MCP job: " + err.Error())
			return
		}
		if err := os.WriteFile(file+".tmp", data, 0600); err != nil {
			logHub("windows MCP job: " + err.Error())
			return
		}
		if err := os.Rename(file+".tmp", file); err != nil {
			logHub("windows MCP job: " + err.Error())
		}
	}()
	return jobID, nil
}

func (a *App) checkWindowsMCPJob(jobID string, offset int64, maxBytes int) gin.H {
	return checkWindowsMCPJob(a.windowsJobDir(), jobID, offset, maxBytes)
}

// checkWindowsMCPJob 以增量方式读取 Windows 作业日志：按 offset 定位后只读
// maxBytes 窗口，避免把整个（可能极大的）日志文件一次性读入内存。
func checkWindowsMCPJob(dir, jobID string, offset int64, maxBytes int) gin.H {
	idPart, ok := strings.CutPrefix(jobID, "windows.")
	if !ok {
		return gin.H{"ok": false, "error": "invalid job_id"}
	}
	id, err := uuid.Parse(idPart)
	if err != nil {
		return gin.H{"ok": false, "error": "invalid job_id"}
	}
	raw, err := os.ReadFile(filepath.Join(dir, id.String()+".json"))
	if err != nil {
		return gin.H{"ok": false, "error": "job not found"}
	}
	var result *mcpExecResult
	if err := json.Unmarshal(raw, &result); err != nil {
		return gin.H{"ok": false, "error": "invalid job record"}
	}
	state := "running"
	var exit any
	if result != nil {
		state, exit = "completed", result.Exit
	}
	if maxBytes <= 0 {
		maxBytes = mcpJobDefaultMaxBytes
	}
	maxBytes = min(maxBytes, mcpJobMaxBytesLimit)

	if res, ok := readWindowsJobLog(dir, id.String(), jobID, offset, maxBytes, state, exit); ok {
		return res
	}
	var output string
	if result != nil {
		output = result.Output
		if result.Err != "" {
			output += "\n" + result.Err
		}
	}
	body, start, next := windowOutput(output, offset, maxBytes)
	size := int64(len(output))
	return gin.H{"ok": true, "job_id": jobID, "state": state, "exit": exit, "bytes": size, "offset": start, "next_offset": next, "has_more": next < size, "output": body}
}

// readWindowsJobLog 用 Seek + LimitReader 读取日志窗口；日志文件不存在或不可读时返回 false。
func readWindowsJobLog(dir, id, jobID string, offset int64, maxBytes int, state string, exit any) (gin.H, bool) {
	f, err := os.Open(filepath.Join(dir, id+".log"))
	if err != nil {
		return nil, false
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return nil, false
	}
	size := info.Size()
	start := offset
	if start < 0 {
		start = max(0, size-int64(maxBytes))
	}
	start = min(start, size)
	if _, err := f.Seek(start, io.SeekStart); err != nil {
		return nil, false
	}
	buf, err := io.ReadAll(io.LimitReader(f, int64(maxBytes)))
	if err != nil {
		return nil, false
	}
	body, actualStart, next := alignUTF8Window(string(buf), start, start+int64(len(buf)) < size)
	return gin.H{
		"ok":          true,
		"job_id":      jobID,
		"state":       state,
		"exit":        exit,
		"bytes":       size,
		"offset":      actualStart,
		"next_offset": next,
		"has_more":    next < size,
		"output":      body,
	}, true
}

// windowOutput 按 maxBytes 窗口从内存字符串中切片，并修剪不完整的 UTF-8 边界。
func windowOutput(output string, offset int64, maxBytes int) (string, int64, int64) {
	size := int64(len(output))
	if offset < 0 {
		offset = max(0, size-int64(maxBytes))
	}
	offset = min(offset, size)
	end := min(size, offset+int64(maxBytes))
	return alignUTF8Window(output[offset:end], offset, end < size)
}
