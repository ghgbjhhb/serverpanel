// Command master certificate hot-reload helper.
package main

import (
	"crypto/tls"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

type sniEntry struct {
	cert            *tls.Certificate
	certMod, keyMod string
	certFile        string
	keyFile         string
}

// certLoader caches the TLS cert and reloads when files change
// (cert renewals take effect without restart).
type certLoader struct {
	certFile, keyFile string
	mu                sync.Mutex
	cert              *tls.Certificate
	certMod, keyMod   string
	sniCerts          map[string]*sniEntry
}

func newCertLoader(certFile, keyFile string) *certLoader {
	return &certLoader{
		certFile: certFile,
		keyFile:  keyFile,
		sniCerts: make(map[string]*sniEntry),
	}
}

func modOf(path string) string {
	st, err := os.Stat(path)
	if err != nil {
		return ""
	}
	// 纳秒精度：续期后 ModTime 秒级相同时也能触发重载。
	return st.ModTime().UTC().Format(time.RFC3339Nano)
}

func (l *certLoader) get(hello *tls.ClientHelloInfo) (*tls.Certificate, error) {
	l.mu.Lock()
	defer l.mu.Unlock()

	// 1. 若客户端携带 SNI 域名，检查同级目录是否有对应域名的证书
	// 例如 /root/cert/ip/fullchain.pem -> baseDir 为 /root/cert
	// 若 /root/cert/<ServerName>/fullchain.pem 存在，则加载并返回
	if hello != nil && hello.ServerName != "" {
		sniName := strings.ToLower(strings.TrimSpace(hello.ServerName))
		baseDir := filepath.Dir(filepath.Dir(l.certFile))
		domainDir := filepath.Join(baseDir, sniName)
		sniCert := filepath.Join(domainDir, "fullchain.pem")
		sniKey := filepath.Join(domainDir, "privkey.pem")

		if _, err := os.Stat(sniCert); err == nil {
			if l.sniCerts == nil {
				l.sniCerts = make(map[string]*sniEntry)
			}
			entry := l.sniCerts[sniName]
			cm, km := modOf(sniCert), modOf(sniKey)
			if entry == nil || entry.certMod != cm || entry.keyMod != km {
				c, err := tls.LoadX509KeyPair(sniCert, sniKey)
				if err == nil {
					entry = &sniEntry{
						cert:     &c,
						certMod:  cm,
						keyMod:   km,
						certFile: sniCert,
						keyFile:  sniKey,
					}
					l.sniCerts[sniName] = entry
					log.Printf("tls SNI cert (re)loaded for %s: %s", sniName, sniCert)
				} else if entry != nil && entry.cert != nil {
					log.Printf("tls SNI reload failed for %s, keeping old: %v", sniName, err)
				}
			}
			if entry != nil && entry.cert != nil {
				return entry.cert, nil
			}
		}
	}

	// 2. 默认证书（如 IP 证书）
	cm, km := modOf(l.certFile), modOf(l.keyFile)
	if l.cert == nil || l.certMod != cm || l.keyMod != km {
		c, err := tls.LoadX509KeyPair(l.certFile, l.keyFile)
		if err != nil {
			if l.cert != nil {
				log.Printf("tls reload failed, keeping old cert: %v", err)
				return l.cert, nil
			}
			return nil, err
		}
		l.cert = &c
		l.certMod, l.keyMod = cm, km
		log.Printf("tls cert (re)loaded: %s", l.certFile)
	}
	return l.cert, nil
}

// serveTLS serves HTTPS with hot-reloaded cert.
func serveTLS(h http.Handler, addr, certFile, keyFile string) error {
	srv := &http.Server{
		Addr:    addr,
		Handler: h,
		TLSConfig: &tls.Config{
			GetCertificate: newCertLoader(certFile, keyFile).get,
			MinVersion:     tls.VersionTLS12,
		},
	}
	return srv.ListenAndServeTLS("", "")
}
