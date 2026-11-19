package agent

import (
	"context"
	"os"
	"runtime"
	"strings"
	"testing"
)

func TestLongScriptExecution(t *testing.T) {
	script := strings.Repeat("# padding\n", 50000) + "printf long-script-ok"
	if runtime.GOOS == "windows" {
		script = strings.Repeat("# padding\r\n", 40000) + "Write-Output 'long-script-ok'"
	}
	cmd, cleanup, err := buildExecCommand(context.Background(), script)
	if err != nil {
		t.Fatal(err)
	}
	path := cmd.Args[len(cmd.Args)-1]
	output, err := cmd.Output()
	cleanup()
	if err != nil || !strings.Contains(string(output), "long-script-ok") {
		t.Fatalf("output=%q error=%v", output, err)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("temporary script remains: %v", err)
	}
}

func TestOutputWindowKeepsFirstAndLast(t *testing.T) {
	window := &outputWindow{}
	data := "HEAD" + strings.Repeat("x", 600000) + "TAIL"
	for pos := 0; pos < len(data); pos += 7000 {
		_, _ = window.Write([]byte(data[pos:min(pos+7000, len(data))]))
	}
	result := string(window.head) + string(window.tail)
	if window.total != len(data) || len(result) != execMaxOut || !strings.HasPrefix(result, "HEAD") || !strings.HasSuffix(result, "TAIL") {
		t.Fatalf("total=%d length=%d head=%q tail=%q", window.total, len(result), result[:4], result[len(result)-4:])
	}
}
