// Command agent 子服务器轻量 Agent（单二进制，常驻 systemd）。
package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/example/server-panel/internal/agent"
	"github.com/example/server-panel/internal/proto"
)

// version 构建注入：Makefile 按 git describe 传入，默认对齐 proto.AgentVersion。
var version = proto.AgentVersion

func main() {
	var (
		configPath = flag.String("config", "", "absolute path to JSON config")
		master     = flag.String("master", "", "master base url, e.g. https://panel.example.com:8080")
		token      = flag.String("token", "", "registration token")
		serverID   = flag.String("server-id", "", "server id from panel")
		interval   = flag.Int("interval", 15, "metrics interval seconds")
		watchdog   = flag.Bool("upgrade-watchdog", false, "run retained upgrade recovery helper (Linux/root only)")
	)
	flag.Parse()
	if *watchdog {
		if err := agent.RunUpgradeWatchdog(); err != nil {
			log.Fatal(err)
		}
		return
	}
	var config diskConfig
	if *configPath != "" {
		var err error
		config, err = loadConfig(*configPath)
		if err != nil {
			log.Fatal(err)
		}
	}
	if *master == "" {
		*master = config.Master
	}
	if *serverID == "" {
		*serverID = config.ServerID
	}
	if *token == "" && config.TokenFile != "" {
		b, err := os.ReadFile(config.TokenFile)
		if err != nil {
			log.Fatalf("read token file: %v", err)
		}
		*token = strings.TrimSpace(string(b))
	}
	// Token 优先读环境变量/文件，避免只走命令行被 ps 看到明文。
	// 变量名顺序：AGENT_* > 旧版安装脚本写入的裸 MASTER/TOKEN/SERVER_ID（兼容存量部署）。
	// flag > env > AGENT_TOKEN_FILE 文件。
	if *token == "" {
		*token = envFirst("AGENT_TOKEN", "TOKEN")
	}
	if *token == "" {
		if f := os.Getenv("AGENT_TOKEN_FILE"); f != "" {
			if b, err := os.ReadFile(f); err == nil {
				*token = strings.TrimSpace(string(b))
			}
		}
	}
	if *master == "" {
		*master = envFirst("AGENT_MASTER", "MASTER")
	}
	if *serverID == "" {
		*serverID = envFirst("AGENT_SERVER_ID", "SERVER_ID")
	}
	if *master == "" || *token == "" || *serverID == "" {
		log.Fatal("usage: agent --master URL --token TOKEN --server-id ID")
	}
	log.Printf("agent version %s", version)
	a := agent.New(agent.Config{
		Master:   *master,
		Token:    *token,
		ServerID: *serverID,
		Interval: time.Duration(*interval) * time.Second,
	})
	if err := runAgent(a); err != nil {
		log.Fatal(err)
	}
}

type diskConfig struct {
	Master    string `json:"master"`
	ServerID  string `json:"server_id"`
	TokenFile string `json:"token_file"`
}

func loadConfig(path string) (diskConfig, error) {
	var cfg diskConfig
	if !filepath.IsAbs(path) {
		return cfg, fmt.Errorf("config path must be absolute")
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return cfg, fmt.Errorf("read config: %w", err)
	}
	if err = json.Unmarshal(data, &cfg); err != nil {
		return cfg, fmt.Errorf("parse config: %w", err)
	}
	if cfg.TokenFile != "" && !filepath.IsAbs(cfg.TokenFile) {
		return cfg, fmt.Errorf("token_file must be absolute")
	}
	return cfg, nil
}

// envFirst 依次取第一个非空环境变量：新旧变量名并存的兼容读取。
func envFirst(names ...string) string {
	for _, k := range names {
		if v := os.Getenv(k); v != "" {
			return v
		}
	}
	return ""
}
