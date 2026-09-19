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
		{"unknown source", "bogus", "", "", false},
	}
	for _, c := range cases {
		err := ValidateLogsSource(c.source, c.service, c.path)
		if (err == nil) != c.ok {
			t.Fatalf("%s: err=%v want ok=%v", c.name, err, c.ok)
		}
	}
}
