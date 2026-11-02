package master

import (
	"compress/gzip"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
)

func TestAssetAcceptEncoding(t *testing.T) {
	for _, tc := range []struct {
		header, encoding string
		want             bool
	}{
		{"br, gzip", "br", true},
		{"gzip;q=1, br;q=0", "br", false},
		{"gzip;q=0.2", "gzip", true},
		{"gzip;q=0", "gzip", false},
		{"xbr, gzip", "br", false},
		{"gzip;q=bad", "gzip", false},
		{"GZIP; Q=1", "gzip", true},
		{"", "br", false},
	} {
		if got := acceptsAssetEncoding(tc.header, tc.encoding); got != tc.want {
			t.Errorf("acceptsAssetEncoding(%q,%q)=%v want %v", tc.header, tc.encoding, got, tc.want)
		}
	}
}

func TestStaticAssetCompressionAndImmutableCache(t *testing.T) {
	gin.SetMode(gin.TestMode)
	root := t.TempDir()
	assets := filepath.Join(root, "assets")
	if err := os.MkdirAll(assets, 0700); err != nil {
		t.Fatal(err)
	}
	original := []byte(strings.Repeat("console.log('hello');\n", 100))
	filename := "index-AbCdEF0123.js"
	if err := os.WriteFile(filepath.Join(assets, filename), original, 0600); err != nil {
		t.Fatal(err)
	}
	f, err := os.Create(filepath.Join(assets, filename) + ".gz")
	if err != nil {
		t.Fatal(err)
	}
	gz := gzip.NewWriter(f)
	if _, err := gz.Write(original); err != nil {
		t.Fatal(err)
	}
	if err := gz.Close(); err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(assets, filename)+".br", []byte("br-sidecar"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(assets, "plain.js"), []byte("plain"), 0600); err != nil {
		t.Fatal(err)
	}

	router := gin.New()
	router.GET("/assets/*filepath", serveStaticAsset(root))
	router.HEAD("/assets/*filepath", serveStaticAsset(root))
	send := func(name, encoding, method string) *httptest.ResponseRecorder {
		t.Helper()
		w := httptest.NewRecorder()
		r := httptest.NewRequest(method, "/assets/"+name, nil)
		if encoding != "" {
			r.Header.Set("Accept-Encoding", encoding)
		}
		router.ServeHTTP(w, r)
		return w
	}
	br := send(filename, "br, gzip", http.MethodGet)
	if br.Code != 200 || br.Header().Get("Content-Encoding") != "br" || br.Body.String() != "br-sidecar" {
		t.Fatalf("brotli response: code=%d encoding=%q body=%q", br.Code, br.Header().Get("Content-Encoding"), br.Body.String())
	}
	if br.Header().Get("Cache-Control") != "public, max-age=31536000, immutable" ||
		br.Header().Get("Vary") != "Accept-Encoding" || !strings.Contains(br.Header().Get("Content-Type"), "javascript") {
		t.Fatalf("bad caching/vary/type headers: %+v", br.Header())
	}
	gzipResponse := send(filename, "gzip, br;q=0", http.MethodGet)
	if gzipResponse.Header().Get("Content-Encoding") != "gzip" {
		t.Fatal("gzip variant not selected")
	}
	reader, err := gzip.NewReader(strings.NewReader(gzipResponse.Body.String()))
	if err != nil {
		t.Fatal(err)
	}
	payload, err := io.ReadAll(reader)
	reader.Close()
	if err != nil || string(payload) != string(original) {
		t.Fatal("gzip payload differs from original")
	}
	plain := send(filename, "", http.MethodGet)
	if plain.Header().Get("Content-Encoding") != "" || plain.Body.String() != string(original) {
		t.Fatal("identity payload mismatch")
	}
	head := send(filename, "br", http.MethodHead)
	if head.Code != 200 || head.Body.Len() != 0 || head.Header().Get("Content-Encoding") != "br" {
		t.Fatal("HEAD must provide encoded metadata without body")
	}
	nonFingerprint := send("plain.js", "gzip", http.MethodGet)
	if nonFingerprint.Header().Get("Cache-Control") != "no-cache" {
		t.Fatal("non-fingerprinted assets must be revalidated")
	}
	missing := send("missing.js", "br", http.MethodGet)
	if missing.Code != http.StatusNotFound {
		t.Fatal("missing asset should be 404, not SPA HTML")
	}
}
