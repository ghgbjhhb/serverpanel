// Command master certificate hot-reload helper.
package main

import (
	"crypto/tls"
	"log"
	"net/http"
	"os"
	"sync"
)

// certLoader caches the TLS cert and reloads when files change
// (cert renewals take effect without restart).
type certLoader struct {
	certFile, keyFile string
	mu                sync.Mutex
	cert              *tls.Certificate
	certMod, keyMod   string
}

func newCertLoader(certFile, keyFile string) *certLoader {
	return &certLoader{certFile: certFile, keyFile: keyFile}
}

func modOf(path string) string {
	st, err := os.Stat(path)
	if err != nil {
		return ""
	}
	return st.ModTime().UTC().String()
}

func (l *certLoader) get(_ *tls.ClientHelloInfo) (*tls.Certificate, error) {
	cm, km := modOf(l.certFile), modOf(l.keyFile)
	l.mu.Lock()
	defer l.mu.Unlock()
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
		Addr:      addr,
		Handler:   h,
		TLSConfig: &tls.Config{GetCertificate: newCertLoader(certFile, keyFile).get},
	}
	return srv.ListenAndServeTLS("", "")
}
