package master

import (
	"encoding/json"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/example/server-panel/internal/modules"
	"github.com/example/server-panel/internal/proto"
	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// atomicCounter 无锁计数（丢弃/失败打点）。
type atomicCounter struct{ n atomic.Int64 }

func (c *atomicCounter) Add(d int64) { c.n.Add(d) }
func (c *atomicCounter) Load() int64 { return c.n.Load() }

// App Master application: db + hub + cfg assembly point.
// Extension: new modules only import + Register, main router untouched.
type App struct {
	Cfg Config
	DB  *gorm.DB
	// MetricsDB 独立时序库（server_metrics + network_probe_samples）。
	// 为 nil 时所有时序读写回退到 DB，保持既有单库单测 100% 兼容。
	MetricsDB *gorm.DB
	Hub       *Hub
	// limiters 登录/IP/API 三级限流。
	limiters *limiters
	// settingsCache 阈值设置缓存：metricsLoop 每条指标都要读阈值，
	// 缓存后只有 PUT /settings 时失效重建，省掉每 15s/台 的重复查询。
	settingsCache atomic.Pointer[Settings]
	// alertStreaks 告警去抖计数（内存态，见 alerts.go）。
	alertStreaks alertStreaks
	// metricsCh metrics 异步落库队列：WS 读循环只做内存更新，
	// 落库 + 告警由单个后台 worker 串行消费，避免阻塞长连接。
	metricsCh chan metricsJob
	// Serialize queued sample persistence with server deletion.
	metricsDeleteMu sync.Mutex
	// probeCh network probe 异步落库队列
	probeCh chan networkProbeJob
	// upgradeThrottle 自动升级节流：同机 1 小时最多推一次，防失败循环反复下载。
	upgradeThrottle      *upgradeThrottler
	mcpSessionMu         sync.Mutex
	mcpSessions          map[string]mcpSession
	mcpSSEMu             sync.Mutex
	mcpSSEStreams        map[string]chan []byte
	mcpTransferMu        sync.Mutex
	mcpTransfers         map[string]*mcpTransferState
	migrationMu          sync.Mutex
	migrationAgentMu     sync.Mutex
	migrationAgentActive map[string]bool
}

type metricsJob struct {
	serverID string
	raw      json.RawMessage
	m        proto.MetricsPayload
	at       time.Time
}

type networkProbeJob struct {
	serverID string
	payload  proto.NetworkProbePayload
}

// metricsDropped/metricsWriteFail 队列丢弃与落库失败计数（/readyz 可观测，避免静默缺数）。
var metricsDropped atomicCounter
var metricsWriteFail atomicCounter
var networkProbeDropped atomicCounter
var networkProbeWriteFail atomicCounter

// metricsDB 返回时序库句柄。单库部署/老单测只传 DB 时自动回退到主库。
func (a *App) metricsDB() *gorm.DB {
	if a != nil && a.MetricsDB != nil {
		return a.MetricsDB
	}
	if a == nil {
		return nil
	}
	return a.DB
}

func NewApp(cfg Config, db *gorm.DB) *App {
	app := NewAppWithMetrics(cfg, db, nil)
	app.StartMetricsLoop()
	// 老单库行为：InitTraffic 仍在构造后后台回填，保持既有测试兼容。
	go func() {
		if err := app.InitTraffic(); err != nil {
			logHub("traffic init: " + err.Error())
		}
	}()
	return app
}

// NewAppWithMetrics 双库入口：main.go 用它构造。
// InitTraffic 与 metricsLoop 故意不在此启动——调用方必须在
// MigrateMetricsToDedicatedDB 之后再显式启动，避免迁移期间新写入污染目标库。
func NewAppWithMetrics(cfg Config, db *gorm.DB, metricsDB *gorm.DB) *App {
	migrateLegacyRules(db)
	app := &App{Cfg: cfg, DB: db, MetricsDB: metricsDB, Hub: NewHub(), mcpSessions: make(map[string]mcpSession), mcpSSEStreams: make(map[string]chan []byte), mcpTransfers: make(map[string]*mcpTransferState), migrationAgentActive: make(map[string]bool)}
	app.limiters = newLimiters(cfg)
	app.ensureSettings()
	app.recoverTaskIndex()
	app.Hub.ConfigurePending(cfg.PendingMax, cfg.PendingTTL, cfg.PendingReap)
	q := cfg.MetricsQueue
	if q <= 0 {
		q = 4096
	}
	app.metricsCh = make(chan metricsJob, q)
	app.probeCh = make(chan networkProbeJob, 512)
	app.upgradeThrottle = newUpgradeThrottler(autoUpgradeInterval)
	app.loadStreaks()
	app.cleanOrphanAlerts()
	return app
}

// StartMetricsLoop 启动指标/探针落库 worker。双库模式下必须在迁移完成后调用。
func (a *App) StartMetricsLoop() { go a.metricsLoop() }

// metricsMaxRaw/metricsMaxMapEntries 限制一帧指标负载：下游 last_metrics 直接
// 按原文入库，未界的 4MB 帧会被磁盘逐秒累积；Map 无界会膨胀 alert 去抖缓存。
const (
	metricsMaxRaw        = 256 << 10
	metricsMaxMapEntries = 64
)

// enqueueMetrics 非阻塞入队：超限/超大的帧计为丢弃，保证读循环永不阻塞
// 且落库不会被畸形帧拖垮。
func (a *App) enqueueMetrics(job metricsJob) {
	if len(job.raw) > metricsMaxRaw || len(job.m.ServiceStatus) > metricsMaxMapEntries || len(job.m.CertExpiry) > metricsMaxMapEntries {
		metricsDropped.Add(1)
		return
	}
	select {
	case a.metricsCh <- job:
	default:
		select {
		case <-a.metricsCh:
			metricsDropped.Add(1)
		default:
		}
		select {
		case a.metricsCh <- job:
		default:
			metricsDropped.Add(1)
		}
	}
}

// metricsLoop 后台串行落库 + 告警评估。
// 指标明细写时序库、快照写主库，各自重试；每 30s 顺带把去抖计数脏项落库。
func (a *App) metricsLoop() {
	flush := time.NewTicker(30 * time.Second)
	defer flush.Stop()
	for {
		select {
		case job, ok := <-a.metricsCh:
			if !ok {
				return
			}
			a.processMetricsJob(job)
		case job, ok := <-a.probeCh:
			if !ok {
				return
			}
			a.processNetworkProbeJob(job)
		case <-flush.C:
			a.flushStreaks()
		}
	}
}

func (a *App) enqueueNetworkProbe(job networkProbeJob) {
	select {
	case a.probeCh <- job:
	default:
		select {
		case <-a.probeCh:
			networkProbeDropped.Add(1)
		default:
		}
		select {
		case a.probeCh <- job:
		default:
			networkProbeDropped.Add(1)
		}
	}
}

func (a *App) processNetworkProbeJob(job networkProbeJob) {
	if len(job.payload.Results) == 0 || len(job.payload.Results) > 3 {
		return
	}
	a.metricsDeleteMu.Lock()
	defer a.metricsDeleteMu.Unlock()
	if !a.metricsServerExists(job.serverID) {
		return
	}
	at := time.UnixMilli(job.payload.SampledAt).UTC()
	now := time.Now().UTC()
	if job.payload.SampledAt <= 0 || at.Before(now.Add(-24*time.Hour)) || at.After(now.Add(time.Minute)) {
		at = now
	}
	samples := make([]NetworkProbeSample, 0, len(job.payload.Results))
	seen := make(map[string]bool, len(job.payload.Results))
	for _, result := range job.payload.Results {
		if result.Carrier != "telecom" && result.Carrier != "unicom" && result.Carrier != "mobile" {
			continue
		}
		if seen[result.Carrier] || result.Sent < 0 || result.Sent > 100 || result.Received < 0 || result.Received > result.Sent {
			continue
		}
		seen[result.Carrier] = true
		if result.LatencyMS < 0 || result.LatencyMS > 120000 {
			result.LatencyMS = 0
		}
		samples = append(samples, NetworkProbeSample{
			ServerID: job.serverID, Carrier: result.Carrier,
			Target: truncateRunes(result.Target, 255), Sent: result.Sent,
			Received: result.Received, LatencyMS: result.LatencyMS,
			Error: truncateRunes(result.Error, 255), SampledAt: at,
		})
	}
	if len(samples) == 0 {
		return
	}
	err := retrySQLiteWrite(func() error {
		return a.metricsDB().Clauses(clause.OnConflict{
			Columns:   []clause.Column{{Name: "server_id"}, {Name: "carrier"}, {Name: "sampled_at"}},
			DoNothing: true,
		}).Create(&samples).Error
	})
	if err != nil {
		networkProbeWriteFail.Add(1)
		logHub("network probe persist fail: " + err.Error())
	}
}

func (a *App) metricsServerExists(serverID string) bool {
	var count int64
	if err := a.DB.Model(&Server{}).Where("id = ?", serverID).Count(&count).Error; err != nil {
		logHub("metrics server lookup failed: " + err.Error())
		return false
	}
	return count != 0
}

func (a *App) processMetricsJob(job metricsJob) {
	a.metricsDeleteMu.Lock()
	defer a.metricsDeleteMu.Unlock()
	if !a.metricsServerExists(job.serverID) {
		return
	}
	a.Hub.SetLive(job.serverID, job.raw)
	// 两步独立写：明细进时序库，快照更新主库 Server.last_metrics。
	// 不再跨库包一个事务（跨 sqlite 文件事务无法保证且易锁）。
	metricErr := retrySQLiteWrite(func() error {
		return a.metricsDB().Create(&ServerMetric{
			ServerID: job.serverID, CPUUsage: job.m.CPUUsage,
			MemoryUsage: memUsageOf(job.m), DiskUsage: diskUsageOf(job.m),
			NetworkRx: job.m.NetTotalRx, NetworkTx: job.m.NetTotalTx,
			DiskRead: job.m.DiskTotalRead, DiskWrite: job.m.DiskTotalWrite,
			Load1: job.m.Load1, Load5: job.m.Load5, Load15: job.m.Load15,
			CreatedAt: job.at,
		}).Error
	})
	if metricErr != nil {
		metricsWriteFail.Add(1)
		logHub("metric persist fail: " + metricErr.Error())
		// Never advance a traffic checkpoint for a sample absent from the
		// metric history. The next successful sample / restart backfill can
		// still reconcile the unprocessed interval conservatively.
	} else {
		if err := retrySQLiteWrite(func() error {
			return a.DB.Model(&Server{}).Where("id = ?", job.serverID).Update("last_metrics", string(job.raw)).Error
		}); err != nil {
			// 明细已落库：快照写失败只记日志，不影响 RecordTraffic 与告警判定。
			logHub("last_metrics snapshot update failed: " + err.Error())
		}
		if err := a.RecordTraffic(job.serverID, job.m.NetTotalRx, job.m.NetTotalTx, job.at); err != nil {
			logHub("traffic record failed: " + err.Error())
		}
	}
	a.evalMetricsAlerts(job.serverID, job.m)
}

// AgentSupports 报告当前在线 Agent 是否声明了指定能力（供模块钩子注入使用）。
func (a *App) AgentSupports(serverID, feature string) bool { return a.agentSupports(serverID, feature) }

func memUsageOf(m proto.MetricsPayload) float64 {
	if m.MemTotal > 0 {
		return float64(m.MemUsed) / float64(m.MemTotal) * 100
	}
	return 0
}

func diskUsageOf(m proto.MetricsPayload) float64 {
	return proto.DiskUsage(m.Disks, true)
}

// Router assembles the gin engine.
func (a *App) Router() *gin.Engine {
	gin.SetMode(gin.ReleaseMode)
	r := gin.New()
	// 默认不信任任何代理头：ClientIP 退化为直连地址；
	// 只有显式配置 TrustedProxies 后才解析 X-Forwarded-*（防限流/审计 IP 伪造）。
	if len(a.Cfg.TrustedProxies) > 0 {
		_ = r.SetTrustedProxies(a.Cfg.TrustedProxies)
	}
	r.Use(gin.Recovery(), a.corsMiddleware(), a.publicBaseMiddleware(), a.securityHeaders(), a.auditMiddleware(), a.apiLimitMiddleware())
	r.GET("/healthz", func(c *gin.Context) { c.String(200, "ok") })
	r.GET("/readyz", a.handleReady)
	r.GET("/api/v1/version", a.handleVersion)

	// One-key installers + agent binaries (self-hosted, no GitHub needed).
	r.GET("/install-agent.sh", a.serveInstallAgent)
	r.GET("/install-agent-windows.ps1", a.serveInstallAgentWindows)
	r.GET("/install-master.sh", a.serveInstallMaster)
	r.Match([]string{"GET", "HEAD"}, "/dl/:name", a.serveDownload)

	api := r.Group("/api/v1")
	api.POST("/login", a.handleLogin)
	api.GET("/captcha", a.handleCaptcha)
	api.GET("/public/status", a.handlePublicStatus)
	authed := api.Group("", a.requireJWT(), a.serverReferences())
	a.RegisterMaintenanceRoutes(authed)
	a.RegisterMFARoutes(authed)
	a.RegisterTokenRoutes(authed)
	authed.GET("/me", a.handleMe)
	authed.GET("/interface-ips", a.handleInterfaceIPs)
	authed.POST("/password", a.handleChangePassword)
	authed.GET("/settings", a.handleGetSettings)
	authed.PUT("/settings", a.handlePutSettings)
	authed.POST("/settings/smtp-test", a.handleSMTPTest)
	authed.GET("/settings/migration", a.handleMigrationStatus)
	authed.POST("/settings/migration", a.handleMigrationStart)
	authed.GET("/settings/diagnostics", a.handlePanelDiagnostics)
	authed.GET("/assets", a.handleAssetList)
	authed.PUT("/assets/:id", a.handleAssetSave)
	authed.DELETE("/assets/:id", a.handleAssetDelete)
	authed.POST("/assets/:id/renew", a.handleAssetRenew)
	authed.GET("/tasks", a.handleTaskList)
	authed.GET("/tasks/:id", a.handleTaskDetail)
	authed.POST("/tasks/:id/cancel", a.handleTaskCancel)
	authed.GET("/automation", a.handleAutomationList)
	authed.GET("/automation/:id", a.handleAutomationGet)
	authed.POST("/automation", a.handleAutomationSave)
	authed.PUT("/automation/:id", a.handleAutomationSave)
	authed.POST("/automation/:id/run", a.handleAutomationRunNow)
	authed.POST("/automation/:id/disable", a.handleAutomationDisable)
	authed.DELETE("/automation/:id", a.handleAutomationDelete)
	authed.GET("/settings/upgrade", a.handlePanelUpgradeStatus)
	authed.POST("/settings/upgrade", a.handlePanelUpgrade)
	authed.GET("/alerts", a.handleListAlerts)
	authed.POST("/alerts/ack-all", a.handleAckAllAlerts)
	authed.DELETE("/alerts/resolved", a.handleClearResolvedAlerts)
	authed.POST("/alerts/:id/ack", a.handleAckAlert)
	authed.GET("/servers", a.handleListServers)
	authed.POST("/servers", a.handleCreateServer)
	authed.GET("/servers/:id", a.handleGetServer)
	authed.GET("/servers/:id/connection", a.handleAgentConnection)
	authed.PATCH("/servers/:id", a.handlePatchServer)
	authed.DELETE("/servers/:id", a.handleDeleteServer)
	authed.POST("/servers/:id/restart", a.handleRestartAgent)
	authed.POST("/servers/:id/upgrade", a.handleUpgradeAgent)
	authed.POST("/servers/:id/reapply", a.handleReapplyServerConfig)
	authed.POST("/servers/:id/service-control", a.handleWindowsServiceControl)
	authed.POST("/servers/:id/services/:name/control", a.handleUnifiedServiceControl)
	authed.POST("/servers/:id/watchlist/certs/check", a.handleProbeCertsNow)
	authed.GET("/servers/:id/log-sources", a.handleLogSources)
	authed.POST("/servers/:id/docker/op", a.handleDockerOp)
	authed.GET("/servers/:id/host-inspect", a.handleHostInspect)
	authed.POST("/servers/:id/power", a.handlePowerOp)
	authed.GET("/servers/:id/metrics", a.handleQueryMetrics)
	authed.GET("/status-monitor", a.handleStatusMonitor)
	authed.POST("/servers/:id/token-reset", a.handleResetToken)
	authed.GET("/servers/:id/traffic", a.handleTraffic)
	authed.GET("/servers/:id/traffic/hourly", a.handleTrafficHourly)
	authed.GET("/traffic/summary", a.handleTrafficSummary)
	authed.GET("/traffic/bandwidth", a.handleTrafficBandwidth)
	authed.GET("/servers/:id/docker", a.handleDockerView)
	authed.GET("/audit-logs", a.handleListAudit)
	authed.GET("/backups", a.handleListBackups)
	authed.POST("/backups", a.handleCreateBackup)
	authed.POST("/servers/:id/exec", a.handleExecPost)
	authed.GET("/servers/:id/exec/:trace", a.handleExecGet)
	authed.POST("/servers/:id/logs", a.handleLogsPost)
	authed.GET("/backups/:id/download", a.handleDownloadBackup)
	authed.DELETE("/backups/:id", a.handleDeleteBackup)
	authed.POST("/backups/:id/restore", a.handleRestoreBackup)
	authed.POST("/backups/upload-restore", a.handleUploadRestoreBackup)

	// 文件管理（Agent 0.5.0+）：浏览/读/写/建目录/改名/删除，写操作自动审计。
	authed.GET("/servers/:id/files", a.handleFileList)
	authed.GET("/servers/:id/files/content", a.handleFileRead)
	authed.PUT("/servers/:id/files/content", a.handleFileWrite)
	authed.POST("/servers/:id/files/mkdir", a.handleFileMkdir)
	authed.POST("/servers/:id/files/rename", a.handleFileRename)
	authed.DELETE("/servers/:id/files", a.handleFileDelete)

	// 原生分块读写/chmod/stat/hash/原子替换（Agent 0.8.2+）：与基础文件接口同级鉴权与审计。
	authed.GET("/servers/:id/files/chunk", a.handleFileChunkRead)
	authed.PUT("/servers/:id/files/chunk", a.handleFileChunkWrite)
	authed.POST("/servers/:id/files/chmod", a.handleFileChmod)
	authed.POST("/servers/:id/files/stat", a.handleFileStat)
	authed.POST("/servers/:id/files/hash", a.handleFileHash)
	authed.POST("/servers/:id/files/replace", a.handleFileReplace)
	authed.POST("/servers/:id/files/copy", a.handleFileCopy)
	authed.POST("/servers/:id/files/move", a.handleFileMove)
	authed.POST("/servers/:id/files/archive", a.handleFileArchive)
	authed.POST("/servers/:id/files/extract", a.handleFileExtract)

	// 远程链接（share 临时访问，0.6.0+）：终端页"复制远程链接"创建，
	// 给 AI 助手一条带有效期/次数的命令执行 URL，不暴露任何系统凭证。
	authed.POST("/servers/:id/share-links", a.handleCreateShareLink)
	authed.GET("/servers/:id/share-links", a.handleListShareLinks)
	authed.DELETE("/servers/:id/share-links/:linkID", a.handleRevokeShareLink)

	// 面板级 MCP：一个链接管理当前面板下的全部服务器。
	authed.POST("/mcp-links", a.handleCreateMCPLink)
	authed.GET("/mcp-links", a.handleListMCPLinks)
	authed.DELETE("/mcp-links/:linkID", a.handleRevokeMCPLink)

	// share 公开端：无 JWT，URL token 即凭证 + 独立严格限流；
	// 审计由 handler 自行掩码写入，auditMiddleware 对此外缀跳过（防 token 明文进库）。
	share := api.Group("/s", shareLimitMiddleware())
	share.GET("/:token", a.handleShareInfo)
	share.POST("/:token/exec", a.handleShareExec)

	for _, prefix := range []string{"/api/v1/mcp", "/panel-mcp"} {
		mcp := r.Group(prefix, mcpDiagnostics(), mcpCORSMiddleware(), mcpLimitMiddleware())
		mcp.OPTIONS("/:token", func(c *gin.Context) { c.Status(http.StatusNoContent) })
		mcp.OPTIONS("/:token/sse", func(c *gin.Context) { c.Status(http.StatusNoContent) })
		mcp.OPTIONS("/:token/messages", func(c *gin.Context) { c.Status(http.StatusNoContent) })
		mcp.GET("/:token", a.handleMCPInfo)
		mcp.POST("/:token", a.handleMCP)
		mcp.DELETE("/:token", a.handleMCPDelete)
		mcp.GET("/:token/sse", a.handleMCPLegacySSE)
		mcp.POST("/:token/messages", a.handleMCPLegacyMessages)
		// Bearer 凭证直连（无 path token）：连接器选 Bearer 认证时 URL 不携带 token。
		mcp.OPTIONS("", func(c *gin.Context) { c.Status(http.StatusNoContent) })
		mcp.GET("", a.handleMCPInfo)
		mcp.POST("", a.handleMCP)
		mcp.DELETE("", a.handleMCPDelete)

	}

	// Agent long-conn (token auth) and browser terminal/log WS.
	r.GET("/ws/agent", a.handleAgentWS)
	authed.GET("/ws/terminal/:serverID", a.handleBrowserTerminal)
	authed.GET("/ws/logs/:serverID", a.handleBrowserLogsWS)
	authed.POST("/ws/ticket", a.handleWSTicket)

	for _, m := range modules.All() {
		m.RegisterRoutes(authed)
	}

	// Single-binary deploy: serve built frontend when web/dist exists.
	// 路径兜底：优先可执行文件同目录，其次工作目录，避免换目录启动 404。
	dist := webDistDir()
	if _, err := os.Stat(filepath.Join(dist, "index.html")); err == nil {
		r.GET("/assets/*filepath", serveStaticAsset(dist))
		r.HEAD("/assets/*filepath", serveStaticAsset(dist))
		r.NoRoute(func(c *gin.Context) {
			p := c.Request.URL.Path
			if strings.HasPrefix(p, "/api/") {
				c.JSON(http.StatusNotFound, gin.H{"error": "not found"})
				return
			}
			if strings.HasPrefix(p, "/ws/") {
				c.AbortWithStatus(http.StatusNotFound)
				return
			}
			// 确保 SPA 入口 index.html 永不被浏览器协商缓存强缓存，发布新前端后用户一刷新即可见
			c.Header("Cache-Control", "no-cache, no-store, must-revalidate")
			c.Header("Pragma", "no-cache")
			c.Header("Expires", "0")
			c.File(filepath.Join(dist, "index.html"))
		})
	}
	return r
}

// webDistDir 前端产物目录：exe 同目录优先，兼容开发期工作目录。
func webDistDir() string {
	if exe, err := os.Executable(); err == nil {
		if d := filepath.Join(filepath.Dir(exe), "web", "dist"); statDir(d) {
			return d
		}
	}
	return "./web/dist"
}

func statDir(d string) bool {
	st, err := os.Stat(filepath.Join(d, "index.html"))
	return err == nil && !st.IsDir()
}

// handleReady 深度健康检查：DB 可写 + Hub 存活，供 compose/K8s 探针。
func (a *App) handleReady(c *gin.Context) {
	sqlDB, err := a.DB.DB()
	if err != nil {
		c.JSON(503, gin.H{"ok": false, "error": "db fail"})
		return
	}
	if err := sqlDB.Ping(); err != nil {
		c.JSON(503, gin.H{"ok": false, "error": "db ping fail"})
		return
	}
	c.JSON(200, gin.H{"ok": true, "version": MasterVersion,
		"metrics_dropped": metricsDropped.Load(), "metrics_write_fail": metricsWriteFail.Load(),
		"network_probe_dropped": networkProbeDropped.Load(), "network_probe_write_fail": networkProbeWriteFail.Load()})
}

// handleVersion 对外版本号：Master/Agent/Proto 三版本统一暴露。
func (a *App) handleVersion(c *gin.Context) {
	c.JSON(200, gin.H{
		"master":       MasterVersion,
		"agent":        proto.AgentVersion,
		"protocol":     proto.ProtocolVersion,
		"build":        a.Cfg.BuildVersion,
		"auto_upgrade": a.Cfg.AutoUpgrade,
	})
}

// corsMiddleware 可配置白名单 CORS：默认关闭（同源部署不受影响），
// 分离部署前端时按需放行显式源。WS 握手同样受 Origin 约束（见 checkWSOrigin）。
func (a *App) corsMiddleware() gin.HandlerFunc {
	allow := map[string]bool{}
	for _, o := range a.Cfg.CORSOrigins {
		if o = strings.TrimSpace(o); o != "" {
			allow[o] = true
		}
	}
	return func(c *gin.Context) {
		if strings.HasPrefix(c.Request.URL.Path, "/api/v1/mcp/") || strings.HasPrefix(c.Request.URL.Path, "/panel-mcp/") {
			c.Next()
			return
		}
		origin := c.GetHeader("Origin")
		if origin == "" || !allow[origin] {
			c.Next()
			return
		}
		c.Header("Access-Control-Allow-Origin", origin)
		c.Header("Vary", "Origin")
		c.Header("Access-Control-Expose-Headers", "X-Refresh-Token")
		c.Header("Access-Control-Allow-Methods", "GET, POST, PUT, PATCH, DELETE, OPTIONS")
		c.Header("Access-Control-Allow-Headers", "Authorization, Content-Type")
		c.Header("Access-Control-Max-Age", "86400")
		if c.Request.Method == http.MethodOptions {
			c.AbortWithStatus(http.StatusNoContent)
			return
		}
		c.Next()
	}
}

// securityHeaders 基础安全响应头：CSP 收紧到同源（降低 token 存 localStorage
// 的 XSS 影响面），禁 MIME 嗅探与 iframe 嵌入。Element Plus/Vue 动态样式
// 依赖内联 style，故 style-src 保留 'unsafe-inline'。
func (a *App) securityHeaders() gin.HandlerFunc {
	return func(c *gin.Context) {
		h := c.Writer.Header()
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("X-Frame-Options", "DENY")
		h.Set("Referrer-Policy", "Same-Origin")
		// HSTS 只在 TLS 直连时下发（明文 :8080/反代回源不下，避免把 http 开发环境锁死）。
		if c.Request.TLS != nil {
			h.Set("Strict-Transport-Security", "max-age=31536000; includeSubDomains")
		}
		h.Set("Content-Security-Policy",
			"default-src 'self'; img-src 'self' data:; style-src 'self' 'unsafe-inline'; "+
				"script-src 'self'; connect-src 'self'; frame-ancestors 'none'; base-uri 'self'")
		c.Next()
	}
}

// publicBaseMiddleware 注入显式 PublicBase：配置了就用配置的，
// 不再无条件信任 Host 头（防升级/下载 URL 投毒）。
// 同时打标 trusted_proxy：只有显式配置 TrustedProxies 且直连 IP 落在其中，
// 后续才采信 X-Forwarded-Proto（默认不采信，防 scheme 伪造）。
func (a *App) publicBaseMiddleware() gin.HandlerFunc {
	return func(c *gin.Context) {
		if a.Cfg.PublicBase != "" {
			c.Set("public_base", a.Cfg.PublicBase)
		}
		if len(a.Cfg.TrustedProxies) > 0 && trustedRemoteIP(c.Request, a.Cfg.TrustedProxies) {
			c.Set("trusted_proxy", true)
		}
		c.Next()
	}
}

// requireJWT Bearer auth for panel APIs (one-time ticket ONLY for browser WS).
func (a *App) requireJWT() gin.HandlerFunc {
	return func(c *gin.Context) {
		h := c.GetHeader("Authorization")
		if h == "" {
			// 浏览器 WS 握手（无法自定 Header）：只接受一次性 ticket，
			// 长效 JWT 不再允许放 query（防浏览器历史/反代日志泄漏）。
			// ticket 由 POST /api/v1/ws/ticket 签发，60 秒单次，绑定机器+用途。
			if p := c.FullPath(); p == "/api/v1/ws/terminal/:serverID" || p == "/api/v1/ws/logs/:serverID" {
				purpose := "terminal"
				if strings.HasSuffix(p, "/logs/:serverID") {
					purpose = "logs"
				}
				// 格式预检先于任何查库：ticket 是 32 字节随机数的 hex（定长 64）。
				// 未带 ticket（含旧的 ?token= 长效 JWT）或长度不符直接 401，
				// 避免攻击者用随机 serverID + 空 ticket 放大成 DB 查询。
				ticket := c.Query("ticket")
				if ticket == "" || len(ticket) != 64 {
					c.AbortWithStatusJSON(http.StatusUnauthorized, gin.H{"error": "missing or expired ticket"})
					return
				}
				id, _, err := a.resolveMCPServer(c.Param("serverID"))
				if err != nil {
					c.AbortWithStatusJSON(http.StatusUnauthorized, gin.H{"error": "missing or expired ticket"})
					return
				}
				for i := range c.Params {
					if c.Params[i].Key == "serverID" {
						c.Params[i].Value = id
					}
				}
				c.Set("server_ref_resolved", true)
				t, ok := consumeWSTicket(ticket, id, purpose)
				if !ok {
					c.AbortWithStatusJSON(http.StatusUnauthorized, gin.H{"error": "missing or expired ticket"})
					return
				}
				var tu User
				if err := a.DB.First(&tu, t.UID).Error; err != nil || tu.ID == 0 || tu.Status != "active" || tu.TokenVersion != t.TokenVersion {
					c.AbortWithStatusJSON(http.StatusUnauthorized, gin.H{"error": "session revoked; please log in again"})
					return
				}
				c.Set("uid", tu.ID)
				c.Set("uname", tu.Username)
				c.Set("token_version", t.TokenVersion)
				if tu.MustChange {
					c.AbortWithStatusJSON(http.StatusForbidden, gin.H{"error": "change password first", "code": "must_change_password"})
					return
				}
				c.Next()
				return
			}
		}
		raw := strings.TrimPrefix(h, "Bearer ")
		if h == "" || raw == h {
			c.AbortWithStatusJSON(http.StatusUnauthorized, gin.H{"error": "missing token"})
			return
		}
		cl, err := ParseJWT(a.Cfg.JWTSecret, raw)
		if err != nil {
			c.AbortWithStatusJSON(http.StatusUnauthorized, gin.H{"error": "bad token"})
			return
		}
		var u User
		if err := a.DB.First(&u, cl.UID).Error; err != nil || u.ID == 0 || u.Status != "active" || u.TokenVersion != cl.TokenVersion {
			c.AbortWithStatusJSON(http.StatusUnauthorized, gin.H{"error": "session revoked; please log in again"})
			return
		}
		c.Set("uid", u.ID)
		c.Set("uname", u.Username)
		c.Set("token_version", cl.TokenVersion)
		// 滑动续期：活跃会话在剩余不足半衰期时顺手换新 token（X-Refresh-Token 头，前端拦截器写回）。
		// 原理：有请求=人在用→续；长期无请求→自然过期。吊销语义不变（version 对不上照样 401）。
		if cl.ExpiresAt != nil && a.Cfg.TokenTTL > 0 && time.Until(cl.ExpiresAt.Time) < a.Cfg.TokenTTL/2 {
			if fresh, err := SignJWT(a.Cfg.JWTSecret, u.ID, u.Username, a.Cfg.TokenTTL, u.TokenVersion); err == nil {
				c.Header("X-Refresh-Token", fresh)
			}
		}
		if u.MustChange {
			allowed := (c.Request.Method == "GET" && c.FullPath() == "/api/v1/me") ||
				(c.Request.Method == "POST" && c.FullPath() == "/api/v1/password") || mfaRequiredPath(c.Request.Method, c.FullPath())
			if !allowed {
				c.AbortWithStatusJSON(http.StatusForbidden, gin.H{"error": "change password first", "code": "must_change_password"})
				return
			}
		}
		c.Next()
	}
}

// auditMiddleware logs all writes + terminal sessions.
// Detail 记录请求摘要：exec 脚本 hash、下发 kind，便于追溯且不存敏感原文。
func (a *App) auditMiddleware() gin.HandlerFunc {
	return func(c *gin.Context) {
		c.Next()
		if c.Request.Method == "GET" {
			return
		}
		// share 公开端跳过：token 明文在 URL path 里，handler 已自行掩码审计；
		// 这里记会把 token 写进 Target，绝不能记。
		if strings.HasPrefix(c.FullPath(), "/api/v1/s/") || strings.HasPrefix(c.FullPath(), "/api/v1/mcp/") || strings.HasPrefix(c.FullPath(), "/panel-mcp/") {
			return
		}
		uid, _ := c.Get("uid")
		var userID uint
		if u, ok := uid.(uint); ok {
			userID = u
		}
		status := "ok"
		if c.Writer.Status() >= 400 {
			status = "fail"
		}
		action := c.Request.Method + " " + c.FullPath()
		target := c.Request.URL.Path
		ip := c.ClientIP()
		serverID := c.Param("id")
		detail := auditDetail(c)
		// 同步写入（测试依赖请求返回时行已落库），但 SQLite 写锁冲突走重试，
		// 避免审计失败静默丢失；最终失败只记日志，不影响业务响应。
		// 记录体在闭包内构造：重试时不会带上上次尝试回填的主键。
		err := retrySQLiteWrite(func() error {
			return a.DB.Create(&AuditLog{
				UserID: userID, ServerID: serverID,
				Action: action, Target: target, IP: ip,
				Status: status, Detail: detail,
				CreatedAt: time.Now(),
			}).Error
		})
		if err != nil {
			logHub("audit write failed: " + action + ": " + err.Error())
		}
	}
}

// trustedRemoteIP 直连 IP 是否落在可信反代白名单（CIDR 或单 IP）。
func trustedRemoteIP(r *http.Request, allow []string) bool {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		host = r.RemoteAddr
	}
	ip := net.ParseIP(strings.TrimSpace(host))
	if ip == nil {
		return false
	}
	for _, a := range allow {
		a = strings.TrimSpace(a)
		if a == "" {
			continue
		}
		if strings.Contains(a, "/") {
			if _, n, err := net.ParseCIDR(a); err == nil && n.Contains(ip) {
				return true
			}
			continue
		}
		if pip := net.ParseIP(a); pip != nil && pip.Equal(ip) {
			return true
		}
	}
	return false
}

// auditDetail 提取可审计摘要：脚本记 sha256 短 hash + 长度，下发记 kind。
func auditDetail(c *gin.Context) string {
	path := c.FullPath()
	switch {
	case strings.HasSuffix(path, "/exec") && c.Request.Method == "POST":
		return "exec len=" + itoa(int(c.Request.ContentLength))
	case strings.HasSuffix(path, "/log-sources"):
		return "log sources discover"
	case strings.HasSuffix(path, "/host-inspect"):
		return "host inspect"
	case strings.HasSuffix(path, "/power"):
		return "power op"
	case strings.HasSuffix(path, "/docker/op"):
		return "docker op: " + c.GetString("docker_op_detail")
	case strings.HasSuffix(path, "/control") && strings.Contains(path, "/services/"):
		return "service control: " + c.GetString("service_control_detail")
	case strings.HasSuffix(path, "/certs/check"):
		return "probe certs now"
	case strings.HasSuffix(path, "/files/copy"):
		return "file copy"
	case strings.HasSuffix(path, "/files/move"):
		return "file move"
	case strings.HasSuffix(path, "/files/archive"):
		return "file archive"
	case strings.HasSuffix(path, "/files/extract"):
		return "file extract"
	case strings.Contains(path, "/files") && c.Request.Method == "GET":
		return "file read"
	case strings.Contains(path, "/files"):
		return "file op: " + c.Request.Method
	case strings.HasSuffix(path, "/logs") && c.Request.Method == "POST":
		return "logs query"
	case strings.Contains(path, "/firewall/"):
		return "firewall change"
	case strings.Contains(path, "/realm"):
		return "realm change"
	case strings.Contains(path, "/frp/"):
		return "frp change"
	case strings.HasSuffix(path, "/service-control"):
		return "windows service " + c.GetString("service_control_detail")
	case strings.HasSuffix(path, "/upgrade"):
		return "agent upgrade"
	case strings.HasSuffix(path, "/reapply"):
		return "reapply config"
	case strings.HasSuffix(path, "/restore"):
		return "db restore"
	case strings.HasSuffix(path, "/upload-restore"):
		return "uploaded db restore"
	case strings.HasSuffix(path, "/token-reset"):
		return "token reset"
	case strings.HasSuffix(path, "/share-links") && c.Request.Method == "POST":
		return "share link create"
	case strings.Contains(path, "/share-links/"):
		return "share link revoke"
	}
	return ""
}
