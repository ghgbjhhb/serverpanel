package master

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
)

func TestServerListDatabaseFailureIsNotEmptyFleet(t *testing.T) {
	app := testApp(t)
	sqlDB, err := app.DB.DB()
	if err != nil {
		t.Fatal(err)
	}
	if err := sqlDB.Close(); err != nil {
		t.Fatal(err)
	}
	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/api/v1/servers", nil)
	c, _ := gin.CreateTestContext(w)
	c.Request = req
	app.handleListServers(c)
	if w.Code != http.StatusServiceUnavailable {
		t.Fatalf("DB unavailable should return 503, not 200 with empty fleet: status=%d body=%s", w.Code, w.Body.String())
	}
	if strings.Contains(w.Body.String(), "items") {
		t.Fatal("failure must not pretend the fleet has zero servers")
	}
}
