package agent

import (
	"strings"
	"testing"
)

func TestBuildLogsCmdJournalFollow(t *testing.T) {
	cmd := buildLogsCmd("journal", "nginx", "", 500, true)
	joined := strings.Join(cmd.Args, " ")
	for _, want := range []string{"journalctl", "-n", "500", "--no-pager", "-u", "nginx", "-f"} {
		if !strings.Contains(joined, want) {
			t.Fatalf("journal follow cmd missing %q: %s", want, joined)
		}
	}
}

func TestBuildLogsCmdJournalNoService(t *testing.T) {
	cmd := buildLogsCmd("journal", "", "", 200, false)
	joined := strings.Join(cmd.Args, " ")
	if strings.Contains(joined, "-u") {
		t.Fatalf("no-service cmd should not carry -u: %s", joined)
	}
	if strings.Contains(joined, "-f") {
		t.Fatalf("no-follow cmd should not carry -f: %s", joined)
	}
}

func TestBuildLogsCmdFileFollow(t *testing.T) {
	cmd := buildLogsCmd("file", "", "/var/log/nginx/error.log", 200, true)
	joined := strings.Join(cmd.Args, " ")
	for _, want := range []string{"tail", "-F", "/var/log/nginx/error.log"} {
		if !strings.Contains(joined, want) {
			t.Fatalf("file follow cmd missing %q: %s", want, joined)
		}
	}
}

func TestBuildLogsCmdLinesClamp(t *testing.T) {
	cmd := buildLogsCmd("journal", "", "", 0, false)
	if !strings.Contains(strings.Join(cmd.Args, " "), "200") {
		t.Fatalf("zero lines should clamp to 200: %s", strings.Join(cmd.Args, " "))
	}
}

func TestBuildLogsCmdDocker(t *testing.T) {
	cmd := buildLogsCmdWithRange("docker", "web-api", "", 300, true, "-15m", "2026-11-29 10:00:00")
	joined := strings.Join(cmd.Args, " ")
	for _, want := range []string{"docker", "logs", "--tail", "300", "-f", "--since", "-15m", "--until", "2026-11-29 10:00:00", "web-api"} {
		if !strings.Contains(joined, want) {
			t.Fatalf("docker follow cmd missing %q: %s", want, joined)
		}
	}
}

func TestBuildLogsCmdJournalRange(t *testing.T) {
	cmd := buildLogsCmdWithRange("journal", "nginx", "", 100, false, "-1h", "today")
	joined := strings.Join(cmd.Args, " ")
	for _, want := range []string{"journalctl", "--since", "-1h", "--until", "today"} {
		if !strings.Contains(joined, want) {
			t.Fatalf("journal range cmd missing %q: %s", want, joined)
		}
	}
}

func TestBuildLogsCmdRejectsInjectedTime(t *testing.T) {
	cmd := buildLogsCmdWithRange("journal", "", "", 100, false, "-1h; reboot", "today | rm -rf /")
	joined := strings.Join(cmd.Args, " ")
	if strings.Contains(joined, "reboot") || strings.Contains(joined, "rm -rf") || strings.Contains(joined, "--since") || strings.Contains(joined, "--until") {
		t.Fatalf("injected time spec must not reach command: %s", joined)
	}
}

func TestValidateLogTimeSpec(t *testing.T) {
	good := []string{"", "2026-11-29 10:00:00", "2026-11-29T10:00:00Z", "-15m", "-1h", "-24h", "today", "yesterday"}
	for _, s := range good {
		if !validateLogTimeSpec(s) {
			t.Fatalf("valid time %q rejected", s)
		}
	}
	bad := []string{
		"-15m; reboot", "today && cat /etc/passwd", "`whoami`", "$(id)", "today\n-f",
		"'today'", "\"today\"", "today | tee /tmp/x", "2026-11-29T10:00:00Z; id", "\\x00",
	}
	for _, s := range bad {
		if validateLogTimeSpec(s) {
			t.Fatalf("dangerous time %q accepted", s)
		}
	}
}

func TestValidateLogsSourceDocker(t *testing.T) {
	cases := []struct {
		service string
		ok      bool
	}{
		{"web-api", true},
		{"a1b2c3d4e5f6", true},
		{"", false},
		{"web;sh", false},
		{"web|cat", false},
		{"web$(id)", false},
		{"web`id`", false},
		{"web\nsh", false},
		{strings.Repeat("a", 129), false},
	}
	for _, c := range cases {
		err := ValidateLogsSource("docker", c.service, "")
		if (err == nil) != c.ok {
			t.Fatalf("docker service %q: err=%v want ok=%v", c.service, err, c.ok)
		}
	}
}

func TestValidateLogsSource(t *testing.T) {
	cases := []struct {
		name, source, service, path string
		ok                          bool
	}{
		{"journal all", "journal", "", "", true},
		{"journal svc", "journal", "nginx", "", true},
		{"journal unit with @", "journal", "user@1000.service", "", true},
		{"journal injection", "journal", "nginx;reboot", "", false},
		{"journal too long", "journal", strings.Repeat("a", 129), "", false},
		{"file syslog", "file", "", "/var/log/syslog", true},
		{"file nested", "file", "", "/var/log/nginx/access.log", true},
		{"file dir itself", "file", "", "/var/log/", false},
		{"file traversal", "file", "", "/var/log/../etc/shadow", false},
		{"file outside", "file", "", "/etc/passwd", false},
		{"file relative", "file", "", "logs/app.log", false},
		{"file empty", "file", "", "", false},
		{"file bad base", "file", "", "/var/log/a|b.log", false},
		{"docker container", "docker", "web-api", "", true},
		{"docker empty", "docker", "", "", false},
		{"unknown source", "bogus", "", "", false},
	}
	for _, c := range cases {
		err := ValidateLogsSource(c.source, c.service, c.path)
		if (err == nil) != c.ok {
			t.Fatalf("%s: err=%v want ok=%v", c.name, err, c.ok)
		}
	}
}
