package master

import (
	"strings"
	"testing"
	"time"

	"github.com/example/server-panel/internal/proto"
	"github.com/gin-gonic/gin"
)

func TestTaskIndexLifecycle(t *testing.T) {
	app := testApp(t)
	const id = "windows.37d2dce2-69eb-4742-b1ba-335e4cbba654"
	app.recordTask(id, "command", "win")
	app.updateTask(id, gin.H{"state": "running", "output": "partial", "has_more": true})
	var row TaskRecord
	if err := app.DB.First(&row, "id = ?", id).Error; err != nil {
		t.Fatal(err)
	}
	if row.State != "running" || row.LogTail != "" {
		t.Fatalf("unexpected running task: %+v", row)
	}
	app.updateTask(id, gin.H{"state": "completed", "exit": 1, "output": strings.Repeat("中", 9000)})
	if err := app.DB.First(&row, "id = ?", id).Error; err != nil {
		t.Fatal(err)
	}
	if row.State != "failed" || row.Exit == nil || *row.Exit != 1 || len([]rune(row.LogTail)) != 8192 {
		t.Fatalf("unexpected final state: %s", row.State)
	}
	app.recoverTaskIndex()
	if err := app.DB.First(&row, "id = ?", id).Error; err != nil {
		t.Fatal(err)
	}
	if row.State != "failed" {
		t.Fatal("completed record was overwritten")
	}
	app.recordTask("windows.interrupted", "command", "win")
	app.recordTask("linux.continuing", "command", "linux")
	app.recoverTaskIndex()
	var recovered TaskRecord
	if err := app.DB.First(&recovered, "id = ?", "windows.interrupted").Error; err != nil {
		t.Fatal(err)
	}
	if recovered.State != "interrupted" {
		t.Fatal(recovered.State)
	}
	if err := app.DB.First(&TaskRecord{}, "id = ? AND state = ?", "linux.continuing", "running").Error; err != nil {
		t.Fatal(err)
	}
}

func TestAgentConnectionPreservesNewerConnection(t *testing.T) {
	app := testApp(t)
	first := time.Now().UTC().Truncate(time.Second)
	next := first.Add(time.Second)
	app.recordAgentConnected("node", "192.0.2.1", "panel.example", first)
	app.recordAgentDisconnected("node", first, "read timeout")
	app.recordAgentConnected("node", "192.0.2.2", "panel.example", next)
	app.recordAgentDisconnected("node", first, "old connection ended")
	app.recordAgentReport("node", next, &proto.ConnectionReport{MasterBase: "https://user:password@panel.example:10443/?token=hidden", DNS: []string{"192.0.2.2", "invalid"}, Failures: 2, LastError: "tls"})
	var row AgentConnectionRecord
	if err := app.DB.First(&row, "server_id = ?", "node").Error; err != nil {
		t.Fatal(err)
	}
	if row.Connections != 2 || row.Peer != "192.0.2.2" || row.DisconnectReason != "read timeout" {
		t.Fatalf("unexpected record: %+v", row)
	}
	if !strings.Contains(row.ReportJSON, "https://panel.example:10443") || strings.Contains(row.ReportJSON, "password") || strings.Contains(row.ReportJSON, "hidden") || strings.Contains(row.ReportJSON, "invalid") {
		t.Fatal(row.ReportJSON)
	}
}
