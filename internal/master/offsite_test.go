package master

import (
	"strings"
	"testing"
)

func TestValidateOffsiteTarget(t *testing.T) {
	good := []string{
		"b2:panel-backups",
		"s3:bucket/panel/db",
		"/mnt/nas/panel-backups",
		"gdrive:backups.server-panel",
		"my_remote-1:dir/sub",
	}
	for _, g := range good {
		if err := validateOffsiteTarget(g); err != nil {
			t.Fatalf("valid target %q rejected: %v", g, err)
		}
	}
	bad := []string{
		"",                       // 空
		"/mnt/../etc",            // 穿越
		"b2:../escape",           // 远端路径穿越
		"a b:bucket",             // 空格
		"target;rm -rf",          // 注入形态
		"$HOME/backup",           // 变量展开形态
		strings.Repeat("a", 250), // 超长
	}
	for _, b := range bad {
		if err := validateOffsiteTarget(b); err == nil {
			t.Fatalf("invalid target %q accepted", b)
		}
	}
}
