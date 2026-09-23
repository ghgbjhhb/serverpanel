package master

import (
	"bytes"
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"
)

// TestSettingsTimezone 默认上海：新库 GET 回默认；PUT 非法 400；PUT 空回默认；PUT 有效持久化。
func TestSettingsTimezone(t *testing.T) {
	app := testApp(t)
	tk := login(t, app)
	r := app.Router()
	get := func() Settings {
		w := httptest.NewRecorder()
		req := httptest.NewRequest("GET", "/api/v1/settings", nil)
		req.Header.Set("Authorization", "Bearer "+tk)
		r.ServeHTTP(w, req)
		if w.Code != 200 {
			t.Fatalf("get settings code=%d body=%s", w.Code, w.Body.String())
		}
		var s Settings
		if err := json.Unmarshal(w.Body.Bytes(), &s); err != nil {
			t.Fatal(err)
		}
		return s
	}
	put := func(tz string) (int, string) {
		body, _ := json.Marshal(map[string]any{
			"cpu_warn": 90, "mem_warn": 90, "disk_warn": 90, "offline_sec": 60,
			"alert_streak": 2, "cert_warn_days": 30, "timezone": tz,
		})
		w := httptest.NewRecorder()
		req := httptest.NewRequest("PUT", "/api/v1/settings", bytes.NewReader(body))
		req.Header.Set("Authorization", "Bearer "+tk)
		r.ServeHTTP(w, req)
		return w.Code, w.Body.String()
	}
	if s := get(); s.Timezone != DefaultTimezone {
		t.Fatalf("default timezone = %q, want %q", s.Timezone, DefaultTimezone)
	}
	if code, body := put("Mars/Olympus"); code != 400 || !strings.Contains(body, "invalid timezone") {
		t.Fatalf("bad tz: code=%d body=%s", code, body)
	}
	if code, _ := put(""); code != 200 {
		t.Fatalf("empty tz code=%d", code)
	}
	if s := get(); s.Timezone != DefaultTimezone {
		t.Fatalf("empty tz should fall back, got %q", s.Timezone)
	}
	if code, _ := put("America/New_York"); code != 200 {
		t.Fatalf("valid tz code=%d", code)
	}
	if s := get(); s.Timezone != "America/New_York" {
		t.Fatalf("tz not persisted, got %q", s.Timezone)
	}
	// 坏数据回退：库里写非法值，读路径仍给默认，不炸展示层。
	if err := app.DB.Model(&Settings{}).Where("id = ?", 1).Update("timezone", "No/Such_Zone").Error; err != nil {
		t.Fatal(err)
	}
	app.settingsCache.Store((*Settings)(nil))
	if s := app.loadSettings(); s.Timezone != DefaultTimezone {
		t.Fatalf("db bad tz should fall back, got %q", s.Timezone)
	}
	if got := normalizeTimezone("No/Such_Zone"); got != DefaultTimezone {
		t.Fatalf("normalize bad tz = %q", got)
	}
	if got := normalizeTimezone(""); got != DefaultTimezone {
		t.Fatalf("normalize empty tz = %q", got)
	}
}
