package master

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"crypto/tls"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

// These workers run in their own systemd units, not in Master or Agent.
func RunMigrationWorker(mode, specFile string) error {
	raw, err := os.ReadFile(specFile)
	if err != nil {
		return err
	}
	var spec migrationSpec
	if err := json.Unmarshal(raw, &spec); err != nil {
		return err
	}
	if mode == "migration-receive" {
		return receiveMigration(spec, spec.stage())
	}
	if mode == "migration-send" {
		return sendMigration(spec)
	}
	return errors.New("unknown migration worker")
}

func migrationClient(spec migrationSpec) *http.Client {
	u, _ := url.Parse(spec.NewBase)
	addr := net.JoinHostPort(spec.TargetIP, migrationPort(u))
	dialer := &net.Dialer{Timeout: 10 * time.Second}
	return &http.Client{
		Transport: &http.Transport{
			DialContext: func(ctx context.Context, network, _ string) (net.Conn, error) {
				return dialer.DialContext(ctx, network, addr)
			},
			TLSClientConfig:       &tls.Config{ServerName: u.Hostname(), MinVersion: tls.VersionTLS12},
			ResponseHeaderTimeout: 10 * time.Minute,
		},
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		Timeout:       2 * time.Hour,
	}
}

func migrationHTTP(ctx context.Context, client *http.Client, spec migrationSpec, method, path string, file *os.File) error {
	var body io.Reader
	if file != nil {
		body = file
	}
	req, err := http.NewRequestWithContext(ctx, method, spec.NewBase+path, body)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+spec.Token)
	if file != nil {
		h := sha256.New()
		n, err := io.Copy(h, file)
		if err != nil {
			return err
		}
		if _, err := file.Seek(0, io.SeekStart); err != nil {
			return err
		}
		req.ContentLength = n
		req.Header.Set("X-Archive-SHA256", hex.EncodeToString(h.Sum(nil)))
	}
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 4096))
	if err != nil {
		return err
	}
	if resp.StatusCode != 200 || strings.TrimSpace(string(raw)) != spec.ID {
		return fmt.Errorf("目标迁移接口 %s: HTTP %d %s", path, resp.StatusCode, strings.TrimSpace(string(raw)))
	}
	return nil
}

func migrationDNSReady(ctx context.Context, spec migrationSpec) bool {
	for _, base := range []string{spec.NewBase, spec.OldBase} {
		u, _ := url.Parse(base)
		ips, err := net.DefaultResolver.LookupIPAddr(ctx, u.Hostname())
		if err != nil || len(ips) == 0 {
			return false
		}
		for _, ip := range ips {
			if !ip.IP.Equal(net.ParseIP(spec.TargetIP)) {
				return false
			}
		}
	}
	return true
}

// Checkpoint after Master exits: all persisted metrics, settings, tokens,
// historical backups and every other file in data/ are transferred together.
func checkpointMigrationDB(path string) error {
	u := sqliteFileURL(path)
	db, err := sql.Open("sqlite", u.String()+"?mode=rw&_pragma=busy_timeout(5000)")
	if err != nil {
		return err
	}
	var busy, logFrames, checkpointed int
	err = db.QueryRow("PRAGMA wal_checkpoint(TRUNCATE)").Scan(&busy, &logFrames, &checkpointed)
	closeErr := db.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	if busy != 0 {
		return errors.New("SQLite 仍有写入，无法完成最终快照")
	}
	return validateSnapshot(path)
}

func sendMigration(spec migrationSpec) (err error) {
	ctx := context.Background()
	client := migrationClient(spec)
	stopped, commitSent := false, false
	defer func() {
		if err == nil {
			return
		}
		if commitSent {
			spec.setStatus(migrationRoot, "needs_attention", "目标接管结果未确认，旧 Master 保持停止，避免双主："+err.Error())
			return
		}
		cancelCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
		defer cancel()
		_ = migrationHTTP(cancelCtx, client, spec, "POST", "/migration/cancel", nil)
		if stopped {
			if restartErr := migrationCommand(ctx, "systemctl", "enable", "--now", migrationService); restartErr != nil {
				spec.setStatus(migrationRoot, "needs_attention", "迁移失败，旧 Master 恢复失败："+restartErr.Error())
				return
			}
		}
		spec.setStatus(migrationRoot, "failed", err.Error()+"；旧面板保留。如已更改 DNS，请恢复原指向。")
	}()
	defer os.Remove(filepath.Join(migrationRoot, ".migration", "send.json"))
	deadline := time.Now().Add(24 * time.Hour)
	for {
		if time.Now().After(deadline) {
			return errors.New("24 小时内未检测到 DNS 切换")
		}
		probeCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
		ready := migrationDNSReady(probeCtx, spec)
		if ready {
			err = migrationHTTP(probeCtx, client, spec, "GET", "/migration/ready", nil)
			ready = err == nil
		}
		cancel()
		if ready {
			break
		}
		time.Sleep(10 * time.Second)
	}
	if _, err := os.Stat(filepath.Join(migrationRoot, "data", pendingRestoreName)); !os.IsNotExist(err) {
		return errors.New("存在待恢复数据库，已取消迁移")
	}
	spec.setStatus(migrationRoot, "transferring", "DNS 已切换，正在停止旧 Master 并传输最终数据")
	// Disable before stop so a reboot cannot resurrect the old control plane.
	if err := migrationCommand(ctx, "systemctl", "disable", migrationService); err != nil {
		return err
	}
	stopped = true
	if err := migrationCommand(ctx, "systemctl", "stop", migrationService); err != nil {
		return err
	}
	if err := checkpointMigrationDB(filepath.Join(migrationRoot, "data", "panel.db")); err != nil {
		return err
	}
	archive, err := os.CreateTemp(filepath.Join(migrationRoot, ".migration"), "data-*.tar.gz")
	if err != nil {
		return err
	}
	name := archive.Name()
	archive.Close()
	defer os.Remove(name)
	if err := migrationCommand(ctx, "tar", "-czf", name, "--exclude=./panel.db-wal", "--exclude=./panel.db-shm", "-C", filepath.Join(migrationRoot, "data"), "."); err != nil {
		return err
	}
	f, err := os.Open(name)
	if err != nil {
		return err
	}
	err = migrationHTTP(ctx, client, spec, "POST", "/migration/upload", f)
	f.Close()
	if err != nil {
		return err
	}
	spec.setStatus(migrationRoot, "activating", "最终数据已校验，正在启动新面板")
	// Once the commit request is sent, never automatically restart the old
	// Master: a lost HTTP response may mean the target already took ownership.
	commitSent = true
	commitCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
	err = migrationHTTP(commitCtx, client, spec, "POST", "/migration/commit", nil)
	cancel()
	if err != nil {
		return err
	}
	for i := 0; i < 60; i++ {
		time.Sleep(2 * time.Second)
		probeCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
		req, _ := http.NewRequestWithContext(probeCtx, "GET", spec.NewBase+"/readyz", nil)
		resp, probeErr := client.Do(req)
		if probeErr == nil {
			resp.Body.Close()
			if resp.StatusCode == 200 {
				cancel()
				spec.setStatus(migrationRoot, "completed", "新 Master 已接管；旧面板程序和全部数据已保留，旧服务已停止")
				return nil
			}
		}
		cancel()
	}
	return errors.New("新面板未通过 /readyz 检查")
}

func receiveMigration(spec migrationSpec, stage string) error {
	cert, key := spec.CertFile, spec.KeyFile
	if spec.CopySSL {
		cert, key = filepath.Join(stage, "tls/fullchain.pem"), filepath.Join(stage, "tls/privkey.pem")
	}
	if err := validateMigrationCert(cert, key, spec.OldBase, spec.NewBase); err != nil {
		return err
	}
	spec.setStatus(stage, "waiting_dns", "目标已准备好，等待 DNS 切换")
	mux := http.NewServeMux()
	var mu sync.Mutex
	uploaded, committed := false, false
	done := make(chan bool, 1)
	auth := func(method string, handler http.HandlerFunc) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			if r.Method != method {
				w.WriteHeader(405)
				return
			}
			if subtle.ConstantTimeCompare([]byte(r.Header.Get("Authorization")), []byte("Bearer "+spec.Token)) != 1 {
				w.WriteHeader(401)
				return
			}
			mu.Lock()
			defer mu.Unlock()
			if committed {
				w.WriteHeader(409)
				return
			}
			handler(w, r)
		}
	}
	mux.HandleFunc("/migration/ready", auth("GET", func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, spec.ID)
	}))
	mux.HandleFunc("/migration/upload", auth("POST", func(w http.ResponseWriter, r *http.Request) {
		if uploaded {
			http.Error(w, "already uploaded", 409)
			return
		}
		spec.setStatus(stage, "transferring", "正在接收最终数据库及历史数据")
		f, err := os.CreateTemp(stage, "incoming-*.tar.gz")
		if err != nil {
			http.Error(w, err.Error(), 500)
			return
		}
		defer os.Remove(f.Name())
		h := sha256.New()
		_, err = io.Copy(io.MultiWriter(f, h), r.Body)
		closeErr := f.Close()
		if err != nil || closeErr != nil || hex.EncodeToString(h.Sum(nil)) != r.Header.Get("X-Archive-SHA256") {
			http.Error(w, "archive upload or checksum failed", 400)
			return
		}
		data := filepath.Join(stage, "data")
		if err := os.Mkdir(data, 0700); err != nil {
			http.Error(w, err.Error(), 500)
			return
		}
		if err := migrationCommand(r.Context(), "tar", "--no-same-owner", "-xzf", f.Name(), "-C", data); err != nil {
			http.Error(w, "extract failed", 500)
			return
		}
		if err := validateSnapshot(filepath.Join(data, "panel.db")); err != nil {
			http.Error(w, "database validation failed", 500)
			return
		}
		uploaded = true
		fmt.Fprint(w, spec.ID)
	}))
	mux.HandleFunc("/migration/commit", auth("POST", func(w http.ResponseWriter, r *http.Request) {
		if !uploaded {
			http.Error(w, "no validated data", 409)
			return
		}
		if _, err := os.Stat(migrationRoot); !os.IsNotExist(err) {
			http.Error(w, "target panel path already exists", 409)
			return
		}
		if _, err := os.Stat("/etc/systemd/system/" + migrationService); !os.IsNotExist(err) {
			http.Error(w, "target panel service already exists", 409)
			return
		}
		committed = true
		fmt.Fprint(w, spec.ID)
		done <- true
	}))
	mux.HandleFunc("/migration/cancel", auth("POST", func(w http.ResponseWriter, r *http.Request) {
		committed = true
		fmt.Fprint(w, spec.ID)
		done <- false
	}))
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store")
		w.WriteHeader(503)
		fmt.Fprint(w, "<html lang='zh'><meta charset='utf-8'><title>面板迁移中</title><h2>Server Panel 正在迁移</h2><p>请稍后刷新，旧面板数据正在交接。</p></html>")
	})
	servers := make([]*http.Server, 0, len(spec.Ports))
	listenErr := make(chan error, len(spec.Ports))
	for _, port := range spec.Ports {
		server := &http.Server{Addr: ":" + port, Handler: mux, ReadHeaderTimeout: 10 * time.Second, IdleTimeout: 30 * time.Second, TLSConfig: &tls.Config{MinVersion: tls.VersionTLS12}}
		ln, err := net.Listen("tcp", server.Addr)
		if err != nil {
			for _, s := range servers {
				_ = s.Close()
			}
			return err
		}
		servers = append(servers, server)
		go func(s *http.Server, ln net.Listener) { listenErr <- s.ServeTLS(ln, cert, key) }(server, ln)
	}
	var activate bool
	select {
	case err := <-listenErr:
		return err
	case activate = <-done:
	case <-time.After(25 * time.Hour):
		activate = false
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	for _, server := range servers {
		if err := server.Shutdown(ctx); err != nil {
			cancel()
			return err
		}
	}
	cancel()
	if !activate {
		spec.setStatus(stage, "failed", "迁移已取消，未启动新 Master")
		return nil
	}
	if err := os.Rename(stage, migrationRoot); err != nil {
		return err
	}
	spec.setStatus(migrationRoot, "activating", "最终数据已接收，正在启动新 Master")
	if err := os.Remove(filepath.Join(migrationRoot, ".migration/spec.json")); err != nil {
		return err
	}
	if err := activateMigration(spec); err != nil {
		spec.setStatus(migrationRoot, "needs_attention", err.Error())
		return err
	}
	spec.setStatus(migrationRoot, "completed", "数据迁移完成；Agent 自动重连并更新面板地址")
	return nil
}

func activateMigration(spec migrationSpec) error {
	const service = "[Unit]\nDescription=Server Panel Master\nAfter=network-online.target\nWants=network-online.target\n\n[Service]\nWorkingDirectory=/opt/server-panel\nEnvironmentFile=/opt/server-panel/.env\nExecStart=/opt/server-panel/master\nRestart=always\nRestartSec=3\n\n[Install]\nWantedBy=multi-user.target\n"
	if err := os.WriteFile("/etc/systemd/system/"+migrationService, []byte(service), 0644); err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	if err := migrationCommand(ctx, "systemctl", "daemon-reload"); err != nil {
		return err
	}
	if err := migrationCommand(ctx, "systemctl", "enable", "--now", migrationService); err != nil {
		return err
	}
	client := &http.Client{Timeout: 3 * time.Second}
	for i := 0; i < 30; i++ {
		resp, err := client.Get("http://127.0.0.1:18081/readyz")
		if err == nil {
			resp.Body.Close()
			if resp.StatusCode == 200 {
				if spec.ACME {
					return activateMigrationACME(ctx)
				}
				return nil
			}
		}
		time.Sleep(time.Second)
	}
	return errors.New("新 Master 未通过本地健康检查")
}
