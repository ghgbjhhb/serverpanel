package master

import (
	"strings"

	"github.com/example/server-panel/internal/modules/firewall"
	"github.com/example/server-panel/internal/modules/frp"
	"github.com/example/server-panel/internal/modules/realm"
	"github.com/example/server-panel/internal/modules/watchlist"
	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
)

// handleDeleteServer removes a server and its tokens/metrics/rules.
// Audit trail rows are kept. Online agents drop on next heartbeat.
func (a *App) handleDeleteServer(c *gin.Context) {
	id := c.Param("id")
	var in struct {
		Confirm bool `json:"confirm"`
	}
	// DELETE 带 body 不可靠：query ?confirm=true 同样接受。
	if c.Request.ContentLength > 0 {
		_ = c.ShouldBindJSON(&in)
	}
	if !in.Confirm && c.Query("confirm") != "true" {
		c.JSON(400, gin.H{"error": "explicit confirmation required", "code": "confirmation_required"})
		return
	}
	var s Server
	if err := a.DB.Where("id = ?", id).First(&s).Error; err != nil {
		c.JSON(404, gin.H{"error": "not found"})
		return
	}
	err := a.DB.Transaction(func(tx *gorm.DB) error {
		if err := tx.Where("server_id = ?", id).Delete(&AgentToken{}).Error; err != nil {
			return err
		}
		if err := tx.Where("server_id = ?", id).Delete(&ServerMetric{}).Error; err != nil {
			return err
		}
		if err := tx.Where("server_id = ?", id).Delete(&TrafficDay{}).Error; err != nil {
			return err
		}
		if err := tx.Where("server_id = ?", id).Delete(&TrafficCheckpoint{}).Error; err != nil {
			return err
		}
		if err := tx.Where("server_id = ?", id).Delete(&firewall.Rule{}).Error; err != nil {
			return err
		}
		if err := tx.Where("server_id = ?", id).Delete(&realm.Rule{}).Error; err != nil {
			return err
		}
		if err := tx.Where("server_id = ?", id).Delete(&realm.ManagedServer{}).Error; err != nil {
			return err
		}
		if err := tx.Where("server_id = ?", id).Delete(&frp.Proxy{}).Error; err != nil {
			return err
		}
		if err := tx.Where("server_id = ?", id).Delete(&watchlist.Item{}).Error; err != nil {
			return err
		}
		if err := tx.Where("server_id = ?", id).Delete(&AlertEvent{}).Error; err != nil {
			return err
		}
		if err := tx.Where("key = ? OR key LIKE ?", id, id+"|%").Delete(&AlertStreak{}).Error; err != nil {
			return err
		}
		if err := tx.Delete(&VPSAsset{}, "server_id = ?", id).Error; err != nil {
			return err
		}
		return tx.Delete(&Server{}, "id = ?", id).Error
	})
	if err != nil {
		c.JSON(500, gin.H{"error": "delete failed; rolled back"})
		return
	}
	// 内存去抖计数同步清理，避免已删机器的旧计数残留（janitor 每 10 分钟也会兜底）。
	a.alertStreaks.mu.Lock()
	for k := range a.alertStreaks.m {
		if k == id || strings.HasPrefix(k, id+"|") {
			delete(a.alertStreaks.m, k)
			delete(a.alertStreaks.dirty, k)
		}
	}
	a.alertStreaks.mu.Unlock()
	a.Hub.DropLive(id)
	// 踢掉在线连接，避免幽灵 Agent 以已删 ID 继续上报。
	if ac, ok := a.Hub.Get(id); ok {
		a.Hub.Detach(id, ac.Conn)
		if ac.Conn != nil {
			_ = ac.Conn.Close()
		}
	}
	c.JSON(200, gin.H{"ok": true})
}
