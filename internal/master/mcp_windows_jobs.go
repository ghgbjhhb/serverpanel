package master

import (
	"context"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
)

// windowsJobCancels 注册当前进程内正在执行的 Windows 任务（key = jobID，
// val = context.CancelFunc）。startWindowsMCPJob 启动时注册，结束（含取消）
// 后注销。取消时触发 runMCPCommandStream 的 ctx.Done() 向 Agent 发送
// op:"stop"，由 Agent 终止远端进程。
var windowsJobCancels sync.Map

func registerWindowsJobCancel(jobID string, cancel context.CancelFunc) {
	windowsJobCancels.Store(jobID, cancel)
}

func unregisterWindowsJobCancel(jobID string) {
	windowsJobCancels.Delete(jobID)
}

// cancelWindowsMCPJob 取消一个正在执行的 Windows 任务；返回 false 表示
// 该任务没有活跃的本地执行句柄（已结束或 Master 重启后的孤儿记录）。
func cancelWindowsMCPJob(jobID string) bool {
	v, ok := windowsJobCancels.Load(jobID)
	if !ok {
		return false
	}
	if cancel, ok := v.(context.CancelFunc); ok {
		cancel()
		return true
	}
	return false
}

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
	ctx, cancel := context.WithCancel(context.Background())
	registerWindowsJobCancel(jobID, cancel)
	go func() {
		// 无论正常结束还是被用户取消，都注销句柄并释放 ctx。
		defer unregisterWindowsJobCancel(jobID)
		defer cancel()
		result := a.runMCPCommandStream(ctx, serverID, script, timeout, true, func(chunk string) {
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
		// updateTask 已内置 cancelled 终态保护：数据库里已被 handleTaskCancel
		// 标为 cancelled 的记录不会被这里的 completed 覆盖。
		finalState := "completed"
		if result.Status == "cancelled" {
			finalState = "cancelled"
		}
		a.updateTask(jobID, gin.H{"state": finalState, "exit": result.Exit, "output": result.Output + "\n" + result.Err})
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
