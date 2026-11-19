package master

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/example/server-panel/internal/proto"
	"github.com/gin-gonic/gin"
)

func TestMasterVersionIsIndependentFromAgentVersion(t *testing.T) {
	if MasterVersion != "0.8.16" {
		t.Fatalf("unexpected Master release version: %s", MasterVersion)
	}
	// Master and Agent release identifiers are independent. A Master-only
	// version bump must not silently pretend that Agents were upgraded.
	if proto.AgentVersion == MasterVersion {
		t.Fatalf("master and agent versions unexpectedly identical: %s", MasterVersion)
	}
	app := &App{Cfg: Config{BuildVersion: "v" + MasterVersion}}
	rec := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(rec)
	c.Request = httptest.NewRequest(http.MethodGet, "/api/v1/version", strings.NewReader(""))
	app.handleVersion(c)
	var data struct {
		Master string `json:"master"`
		Agent  string `json:"agent"`
		Build  string `json:"build"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &data); err != nil {
		t.Fatalf("version response decode: %v", err)
	}
	if data.Master != MasterVersion || data.Agent != proto.AgentVersion || data.Build != "v"+MasterVersion {
		t.Fatalf("version response unexpected: %+v", data)
	}
}
