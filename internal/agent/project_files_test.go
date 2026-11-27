package agent

import (
	"encoding/base64"
	"os"
	"path/filepath"
	"testing"

	"github.com/example/server-panel/internal/proto"
)

func TestProjectFiles(t *testing.T) {
	parent := t.TempDir()
	root := filepath.Join(parent, "project")
	if err := os.Mkdir(root, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "main.txt"), []byte("inside"), 0600); err != nil {
		t.Fatal(err)
	}
	outside := filepath.Join(parent, "secret.txt")
	if err := os.WriteFile(outside, []byte("outside"), 0600); err != nil {
		t.Fatal(err)
	}
	read := func(rel string) proto.FileOpResultPayload {
		return runFileOp(proto.FileOpPayload{Op: "project_read", Path: root, Path2: rel})
	}
	res := read("main.txt")
	raw, err := base64.StdEncoding.DecodeString(res.ContentB64)
	if res.Status != "ok" || err != nil || string(raw) != "inside" {
		t.Fatalf("unexpected read: %+v", res)
	}
	res = runFileOp(proto.FileOpPayload{Op: "project_list", Path: root, Path2: "."})
	if res.Status != "ok" || len(res.Entries) != 1 || res.Entries[0].Name != "main.txt" {
		t.Fatalf("unexpected listing: %+v", res)
	}
	for _, rel := range []string{"../secret.txt", outside} {
		if res := read(rel); res.Status == "ok" {
			t.Fatalf("escaped root: %s", rel)
		}
	}
	if err := os.Symlink(outside, filepath.Join(root, "link")); err == nil {
		if res := read("link"); res.Status == "ok" {
			t.Fatal("escaped root through symlink")
		}
	} else {
		t.Logf("symlink creation unavailable: %v", err)
	}
}
