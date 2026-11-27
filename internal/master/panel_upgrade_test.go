package master

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
)

func TestPanelUpgradeArchive(t *testing.T) {
	for _, tt := range []struct {
		name, entry string
		kind        byte
		ok          bool
	}{
		{"release", "dist/assets/app.js", tar.TypeReg, true},
		{"traversal", "dist/../../outside", tar.TypeReg, false},
		{"unexpected", "data/panel.db", tar.TypeReg, false},
		{"symlink", "dist/link", tar.TypeSymlink, false},
		{"duplicate", "dist/index.html", tar.TypeReg, false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			var buf bytes.Buffer
			gz := gzip.NewWriter(&buf)
			tw := tar.NewWriter(gz)
			for _, entry := range []struct {
				name, body string
				kind       byte
			}{
				{"master", "binary", tar.TypeReg},
				{"dist/index.html", "<html></html>", tar.TypeReg},
				{tt.entry, "", tt.kind},
			} {
				if err := tw.WriteHeader(&tar.Header{Name: entry.name, Mode: 0600, Size: int64(len(entry.body)), Typeflag: entry.kind}); err != nil {
					t.Fatal(err)
				}
				if _, err := tw.Write([]byte(entry.body)); err != nil {
					t.Fatal(err)
				}
			}
			if err := tw.Close(); err != nil {
				t.Fatal(err)
			}
			if err := gz.Close(); err != nil {
				t.Fatal(err)
			}
			dir := t.TempDir()
			err := extractPanelUpgrade(&buf, dir)
			if (err == nil) != tt.ok {
				t.Fatalf("extract err=%v, want success=%v", err, tt.ok)
			}
			if tt.ok {
				got, err := os.ReadFile(filepath.Join(dir, "dist", "index.html"))
				if err != nil || string(got) != "<html></html>" {
					t.Fatalf("unexpected content %q: %v", got, err)
				}
				if err := validateUpgradeBinary(filepath.Join(dir, "master")); err == nil {
					t.Fatal("accepted non-ELF binary")
				}
			}
		})
	}
}

func TestPanelUpgradeHealth(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/readyz" {
			t.Errorf("unexpected path: %s", r.URL.Path)
		}
		_, _ = w.Write([]byte(`{"ok":true,"version":"0.8.18"}`))
	}))
	defer server.Close()
	if err := panelHealth(server.URL, "0.8.18"); err != nil {
		t.Fatal(err)
	}
	if err := panelHealth(server.URL, "0.8.19"); err == nil {
		t.Fatal("accepted wrong version")
	}
}
