// Command agent 子服务器轻量 Agent（单二进制，常驻 systemd）。
package main

import (
	"flag"
	"log"
	"time"

	"github.com/example/server-panel/internal/agent"
)

func main() {
	var (
		master   = flag.String("master", "", "master base url, e.g. https://panel.example.com:8080")
		token    = flag.String("token", "", "registration token")
		serverID = flag.String("server-id", "", "server id from panel")
		interval = flag.Int("interval", 15, "metrics interval seconds")
	)
	flag.Parse()
	if *master == "" || *token == "" || *serverID == "" {
		log.Fatal("usage: agent --master URL --token TOKEN --server-id ID")
	}
	a := agent.New(agent.Config{
		Master:   *master,
		Token:    *token,
		ServerID: *serverID,
		Interval: time.Duration(*interval) * time.Second,
	})
	a.Run()
}
