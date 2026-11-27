package master

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"encoding/pem"
	"math/big"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"
)

func TestMigrationOriginAndPorts(t *testing.T) {
	old, err := migrationOrigin("https://panel.example.com:10443/")
	if err != nil {
		t.Fatal(err)
	}
	next, err := migrationOrigin("NEW.example.com")
	if err != nil {
		t.Fatal(err)
	}
	if next.String() != "https://new.example.com" {
		t.Fatal(next)
	}
	if got := migrationPorts(old, next, ":10443", ":8443"); !reflect.DeepEqual(got, []string{"443", "10443", "8443"}) {
		t.Fatal(got)
	}
	for _, invalid := range []string{"http://panel.example.com", "https://panel.example.com/abc", "https://user@panel.example.com", "https://127.0.0.1", "https://panel.example.com:99999", "https://panel.example.com?token=x"} {
		if _, err := migrationOrigin(invalid); err == nil {
			t.Fatalf("accepted %q", invalid)
		}
	}
}

func TestMigrationReceiverTransfersConsistentDatabase(t *testing.T) {
	stage := t.TempDir()
	source := t.TempDir()
	path := filepath.Join(source, "panel.db")
	db, err := OpenDB(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := db.Create(&User{Username: "migration-user", PasswordHash: "test-hash", Status: "active"}).Error; err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(source, "backups"), 0700); err != nil {
		t.Fatal(err)
	}
	backup := filepath.Join(source, "backups", "history.db")
	if err := db.Exec("VACUUM INTO ?", backup).Error; err != nil {
		t.Fatal(err)
	}
	sqlDB, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	if err := sqlDB.Close(); err != nil {
		t.Fatal(err)
	}
	if err := checkpointMigrationDB(path); err != nil {
		t.Fatal(err)
	}
	archive := filepath.Join(t.TempDir(), "data.tar.gz")
	if err := migrationCommand(context.Background(), "tar", "-czf", archive, "--exclude=./panel.db-wal", "--exclude=./panel.db-shm", "-C", source, "."); err != nil {
		t.Fatal(err)
	}

	// Exercise the real receiver, including TLS, upload hash, tar extraction
	// and SQLite validation. Cancel before activation; no host services change.
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	template := &x509.Certificate{SerialNumber: big.NewInt(1), DNSNames: []string{"old.example.com", "new.example.com"},
		NotBefore: now.Add(-time.Hour), NotAfter: now.Add(time.Hour), IsCA: true, BasicConstraintsValid: true,
		KeyUsage: x509.KeyUsageCertSign | x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}}
	der, err := x509.CreateCertificate(rand.Reader, template, template, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	keyDER, err := x509.MarshalECPrivateKey(key)
	if err != nil {
		t.Fatal(err)
	}
	certPath, keyPath := filepath.Join(stage, "cert.pem"), filepath.Join(stage, "key.pem")
	certPEM := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})
	if err := os.WriteFile(certPath, certPEM, 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(keyPath, pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: keyDER}), 0600); err != nil {
		t.Fatal(err)
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	_, port, err := net.SplitHostPort(ln.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	ln.Close()
	spec := migrationSpec{ID: "migration-test", Token: "one-time-test-token", TargetIP: "127.0.0.1", OldBase: "https://old.example.com:" + port, NewBase: "https://new.example.com:" + port, Ports: []string{port}, CertFile: certPath, KeyFile: keyPath}
	if err := validateMigrationCert(certPath, keyPath, spec.OldBase, "https://uncovered.example.com"); err == nil {
		t.Fatal("accepted uncovered domain")
	}
	ca := x509.NewCertPool()
	ca.AppendCertsFromPEM(certPEM)
	client := migrationClient(spec)
	client.Transport.(*http.Transport).TLSClientConfig = &tls.Config{RootCAs: ca, ServerName: "new.example.com", MinVersion: tls.VersionTLS12}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- receiveMigration(spec, stage) }()
	t.Cleanup(func() {
		cancelCtx, stop := context.WithTimeout(context.Background(), time.Second)
		defer stop()
		_ = migrationHTTP(cancelCtx, client, spec, "POST", "/migration/cancel", nil)
	})
	for {
		if err := migrationHTTP(ctx, client, spec, "GET", "/migration/ready", nil); err == nil {
			break
		}
		if ctx.Err() != nil {
			t.Fatal(ctx.Err())
		}
		time.Sleep(25 * time.Millisecond)
	}
	bad := spec
	bad.Token = "incorrect"
	if err := migrationHTTP(ctx, client, bad, "GET", "/migration/ready", nil); err == nil {
		t.Fatal("unauthenticated receiver accepted request")
	}
	f, err := os.Open(archive)
	if err != nil {
		t.Fatal(err)
	}
	if err := migrationHTTP(ctx, client, spec, "POST", "/migration/upload", f); err != nil {
		f.Close()
		t.Fatal(err)
	}
	f.Close()
	dst := filepath.Join(stage, "data", "panel.db")
	if err := validateSnapshot(dst); err != nil {
		t.Fatal(err)
	}
	restored, err := OpenDB(dst)
	if err != nil {
		t.Fatal(err)
	}
	var user User
	if err := restored.Where("username = ?", "migration-user").First(&user).Error; err != nil {
		t.Fatal(err)
	}
	if user.PasswordHash != "test-hash" {
		t.Fatal("credential data changed")
	}
	rd, err := restored.DB()
	if err != nil {
		t.Fatal(err)
	}
	rd.Close()
	if err := validateSnapshot(filepath.Join(stage, "data", "backups", "history.db")); err != nil {
		t.Fatal(err)
	}
	if err := migrationHTTP(ctx, client, spec, "POST", "/migration/cancel", nil); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
}
