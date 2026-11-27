package master

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/google/uuid"
)

func TestWindowsJobIncrementalOutput(t *testing.T) {
	if err := os.MkdirAll(windowsJobDir, 0700); err != nil {
		t.Fatal(err)
	}
	id := uuid.NewString()
	status := filepath.Join(windowsJobDir, id+".json")
	logPath := filepath.Join(windowsJobDir, id+".log")
	t.Cleanup(func() { _ = os.Remove(status); _ = os.Remove(logPath) })
	if err := os.WriteFile(status, []byte("null"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(logPath, []byte("first\n"), 0600); err != nil {
		t.Fatal(err)
	}
	res := checkWindowsMCPJob("windows."+id, 0, 1024)
	if res["state"] != "running" || res["output"] != "first\n" {
		t.Fatalf("running log missing: %v", res)
	}
	offset := res["next_offset"].(int64)
	if err := os.WriteFile(logPath, []byte("first\nsecond\n"), 0600); err != nil {
		t.Fatal(err)
	}
	res = checkWindowsMCPJob("windows."+id, offset, 1024)
	if res["output"] != "second\n" || res["state"] != "running" {
		t.Fatalf("incremental log missing: %v", res)
	}
	result, err := json.Marshal(mcpExecResult{Exit: 0, Completed: true, Status: "completed"})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(status, result, 0600); err != nil {
		t.Fatal(err)
	}
	res = checkWindowsMCPJob("windows."+id, 0, 1024)
	if res["state"] != "completed" || res["exit"] != 0 || res["output"] != "first\nsecond\n" {
		t.Fatalf("completed log missing: %v", res)
	}
}
