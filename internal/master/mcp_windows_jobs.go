package master

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
)

const windowsJobDir = "/tmp/panel-mcp-windows-jobs"

func (a *App) startWindowsMCPJob(serverID, script string, timeout int) (string, error) {
	if timeout == 0 {
		timeout = 600
	}
	id := uuid.NewString()
	if err := os.MkdirAll(windowsJobDir, 0700); err != nil {
		return "", err
	}
	entries, err := os.ReadDir(windowsJobDir)
	if err != nil {
		return "", err
	}
	for _, entry := range entries {
		if info, err := entry.Info(); err == nil && time.Since(info.ModTime()) > 7*24*time.Hour {
			_ = os.Remove(filepath.Join(windowsJobDir, entry.Name()))
		}
	}
	file := filepath.Join(windowsJobDir, id+".json")
	logFile, err := os.OpenFile(filepath.Join(windowsJobDir, id+".log"), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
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

func checkWindowsMCPJob(jobID string, offset int64, maxBytes int) gin.H {
	id, err := uuid.Parse(jobID[len("windows."):])
	if err != nil {
		return gin.H{"ok": false, "error": "invalid job_id"}
	}
	raw, err := os.ReadFile(filepath.Join(windowsJobDir, id.String()+".json"))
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
	var output string
	if data, err := os.ReadFile(filepath.Join(windowsJobDir, id.String()+".log")); err == nil {
		output = string(data)
	} else if result != nil {
		output = result.Output
		if result.Err != "" {
			output += "\n" + result.Err
		}
	}
	size := int64(len(output))
	if offset < 0 {
		offset = max(0, size-int64(maxBytes))
	}
	offset = min(offset, size)
	end := min(size, offset+int64(maxBytes))
	body, start, next := alignUTF8Window(output[offset:end], offset, end < size)
	return gin.H{"ok": true, "job_id": jobID, "state": state, "exit": exit, "bytes": size, "offset": start, "next_offset": next, "has_more": next < size, "output": body}
}
