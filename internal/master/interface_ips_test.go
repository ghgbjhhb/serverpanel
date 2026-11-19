package master

import (
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"reflect"
	"slices"
	"testing"
	"time"
)

func TestInterfaceIPs(t *testing.T) {
	addr := func(ip string) net.Addr { return &net.IPNet{IP: net.ParseIP(ip)} }
	addrs := []net.Addr{
		addr("127.0.0.1"), addr("::1"), addr("0.0.0.0"), addr("::"),
		addr("169.254.1.2"), addr("fe80::1"), addr("224.0.0.1"), addr("ff02::1"),
		addr("192.168.1.4"), &net.IPAddr{IP: net.ParseIP("192.168.1.4")},
		addr("2001:db8::1"), addr("10.0.0.2"), &net.IPAddr{},
	}
	want := []string{"10.0.0.2", "192.168.1.4", "2001:db8::1"}
	if got := interfaceIPs(addrs); !reflect.DeepEqual(got, want) {
		t.Fatalf("interfaceIPs() = %v, want %v", got, want)
	}
	if got := interfaceIPs(nil); got == nil || len(got) != 0 {
		t.Fatalf("empty result = %#v, want non-nil empty slice", got)
	}
}

func TestInterfaceIPsRouteRequiresAuthentication(t *testing.T) {
	original := panelPublicIP
	panelPublicIP = &publicIPLookup{ip: "8.8.8.8", expires: time.Now().Add(time.Minute)}
	t.Cleanup(func() { panelPublicIP = original })
	app := testApp(t)
	router := app.Router()
	req := httptest.NewRequest(http.MethodGet, "/api/v1/interface-ips", nil)
	response := httptest.NewRecorder()
	router.ServeHTTP(response, req)
	if response.Code != http.StatusUnauthorized {
		t.Fatalf("unauthenticated status = %d, want 401", response.Code)
	}

	req = httptest.NewRequest(http.MethodGet, "/api/v1/interface-ips", nil)
	req.Host = "203.0.113.42"
	req.Header.Set("Authorization", "Bearer "+login(t, app))
	response = httptest.NewRecorder()
	router.ServeHTTP(response, req)
	if response.Code != http.StatusOK {
		t.Fatalf("authenticated status = %d, body = %s", response.Code, response.Body.String())
	}
	var result struct {
		IPs       []string `json:"ips"`
		PublicIPs []string `json:"public_ips"`
	}
	if err := json.Unmarshal(response.Body.Bytes(), &result); err != nil || result.IPs == nil {
		t.Fatalf("invalid response: %s (%v)", response.Body.String(), err)
	}
	if !slices.Contains(result.PublicIPs, "8.8.8.8") {
		t.Fatalf("missing public address: %v", result.PublicIPs)
	}
	if response.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("missing no-store header")
	}
}
