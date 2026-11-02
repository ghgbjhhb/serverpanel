package master

import (
	"mime"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"

	"github.com/gin-gonic/gin"
)

// Vite embeds a content digest in production filenames. These assets can be
// cached indefinitely, while index.html remains no-store (handled by NoRoute).
var fingerprintedAsset = regexp.MustCompile(`-[A-Za-z0-9_-]{8,}\.[A-Za-z0-9]+$`)

// acceptsAssetEncoding checks explicit encodings and q=0. Unlike a substring
// check, it won't accidentally send an unsupported or excluded encoding.
func acceptsAssetEncoding(header, desired string) bool {
	for _, item := range strings.Split(header, ",") {
		fields := strings.Split(item, ";")
		if !strings.EqualFold(strings.TrimSpace(fields[0]), desired) {
			continue
		}
		quality := 1.0
		for _, p := range fields[1:] {
			key, value, ok := strings.Cut(strings.TrimSpace(p), "=")
			if ok && strings.EqualFold(strings.TrimSpace(key), "q") {
				f, err := strconv.ParseFloat(strings.TrimSpace(value), 64)
				if err != nil || f < 0 || f > 1 {
					return false
				}
				quality = f
				break
			}
		}
		return quality > 0
	}
	return false
}

// serveStaticAsset serves precompressed build files directly without spending
// CPU on compression on every request. It never varies API/HTML/cache behavior.
func serveStaticAsset(dist string) gin.HandlerFunc {
	assets := filepath.Join(dist, "assets")
	return func(c *gin.Context) {
		name := strings.TrimPrefix(c.Param("filepath"), "/")
		if name == "" || strings.ContainsAny(name, "\\") {
			c.AbortWithStatus(http.StatusNotFound)
			return
		}
		clean := filepath.Clean(name)
		if clean == "." || clean == ".." || strings.HasPrefix(clean, ".."+string(filepath.Separator)) {
			c.AbortWithStatus(http.StatusNotFound)
			return
		}
		original := filepath.Join(assets, clean)
		st, err := os.Lstat(original)
		if err != nil || !st.Mode().IsRegular() {
			c.AbortWithStatus(http.StatusNotFound)
			return
		}
		if fingerprintedAsset.MatchString(filepath.Base(clean)) {
			c.Header("Cache-Control", "public, max-age=31536000, immutable")
		} else {
			c.Header("Cache-Control", "no-cache")
		}
		c.Header("Vary", "Accept-Encoding")
		contentType := mime.TypeByExtension(filepath.Ext(clean))
		if contentType == "" {
			contentType = "application/octet-stream"
		}
		c.Header("Content-Type", contentType)

		chosen := original
		encoding := ""
		for _, variant := range []struct{ extension, name string }{{".br", "br"}, {".gz", "gzip"}} {
			if !acceptsAssetEncoding(c.Request.Header.Get("Accept-Encoding"), variant.name) {
				continue
			}
			// Sidecars are generated from the same trusted build as the
			// original, and never used if missing or non-regular.
			sidecar := original + variant.extension
			if sideStat, err := os.Lstat(sidecar); err == nil && sideStat.Mode().IsRegular() {
				chosen, encoding = sidecar, variant.name
				break
			}
		}
		f, err := os.Open(chosen)
		if err != nil {
			c.AbortWithStatus(http.StatusNotFound)
			return
		}
		defer f.Close()
		if encoding != "" {
			c.Header("Content-Encoding", encoding)
		}
		// ServeContent handles HEAD, If-Modified-Since and byte ranges.
		// Supply the *original* name/type even when reading a .br/.gz file.
		http.ServeContent(c.Writer, c.Request, filepath.Base(clean), st.ModTime(), f)
	}
}
