package master

import (
	"bytes"
	"encoding/json"
	"net/http/httptest"
	"testing"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
)

func TestMCPVersionAndSessionLifecycle(t *testing.T) {
	mcpLimitBucket = newBucket(1000, time.Minute)
	app := testApp(t)
	const token = "protocol-test-token"
	app.DB.Create(&MCPLink{TokenHash: shareTokenHash(token), ExpiresAt: time.Now().Add(time.Hour)})
	router := app.Router()
	endpoint := "/api/v1/mcp/" + token
	call := func(method, body, session string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, endpoint, bytes.NewBufferString(body))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Mcp-Session-Id", session)
		response := httptest.NewRecorder()
		router.ServeHTTP(response, req)
		return response
	}

	response := call("POST", `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2099-01-01"}}`, "")
	var initialized struct { Result struct { ProtocolVersion string `json:"protocolVersion"` } `json:"result"` }
	if err := json.Unmarshal(response.Body.Bytes(), &initialized); err != nil || response.Code != 200 || initialized.Result.ProtocolVersion != "2025-11-25" {
		t.Fatalf("initialize: status=%d body=%s", response.Code, response.Body)
	}
	session := response.Header().Get("Mcp-Session-Id")
	if session == "" { t.Fatal("missing session ID") }
	list := `{"jsonrpc":"2.0","id":2,"method":"tools/list"}`
	if response = call("POST", list, session); response.Code != 200 { t.Fatalf("list: %d", response.Code) }
	var listed struct {
		Result struct {
			Tools []struct {
				Name        string `json:"name"`
				Annotations struct {
					ReadOnlyHint bool `json:"readOnlyHint"`
				} `json:"annotations"`
			} `json:"tools"`
		} `json:"result"`
	}
	if err := json.Unmarshal(response.Body.Bytes(), &listed); err != nil || len(listed.Result.Tools) == 0 {
		t.Fatalf("tools/list parse: %v body=%s", err, response.Body)
	}
	for _, tool := range listed.Result.Tools {
		switch tool.Name {
		case "list_servers", "inspect_service", "read_file_lines":
			if !tool.Annotations.ReadOnlyHint {
				t.Fatalf("expected readOnlyHint=true for %s", tool.Name)
			}
		case "execute_command", "write_file":
			if tool.Annotations.ReadOnlyHint {
				t.Fatalf("expected readOnlyHint=false for %s", tool.Name)
			}
		}
	}
	if response = call("POST", list, "unknown-session"); response.Code != 404 { t.Fatalf("unknown session: %d", response.Code) }
	if response = call("DELETE", "", session); response.Code != 204 { t.Fatalf("delete: %d", response.Code) }
	if response = call("POST", list, session); response.Code != 404 { t.Fatalf("deleted session: %d", response.Code) }
}

func TestServerReferencesAndTags(t *testing.T) {
	app := testApp(t)
	app.DB.Create(&Server{ID: "a", Name: "web-hk", IPv4: "192.0.2.1", Group: "prod", Tags: []string{"hk"}})
	app.DB.Create(&Server{ID: "b", Name: "web-us", IPv4: "192.0.2.2", Group: "prod", Tags: []string{"us"}})
	ids, err := app.resolveMCPServerIDs([]string{"tag:hk", "group:prod", "192.0.2.1"})
	if err != nil || len(ids) != 2 || ids[0] != "a" || ids[1] != "b" { t.Fatalf("ids=%v error=%v", ids, err) }
	token := login(t, app)
	req := httptest.NewRequest("GET", "/api/v1/servers/web-hk", nil)
	req.Header.Set("Authorization", "Bearer "+token)
	response := httptest.NewRecorder()
	app.Router().ServeHTTP(response, req)
	if response.Code != 200 { t.Fatalf("name route: %d %s", response.Code, response.Body) }
	req = httptest.NewRequest("PATCH", "/api/v1/servers/192.0.2.1", bytes.NewBufferString(`{"tags":["hk","edge"]}`))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+token)
	response = httptest.NewRecorder()
	app.Router().ServeHTTP(response, req)
	if response.Code != 200 { t.Fatalf("tag update: %d %s", response.Code, response.Body) }
	ids, err = app.resolveMCPServerIDs([]string{"tag:edge"})
	if err != nil || len(ids) != 1 || ids[0] != "a" { t.Fatalf("updated tags=%v error=%v", ids, err) }
}

func TestMCPAnnotationsAndLargeResultAvoidsDoublePayload(t *testing.T) {
	tools := mcpToolDefinitions()
	if len(tools) != 14 {
		t.Fatalf("expected 14 tools, got %d", len(tools))
	}
	seenReadOnly := map[string]bool{}
	for _, tool := range tools {
		name, _ := tool["name"].(string)
		ann, ok := tool["annotations"].(gin.H)
		if !ok {
			t.Fatalf("tool %s missing annotations", name)
		}
		if ro, _ := ann["readOnlyHint"].(bool); ro {
			seenReadOnly[name] = true
		}
	}
	for _, roName := range []string{"list_servers", "check_servers", "check_job", "get_project_overview", "read_file_lines", "search_code", "inspect_service"} {
		if !seenReadOnly[roName] {
			t.Fatalf("expected %s to have readOnlyHint=true", roName)
		}
	}
	if seenReadOnly["execute_command"] || seenReadOnly["write_file"] {
		t.Fatal("mutating tools must not set readOnlyHint=true")
	}

	large := gin.H{"output": strings.Repeat("A", 40<<10)}
	modernRes := mcpToolResult(large, true)
	content := modernRes["content"].([]gin.H)
	if len(content[0]["text"].(string)) > 256 {
		t.Fatalf("expected compact summary in content[0].text for large modern response, got len=%d", len(content[0]["text"].(string)))
	}
	legacyRes := mcpToolResult(large, false)
	legacyContent := legacyRes["content"].([]gin.H)
	if len(legacyContent[0]["text"].(string)) < 40<<10 {
		t.Fatalf("expected full text for legacy client, got len=%d", len(legacyContent[0]["text"].(string)))
	}
}
