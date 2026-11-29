// Package watchlist 每台机器的自定义监控清单：systemd 服务 + 站点证书域名。
// 服务清单驱动 Agent 的 systemctl is-active 探测（进指标 services 字段）；
// 证书清单驱动 Agent 的 TLS 到期探测（进指标 cert_expiry 字段）。
// 数据为准 + 注册/修改时全量下发，与 firewall/realm 模块同构。
package watchlist

import (
	"fmt"
	"log"
	"net"
	"net/http"
	"regexp"
	"strconv"
	"strings"

	"github.com/example/server-panel/internal/modules"
	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
)

const (
	KindService = "service"
	KindCert    = "cert"
	MaxItems    = 32
)

type Item struct {
	ID       uint   `gorm:"primaryKey" json:"id"`
	ServerID string `gorm:"index;size:36" json:"server_id"`
	Kind     string `gorm:"size:16" json:"kind"`
	Name     string `gorm:"size:128" json:"name"`
}

func (Item) TableName() string { return "watchlist_items" }

type Module struct{ db *gorm.DB }

func New(db *gorm.DB) modules.Module {
	if err := db.AutoMigrate(&Item{}); err != nil {
		log.Printf("watchlist: automigrate failed: %v", err)
	}
	return &Module{db: db}
}

func (m *Module) Name() string { return "watchlist" }

// PushServer 实现 modules.ServerSyncer：Agent 重连后重推服务/证书清单。
func (m *Module) PushServer(serverID string) error { return PushAll(m.db, serverID) }

// DeleteServerData 实现 modules.ServerCleaner：在删除机器的事务内清理监控清单。
func (m *Module) DeleteServerData(tx *gorm.DB, serverID string) error {
	return tx.Where("server_id = ?", serverID).Delete(&Item{}).Error
}

func (m *Module) RegisterRoutes(rg *gin.RouterGroup) {
	g := rg.Group("/servers/:id/watchlist")
	g.GET("", m.get)
	g.PUT("", m.put)
}

// Senders 由 Master 注入：services/certs 清单变化或 Agent 注册时全量下发。
var (
	PushServices func(serverID string, services []string) error
	PushCerts    func(serverID string, domains []string) error
)

// serviceNameRe systemd 单元名字符集（与 Agent 侧白名单同构）。
var serviceNameRe = regexp.MustCompile(`^[A-Za-z0-9_.@:-]{1,128}$`)

// hostnameRe 域名字符集（探测走 443，端口不开放/私网域无意义但无害）。
var hostnameRe = regexp.MustCompile(`^[A-Za-z0-9]([A-Za-z0-9.-]{0,251}[A-Za-z0-9])?$`)

func validName(kind, name string) bool {
	name = strings.TrimSpace(name)
	if name == "" || len(name) > 128 {
		return false
	}
	if kind == KindService {
		return serviceNameRe.MatchString(name)
	}
	// cert：纯域名或 域名:端口（非 443 的自定义端口，如 panel.example.com:10443），
	// 支持 *.example.com 通配形式
	host := strings.TrimPrefix(name, "*.")
	if h, p, err := net.SplitHostPort(host); err == nil && h != "" {
		port, perr := strconv.Atoi(p)
		if perr != nil || port < 1 || port > 65535 {
			return false
		}
		host = h
	}
	return hostnameRe.MatchString(host)
}

func normalizeList(kind string, in []string) []string {
	seen := map[string]bool{}
	out := make([]string, 0, len(in))
	for _, s := range in {
		s = strings.TrimSpace(s)
		if s == "" || seen[s] || !validName(kind, s) {
			continue
		}
		seen[s] = true
		out = append(out, s)
	}
	if len(out) > MaxItems {
		out = out[:MaxItems]
	}
	return out
}

func (m *Module) get(c *gin.Context) {
	sid := c.Param("id")
	var items []Item
	if err := m.db.Where("server_id = ?", sid).Order("id asc").Find(&items).Error; err != nil {
		c.JSON(500, gin.H{"error": "db fail"})
		return
	}
	services, certs := make([]string, 0, len(items)), make([]string, 0, len(items))
	for _, it := range items {
		if it.Kind == KindCert {
			certs = append(certs, it.Name)
		} else {
			services = append(services, it.Name)
		}
	}
	c.JSON(200, gin.H{"services": services, "certs": certs})
}

// put 全量替换（幂等）：非法项静默丢弃（响应回显规范化结果），同时立即下发。
func (m *Module) put(c *gin.Context) {
	sid := c.Param("id")
	var in struct {
		Services []string `json:"services"`
		Certs    []string `json:"certs"`
	}
	if err := c.ShouldBindJSON(&in); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "bad request"})
		return
	}
	services, certs := normalizeList(KindService, in.Services), normalizeList(KindCert, in.Certs)
	err := m.db.Transaction(func(tx *gorm.DB) error {
		if err := tx.Where("server_id = ?", sid).Delete(&Item{}).Error; err != nil {
			return err
		}
		for _, name := range services {
			if err := tx.Create(&Item{ServerID: sid, Kind: KindService, Name: name}).Error; err != nil {
				return err
			}
		}
		for _, name := range certs {
			if err := tx.Create(&Item{ServerID: sid, Kind: KindCert, Name: name}).Error; err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		c.JSON(500, gin.H{"error": "db fail"})
		return
	}
	if err := PushAll(m.db, sid); err != nil {
		log.Printf("watchlist: push to %s failed: %v", sid, err)
	}
	c.JSON(200, gin.H{"services": services, "certs": certs})
}

// PushAll 清单下发（注册/修改后调用）；空清单也下发，Agent 收到空即恢复默认。
func PushAll(db *gorm.DB, serverID string) error {
	if db == nil {
		return nil
	}
	var items []Item
	if err := db.Where("server_id = ?", serverID).Find(&items).Error; err != nil {
		return fmt.Errorf("load watchlist: %w", err)
	}
	services, certs := []string{}, []string{}
	for _, it := range items {
		if it.Kind == KindCert {
			certs = append(certs, it.Name)
		} else {
			services = append(services, it.Name)
		}
	}
	if PushServices != nil {
		if err := PushServices(serverID, services); err != nil {
			log.Printf("watchlist: push services to %s failed: %v", serverID, err)
			return err
		}
	}
	if PushCerts != nil {
		if err := PushCerts(serverID, certs); err != nil {
			log.Printf("watchlist: push certs to %s failed: %v", serverID, err)
			return err
		}
	}
	return nil
}
