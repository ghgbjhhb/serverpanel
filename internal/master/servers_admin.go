package master

import (
	"slices"
	"strings"

	"github.com/example/server-panel/internal/modules"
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
	a.metricsDeleteMu.Lock()
	defer a.metricsDeleteMu.Unlock()
	var s Server
	if err := a.DB.Where("id = ?", id).First(&s).Error; err != nil {
		c.JSON(404, gin.H{"error": "not found"})
		return
	}
	// 整个事务交给 retrySQLiteWrite：SQLite 单写者，删除涉及十余张表，
	// 与 janitor/指标落库并发时可能撞 SQLITE_BUSY，重试必须重开事务。
	metricsDB := a.metricsDB()
	err := retrySQLiteWrite(func() error {
		return a.DB.Transaction(func(tx *gorm.DB) error {
			if err := tx.Where("server_id = ?", id).Delete(&AgentToken{}).Error; err != nil {
				return err
			}
			if metricsDB == a.DB {
				for _, model := range MetricsModels() {
					if err := tx.Where("server_id = ?", id).Delete(model).Error; err != nil {
						return err
					}
				}
			}
			if err := tx.Where("server_id = ?", id).Delete(&TrafficDay{}).Error; err != nil {
				return err
			}
			if err := tx.Where("server_id = ?", id).Delete(&TrafficCheckpoint{}).Error; err != nil {
				return err
			}
			// 模块自有数据交给各模块清理（ServerCleaner），Master 不再直接
			// 依赖任何具体模块；未实现该接口的模块不参与。
			for _, m := range modules.All() {
				cleaner, ok := m.(modules.ServerCleaner)
				if !ok {
					continue
				}
				if err := cleaner.DeleteServerData(tx, id); err != nil {
					return err
				}
			}
			if err := tx.Where("server_id = ?", id).Delete(&AlertEvent{}).Error; err != nil {
				return err
			}
			if err := tx.Where("key = ? OR key LIKE ?", id, id+"|%").Delete(&AlertStreak{}).Error; err != nil {
				return err
			}
			if err := tx.Where("server_id = ?", id).Delete(&AgentConnectionRecord{}).Error; err != nil {
				return err
			}
			if err := tx.Where("server_id = ?", id).Delete(&ShareLink{}).Error; err != nil {
				return err
			}
			// 自动化规则用 JSON 序列化存目标列表，无法用 SQL 精确剔除：
			// 逐条比对，去掉悬空 server ID，清空后同时停用，避免每轮任务反复失败。
			var rules []AutomationRule
			if err := tx.Select("ID", "ServerIDs", "Enabled").Find(&rules).Error; err != nil {
				return err
			}
			for i := range rules {
				if !slices.Contains(rules[i].ServerIDs, id) {
					continue
				}
				kept := make([]string, 0, len(rules[i].ServerIDs))
				for _, sid := range rules[i].ServerIDs {
					if sid != id {
						kept = append(kept, sid)
					}
				}
				update := AutomationRule{ServerIDs: kept, Enabled: rules[i].Enabled}
				if len(kept) == 0 {
					update.Enabled = false
				}
				if err := tx.Model(&AutomationRule{}).Where("id = ?", rules[i].ID).
					Select("ServerIDs", "Enabled").Updates(&update).Error; err != nil {
					return err
				}
			}
			if err := tx.Delete(&VPSAsset{}, "server_id = ?", id).Error; err != nil {
				return err
			}
			return tx.Delete(&Server{}, "id = ?", id).Error
		})
	})
	if err != nil {
		c.JSON(500, gin.H{"error": "delete failed; rolled back"})
		return
	}
	// 独立时序库在主库提交后单独清理；单库模式已在主事务中完成。
	if metricsDB != a.DB {
		if err := retrySQLiteWrite(func() error {
			return metricsDB.Transaction(func(tx *gorm.DB) error {
				for _, model := range MetricsModels() {
					if err := tx.Where("server_id = ?", id).Delete(model).Error; err != nil {
						return err
					}
				}
				return nil
			})
		}); err != nil {
			logHub("delete server metrics cleanup failed for " + id + ": " + err.Error())
		}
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
