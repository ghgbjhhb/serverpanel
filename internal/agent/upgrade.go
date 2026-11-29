package agent

import (
	"context"
	"crypto/sha256"
	"debug/elf"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"
)

const upgradeService = "server-panel-agent.service"
const rollbackUnit = "server-panel-agent-rollback"
const upgradeWindow = 5 * time.Minute
const maxUpgradeBinary = 512 << 20

// allowUpgradeHTTPForTest 仅单测打开：httptest 回环 http 豁免，生产恒为 false。
var allowUpgradeHTTPForTest = false

// State and units are root-only. The previous executable, not the new one,
// implements the watchdog. Persistent calendar timers also survive a reboot.
type upgradeState struct {
	Schema       int       `json:"schema"`
	Target       string    `json:"target"`
	PreviousHash string    `json:"previous_sha256"`
	NewHash      string    `json:"sha256"`
	Deadline     time.Time `json:"deadline"`
	Status       string    `json:"status"`
}

type upgradeManager struct {
	exe, dir, units, arch string
	now                   func() time.Time
	run                   func(context.Context, string, ...string) ([]byte, error)
	client                *http.Client
	secure                func(string, bool) error
}

var upgradeMu sync.Mutex

func newUpgradeManager(watchdog bool) (*upgradeManager, error) {
	if runtime.GOOS != "linux" || os.Geteuid() != 0 {
		return nil, fmt.Errorf("reliable upgrades require Linux, root and systemd")
	}
	exe, err := os.Executable()
	if err != nil {
		return nil, err
	}
	exe, err = filepath.EvalSymlinks(exe)
	if err != nil {
		return nil, err
	}
	dir := filepath.Join(filepath.Dir(exe), ".agent-upgrade")
	if watchdog {
		if filepath.Base(exe) != "previous" || filepath.Base(filepath.Dir(exe)) != ".agent-upgrade" {
			return nil, fmt.Errorf("watchdog must run from retained old executable")
		}
		dir = filepath.Dir(exe)
	}
	m := &upgradeManager{exe: exe, dir: dir, units: "/etc/systemd/system", arch: runtime.GOARCH, now: time.Now, secure: secureUpgradePath,
		run: func(ctx context.Context, name string, args ...string) ([]byte, error) {
			return exec.CommandContext(ctx, name, args...).CombinedOutput()
		},
		client: &http.Client{Timeout: 6 * time.Minute, CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= 5 || req.URL.Scheme != via[0].URL.Scheme || req.URL.Host != via[0].URL.Host {
				return fmt.Errorf("upgrade redirect must remain on the same origin")
			}
			return nil
		}},
	}
	if err = m.secure(filepath.Dir(dir), true); err != nil {
		return nil, err
	}
	if err = os.Mkdir(dir, 0700); err != nil && !os.IsExist(err) {
		return nil, err
	}
	if err = m.secure(dir, true); err != nil {
		return nil, err
	}
	if st, e := os.Stat(dir); e != nil || st.Mode().Perm() != 0700 {
		return nil, fmt.Errorf("upgrade directory must have mode 0700")
	}
	return m, nil
}

// Reject symlinks, non-root ownership, and group/world writable ancestors.
func secureUpgradePath(path string, directory bool) error {
	for p := filepath.Clean(path); ; p = filepath.Dir(p) {
		st, err := os.Lstat(p)
		if err != nil {
			return err
		}
		if st.Mode()&os.ModeSymlink != 0 || st.Mode().Perm()&0022 != 0 {
			return fmt.Errorf("unsafe upgrade path %s", p)
		}
		if p == filepath.Clean(path) && ((directory && !st.IsDir()) || (!directory && !st.Mode().IsRegular())) {
			return fmt.Errorf("invalid upgrade path %s", p)
		}
		v := reflect.ValueOf(st.Sys())
		if v.Kind() == reflect.Ptr {
			v = v.Elem()
		}
		if v.Kind() != reflect.Struct {
			return fmt.Errorf("cannot verify upgrade path owner")
		}
		uid := v.FieldByName("Uid")
		if !uid.IsValid() || uid.Uint() != 0 {
			return fmt.Errorf("upgrade path must be root owned: %s", p)
		}
		if filepath.Dir(p) == p {
			break
		}
	}
	return nil
}

func (m *upgradeManager) command(args ...string) ([]byte, error) {
	timeout := 45 * time.Second
	for _, a := range args {
		if a == "daemon-reload" {
			timeout = 90 * time.Second
			break
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	b, err := m.run(ctx, "systemctl", args...)
	if err != nil {
		return b, fmt.Errorf("systemctl %s: %w (%s)", strings.Join(args, " "), err, strings.TrimSpace(string(b)))
	}
	return b, nil
}

// The disk lock serializes the old watchdog with the new Agent. Dead owners
// are reclaimed; a live/hung owner fails closed instead of permitting a race.
func (m *upgradeManager) locked(fn func() error) error {
	upgradeMu.Lock()
	defer upgradeMu.Unlock()
	lock := filepath.Join(m.dir, "lock")
	for attempt := 0; attempt < 2; attempt++ {
		err := os.Mkdir(lock, 0700)
		if err == nil {
			defer os.RemoveAll(lock)
			if err = os.WriteFile(filepath.Join(lock, "pid"), []byte(strconv.Itoa(os.Getpid())), 0600); err != nil {
				return err
			}
			return fn()
		}
		if !os.IsExist(err) {
			return err
		}
		b, e := os.ReadFile(filepath.Join(lock, "pid"))
		pid, _ := strconv.Atoi(string(b))
		stale := false
		if e == nil && pid > 0 {
			p, pe := os.FindProcess(pid)
			if pe == nil {
				pe = p.Signal(syscall.Signal(0))
				_ = p.Release()
			}
			stale = errors.Is(pe, os.ErrProcessDone) || errors.Is(pe, syscall.ESRCH)
		} else if st, se := os.Stat(lock); se == nil {
			stale = m.now().Sub(st.ModTime()) > time.Minute
		}
		if !stale {
			return fmt.Errorf("upgrade operation already in progress")
		}
		if err = os.RemoveAll(lock); err != nil {
			return err
		}
	}
	return fmt.Errorf("cannot acquire upgrade lock")
}

func syncUpgradeDir(dir string) error {
	if runtime.GOOS != "linux" {
		return nil
	} // Windows unit tests exercise the same transaction.
	f, e := os.Open(dir)
	if e != nil {
		return e
	}
	defer f.Close()
	return f.Sync()
}

func atomicUpgradeFile(path string, mode os.FileMode, write func(*os.File) error) error {
	f, err := os.CreateTemp(filepath.Dir(path), ".upgrade-*")
	if err != nil {
		return err
	}
	tmp := f.Name()
	defer os.Remove(tmp)
	if err = f.Chmod(mode); err == nil {
		err = write(f)
	}
	if err == nil {
		err = f.Sync()
	}
	closeErr := f.Close()
	if err == nil {
		err = closeErr
	}
	if err != nil {
		return err
	}
	if err = os.Rename(tmp, path); err != nil {
		return err
	}
	return syncUpgradeDir(filepath.Dir(path))
}

func (m *upgradeManager) save(s upgradeState) error {
	return atomicUpgradeFile(filepath.Join(m.dir, "state.json"), 0600, func(f *os.File) error { return json.NewEncoder(f).Encode(s) })
}
func (m *upgradeManager) load() (upgradeState, error) {
	var s upgradeState
	path := filepath.Join(m.dir, "state.json")
	if err := m.secure(path, false); err != nil {
		return s, err
	}
	b, err := os.ReadFile(path)
	if err != nil {
		return s, err
	}
	if err = json.Unmarshal(b, &s); err != nil {
		return s, err
	}
	if s.Schema != 1 || !filepath.IsAbs(s.Target) || filepath.Dir(s.Target) != filepath.Dir(m.dir) || s.Target == m.dir || !validUpgradeHash(s.NewHash) || !validUpgradeHash(s.PreviousHash) {
		return s, fmt.Errorf("invalid upgrade state")
	}
	return s, nil
}
func hashUpgradeFile(path string) (string, error) {
	f, e := os.Open(path)
	if e != nil {
		return "", e
	}
	defer f.Close()
	h := sha256.New()
	_, e = io.Copy(h, f)
	return hex.EncodeToString(h.Sum(nil)), e
}
func validUpgradeHash(s string) bool {
	b, e := hex.DecodeString(s)
	return e == nil && len(b) == sha256.Size
}
func copyUpgradeFile(src, dst string, mode os.FileMode) error {
	return atomicUpgradeFile(dst, mode, func(f *os.File) error {
		in, e := os.Open(src)
		if e != nil {
			return e
		}
		defer in.Close()
		_, e = io.Copy(f, in)
		return e
	})
}

func validateUpgradeELF(path, arch string) error {
	f, err := elf.Open(path)
	if err != nil {
		return fmt.Errorf("invalid ELF: %w", err)
	}
	defer f.Close()
	machine := elf.EM_NONE
	switch arch {
	case "amd64":
		machine = elf.EM_X86_64
	case "arm64":
		machine = elf.EM_AARCH64
	default:
		return fmt.Errorf("unsupported upgrade architecture %s", arch)
	}
	if f.Class != elf.ELFCLASS64 || f.Data != elf.ELFDATA2LSB || f.Machine != machine || (f.Type != elf.ET_EXEC && f.Type != elf.ET_DYN) {
		return fmt.Errorf("ELF architecture/type mismatch")
	}
	executable := false
	for _, p := range f.Progs {
		if p.Type == elf.PT_LOAD && p.Flags&elf.PF_X != 0 && p.Memsz > 0 {
			executable = true
		}
	}
	if !executable || f.Entry == 0 {
		return fmt.Errorf("ELF has no executable entry")
	}
	return nil
}

func validUpgradeURL(raw string) bool {
	u, e := url.Parse(raw)
	// 升级包只允许 https：明文 http 仅靠 sha256 保完整，仍会被替换流量指纹/劫持，
	// 且 Master 侧 UpgradeTransportAllowed 已强制 https，这里对齐收紧。
	// 单测用 httptest 直调 m.apply，走回环豁免，不影响生产约束。
	if e != nil || u.Host == "" || u.User != nil || u.Fragment != "" {
		return false
	}
	if u.Scheme == "https" {
		return true
	}
	if u.Scheme == "http" && allowUpgradeHTTPForTest {
		if h, _, err := net.SplitHostPort(u.Host); err == nil {
			return net.ParseIP(h).IsLoopback()
		}
		return u.Host == "localhost" || strings.HasPrefix(u.Host, "127.") || u.Host == "[::1]"
	}
	return false
}

// UpgradeTransportAllowed rejects unauthenticated plaintext command channels.
// SHA256 protects integrity but is not a substitute for Master authentication.
func UpgradeTransportAllowed(master string) bool {
	u, e := url.Parse(master)
	return e == nil && u.Scheme == "https" && u.Host != "" && u.User == nil
}

// ApplyUpgrade retains the old call shape, but legacy requests without a hash
// fail closed. The Master must send sha256 with its authenticated command.
// 注意：当前为同通道 SHA256 完整性（防传输损坏/误发），不等同于离线签名；
// Master 被控即等价全控，后续应加 ed25519 离线签名做纵深防御。
func ApplyUpgrade(binURL string, sha256sum ...string) error {
	if len(sha256sum) != 1 || !validUpgradeHash(sha256sum[0]) {
		return fmt.Errorf("upgrade requires expected sha256; update Master")
	}
	m, e := newUpgradeManager(false)
	if e != nil {
		return e
	}
	return m.locked(func() error { return m.apply(binURL, strings.ToLower(sha256sum[0])) })
}

func (m *upgradeManager) apply(binURL, expected string) error {
	if !validUpgradeURL(binURL) || !validUpgradeHash(expected) {
		return fmt.Errorf("valid URL and sha256 required")
	}
	if err := m.secure(m.exe, false); err != nil {
		return err
	}
	if err := m.secure(m.units, true); err != nil {
		return err
	}
	if s, e := m.load(); e == nil {
		if s.Status != "healthy" && s.Status != "rolled_back" {
			return fmt.Errorf("previous upgrade not resolved")
		}
	} else if !os.IsNotExist(e) {
		return e
	}
	active, e := m.command("is-active", upgradeService)
	if e != nil || strings.TrimSpace(string(active)) != "active" {
		return fmt.Errorf("Agent systemd service must be active")
	}
	// Do not upgrade a manual invocation or a differently installed service.
	pid, e := m.command("show", upgradeService, "--property=MainPID", "--value")
	if e != nil {
		return e
	}
	if strings.TrimSpace(string(pid)) != strconv.Itoa(os.Getpid()) {
		return fmt.Errorf("upgrade must run in the managed Agent service")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 6*time.Minute)
	defer cancel()
	req, e := http.NewRequestWithContext(ctx, http.MethodGet, binURL, nil)
	if e != nil {
		return e
	}
	resp, e := m.client.Do(req)
	if e != nil {
		return e
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("download HTTP %d", resp.StatusCode)
	}
	candidate := filepath.Join(m.dir, "candidate")
	defer os.Remove(candidate)
	e = atomicUpgradeFile(candidate, 0700, func(f *os.File) error {
		n, e := io.Copy(f, io.LimitReader(resp.Body, maxUpgradeBinary+1))
		if e != nil {
			return e
		}
		if n == 0 || n > maxUpgradeBinary {
			return fmt.Errorf("bad binary size")
		}
		return nil
	})
	if e != nil {
		return e
	}
	got, e := hashUpgradeFile(candidate)
	if e != nil {
		return e
	}
	if got != strings.ToLower(expected) {
		return fmt.Errorf("upgrade sha256 mismatch")
	}
	if e = validateUpgradeELF(candidate, m.arch); e != nil {
		return e
	}
	oldHash, e := hashUpgradeFile(m.exe)
	if e != nil {
		return e
	}
	if oldHash == got {
		// 目标二进制与当前正在运行的二进制一致：属于幂等就绪状态，返回成功（无报错），避免误报告警
		return nil
	}
	if e = copyUpgradeFile(m.exe, filepath.Join(m.dir, "previous"), 0700); e != nil {
		return e
	}
	s := upgradeState{Schema: 1, Target: m.exe, PreviousHash: oldHash, NewHash: got, Deadline: m.now().UTC().Add(upgradeWindow), Status: "pending"}
	if e = m.save(s); e != nil {
		return e
	}
	// Install + verify the external recovery path BEFORE touching the live binary.
	if e = m.arm(s); e != nil {
		s.Status = "rolled_back"
		_ = m.save(s)
		return e
	}
	if !m.now().Before(s.Deadline.Add(-time.Minute)) {
		return fmt.Errorf("insufficient rollback window")
	}
	if e = os.Rename(candidate, m.exe); e != nil {
		return e
	}
	return syncUpgradeDir(filepath.Dir(m.exe))
}

func systemdUpgradeQuote(s string) (string, error) {
	if strings.ContainsAny(s, "\n\r\x00") {
		return "", fmt.Errorf("unsafe systemd path")
	}
	s = strings.ReplaceAll(s, "%", "%%")
	s = strings.ReplaceAll(s, "\\", "\\\\")
	s = strings.ReplaceAll(s, "\"", "\\\"")
	return "\"" + s + "\"", nil
}
func (m *upgradeManager) arm(s upgradeState) error {
	previous, e := systemdUpgradeQuote(filepath.Join(m.dir, "previous"))
	if e != nil {
		return e
	}
	service := "[Unit]\nDescription=Agent upgrade rollback\n[Service]\nType=oneshot\nUser=root\nUMask=0077\nExecStart=" + previous + " --upgrade-watchdog\nRestart=on-failure\nRestartSec=10s\n"
	timer := "[Unit]\nDescription=Agent upgrade health deadline\n[Timer]\nOnCalendar=" + s.Deadline.UTC().Format("2006-01-02 15:04:05") + " UTC\nPersistent=true\nAccuracySec=1s\nUnit=" + rollbackUnit + ".service\n[Install]\nWantedBy=timers.target\n"
	for ext, body := range map[string]string{".service": service, ".timer": timer} {
		if e = atomicUpgradeFile(filepath.Join(m.units, rollbackUnit+ext), 0600, func(f *os.File) error { _, e := io.WriteString(f, body); return e }); e != nil {
			return e
		}
	}
	// daemon-reload 支持重试 1 次（应对慢 IO 或偶发锁竞争）
	var reloadErr error
	for retry := 0; retry < 2; retry++ {
		_, reloadErr = m.command("daemon-reload")
		if reloadErr == nil {
			break
		}
		time.Sleep(2 * time.Second)
	}
	if reloadErr != nil {
		return reloadErr
	}
	if _, e = m.command("enable", rollbackUnit+".timer"); e != nil {
		return e
	}
	if _, e = m.command("restart", rollbackUnit+".timer"); e != nil {
		return e
	}
	active, e := m.command("is-active", rollbackUnit+".timer")
	if e != nil {
		return e
	}
	if strings.TrimSpace(string(active)) != "active" {
		return fmt.Errorf("rollback timer failed startup handshake")
	}
	return nil
}

// MarkUpgradeHealthy is called only after a successful heartbeat and a pong
// on a connection that has remained up for >=30s. It hashes the running image,
// not the pathname (which may already have been replaced by another process).
func MarkUpgradeHealthy() error {
	m, e := newUpgradeManager(false)
	if e != nil {
		return e
	}
	return m.locked(func() error { return m.healthy("/proc/self/exe") })
}
func (m *upgradeManager) healthy(running string) error {
	s, e := m.load()
	if os.IsNotExist(e) {
		return nil
	}
	if e != nil {
		return e
	}
	if s.Status != "pending" {
		return nil
	}
	if !m.now().Before(s.Deadline.Add(-5 * time.Second)) {
		return fmt.Errorf("upgrade health deadline expired")
	}
	got, e := hashUpgradeFile(running)
	if e != nil {
		return e
	}
	if got != s.NewHash {
		return nil
	}
	s.Status = "healthy"
	return m.save(s) // Leave timer enabled: the old watchdog safely observes this durable ack.
}

// ApplyRollback restores only the retained, hash-checked binary. No URL, path,
// service name or shell command is accepted from the API. Requires an
// authenticated Master command (the caller enforces TLS and API authorization).
func ApplyRollback() error {
	m, e := newUpgradeManager(false)
	if e != nil {
		return e
	}
	return m.locked(func() error { return m.rollback(true) })
}
func RunUpgradeWatchdog() error {
	m, e := newUpgradeManager(true)
	if e != nil {
		return e
	}
	return m.locked(func() error { return m.rollback(false) })
}
func (m *upgradeManager) rollback(force bool) error {
	s, e := m.load()
	if e != nil {
		return e
	}
	if !force && s.Status == "healthy" {
		return nil
	}
	if s.Status == "rolled_back" {
		return nil
	}
	if s.Status != "pending" && s.Status != "healthy" && s.Status != "restoring" {
		return fmt.Errorf("invalid rollback status")
	}
	if !force && s.Status == "pending" && m.now().Before(s.Deadline) {
		return fmt.Errorf("rollback deadline not reached")
	}
	previous := filepath.Join(m.dir, "previous")
	if e = m.secure(previous, false); e != nil {
		return e
	}
	got, e := hashUpgradeFile(previous)
	if e != nil {
		return e
	}
	if got != s.PreviousHash {
		return fmt.Errorf("retained binary sha256 mismatch")
	}
	if e = m.secure(filepath.Dir(s.Target), true); e != nil {
		return e
	}
	s.Status = "restoring"
	if e = m.save(s); e != nil {
		return e
	}
	// Copy to a same-directory temp then rename; never consume the old backup.
	if e = copyUpgradeFile(previous, s.Target, 0700); e != nil {
		return e
	}
	if _, e = m.command("reset-failed", upgradeService); e != nil {
		return e
	}
	// --no-block avoids deadlocking with systemd while this helper owns the lock.
	if _, e = m.command("restart", "--no-block", upgradeService); e != nil {
		return e
	}
	s.Status = "rolled_back"
	return m.save(s)
}

// rollbackReported 记录本进程已上报过的回滚（按升级 NewHash 去重），
// 避免同一进程内多次 reconnect 重复刷 apply_result。
var rollbackReported atomic.Value // stores string

// ReportUpgradeStatus 在 Agent 每次成功注册/连上 Master 后调用一次（仅 Linux）。
// 若上一次升级被 watchdog 回滚且尚未上报，则补发一条 apply_result：
// "upgrade" / fail / "upgrade rolled back by watchdog"，消除面板长期停留在
// "upgrade ok" 的假象。上报标记按 NewHash 持久化到 .agent-upgrade/rollback_reported，
// 重启后也不会重复上报；新的升级产生新 hash 时可再次上报。
func ReportUpgradeStatus(w *wsConn, serverID string) {
	if runtime.GOOS != "linux" || w == nil {
		return
	}
	exe, err := os.Executable()
	if err != nil {
		return
	}
	if resolved, e := filepath.EvalSymlinks(exe); e == nil {
		exe = resolved
	}
	dir := filepath.Join(filepath.Dir(exe), ".agent-upgrade")
	statePath := filepath.Join(dir, "state.json")
	markPath := filepath.Join(dir, "rollback_reported")

	b, err := os.ReadFile(statePath)
	if err != nil {
		return
	}
	var s upgradeState
	if json.Unmarshal(b, &s) != nil || s.Schema != 1 || s.Status != "rolled_back" || !validUpgradeHash(s.NewHash) {
		return
	}

	// 进程内去重：本 hash 已上报过则直接返回。
	if seen, ok := rollbackReported.Load().(string); ok && seen == s.NewHash {
		return
	}
	// 磁盘去重：上次进程已上报过则同步进程内标记并返回。
	if seen, e := os.ReadFile(markPath); e == nil && strings.TrimSpace(string(seen)) == s.NewHash {
		rollbackReported.Store(s.NewHash)
		return
	}

	// 先落标记再发上报，避免写入成功但上报失败导致的重复刷屏；
	// 标记写失败（如只读目录）时仍以进程内标记兜底。
	rollbackReported.Store(s.NewHash)
	_ = atomicUpgradeFile(markPath, 0600, func(f *os.File) error {
		_, e := io.WriteString(f, s.NewHash+"\n")
		return e
	})
	replyApply(w, serverID, "upgrade", errors.New("upgrade rolled back by watchdog"))
}
