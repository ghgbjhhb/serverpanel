package watchlist

import (
	"strings"
	"testing"
)

func TestNormalizeList(t *testing.T) {
	services := normalizeList(KindService, []string{
		"nginx", " nginx ", "nginx", "frps.service", "user@1000", "bad name;rm", "", "xray",
	})
	if len(services) != 4 {
		t.Fatalf("services normalized = %v, want 4 items", services)
	}
	certs := normalizeList(KindCert, []string{
		"example.com", "*.example.org", "EXAMPLE.com/", "a b.com", "-bad-.com", "example.com",
	})
	if len(certs) != 2 {
		t.Fatalf("certs normalized = %v, want 2 items", certs)
	}
	// 超量截断
	many := make([]string, 50)
	for i := range many {
		many[i] = "svc-" + string(rune('a'+i%26)) + string(rune('a'+i/26))
	}
	if got := normalizeList(KindService, many); len(got) > MaxItems {
		t.Fatalf("cap broken: %d items", len(got))
	}
}

func TestValidName(t *testing.T) {
	if validName(KindService, "nginx;reboot") || validName(KindService, "") {
		t.Fatal("service injection must be rejected")
	}
	if !validName(KindCert, "panel.example.com") || !validName(KindCert, "*.example.com") {
		t.Fatal("valid domains rejected")
	}
	if validName(KindCert, "http://x.com") || validName(KindCert, strings.Repeat("a", 250)) {
		t.Fatal("cert with scheme/oversize must be rejected")
	}
	if !validName(KindCert, "panel.example.com:10443") {
		t.Fatal("cert with valid port rejected")
	}
	if validName(KindCert, "x.com:99999") || validName(KindCert, "x.com:0") {
		t.Fatal("cert with bad port must be rejected")
	}
}
