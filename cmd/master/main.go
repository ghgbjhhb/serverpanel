// Command master multi-server panel control plane.
package main

import (
	"encoding/json"
	"errors"
	"flag"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/example/server-panel/internal/master"
	"github.com/example/server-panel/internal/modules"
	"github.com/example/server-panel/internal/modules/firewall"
	"github.com/example/server-panel/internal/modules/frp"
	"github.com/example/server-panel/internal/modules/realm"
	"github.com/example/server-panel/internal/modules/watchlist"
	"github.com/example/server-panel/internal/proto"
)

// version 构建注入：Makefile/Docker 按 git describe 传入，/api/v1/version 对外暴露。
var version = "v" + master.MasterVersion

func main() {
	if len(os.Args) == 3 && os.Args[1] == "panel-upgrade" {
		if err := master.RunPanelUpgrade(os.Args[2]); err != nil {
			log.Fatal(err)
		}
		return
	}
	if len(os.Args) == 3 && (os.Args[1] == "migration-send" || os.Args[1] == "migration-receive") {
		if err := master.RunMigrationWorker(os.Args[1], os.Args[2]); err != nil {
			log.Fatal(err)
		}
		return
	}
	var (
		addr        = flag.String("listen", envOr("LISTEN", ":8080"), "http listen addr")
		dataDir     = flag.String("data", envOr("DATA_DIR", "./data"), "data dir")
		secret      = flag.String("secret", os.Getenv("JWT_SECRET"), "jwt secret")
		pubBase     = flag.String("public-base", os.Getenv("PUBLIC_BASE"), "public base url, e.g. https://panel.example.com:8080 (anti Host-spoof)")
		mcpBase     = flag.String("mcp-public-base", os.Getenv("MCP_PUBLIC_BASE"), "public base url for MCP link URLs, e.g. https://panel.example.com/panel-mcp (empty: PUBLIC_BASE + /api/v1/mcp)")
		trusted     = flag.String("trusted-proxies", os.Getenv("TRUSTED_PROXIES"), "comma-separated CIDR/IP trusted for X-Forwarded-* headers, empty trusts none")
		cors        = flag.String("cors-origins", os.Getenv("CORS_ORIGINS"), "comma-separated origins allowed for CORS, empty disables")
		tlsExtra    = flag.String("tls-extra-addr", os.Getenv("TLS_EXTRA_ADDR"), "additional HTTPS listen addresses, comma separated")
		acmeWebroot = flag.String("acme-webroot", os.Getenv("ACME_WEBROOT"), "serve ACME HTTP-01 challenges from this webroot on port 80")
		tlsAddr     = flag.String("tls-addr", os.Getenv("TLS_ADDR"), "https listen addr, empty disables TLS")
		tlsCert     = flag.String("tls-cert", os.Getenv("TLS_CERT"), "tls fullchain pem")
		tlsKey      = flag.String("tls-key", os.Getenv("TLS_KEY"), "tls privkey pem")
		noAutoUp    = flag.String("auto-upgrade", os.Getenv("AUTO_UPGRADE"), "agent auto upgrade on version drift (1/true default, 0/false to disable)")
	)
	flag.Parse()
	if *secret == "" {
		log.Fatal("JWT_SECRET required")
	}
	_ = os.MkdirAll(*dataDir, 0755)

	cfg := master.DefaultConfig()
	cfg.ListenAddr = *addr
	cfg.DataDir = *dataDir
	cfg.JWTSecret = *secret
	cfg.PublicBase = *pubBase
	cfg.MCPPublicBase = *mcpBase
	cfg.BuildVersion = version
	cfg.TLSAddr, cfg.TLSExtraAddr, cfg.TLSCert, cfg.TLSKey = *tlsAddr, *tlsExtra, *tlsCert, *tlsKey
	cfg.MigrationAgentBase = os.Getenv("MIGRATION_AGENT_BASE")
	switch v := strings.ToLower(strings.TrimSpace(*noAutoUp)); v {
	case "0", "false", "no", "off", "disable", "disabled":
		cfg.AutoUpgrade = false
	}
	if v := strings.TrimSpace(*trusted); v != "" {
		for _, p := range strings.Split(v, ",") {
			if p = strings.TrimSpace(p); p != "" {
				cfg.TrustedProxies = append(cfg.TrustedProxies, p)
			}
		}
	}
	if v := strings.TrimSpace(*cors); v != "" {
		for _, o := range strings.Split(v, ",") {
			if o = strings.TrimSpace(o); o != "" {
				cfg.CORSOrigins = append(cfg.CORSOrigins, o)
			}
		}
	}

	if err := master.ApplyPendingRestore(*dataDir); err != nil {
		log.Fatalf("pending restore: %v", err)
	}
	db, err := master.OpenDB(filepath.Join(*dataDir, "panel.db"))
	if err != nil {
		log.Fatal(err)
	}
	// 主库含口令/token hash：强制 0600（覆盖历史遗留的 0644），同目录 wal/shm 尽力而为。
	for _, f := range []string{"panel.db", "panel.db-wal", "panel.db-shm"} {
		_ = os.Chmod(filepath.Join(*dataDir, f), 0600)
	}
	// 独立时序库：高写入指标/探针；auto_vacuum(INCREMENTAL) 在 store.go 中启用。
	metricsDB, err := master.OpenMetricsDB(filepath.Join(*dataDir, "metrics.db"))
	if err != nil {
		log.Fatal(err)
	}
	for _, f := range []string{"metrics.db", "metrics.db-wal", "metrics.db-shm"} {
		_ = os.Chmod(filepath.Join(*dataDir, f), 0600)
	}
	// downloads/release 可写即 Agent RCE 单点：组/他可写直接告警（不清退，避免误杀已有部署）。
	for _, d := range []string{"downloads", "release"} {
		if st, err := os.Stat(d); err == nil && st.IsDir() && st.Mode().Perm()&0022 != 0 {
			log.Printf("SECURITY WARNING: %s is group/world-writable (mode %o); anyone who can write it can ship trojaned agent binaries", d, st.Mode().Perm())
		}
	}
	// Register pluggable modules: one line per new module.
	modules.Reset()
	modules.Register(firewall.New(db))
	modules.Register(realm.New(db))
	modules.Register(frp.New(db))
	modules.Register(watchlist.New(db))

	app := master.NewAppWithMetrics(cfg, db, metricsDB)
	// 先迁出主库中的历史指标/探针并 VACUUM 主库，再启动流量回填与 janitor，
	// 避免回填/清理读到尚未迁走的表。
	if err := app.MigrateMetricsToDedicatedDB(); err != nil {
		log.Fatalf("metrics split migration: %v", err)
	}
	app.StartMetricsLoop()
	go func() {
		if err := app.InitTraffic(); err != nil {
			log.Printf("traffic init: %v", err)
		}
	}()
	if err := app.InitMaintenance(*tlsCert); err != nil {
		log.Fatalf("maintenance initialization: %v", err)
	}
	app.StartJanitor()
	app.StartAutomation()
	ensureAdmin(app)

	// Reject unsupported platform configurations before modules persist them.
	modules.CheckServerCapability = app.CheckServerCapability

	// Module push channels: DB change -> Agent.
	firewall.Sender = func(serverID string, rules []firewall.Rule) error {
		return app.Hub.Send(serverID, proto.CmdApplyFW, map[string]any{"rules": firewall.ToProtoRules(rules)})
	}
	firewall.Inspector = func(serverID string) (*proto.FirewallInspectResult, error) {
		if !app.AgentSupports(serverID, "firewall.inspect.v1") {
			return nil, firewall.ErrInspectorUnsupported
		}
		trace, err := app.Hub.SendTrace(serverID, proto.CmdFirewallInspect, nil)
		if err != nil {
			return nil, err
		}
		raw, ok := app.Hub.Wait(trace, 15*time.Second)
		if !ok {
			return nil, errors.New("firewall inspect timeout")
		}
		var result proto.FirewallInspectResult
		if err := json.Unmarshal(raw, &result); err != nil {
			return nil, err
		}
		return &result, nil
	}
	realm.Sender = func(serverID string, rules []realm.Rule) error {
		return app.Hub.Send(serverID, proto.CmdApplyRealm, map[string]any{"toml": realm.RenderTOML(rules)})
	}
	realm.Dialer = func(serverID, address string) (*proto.NetDialResult, error) {
		if !app.AgentSupports(serverID, "net_dial.v1") {
			return nil, realm.ErrDialerUnsupported
		}
		trace, err := app.Hub.SendTrace(serverID, proto.CmdNetDial, map[string]any{
			"network": "tcp", "address": address, "timeout_ms": 4000,
		})
		if err != nil {
			return nil, err
		}
		raw, ok := app.Hub.Wait(trace, 8*time.Second)
		if !ok {
			return nil, errors.New("net dial timeout")
		}
		var result proto.NetDialResult
		if err := json.Unmarshal(raw, &result); err != nil {
			return nil, err
		}
		return &result, nil
	}
	frp.Sender = func(serverID, toml string) error {
		return app.Hub.Send(serverID, proto.CmdApplyFRP, map[string]any{"toml": toml})
	}
	frp.AddrPort = func() (string, string) {
		s := app.LoadSettings()
		return s.FrpsAddr, s.FrpsToken
	}
	watchlist.PushServices = func(serverID string, services []string) error {
		return app.Hub.Send(serverID, proto.CmdApplyServices, map[string]any{"services": services})
	}
	watchlist.PushCerts = func(serverID string, domains []string) error {
		return app.Hub.Send(serverID, proto.CmdApplyCerts, map[string]any{"domains": domains})
	}

	router := app.Router()
	if *tlsAddr != "" {
		if *tlsCert == "" || *tlsKey == "" {
			log.Fatal("tls-addr set but tls-cert/tls-key missing")
		}
		// 显式配置了 --listen（flag 或 env）时，TLS 之外再开明文监听，
		// 供本机健康检查/反代回源使用；未显式配置则只开 TLS，避免意外裸奔 :8080。
		if *addr != envOr("LISTEN", ":8080") || os.Getenv("LISTEN") != "" {
			go func() {
				log.Printf("master plain listening on %s", *addr)
				if err := router.Run(*addr); err != nil {
					log.Printf("plain listener exited: %v", err)
				}
			}()
		}
		for _, extra := range strings.Split(*tlsExtra, ",") {
			if extra = strings.TrimSpace(extra); extra != "" && extra != *tlsAddr {
				go func(addr string) { log.Fatal(serveTLS(router, addr, *tlsCert, *tlsKey)) }(extra)
			}
		}
		if *acmeWebroot != "" {
			mux := http.NewServeMux()
			mux.Handle("/.well-known/acme-challenge/", http.FileServer(http.Dir(*acmeWebroot)))
			mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
				http.Redirect(w, r, strings.TrimRight(*pubBase, "/")+r.URL.RequestURI(), http.StatusPermanentRedirect)
			})
			go func() { log.Fatal(http.ListenAndServe(":80", mux)) }()
		}
		log.Printf("master TLS listening on %s", *tlsAddr)
		log.Fatal(serveTLS(router, *tlsAddr, *tlsCert, *tlsKey))
	}
	log.Printf("master listening on %s", cfg.ListenAddr)
	log.Fatal(router.Run(cfg.ListenAddr))
}

// ensureAdmin creates admin on first boot (password printed once, bcrypt stored).
func ensureAdmin(app *master.App) {
	var n int64
	app.DB.Model(&master.User{}).Count(&n)
	if n > 0 {
		return
	}
	pw := randomPW()
	hash, _ := master.HashPassword(pw)
	app.DB.Create(&master.User{Username: "admin", PasswordHash: hash, Status: "active", MustChange: true})
	log.Printf("initial admin created: username=admin (password printed once below, change it after login!)")
	log.Printf("initial admin password: %s", pw)
}

func envOr(k, d string) string {
	if v := os.Getenv(k); v != "" {
		return v
	}
	return d
}

func randomPW() string {
	raw, _, err := master.NewInstallToken()
	if err != nil {
		return "change-me-please"
	}
	return raw[:16]
}
