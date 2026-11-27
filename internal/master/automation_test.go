package master

import (
	"testing"
	"time"
)

func TestAutomationValidation(t *testing.T) {
	req := automationRequest{Name: "maintenance", Kind: "command", Platform: "linux", ServerIDs: []string{"node"}, IntervalMinutes: 5, Script: "echo ok", Enabled: true}
	if validateAutomation(req) == nil {
		t.Fatal("enabled without confirmation")
	}
	req.Confirm = true
	if err := validateAutomation(req); err != nil {
		t.Fatal(err)
	}
	req.IntervalMinutes = 4
	if validateAutomation(req) == nil {
		t.Fatal("too short interval")
	}
	req.IntervalMinutes = 5
	req.Kind = "recovery"
	for _, name := range []string{"nginx;reboot", "-foo", "server-panel-master.service", "ServerPanelAgent", "*"} {
		req.Service = name
		if validateAutomation(req) == nil {
			t.Fatalf("accepted invalid service %q", name)
		}
	}
	req.Service = "nginx.service"
	if err := validateAutomation(req); err != nil {
		t.Fatal(err)
	}
}

func TestAutomationClaimSkipsOfflineAndDoesNotReplay(t *testing.T) {
	app := testApp(t)
	if err := app.DB.Create(&Server{ID: "offline", Name: "offline", OS: "linux ubuntu", Status: "offline"}).Error; err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	rule := AutomationRule{ID: "rule", Name: "job", Kind: "command", Platform: "linux", ServerIDs: []string{"offline"}, Script: "echo ok", IntervalMinutes: 5, Enabled: true, NextRun: now.Add(-time.Hour)}
	if err := app.DB.Create(&rule).Error; err != nil {
		t.Fatal(err)
	}
	app.runDueAutomation(now)
	var got AutomationRule
	if err := app.DB.First(&got, "id = ?", rule.ID).Error; err != nil {
		t.Fatal(err)
	}
	if got.Running || got.LastRun == nil || got.LastResult != "成功 0 · 正常 0 · 失败 0 · 跳过 1" || !got.NextRun.After(now) {
		t.Fatalf("unexpected result %+v", got)
	}
	next := got.NextRun
	app.runDueAutomation(now.Add(time.Minute))
	if err := app.DB.First(&got, "id = ?", rule.ID).Error; err != nil {
		t.Fatal(err)
	}
	if !got.NextRun.Equal(next) {
		t.Fatal("task replayed early")
	}
	var count int64
	if err := app.DB.Model(&TaskRecord{}).Count(&count).Error; err != nil || count != 0 {
		t.Fatalf("offline job should not execute: %d %v", count, err)
	}
}
