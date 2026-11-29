package master

import (
	"fmt"
	"math"
	"regexp"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
)

type VPSAsset struct {
	ServerID      string    `gorm:"primaryKey;size:36" json:"server_id"`
	Provider      string    `gorm:"size:128" json:"provider"`
	Currency      string    `gorm:"size:3" json:"currency"`
	Price         float64   `json:"price"`
	CycleMonths   int       `json:"cycle_months"`
	RenewalDate   string    `gorm:"size:10" json:"renewal_date"`
	ReminderDays  int       `json:"reminder_days"`
	BandwidthMbps float64   `json:"bandwidth_mbps"`
	UpdatedAt     time.Time `json:"updated_at"`
}

var currencyCode = regexp.MustCompile(`^[A-Z]{3}$`)

func validateAsset(asset *VPSAsset) error {
	asset.Provider = strings.TrimSpace(asset.Provider)
	asset.Currency = strings.ToUpper(strings.TrimSpace(asset.Currency))
	asset.RenewalDate = strings.TrimSpace(asset.RenewalDate)
	if len([]rune(asset.Provider)) > 128 || !currencyCode.MatchString(asset.Currency) || math.IsNaN(asset.Price) || math.IsInf(asset.Price, 0) || asset.Price < 0 || asset.Price > 1e9 || math.IsNaN(asset.BandwidthMbps) || math.IsInf(asset.BandwidthMbps, 0) || asset.BandwidthMbps < 0 || asset.BandwidthMbps > 1e7 || asset.ReminderDays < 0 || asset.ReminderDays > 365 {
		return fmt.Errorf("供应商、币种、费用、带宽或提醒天数无效")
	}
	switch asset.CycleMonths {
	case 1, 3, 6, 12, 24, 36:
	default:
		return fmt.Errorf("续费周期须为 1、3、6、12、24 或 36 个月")
	}
	if asset.RenewalDate != "" {
		if _, err := time.Parse("2006-01-02", asset.RenewalDate); err != nil {
			return fmt.Errorf("到期日期格式无效")
		}
	}
	asset.Price = math.Round(asset.Price*100) / 100
	return nil
}

func (a *App) handleAssetList(c *gin.Context) {
	var rows []VPSAsset
	if err := a.DB.Order("server_id").Find(&rows).Error; err != nil {
		c.JSON(500, gin.H{"error": err.Error()})
		return
	}
	c.JSON(200, gin.H{"items": rows})
}

func (a *App) handleAssetSave(c *gin.Context) {
	var asset VPSAsset
	if err := c.ShouldBindJSON(&asset); err != nil {
		c.JSON(400, gin.H{"error": "请求格式错误"})
		return
	}
	asset.ServerID = c.Param("id")
	asset.UpdatedAt = time.Now()
	if err := validateAsset(&asset); err != nil {
		c.JSON(400, gin.H{"error": err.Error()})
		return
	}
	var server Server
	if err := a.DB.Select("id").First(&server, "id = ?", asset.ServerID).Error; err != nil {
		c.JSON(404, gin.H{"error": "服务器不存在"})
		return
	}
	if err := a.DB.Save(&asset).Error; err != nil {
		c.JSON(500, gin.H{"error": err.Error()})
		return
	}
	c.JSON(200, asset)
}

// addCalendarMonths 将日期“日”钳位到目标月的实际天数：
// 2026-01-31 + 1 月 = 2026-02-28（闰年为 02-29），而不是 03-03。
func addCalendarMonths(base time.Time, months int) time.Time {
	year, month, day := base.Date()
	first := time.Date(year, month+time.Month(months), 1, 0, 0, 0, 0, time.UTC)
	daysInMonth := time.Date(first.Year(), first.Month()+1, 0, 0, 0, 0, 0, time.UTC).Day()
	if day > daysInMonth {
		day = daysInMonth
	}
	return time.Date(first.Year(), first.Month(), day, 0, 0, 0, 0, time.UTC)
}

// renewalBase 计算续期起算日：原到期日已逾期时从今天（UTC 日期）起顺延，
// 否则仍从原到期日起顺延。避免一次性补费后连续数月反复续期还停留在过去。
func renewalBase(oldRenewalDate string, now time.Time) (time.Time, error) {
	today := now.UTC().Truncate(24 * time.Hour)
	if oldRenewalDate == "" {
		return today, nil
	}
	parsed, err := time.Parse("2006-01-02", oldRenewalDate)
	if err != nil {
		return time.Time{}, err
	}
	if parsed.Before(today) {
		return today, nil
	}
	return parsed, nil
}

func (a *App) handleAssetRenew(c *gin.Context) {
	serverID := c.Param("id")
	var asset VPSAsset
	if err := a.DB.First(&asset, "server_id = ?", serverID).Error; err != nil {
		c.JSON(404, gin.H{"error": "资产不存在"})
		return
	}
	var payload struct {
		Months int `json:"months"`
	}
	// 不合法的 body 也会退回到资产的 CycleMonths（例如前端未带 body）。
	_ = c.ShouldBindJSON(&payload)
	months := payload.Months
	if months <= 0 {
		months = asset.CycleMonths
	}
	switch months {
	case 1, 3, 6, 12, 24, 36:
	default:
		c.JSON(400, gin.H{"error": "续费月数须为 1、3、6、12、24 或 36"})
		return
	}
	base, err := renewalBase(asset.RenewalDate, time.Now())
	if err != nil {
		c.JSON(400, gin.H{"error": "原到期日期格式无效"})
		return
	}
	asset.RenewalDate = addCalendarMonths(base, months).Format("2006-01-02")
	asset.UpdatedAt = time.Now()
	if err := retrySQLiteWrite(func() error { return a.DB.Save(&asset).Error }); err != nil {
		c.JSON(500, gin.H{"error": err.Error()})
		return
	}
	// 已延长的到期日会消解旧日期的 renewal 告警（异步，不阻塞响应）。
	a.CheckAssetRenewals(time.Now())
	c.JSON(200, asset)
}

func (a *App) handleAssetDelete(c *gin.Context) {
	if err := a.DB.Delete(&VPSAsset{}, "server_id = ?", c.Param("id")).Error; err != nil {
		c.JSON(500, gin.H{"error": err.Error()})
		return
	}
	c.JSON(200, gin.H{"ok": true})
}

// Dates are calendar dates interpreted in UTC; zero disables notifications.
// A changed renewal date resolves the prior alert and starts a new cycle.
func assetDaysRemaining(date string, now time.Time) (int, error) {
	expiry, err := time.Parse("2006-01-02", date)
	if err != nil {
		return 0, err
	}
	return int(expiry.Sub(now.UTC().Truncate(24*time.Hour)) / (24 * time.Hour)), nil
}

func (a *App) CheckAssetRenewals(now time.Time) {
	var assets []VPSAsset
	if err := a.DB.Find(&assets).Error; err != nil {
		logHub("asset renewal: " + err.Error())
		return
	}
	active := map[string]string{}
	for _, asset := range assets {
		if asset.ReminderDays == 0 || asset.RenewalDate == "" {
			continue
		}
		days, err := assetDaysRemaining(asset.RenewalDate, now)
		if err != nil || days > asset.ReminderDays {
			continue
		}
		active[asset.ServerID] = asset.RenewalDate
	}
	var events []AlertEvent
	if err := a.DB.Where("kind = ? AND status IN ?", "renewal", []string{"firing", "acked"}).Find(&events).Error; err != nil {
		logHub("asset renewal alerts: " + err.Error())
		return
	}
	for _, ev := range events {
		if active[ev.ServerID] != ev.Sub {
			a.resolveAlertSub(ev.ServerID, "renewal", ev.Sub)
		}
	}
	for _, asset := range assets {
		if active[asset.ServerID] == "" {
			continue
		}
		days, _ := assetDaysRemaining(asset.RenewalDate, now)
		message := fmt.Sprintf("VPS 到期日 %s，剩余 %d 天", asset.RenewalDate, days)
		if days < 0 {
			message = fmt.Sprintf("VPS 到期日 %s，已过期 %d 天", asset.RenewalDate, -days)
		}
		a.fireAlertSub(asset.ServerID, "renewal", asset.RenewalDate, message, float64(days))
	}
}
