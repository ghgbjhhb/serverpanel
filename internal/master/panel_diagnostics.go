package master

import (
	"context"
	"crypto/tls"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/shirou/gopsutil/v3/disk"
)

type panelCheck struct {
	Name   string `json:"name"`
	State  string `json:"state"`
	Detail string `json:"detail"`
}

func (a *App) handlePanelDiagnostics(c *gin.Context) {
	ctx, cancel := context.WithTimeout(c.Request.Context(), 12*time.Second)
	defer cancel()
	checks := []panelCheck{}
	add := func(name, state, detail string) {
		checks = append(checks, panelCheck{name, state, detail})
	}
	var count int
	if err := a.DB.WithContext(ctx).Raw("SELECT 1").Scan(&count).Error; err != nil {
		add("数据库", "error", err.Error())
	} else {
		st, err := os.Stat(a.dbPath())
		if err != nil {
			add("数据库", "error", err.Error())
		} else {
			add("数据库", "ok", fmt.Sprintf("SQLite 可读取 · %.1f MiB", float64(st.Size())/(1<<20)))
		}
	}
	if d, err := disk.Usage(a.Cfg.DataDir); err != nil {
		add("磁盘空间", "error", err.Error())
	} else {
		state := "ok"
		if d.Free < 1<<30 || d.UsedPercent >= 90 {
			state = "warning"
		}
		add("磁盘空间", state, fmt.Sprintf("剩余 %.2f GiB · 使用率 %.1f%%", float64(d.Free)/(1<<30), d.UsedPercent))
	}
	var servers []Server
	if err := a.DB.WithContext(ctx).Select("id", "name", "ipv4", "last_heartbeat", "status").Find(&servers).Error; err != nil {
		add("Agent", "error", err.Error())
	} else {
		online := 0
		var offline, missing []string
		for _, s := range servers {
			a.fillLive(&s, false)
			if s.Status == "online" {
				online++
				if s.IPv4 == "" {
					missing = append(missing, s.Name)
				}
			} else {
				offline = append(offline, s.Name)
			}
		}
		state := "ok"
		if len(offline) > 0 || len(missing) > 0 {
			state = "warning"
		}
		detail := fmt.Sprintf("在线 %d / %d", online, len(servers))
		if len(offline) > 0 {
			detail += "；离线：" + strings.Join(offline, "、")
		}
		if len(missing) > 0 {
			detail += "；公网 IPv4 缺失：" + strings.Join(missing, "、")
		}
		add("Agent", state, detail)
	}
	lost := metricsDropped.Load() + metricsWriteFail.Load() + networkProbeDropped.Load() + networkProbeWriteFail.Load()
	state := "ok"
	if lost > 0 {
		state = "warning"
	}
	add("指标采集", state, fmt.Sprintf("本次启动以来：指标丢弃 %d / 写入失败 %d；探测丢弃 %d / 写入失败 %d", metricsDropped.Load(), metricsWriteFail.Load(), networkProbeDropped.Load(), networkProbeWriteFail.Load()))
	var last Backup
	if err := a.DB.WithContext(ctx).Order("created_at desc").First(&last).Error; err != nil {
		add("数据库备份", "warning", "暂无可查询的备份记录")
	} else {
		state := "ok"
		if _, err := os.Stat(filepath.Join(a.backupDir(), last.Filename)); err != nil || time.Since(last.CreatedAt) > 48*time.Hour {
			state = "warning"
		}
		add("数据库备份", state, fmt.Sprintf("最近备份 %s · %.1f MiB", last.CreatedAt.Format(time.RFC3339), float64(last.Size)/(1<<20)))
	}
	base, err := url.Parse(a.Cfg.PublicBase)
	if err != nil || base.Hostname() == "" || (base.Scheme != "https" && base.Scheme != "http") {
		add("DNS / HTTPS", "warning", "未配置有效 PUBLIC_BASE")
	} else {
		ips, err := net.DefaultResolver.LookupHost(ctx, base.Hostname())
		if err != nil {
			add("DNS", "error", err.Error())
		} else {
			add("DNS", "ok", base.Hostname()+" → "+strings.Join(ips, ", "))
		}
		client := &http.Client{Timeout: 4 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
		req, err := http.NewRequestWithContext(ctx, "GET", strings.TrimRight(a.Cfg.PublicBase, "/")+"/readyz", nil)
		if err != nil {
			add("HTTPS / 反代", "error", err.Error())
		} else if resp, err := client.Do(req); err != nil {
			add("HTTPS / 反代", "error", err.Error())
		} else {
			resp.Body.Close()
			state := "ok"
			if resp.StatusCode != 200 {
				state = "error"
			}
			add("HTTPS / 反代", state, fmt.Sprintf("PUBLIC_BASE /readyz HTTP %d", resp.StatusCode))
			if resp.TLS != nil && len(resp.TLS.PeerCertificates) > 0 {
				cert := resp.TLS.PeerCertificates[0]
				state := "ok"
				if time.Until(cert.NotAfter) < 30*24*time.Hour {
					state = "warning"
				}
				add("公网 SSL", state, "有效期至 "+cert.NotAfter.Format(time.RFC3339))
			}
		}
		mcp := a.Cfg.MCPPublicBase
		if mcp == "" {
			mcp = strings.TrimRight(a.Cfg.PublicBase, "/") + "/api/v1/mcp"
		}
		// No bearer token is required to verify the gateway rejects an unauthenticated request.
		req, err = http.NewRequestWithContext(ctx, "POST", strings.TrimRight(mcp, "/")+"/diagnostic-probe", strings.NewReader("{}"))
		if err != nil {
			add("MCP 网关", "error", err.Error())
		} else if resp, err := client.Do(req); err != nil {
			add("MCP 网关", "error", err.Error())
		} else {
			body, readErr := io.ReadAll(io.LimitReader(resp.Body, 1024))
			resp.Body.Close()
			state := "warning"
			if resp.StatusCode == 401 || resp.StatusCode == 403 || (resp.StatusCode == 404 && readErr == nil && strings.TrimSpace(string(body)) == `{"error":"not found"}` && strings.Contains(resp.Header.Get("Access-Control-Allow-Headers"), "Mcp-Session-Id")) {
				state = "ok"
			}
			add("MCP 网关", state, fmt.Sprintf("无效凭证探测 HTTP %d（仅验证网关拒绝未授权访问，不验证 Agent 执行）", resp.StatusCode))
		}
	}
	if a.Cfg.TLSCert != "" {
		if _, err := tls.LoadX509KeyPair(a.Cfg.TLSCert, a.Cfg.TLSKey); err != nil {
			add("本地 SSL 文件", "error", err.Error())
		} else {
			add("本地 SSL 文件", "ok", "证书与私钥可读取且匹配")
		}
	}
	c.JSON(200, gin.H{"version": MasterVersion, "checks": checks, "checked_at": time.Now()})
}
