// Command master 多服务器统一管理面板主控端。
package main

import (
	"flag"
	"log"
	"os"
	"path/filepath"

	"github.com/example/server-panel/internal/master"
	"github.com/example/server-panel/internal/modules"
	"github.com/example/server-panel/internal/modules/firewall"
	"github.com/example/server-panel/internal/modules/frp"
	"github.com/example/server-panel/internal/modules/realm"
	"github.com/example/server-panel/internal/proto"
)

func main() {
	var (
		addr    = flag.String("listen", envOr("LISTEN", ":8080"), "listen addr")
		dataDir = flag.String("data", envOr("DATA_DIR", "./data"), "data dir")
		secret  = flag.String("secret", os.Getenv("JWT_SECRET"), "jwt secret")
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

	db, err := master.OpenDB(filepath.Join(*dataDir, "panel.db"))
	if err != nil {
		log.Fatal(err)
	}
	// 注册可插拔模块：新增模块只加下面一行（开闭原则）。
	modules.Reset()
	modules.Register(firewall.New(db))
	modules.Register(realm.New(db))
	modules.Register(frp.New(db))

	app := master.NewApp(cfg, db)
	ensureAdmin(app)

	// 模块下发通道：DB 变更 -> Agent。
	firewall.Sender = func(serverID string, rules []firewall.Rule) error {
		return app.Hub.Send(serverID, proto.CmdApplyFW, map[string]any{"rules": rules})
	}
	realm.Sender = func(serverID string, rules []realm.Rule) error {
		return app.Hub.Send(serverID, proto.CmdApplyRealm, map[string]any{"toml": realm.RenderTOML(rules)})
	}

	log.Printf("master listening on %s", cfg.ListenAddr)
	log.Fatal(app.Router().Run(cfg.ListenAddr))
}

// ensureAdmin 首次启动创建 admin（密码打印一次，bcrypt 入库）。
func ensureAdmin(app *master.App) {
	var n int64
	app.DB.Model(&master.User{}).Count(&n)
	if n > 0 {
		return
	}
	pw := randomPW()
	hash, _ := master.HashPassword(pw)
	app.DB.Create(&master.User{Username: "admin", PasswordHash: hash, Status: "active"})
	log.Printf("initial admin created: username=admin password=%s (change it after login!)", pw)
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
