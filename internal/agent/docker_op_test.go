package agent

import (
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/example/server-panel/internal/proto"
)

func TestBuildDockerOpArgs(t *testing.T) {
	for _, tt := range []struct {
		name    string
		p       proto.DockerOpPayload
		args    []string
		dir     string
		timeout time.Duration
	}{
		{name: "start", p: proto.DockerOpPayload{Action: "start", Target: "web-01"}, args: []string{"start", "web-01"}, timeout: dockerOpDefaultTimeout},
		{name: "stop", p: proto.DockerOpPayload{Action: "stop", Target: "web_01"}, args: []string{"stop", "web_01"}, timeout: dockerOpDefaultTimeout},
		{name: "restart", p: proto.DockerOpPayload{Action: "restart", Target: "My.Container"}, args: []string{"restart", "My.Container"}, timeout: dockerOpDefaultTimeout},
		{name: "pause", p: proto.DockerOpPayload{Action: "pause", Target: "abc123"}, args: []string{"pause", "abc123"}, timeout: dockerOpDefaultTimeout},
		{name: "unpause", p: proto.DockerOpPayload{Action: "unpause", Target: "abc123"}, args: []string{"unpause", "abc123"}, timeout: dockerOpDefaultTimeout},
		{name: "rm", p: proto.DockerOpPayload{Action: "rm", Target: "web01"}, args: []string{"rm", "web01"}, timeout: dockerOpDefaultTimeout},
		{name: "rm force", p: proto.DockerOpPayload{Action: "rm", Target: "web01", Force: true}, args: []string{"rm", "-f", "web01"}, timeout: dockerOpDefaultTimeout},
		{name: "image_pull", p: proto.DockerOpPayload{Action: "image_pull", Target: "nginx:1.25"}, args: []string{"pull", "nginx:1.25"}, timeout: dockerOpPullTimeout},
		{name: "image_pull registry", p: proto.DockerOpPayload{Action: "image_pull", Target: "registry.example.com:5000/team/app:v1"}, args: []string{"pull", "registry.example.com:5000/team/app:v1"}, timeout: dockerOpPullTimeout},
		{name: "image_rm", p: proto.DockerOpPayload{Action: "image_rm", Target: "nginx"}, args: []string{"image", "rm", "nginx"}, timeout: dockerOpDefaultTimeout},
		{name: "image_rm force", p: proto.DockerOpPayload{Action: "image_rm", Target: "nginx", Force: true}, args: []string{"image", "rm", "-f", "nginx"}, timeout: dockerOpDefaultTimeout},
		{name: "image_prune", p: proto.DockerOpPayload{Action: "image_prune"}, args: []string{"image", "prune", "-f"}, timeout: dockerOpDefaultTimeout},
		{name: "net_rm", p: proto.DockerOpPayload{Action: "net_rm", Target: "my-net"}, args: []string{"network", "rm", "my-net"}, timeout: dockerOpDefaultTimeout},
		{name: "vol_rm", p: proto.DockerOpPayload{Action: "vol_rm", Target: "my_vol.1"}, args: []string{"volume", "rm", "my_vol.1"}, timeout: dockerOpDefaultTimeout},
		{name: "compose_up", p: proto.DockerOpPayload{Action: "compose_up", ProjectDir: "/srv/app"}, args: []string{"compose", "up", "-d"}, dir: "/srv/app", timeout: dockerOpDefaultTimeout},
		{name: "compose_up yaml", p: proto.DockerOpPayload{Action: "compose_up", ProjectDir: "/srv/app", ComposeYAML: "services: {}"}, args: []string{"compose", "up", "-d"}, dir: "/srv/app", timeout: dockerOpDefaultTimeout},
		{name: "compose_down", p: proto.DockerOpPayload{Action: "compose_down", ProjectDir: "/srv/app"}, args: []string{"compose", "down"}, dir: "/srv/app", timeout: dockerOpDefaultTimeout},
		{name: "compose_restart", p: proto.DockerOpPayload{Action: "compose_restart", ProjectDir: "/srv/app"}, args: []string{"compose", "restart"}, dir: "/srv/app", timeout: dockerOpDefaultTimeout},
		{name: "compose_pull", p: proto.DockerOpPayload{Action: "compose_pull", ProjectDir: "/srv/app"}, args: []string{"compose", "pull"}, dir: "/srv/app", timeout: dockerOpDefaultTimeout},
	} {
		t.Run(tt.name, func(t *testing.T) {
			args, dir, timeout, err := buildDockerOpArgs(tt.p)
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if !reflect.DeepEqual(args, tt.args) {
				t.Fatalf("args=%v want=%v", args, tt.args)
			}
			if dir != tt.dir || timeout != tt.timeout {
				t.Fatalf("dir=%q timeout=%s", dir, timeout)
			}
			// 任何参数都不得变成 shell 元字符或独立选项片段。
			for _, arg := range args {
				if strings.ContainsAny(arg, ";|&$`\n\r'\"\\<>") {
					t.Fatalf("unsafe arg %q", arg)
				}
			}
		})
	}
}

func TestBuildDockerOpArgsRejectsInjection(t *testing.T) {
	for _, tt := range []struct {
		name string
		p    proto.DockerOpPayload
	}{
		{name: "unknown action", p: proto.DockerOpPayload{Action: "exec", Target: "web"}},
		{name: "empty action", p: proto.DockerOpPayload{}},
		{name: "action with shell", p: proto.DockerOpPayload{Action: "start;rm -rf /", Target: "web"}},
		{name: "semicolon", p: proto.DockerOpPayload{Action: "start", Target: "web;whoami"}},
		{name: "command substitution", p: proto.DockerOpPayload{Action: "start", Target: "$(whoami)"}},
		{name: "backtick", p: proto.DockerOpPayload{Action: "restart", Target: "`id`"}},
		{name: "pipe", p: proto.DockerOpPayload{Action: "stop", Target: "web|sh"}},
		{name: "newline", p: proto.DockerOpPayload{Action: "start", Target: "web\nrm -rf /"}},
		{name: "leading dash option", p: proto.DockerOpPayload{Action: "rm", Target: "--privileged"}},
		{name: "empty target", p: proto.DockerOpPayload{Action: "start"}},
		{name: "spaces", p: proto.DockerOpPayload{Action: "start", Target: "web 1"}},
		{name: "too long target", p: proto.DockerOpPayload{Action: "start", Target: strings.Repeat("a", 129)}},
		{name: "image injection", p: proto.DockerOpPayload{Action: "image_pull", Target: "nginx;sh"}},
		{name: "image path traversal", p: proto.DockerOpPayload{Action: "image_pull", Target: "a/../b"}},
		{name: "image double slash", p: proto.DockerOpPayload{Action: "image_pull", Target: "a//b"}},
		{name: "image leading dash", p: proto.DockerOpPayload{Action: "image_rm", Target: "--force"}},
		{name: "net injection", p: proto.DockerOpPayload{Action: "net_rm", Target: "net && reboot"}},
		{name: "vol injection", p: proto.DockerOpPayload{Action: "vol_rm", Target: "vol;id"}},
		{name: "relative project dir", p: proto.DockerOpPayload{Action: "compose_up", ProjectDir: "srv/app"}},
		{name: "project dir traversal", p: proto.DockerOpPayload{Action: "compose_up", ProjectDir: "/srv/../../etc"}},
		{name: "project dir injection", p: proto.DockerOpPayload{Action: "compose_down", ProjectDir: "/srv/app; whoami"}},
		{name: "compose yaml wrong action", p: proto.DockerOpPayload{Action: "compose_down", ProjectDir: "/srv/app", ComposeYAML: "services: {}"}},
		{name: "compose yaml oversized", p: proto.DockerOpPayload{Action: "compose_up", ProjectDir: "/srv/app", ComposeYAML: strings.Repeat("x", dockerOpComposeMaxBytes+1)}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			args, dir, timeout, err := buildDockerOpArgs(tt.p)
			if err == nil {
				t.Fatalf("expected rejection, got args=%v dir=%q timeout=%s", args, dir, timeout)
			}
			if args != nil || dir != "" || timeout != 0 {
				t.Fatalf("partial result on error: args=%v dir=%q timeout=%s", args, dir, timeout)
			}
		})
	}
}

func TestDockerOpWriter(t *testing.T) {
	w := &dockerOpWriter{limit: 8}
	if n, _ := w.Write([]byte("12345678")); n != 8 {
		t.Fatal("bad write count")
	}
	if got := w.result(); got != "12345678" {
		t.Fatalf("result=%q", got)
	}
	// 正常上限下：原文前缀 + 截断标记。
	w2 := &dockerOpWriter{limit: 64}
	n, err := w2.Write([]byte(strings.Repeat("x", 100)))
	if n != 100 || err != nil {
		t.Fatalf("write=%d err=%v", n, err)
	}
	got := w2.result()
	if !strings.Contains(got, "xxxx") || !strings.Contains(got, "truncated") {
		t.Fatalf("truncation marker missing: %q", got)
	}
	if len(got) > 64 {
		t.Fatalf("result exceeds cap: %d", len(got))
	}
}
