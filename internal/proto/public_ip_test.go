package proto

import "testing"

func TestPublicIP(t *testing.T) {
	cases := map[string]string{
		"154.40.43.179":            "154.40.43.179",
		"10.0.165.3":               "",
		"192.168.250.1":            "",
		"172.17.0.1":               "",
		"169.254.5.6":              "",
		"127.0.0.1":                "",
		"fe80::62f7:fcff:fe00:5d0": "",
		"::1":                      "",
		"2606:4700::1111":          "2606:4700::1111",
		"100.64.0.9":               "",
		"not-an-ip":                "",
	}
	for in, want := range cases {
		if got := PublicIP(in); got != want {
			t.Errorf("PublicIP(%q)=%q want %q", in, got, want)
		}
	}
}

func TestHostPublicIPsPeerWins(t *testing.T) {
	v4, v6 := HostPublicIPs("10.0.165.3", "fe80::1", "154.40.43.179")
	if v4 != "154.40.43.179" || v6 != "" {
		t.Fatalf("got v4=%q v6=%q", v4, v6)
	}
	v4, v6 = HostPublicIPs("10.0.165.3", "fe80::1", "")
	if v4 != "" || v6 != "" {
		t.Fatalf("no peer must yield empty, got v4=%q v6=%q", v4, v6)
	}
}
