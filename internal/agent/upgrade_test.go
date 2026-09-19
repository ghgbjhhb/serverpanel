package agent

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"time"
)

// Tiny ELF fixture with a loadable executable segment; never executed.
func init() {
	// 单测经 httptest 回环直调 m.apply：打开回环 http 豁免，生产代码恒为 false。
	allowUpgradeHTTPForTest = true
}
func upgradeELFFixture(machine uint16) []byte {
	b := make([]byte, 128)
	copy(b, []byte{0x7f, 'E', 'L', 'F', 2, 1, 1})
	binary.LittleEndian.PutUint16(b[16:], 2)
	binary.LittleEndian.PutUint16(b[18:], machine)
	binary.LittleEndian.PutUint32(b[20:], 1)
	binary.LittleEndian.PutUint64(b[24:], 0x400078)
	binary.LittleEndian.PutUint64(b[32:], 64)
	binary.LittleEndian.PutUint16(b[52:], 64)
	binary.LittleEndian.PutUint16(b[54:], 56)
	binary.LittleEndian.PutUint16(b[56:], 1)
	binary.LittleEndian.PutUint32(b[64:], 1)
	binary.LittleEndian.PutUint32(b[68:], 5)
	binary.LittleEndian.PutUint64(b[80:], 0x400000)
	binary.LittleEndian.PutUint64(b[96:], 128)
	binary.LittleEndian.PutUint64(b[104:], 128)
	binary.LittleEndian.PutUint64(b[112:], 4096)
	return b
}
func upgradeDigest(b []byte) string { h := sha256.Sum256(b); return hex.EncodeToString(h[:]) }
func upgradeTestManager(t *testing.T) (*upgradeManager, *[]string) {
	t.Helper()
	root := t.TempDir()
	dir := filepath.Join(root, ".agent-upgrade")
	units := filepath.Join(root, "units")
	for _, p := range []string{dir, units} {
		if e := os.Mkdir(p, 0700); e != nil {
			t.Fatal(e)
		}
	}
	exe := filepath.Join(root, "agent")
	if e := os.WriteFile(exe, []byte("known working previous Agent"), 0700); e != nil {
		t.Fatal(e)
	}
	now := time.Date(2026, 9, 17, 1, 2, 3, 0, time.UTC)
	calls := []string{}
	m := &upgradeManager{exe: exe, dir: dir, units: units, arch: "amd64", now: func() time.Time { return now }, client: http.DefaultClient,
		secure: func(p string, d bool) error { _, e := os.Lstat(p); return e },
		run: func(ctx context.Context, name string, args ...string) ([]byte, error) {
			if name != "systemctl" {
				t.Fatalf("unexpected command %q", name)
			}
			calls = append(calls, strings.Join(args, " "))
			if args[0] == "show" {
				return []byte(strconv.Itoa(os.Getpid())), nil
			}
			if args[0] == "is-active" {
				return []byte("active\n"), nil
			}
			return nil, nil
		}}
	return m, &calls
}
func upgradeServe(t *testing.T, b []byte, status int) string {
	t.Helper()
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(status); _, _ = w.Write(b) }))
	t.Cleanup(s.Close)
	return s.URL + "/agent"
}
func upgradeRead(t *testing.T, path string) []byte {
	t.Helper()
	b, e := os.ReadFile(path)
	if e != nil {
		t.Fatal(e)
	}
	return b
}
func upgradeAssertMode(t *testing.T, path string, mode os.FileMode) {
	t.Helper()
	if runtime.GOOS == "windows" {
		return
	}
	st, e := os.Stat(path)
	if e != nil {
		t.Fatal(e)
	}
	if st.Mode().Perm() != mode {
		t.Fatalf("%s mode %o != %o", path, st.Mode().Perm(), mode)
	}
}

func TestUpgradeValidation(t *testing.T) {
	for _, tc := range []struct {
		name string
		data []byte
		arch string
		ok   bool
	}{
		{"amd64", upgradeELFFixture(62), "amd64", true},
		{"arm64", upgradeELFFixture(183), "arm64", true},
		{"wrong arch", upgradeELFFixture(183), "amd64", false},
		{"unknown arch", upgradeELFFixture(62), "386", false},
		{"script", []byte("#!/bin/sh\nexit 0"), "amd64", false},
		{"truncated", []byte("\x7fELF"), "amd64", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := filepath.Join(t.TempDir(), "candidate")
			if e := os.WriteFile(p, tc.data, 0600); e != nil {
				t.Fatal(e)
			}
			e := validateUpgradeELF(p, tc.arch)
			if (e == nil) != tc.ok {
				t.Fatalf("validation = %v", e)
			}
		})
	}
	if e := ApplyUpgrade("https://example.invalid/agent"); e == nil {
		t.Fatal("legacy command without hash accepted")
	}
	for _, u := range []string{"file:///tmp/agent", "http://", "https://user:pass@host/agent", "https://host/#x"} {
		if validUpgradeURL(u) {
			t.Fatalf("accepted %s", u)
		}
	}
	// 生产约束：非回环明文 http 必须拒绝（回环仅单测豁免）。
	for _, u := range []string{"http://example.com/agent", "http://192.168.1.1/agent"} {
		if validUpgradeURL(u) {
			t.Fatalf("plaintext accepted %s", u)
		}
	}
	for _, u := range []string{"http://host", "ws://host", "https://u:p@host"} {
		if UpgradeTransportAllowed(u) {
			t.Fatalf("unsafe command channel %s", u)
		}
	}
	if !UpgradeTransportAllowed("https://panel.example") {
		t.Fatal("TLS rejected")
	}
}

func TestUpgradeFailureKeepsLiveBinary(t *testing.T) {
	for _, kind := range []string{"http", "hash", "elf", "arch", "empty", "timer-reload", "timer-enable", "timer-restart", "timer-inactive", "not-main-pid"} {
		t.Run(kind, func(t *testing.T) {
			m, calls := upgradeTestManager(t)
			old := upgradeRead(t, m.exe)
			data := upgradeELFFixture(62)
			status := 200
			switch kind {
			case "http":
				status = 500
			case "elf":
				data = []byte("not ELF")
			case "arch":
				data = upgradeELFFixture(183)
			case "empty":
				data = nil
			}
			hash := upgradeDigest(data)
			if kind == "hash" {
				hash = strings.Repeat("0", 64)
			}
			originalRun := m.run
			m.run = func(ctx context.Context, name string, args ...string) ([]byte, error) {
				if kind == "not-main-pid" && args[0] == "show" {
					return []byte("0"), nil
				}
				if (kind == "timer-reload" && args[0] == "daemon-reload") || (kind == "timer-enable" && args[0] == "enable") || (kind == "timer-restart" && args[0] == "restart") {
					return nil, errors.New("injected failure")
				}
				if kind == "timer-inactive" && args[0] == "is-active" && args[1] == rollbackUnit+".timer" {
					return []byte("inactive"), nil
				}
				return originalRun(ctx, name, args...)
			}
			if e := m.locked(func() error { return m.apply(upgradeServe(t, data, status), hash) }); e == nil {
				t.Fatal("expected failure")
			}
			if !bytes.Equal(old, upgradeRead(t, m.exe)) {
				t.Fatal("live binary changed on failure")
			}
			if _, e := os.Stat(filepath.Join(m.dir, "candidate")); !os.IsNotExist(e) {
				t.Fatalf("candidate not cleaned: %v", e)
			}
			if strings.Contains(strings.Join(*calls, "\n"), "restart --no-block") {
				t.Fatal("service restarted on download failure")
			}
		})
	}
}

func TestUpgradeTimerBeforeReplacementAndRecovery(t *testing.T) {
	m, calls := upgradeTestManager(t)
	old := upgradeRead(t, m.exe)
	data := upgradeELFFixture(62)
	run := m.run
	m.run = func(ctx context.Context, name string, args ...string) ([]byte, error) {
		if !bytes.Equal(old, upgradeRead(t, m.exe)) {
			t.Fatal("binary replaced before external timer handshake")
		}
		return run(ctx, name, args...)
	}
	if e := m.locked(func() error { return m.apply(upgradeServe(t, data, 200), upgradeDigest(data)) }); e != nil {
		t.Fatal(e)
	}
	m.run = run
	if !bytes.Equal(data, upgradeRead(t, m.exe)) {
		t.Fatal("new binary missing")
	}
	if !bytes.Equal(old, upgradeRead(t, filepath.Join(m.dir, "previous"))) {
		t.Fatal("backup changed")
	}
	s, e := m.load()
	if e != nil {
		t.Fatal(e)
	}
	if s.Status != "pending" {
		t.Fatal(s.Status)
	}
	for _, p := range []string{filepath.Join(m.dir, "state.json"), filepath.Join(m.units, rollbackUnit+".service"), filepath.Join(m.units, rollbackUnit+".timer")} {
		upgradeAssertMode(t, p, 0600)
	}
	upgradeAssertMode(t, m.dir, 0700)
	upgradeAssertMode(t, filepath.Join(m.dir, "previous"), 0700)
	service := string(upgradeRead(t, filepath.Join(m.units, rollbackUnit+".service")))
	timer := string(upgradeRead(t, filepath.Join(m.units, rollbackUnit+".timer")))
	if !strings.Contains(service, "previous\" --upgrade-watchdog") || strings.Contains(service, "/bin/sh") || !strings.Contains(timer, "Persistent=true") || !strings.Contains(timer, "OnCalendar=") {
		t.Fatalf("unsafe units: %s %s", service, timer)
	}
	if e = m.rollback(false); e == nil {
		t.Fatal("early automatic rollback accepted")
	}
	// Simulate total failure to start: no new process calls any upgrade code.
	m.now = func() time.Time { return s.Deadline.Add(time.Second) }
	if e = m.locked(func() error { return m.rollback(false) }); e != nil {
		t.Fatal(e)
	}
	if !bytes.Equal(old, upgradeRead(t, m.exe)) {
		t.Fatal("old binary not restored")
	}
	if !bytes.Equal(old, upgradeRead(t, filepath.Join(m.dir, "previous"))) {
		t.Fatal("rollback consumed backup")
	}
	s, e = m.load()
	if e != nil || s.Status != "rolled_back" {
		t.Fatalf("state %v %v", s, e)
	}
	all := strings.Join(*calls, "\n")
	if !strings.Contains(all, "reset-failed "+upgradeService) || !strings.Contains(all, "restart --no-block "+upgradeService) {
		t.Fatalf("recovery restart missing: %s", all)
	}
	count := len(*calls)
	if e = m.rollback(false); e != nil {
		t.Fatal(e)
	}
	if len(*calls) != count {
		t.Fatal("completed rollback is not idempotent")
	}
}

func TestUpgradeHealthAndManualRollback(t *testing.T) {
	m, _ := upgradeTestManager(t)
	old := upgradeRead(t, m.exe)
	data := upgradeELFFixture(62)
	if e := m.apply(upgradeServe(t, data, 200), upgradeDigest(data)); e != nil {
		t.Fatal(e)
	}
	if e := m.healthy(filepath.Join(m.dir, "previous")); e != nil {
		t.Fatal(e)
	}
	s, _ := m.load()
	if s.Status != "pending" {
		t.Fatal("old process marked new binary healthy")
	}
	if e := m.healthy(m.exe); e != nil {
		t.Fatal(e)
	}
	s, _ = m.load()
	if s.Status != "healthy" {
		t.Fatal("missing durable health ack")
	}
	m.now = func() time.Time { return s.Deadline.Add(time.Hour) }
	if e := m.rollback(false); e != nil {
		t.Fatal(e)
	}
	if !bytes.Equal(data, upgradeRead(t, m.exe)) {
		t.Fatal("healthy upgrade automatically rolled back")
	}
	if e := m.rollback(true); e != nil {
		t.Fatal(e)
	}
	if !bytes.Equal(old, upgradeRead(t, m.exe)) {
		t.Fatal("manual rollback failed")
	}
}

func TestUpgradeHealthAfterDeadlineRejected(t *testing.T) {
	m, _ := upgradeTestManager(t)
	data := upgradeELFFixture(62)
	if e := m.apply(upgradeServe(t, data, 200), upgradeDigest(data)); e != nil {
		t.Fatal(e)
	}
	s, _ := m.load()
	m.now = func() time.Time { return s.Deadline }
	if e := m.healthy(m.exe); e == nil {
		t.Fatal("late health ack accepted")
	}
}

func TestUpgradeRestartFailureRetriesAndBackupTamperFails(t *testing.T) {
	m, _ := upgradeTestManager(t)
	data := upgradeELFFixture(62)
	if e := m.apply(upgradeServe(t, data, 200), upgradeDigest(data)); e != nil {
		t.Fatal(e)
	}
	run := m.run
	m.run = func(context.Context, string, ...string) ([]byte, error) {
		return nil, errors.New("systemd temporarily unavailable")
	}
	if e := m.rollback(true); e == nil {
		t.Fatal("restart error hidden")
	}
	s, _ := m.load()
	if s.Status != "restoring" {
		t.Fatal("recovery retry state lost")
	}
	m.run = run
	if e := m.rollback(false); e != nil {
		t.Fatal(e)
	}
	s.Status = "pending"
	if e := m.save(s); e != nil {
		t.Fatal(e)
	}
	if e := os.WriteFile(filepath.Join(m.dir, "previous"), []byte("tampered"), 0700); e != nil {
		t.Fatal(e)
	}
	before := upgradeRead(t, m.exe)
	if e := m.rollback(true); e == nil {
		t.Fatal("corrupted backup accepted")
	}
	if !bytes.Equal(before, upgradeRead(t, m.exe)) {
		t.Fatal("target changed on backup hash failure")
	}
}

func TestUpgradeRejectsConcurrentAndInvalidState(t *testing.T) {
	m, _ := upgradeTestManager(t)
	lock := filepath.Join(m.dir, "lock")
	if e := os.Mkdir(lock, 0700); e != nil {
		t.Fatal(e)
	}
	if e := os.WriteFile(filepath.Join(lock, "pid"), []byte(strconv.Itoa(os.Getpid())), 0600); e != nil {
		t.Fatal(e)
	}
	if e := m.locked(func() error { t.Fatal("entered locked operation"); return nil }); e == nil {
		t.Fatal("concurrent operation accepted")
	}
	if e := os.RemoveAll(lock); e != nil {
		t.Fatal(e)
	}
	if e := m.locked(func() error { return nil }); e != nil {
		t.Fatal(e)
	}
	for _, target := range []string{"relative", filepath.Join(filepath.Dir(m.exe), "outside", "agent")} {
		s := upgradeState{Schema: 1, Target: target, NewHash: strings.Repeat("a", 64), PreviousHash: strings.Repeat("b", 64)}
		if e := m.save(s); e != nil {
			t.Fatal(e)
		}
		if _, e := m.load(); e == nil {
			t.Fatal("invalid state target accepted")
		}
	}
}

func TestUpgradeSystemdQuoting(t *testing.T) {
	q, e := systemdUpgradeQuote("/opt/space here/100%/agent")
	if e != nil || q != "\"/opt/space here/100%%/agent\"" {
		t.Fatalf("quote %q %v", q, e)
	}
	if _, e = systemdUpgradeQuote("/opt/agent\nExecStart=bad"); e == nil {
		t.Fatal("unit injection accepted")
	}
}

func TestUpgradeSecurePaths(t *testing.T) {
	if runtime.GOOS != "linux" || os.Geteuid() != 0 {
		t.Skip("root ownership/mode enforcement is Linux only")
	}
	root := t.TempDir()
	// /tmp itself is writable, so even a private child must be rejected.
	if e := secureUpgradePath(root, true); e == nil {
		t.Fatal("world-writable ancestor accepted")
	}
	if e := secureUpgradePath("/proc/self/exe", false); e == nil {
		t.Fatal("symlink accepted")
	}
}

func TestUpgradePendingRejectsSecondUpgrade(t *testing.T) {
	m, _ := upgradeTestManager(t)
	data := upgradeELFFixture(62)
	u := upgradeServe(t, data, 200)
	if e := m.apply(u, upgradeDigest(data)); e != nil {
		t.Fatal(e)
	}
	old := upgradeRead(t, filepath.Join(m.dir, "previous"))
	if e := m.apply(u, upgradeDigest(data)); e == nil {
		t.Fatal("pending upgrade overwritten")
	}
	if !bytes.Equal(old, upgradeRead(t, filepath.Join(m.dir, "previous"))) {
		t.Fatal("pending backup overwritten")
	}
}

func ExampleUpgradeTransportAllowed() {
	fmt.Println(UpgradeTransportAllowed("http://panel.example"))
	fmt.Println(UpgradeTransportAllowed("https://panel.example"))
	// Output:
	// false
	// true
}
