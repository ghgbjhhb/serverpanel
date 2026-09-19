package master

import "testing"

func TestAgentVersionAtLeast(t *testing.T) {
	cases := []struct {
		ver, min string
		want     bool
	}{
		{"0.2.0", "0.3.0", false},
		{"0.3.0", "0.3.0", true},
		{"0.3.1", "0.3.0", true},
		{"1.0.0", "0.3.0", true},
		{"0.4.0", "0.5.0", false},
		{"0.5.0", "0.5.0", true},
		{"", "0.3.0", false},
		{"dev", "0.3.0", false},
		{"garbage", "0.3.0", false},
	}
	for _, c := range cases {
		if got := agentVersionAtLeast(c.ver, c.min); got != c.want {
			t.Fatalf("agentVersionAtLeast(%q, %q) = %v, want %v", c.ver, c.min, got, c.want)
		}
	}
}

func TestValidateLogsStart(t *testing.T) {
	if err := validateLogsStart("journal", "nginx", ""); err != nil {
		t.Fatalf("journal nginx should pass: %v", err)
	}
	if err := validateLogsStart("journal", "nginx;reboot", ""); err == nil {
		t.Fatal("journal injection should fail")
	}
	if err := validateLogsStart("file", "", "/var/log/../etc/shadow"); err == nil {
		t.Fatal("path traversal should fail")
	}
	if err := validateLogsStart("file", "", "/var/log/syslog"); err != nil {
		t.Fatalf("/var/log/syslog should pass: %v", err)
	}
	if err := validateLogsStart("weird", "", ""); err == nil {
		t.Fatal("unknown source should fail")
	}
}
