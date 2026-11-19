package master

import (
	"crypto/sha256"
	_ "embed"
	"encoding/hex"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/gin-gonic/gin"
)

//go:embed scripts/install-agent.sh
var installAgentSh string

//go:embed scripts/install-agent-windows.ps1
var installAgentWindowsPS1 string

//go:embed scripts/install-master.sh
var installMasterSh string

// serveInstallAgent serves the one-key agent installer with Master base and
// per-arch reference sha256 prefilled (Agent 下载后校验，防传输损坏/替换).
func (a *App) serveInstallAgent(c *gin.Context) {
	body := strings.ReplaceAll(installAgentSh, "{{BASE}}", publicBase(c))
	body = strings.ReplaceAll(body, "{{SHA256_AMD64}}", binaryHash("agent-linux-amd64"))
	body = strings.ReplaceAll(body, "{{SHA256_ARM64}}", binaryHash("agent-linux-arm64"))
	c.Header("Content-Type", "text/x-shellscript")
	c.String(200, body)
}

func (a *App) serveInstallAgentWindows(c *gin.Context) {
	c.Data(200, "text/plain; charset=utf-8", []byte(installAgentWindowsPS1))
}

// windowsInstallCommand quotes every value for PowerShell single-quoted strings.
func windowsInstallCommand(base, token, serverID string) string {
	quote := func(s string) string { return "'" + strings.ReplaceAll(s, "'", "''") + "'" }
	base = strings.TrimRight(base, "/")
	return fmt.Sprintf("& ([scriptblock]::Create((Invoke-RestMethod -Uri %s))) -Master %s -Token %s -ServerId %s", quote(base+"/install-agent-windows.ps1"), quote(base), quote(token), quote(serverID))
}

// serveInstallMaster serves the master installer.
func (a *App) serveInstallMaster(c *gin.Context) {
	c.Header("Content-Type", "text/x-shellscript")
	c.String(200, strings.ReplaceAll(installMasterSh, "{{BASE}}", publicBase(c)))
}

// binaryHash 计算 downloads/ 或 release/ 下二进制的 sha256（找不到返回空）。
// 与 handleUpgradeAgent 共用同一查找顺序。
func binaryHash(name string) string {
	for _, dir := range []string{"downloads", "release"} {
		f, err := os.Open(filepath.Join(dir, name))
		if err != nil {
			continue
		}
		h := sha256.New()
		_, err = io.Copy(h, f)
		f.Close()
		if err != nil {
			return ""
		}
		return hex.EncodeToString(h.Sum(nil))
	}
	return ""
}

func (a *App) serveDownload(c *gin.Context) {
	name := filepath.Base(c.Param("name"))
	if name == "" || name == "." || name == string(filepath.Separator) {
		c.JSON(404, gin.H{"error": "not found"})
		return
	}
	if !allowedDownload(name) {
		c.JSON(404, gin.H{"error": "not found"})
		return
	}
	for _, dir := range []string{"downloads", "release"} {
		p := filepath.Join(dir, name)
		if st, err := os.Stat(p); err == nil && !st.IsDir() {
			c.File(p)
			return
		}
	}
	c.JSON(404, gin.H{"error": "missing " + name + " (put binary in downloads/ or release/)"})
}

// allowedDownload 下载白名单：仅 Agent 二进制 + 安装脚本，
// 避免 /dl 成为任意文件读取口。
func allowedDownload(name string) bool {
	if name == "install-agent.sh" || name == "install-master.sh" {
		return true
	}
	if name == "agent-windows-amd64.exe" || name == "agent-windows-arm64.exe" {
		return true
	}
	if len(name) > 12 && name[:12] == "agent-linux-" {
		return true
	}
	return false
}
