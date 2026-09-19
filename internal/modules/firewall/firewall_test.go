package firewall

import "testing"

func TestValidateSource(t *testing.T) {
	for _, s := range []string{"", "any", "0.0.0.0/0", "::/0", "1.2.3.4", "10.0.0.0/8", "2001:db8::/32"} {
		r := &Rule{Protocol: "tcp", PortStart: 80, PortEnd: 80, Action: "allow", Source: s}
		if err := Validate(r); err != nil {
			t.Fatalf("source %q should pass: %v", s, err)
		}
	}
	for _, s := range []string{"evil; rm -rf /", "1.2.3.999", "10.0.0.0/99", "abc"} {
		r := &Rule{Protocol: "tcp", PortStart: 80, PortEnd: 80, Action: "allow", Source: s}
		if err := Validate(r); err == nil {
			t.Fatalf("source %q should fail", s)
		}
	}
}
