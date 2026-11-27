package master

import (
	"bytes"
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestProjectRelative(t *testing.T) {
	for _, tt := range []struct {
		root, requested, want string
		ok                    bool
	}{
		{"/srv/project", "/srv/project", ".", true},
		{"/srv/project", "/srv/project/a/b.go", "a/b.go", true},
		{"/srv/project", "/srv/project-other/a.go", "", false},
		{"/srv/project", "/srv/project/../secret", "", false},
		{"D:\\项目", "d:\\项目\\src\\main.go", "src/main.go", true},
		{"D:\\项目", "D:\\项目\\..\\secret", "", false},
		{"D:\\项目", "D:\\项目\\a.txt:stream", "", false},
		{"D:\\项目", "C:\\项目\\a", "", false},
		{"/", "/a", "a", true},
		{"D:\\", "D:\\src\\main.go", "src/main.go", true},
	} {
		got, err := projectRelative(tt.root, tt.requested)
		if (err == nil) != tt.ok || got != tt.want {
			t.Errorf("%q %q => %q %v; want %q (%v)", tt.root, tt.requested, got, err, tt.want, tt.ok)
		}
	}
}

func TestProjectMCPScope(t *testing.T) {
	app := testApp(t)
	app.DB.Create(&Server{ID: "project-node", Name: "project-server", OS: "linux"})
	app.DB.Create(&Server{ID: "other-node", Name: "not-in-project", OS: "linux"})
	const token = "project-scope-test"
	app.DB.Create(&MCPLink{TokenHash: shareTokenHash(token), Scope: mcpScopeProject, ProjectServerID: "project-node", ProjectRoot: "/srv/project", ExpiresAt: time.Now().Add(time.Hour)})
	router := app.Router()
	rpc := func(body string) string {
		req := httptest.NewRequest("POST", "/api/v1/mcp/"+token, bytes.NewBufferString(body))
		req.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		router.ServeHTTP(w, req)
		return w.Body.String()
	}
	var listed struct {
		Result struct{ Tools []struct{ Name string } }
	}
	if err := json.Unmarshal([]byte(rpc(`{"jsonrpc":"2.0","id":1,"method":"tools/list"}`)), &listed); err != nil {
		t.Fatal(err)
	}
	if len(listed.Result.Tools) != 4 {
		t.Fatalf("unexpected tools %+v", listed)
	}
	result := rpc(`{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"list_servers","arguments":{}}}`)
	if !strings.Contains(result, "project-server") || strings.Contains(result, "not-in-project") {
		t.Fatal(result)
	}
	for _, name := range []string{"execute_command", "write_file", "search_code", "check_job", "transfer_file"} {
		result = rpc(`{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"` + name + `","arguments":{}}}`)
		if !strings.Contains(result, "tool not available") {
			t.Fatal(result)
		}
	}
	result = rpc(`{"jsonrpc":"2.0","id":4,"method":"tools/call","params":{"name":"list_dir","arguments":{"server_id":"project-node","path":"/etc"}}}`)
	if !strings.Contains(result, "outside the project root") {
		t.Fatal(result)
	}
	result = rpc(`{"jsonrpc":"2.0","id":5,"method":"tools/call","params":{"name":"list_dir","arguments":{"server_id":"other-node","path":"/srv/project"}}}`)
	if !strings.Contains(result, "outside this project link") {
		t.Fatal(result)
	}
	result = rpc(`{"jsonrpc":"2.0","id":6,"method":"tools/call","params":{"name":"list_dir","arguments":{"server_id":"project-node","path":"/srv/project"}}}`)
	if !strings.Contains(result, "project_files.v1") {
		t.Fatal(result)
	}
}
