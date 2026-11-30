package master

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/example/server-panel/internal/proto"
	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
)

const (
	mcpTransferChunk       = 5 << 20   // 5MB native chunk (base64 ~6.7MB < 8MB WS limit)
	mcpTransferLegacyChunk = 512 << 10 // 512KB fallback for legacy 0.8.1 agents
	mcpTransferWorkers     = 4         // 4 concurrent chunk workers
	mcpTransferLimit       = 1 << 30   // 1GB max file size
)

// transferStateDirFor 计算断点记录的持久化目录：优先 Master 数据目录
// （Windows 上没有 /tmp），未配置数据目录时回退到系统临时目录。
func transferStateDirFor(dataDir string) string {
	if dir := strings.TrimSpace(dataDir); dir != "" {
		return filepath.Join(dir, "mcp-transfers")
	}
	return filepath.Join(os.TempDir(), "panel-mcp-transfers")
}

func (a *App) transferStateDir() string {
	if a == nil {
		return transferStateDirFor("")
	}
	return transferStateDirFor(a.Cfg.DataDir)
}

type mcpTransferState struct {
	mu         sync.Mutex
	dir        string // 持久化目录，由 mcpTransfer 按 Master 配置注入
	state      string
	bytes      int64
	total      int64
	startedAt  time.Time
	finishedAt time.Time
	lastSave   time.Time
	result     gin.H
}

// finishMCPTransfer 落终态并记录 finishedAt，供 janitor 15 分钟后回收内存条目。
func finishMCPTransfer(state *mcpTransferState, res gin.H) {
	state.mu.Lock()
	state.result = res
	state.state = "completed"
	if res["ok"] != true {
		state.state = "failed"
	}
	state.finishedAt = time.Now()
	state.mu.Unlock()
}

type mcpTransferDiskRecord struct {
	JobID      string `json:"job_id"`
	TransferID string `json:"transfer_id"`
	State      string `json:"state"`
	Bytes      int64  `json:"bytes"`
	Total      int64  `json:"total"`
	Percent    int    `json:"percent"`
	SpeedBps   int64  `json:"speed_bps"`
	UpdatedAt  int64  `json:"updated_at"`
	Result     gin.H  `json:"result,omitempty"`
}

func (s *mcpTransferState) snapshot(id string) gin.H {
	s.mu.Lock()
	defer s.mu.Unlock()
	pct := 0
	if s.total > 0 {
		pct = int((s.bytes * 100) / s.total)
		if pct > 100 {
			pct = 100
		}
	} else if s.state == "completed" {
		pct = 100
	}
	var speedBps int64
	if !s.startedAt.IsZero() && s.bytes > 0 {
		if elapsed := time.Since(s.startedAt).Seconds(); elapsed > 0.05 {
			speedBps = int64(float64(s.bytes) / elapsed)
		}
	}
	return gin.H{
		"job_id":      "transfer." + id,
		"transfer_id": id,
		"state":       s.state,
		"bytes":       s.bytes,
		"total":       s.total,
		"percent":     pct,
		"speed_bps":   speedBps,
		"result":      s.result,
	}
}

// stateDir 返回该次传输的断点目录：由 mcpTransfer 按 App 配置注入；
// 零值（例如测试中直接构造的状态）回退到系统临时目录。
func (s *mcpTransferState) stateDir() string {
	s.mu.Lock()
	dir := s.dir
	s.mu.Unlock()
	if dir == "" {
		return transferStateDirFor("")
	}
	return dir
}

func (s *mcpTransferState) persist(id string, force bool) {
	s.mu.Lock()
	now := time.Now()
	if !force && !s.lastSave.IsZero() && now.Sub(s.lastSave) < 500*time.Millisecond {
		s.mu.Unlock()
		return
	}
	s.lastSave = now
	s.mu.Unlock()

	snap := s.snapshot(id)
	rec := mcpTransferDiskRecord{
		JobID:      "transfer." + id,
		TransferID: id,
		State:      snap["state"].(string),
		Bytes:      snap["bytes"].(int64),
		Total:      snap["total"].(int64),
		Percent:    snap["percent"].(int),
		SpeedBps:   snap["speed_bps"].(int64),
		UpdatedAt:  now.Unix(),
	}
	if res, ok := snap["result"].(gin.H); ok {
		rec.Result = res
	}
	raw, err := json.Marshal(rec)
	if err != nil {
		return
	}
	dir := s.stateDir()
	_ = os.MkdirAll(dir, 0700)
	dst := filepath.Join(dir, id+".json")
	tmp := dst + ".tmp"
	if os.WriteFile(tmp, raw, 0600) == nil {
		_ = os.Rename(tmp, dst)
	}
}

func (a *App) mcpTransferStatus(id string) gin.H {
	a.mcpTransferMu.Lock()
	state := a.mcpTransfers[id]
	a.mcpTransferMu.Unlock()
	if state != nil {
		return state.snapshot(id)
	}
	dir := a.transferStateDir()
	if parsed, err := uuid.Parse(id); err == nil {
		raw, err := os.ReadFile(filepath.Join(dir, parsed.String()+".json"))
		if err == nil {
			var rec mcpTransferDiskRecord
			if json.Unmarshal(raw, &rec) == nil {
				if rec.State == "running" {
					rec.State = "interrupted"
					rec.Result = gin.H{"ok": false, "error": "master restarted during transfer; resubmit with the same transfer_id to resume"}
				}
				return gin.H{
					"job_id":      rec.JobID,
					"transfer_id": rec.TransferID,
					"state":       rec.State,
					"bytes":       rec.Bytes,
					"total":       rec.Total,
					"percent":     rec.Percent,
					"speed_bps":   rec.SpeedBps,
					"result":      rec.Result,
				}
			}
		}
	}
	return gin.H{"ok": false, "error": "transfer not found; resubmit with the same transfer_id to resume"}
}

// janitorMCPTransfers 回收已结束 15 分钟的内存状态与 7 天前的磁盘断点记录。
func (a *App) janitorMCPTransfers() {
	now := time.Now()
	a.mcpTransferMu.Lock()
	for id, st := range a.mcpTransfers {
		st.mu.Lock()
		done := !st.finishedAt.IsZero() && now.Sub(st.finishedAt) > 15*time.Minute
		st.mu.Unlock()
		if done {
			delete(a.mcpTransfers, id)
		}
	}
	a.mcpTransferMu.Unlock()
	dir := a.transferStateDir()
	if entries, err := os.ReadDir(dir); err == nil {
		for _, e := range entries {
			if info, ierr := e.Info(); ierr == nil && now.Sub(info.ModTime()) > 7*24*time.Hour {
				_ = os.Remove(filepath.Join(dir, e.Name()))
			}
		}
	}
}

func parseTransferMeta(raw string) (hash string, committed int64) {
	fields := strings.Fields(raw)
	if len(fields) >= 1 {
		hash = fields[0]
	}
	if len(fields) >= 2 {
		if v, err := strconv.ParseInt(fields[1], 10, 64); err == nil && v >= 0 {
			committed = v
		}
	}
	return hash, committed
}

func formatTransferMeta(hash string, committed int64) string {
	// Fixed width permits in-place native writes without leaving a stale suffix.
	return fmt.Sprintf("%s %019d", hash, committed)
}

const mcpTransferAutoAsyncBytes = 5 << 20 // auto-background transfers > 5MB or directories

func (a *App) mcpSourceNeedsAsync(srcRef, srcPath string) bool {
	t := strings.TrimSpace(srcRef)
	if strings.EqualFold(t, "master") || strings.EqualFold(t, "local") {
		if st, err := os.Stat(srcPath); err == nil {
			return st.IsDir() || st.Size() > mcpTransferAutoAsyncBytes
		}
		return false
	}
	sourceID, _, err := a.resolveMCPServer(srcRef)
	if err != nil {
		return false
	}
	if a.agentSupports(sourceID, "chunked_files") {
		if st, err := a.mcpFileOp(sourceID, proto.FileOpPayload{Op: "stat", Path: srcPath}); err == nil && st.Exists {
			return st.IsDir || st.Size > mcpTransferAutoAsyncBytes
		}
	}
	return false
}

func (a *App) mcpTransfer(ctx context.Context, srcRef, srcPath, dstRef, dstPath, mode, id string, state *mcpTransferState) gin.H {
	started := time.Now()
	state.mu.Lock()
	state.startedAt = started
	if state.dir == "" {
		state.dir = a.transferStateDir()
	}
	state.mu.Unlock()
	defer state.persist(id, true)

	fileMode := uint64(0644)
	if mode != "" {
		parsed, err := strconv.ParseUint(mode, 8, 32)
		if err != nil || parsed > 0777 {
			return gin.H{"ok": false, "error": "invalid destination mode"}
		}
		fileMode = parsed
	}
	isLocal := func(ref string) bool {
		t := strings.TrimSpace(ref)
		return strings.EqualFold(t, "master") || strings.EqualFold(t, "local")
	}
	sourceLocal, destLocal := isLocal(srcRef), isLocal(dstRef)
	if (sourceLocal && !filepath.IsAbs(srcPath)) || (destLocal && !filepath.IsAbs(dstPath)) {
		return gin.H{"ok": false, "error": "Master paths must be absolute on the Master filesystem"}
	}
	var sourceID, destID string
	var err error
	if !sourceLocal {
		sourceID, _, err = a.resolveMCPServer(srcRef)
		if err != nil {
			return gin.H{"ok": false, "error": err.Error()}
		}
	}
	if !destLocal {
		destID, _, err = a.resolveMCPServer(dstRef)
		if err != nil {
			return gin.H{"ok": false, "error": err.Error()}
		}
	}

	// Detect if srcPath is a directory; if so, pack -> chunk-transfer -> extract transparently.
	srcIsDir := false
	if sourceLocal {
		if st, serr := os.Stat(srcPath); serr == nil && st.IsDir() {
			srcIsDir = true
		}
	} else if a.agentSupports(sourceID, "chunked_files") {
		if st, serr := a.mcpFileOp(sourceID, proto.FileOpPayload{Op: "stat", Path: srcPath}); serr == nil && st.Exists && st.IsDir {
			srcIsDir = true
		}
	} else {
		chk := a.runMCPCommand(ctx, sourceID, "[ -d "+shellSingleQuote(srcPath)+" ] && echo DIR || true", 15)
		if strings.TrimSpace(chk.Output) == "DIR" {
			srcIsDir = true
		}
	}
	if srcIsDir {
		sourceWindows := !sourceLocal && a.mcpWindows(sourceID)
		destWindows := !destLocal && a.mcpWindows(destID)
		if (sourceWindows && !a.agentSupports(sourceID, "chunked_files")) || (destWindows && !a.agentSupports(destID, "chunked_files")) {
			return gin.H{"ok": false, "error": "Windows directory transfer requires native chunked file support"}
		}
		srcTar := fmt.Sprintf("/tmp/.mcp-dir-src-%s.tar.gz", id)
		if sourceLocal {
			srcTar = filepath.Join(os.TempDir(), fmt.Sprintf(".mcp-dir-src-%s.tar.gz", id))
		} else if sourceWindows {
			srcPath = path.Clean(strings.ReplaceAll(srcPath, "\\", "/"))
			if !mcpWindowsPath(srcPath) {
				return gin.H{"ok": false, "error": "Windows directory source must be below a drive root"}
			}
			srcTar = mcpParent(srcPath) + "/.mcp-dir-src-" + id + ".tar.gz"
		}
		dstTar := fmt.Sprintf("/tmp/.mcp-dir-dst-%s.tar.gz", id)
		if destLocal {
			dstTar = filepath.Join(os.TempDir(), fmt.Sprintf(".mcp-dir-dst-%s.tar.gz", id))
		} else if destWindows {
			dstPath = path.Clean(strings.ReplaceAll(dstPath, "\\", "/"))
			if !mcpWindowsPath(dstPath) {
				return gin.H{"ok": false, "error": "Windows directory destination must be below a drive root"}
			}
			dstTar = mcpParent(dstPath) + "/.mcp-dir-dst-" + id + ".tar.gz"
		}
		if sourceLocal {
			if perr := a.runLocalTar(ctx, 120, "-czf", srcTar, "-C", srcPath, "."); perr != nil {
				return gin.H{"ok": false, "error": "pack local directory failed: " + perr.Error()}
			}
			defer func() { _ = os.Remove(srcTar) }()
		} else {
			defer func() {
				_, _ = a.mcpFileOp(sourceID, proto.FileOpPayload{Op: "delete", Path: srcTar})
			}()
			packCmd := fmt.Sprintf("tar -czf %s -C %s .", shellSingleQuote(srcTar), shellSingleQuote(srcPath))
			if sourceWindows {
				packCmd = "tar.exe -czf " + psLiteral(srcTar) + " -C " + psLiteral(srcPath) + " .\nexit $LASTEXITCODE"
			}
			packRes := a.runMCPCommandForOS(ctx, sourceID, packCmd, 120, sourceWindows)
			if packRes.Exit != 0 {
				return gin.H{"ok": false, "error": "pack source directory failed: " + strings.TrimSpace(packRes.Err+" "+packRes.Output)}
			}
		}

		res := a.mcpTransfer(ctx, srcRef, srcTar, dstRef, dstTar, "0600", id, state)
		if res["ok"] != true {
			return res
		}

		if destLocal {
			if merr := os.MkdirAll(dstPath, 0755); merr != nil {
				_ = os.Remove(dstTar)
				return gin.H{"ok": false, "error": "create local directory failed: " + merr.Error()}
			}
			uerr := a.runLocalTar(ctx, 120, "-xzf", dstTar, "-C", dstPath)
			_ = os.Remove(dstTar)
			if uerr != nil {
				return gin.H{"ok": false, "error": "extract local directory failed: " + uerr.Error()}
			}
		} else {
			unpackCmd := fmt.Sprintf("mkdir -p %s && tar -xzf %s -C %s && rm -f -- %s",
				shellSingleQuote(dstPath), shellSingleQuote(dstTar), shellSingleQuote(dstPath), shellSingleQuote(dstTar))
			if destWindows {
				unpackCmd = "[IO.Directory]::CreateDirectory(" + psLiteral(dstPath) + ") | Out-Null\ntar.exe -xzf " + psLiteral(dstTar) + " -C " + psLiteral(dstPath) + "\nif ($LASTEXITCODE -ne 0) { exit $LASTEXITCODE }\nRemove-Item -LiteralPath " + psLiteral(dstTar) + " -Force\nexit 0"
			}
			unpackRes := a.runMCPCommandForOS(ctx, destID, unpackCmd, 120, destWindows)
			if unpackRes.Exit != 0 {
				return gin.H{"ok": false, "error": "extract destination directory failed: " + strings.TrimSpace(unpackRes.Err+" "+unpackRes.Output)}
			}
		}
		res["directory"] = true
		res["src"] = srcRef + ":" + srcPath
		res["dst"] = dstRef + ":" + dstPath
		return res
	}

	sourceNative := sourceLocal || a.agentSupports(sourceID, "chunked_files")
	if (!sourceLocal && a.mcpWindows(sourceID) && !sourceNative) || (!destLocal && a.mcpWindows(destID) && !a.agentSupports(destID, "chunked_files")) {
		return gin.H{"ok": false, "error": "Windows file transfer requires a chunked-files-capable Agent"}
	}
	destNative := destLocal || a.agentSupports(destID, "chunked_files")

	var source *os.File
	var size int64
	var expected string
	if sourceLocal {
		source, err = os.Open(srcPath)
		if err != nil {
			return gin.H{"ok": false, "error": err.Error()}
		}
		defer source.Close()
		info, err := source.Stat()
		if err != nil || !info.Mode().IsRegular() {
			return gin.H{"ok": false, "error": "source is not a regular file"}
		}
		size = info.Size()
		if size > mcpTransferLimit {
			return gin.H{"ok": false, "error": "source exceeds 1GB limit"}
		}
		hash := sha256.New()
		if _, err = io.Copy(hash, source); err != nil {
			return gin.H{"ok": false, "error": err.Error()}
		}
		expected = hex.EncodeToString(hash.Sum(nil))
	} else if sourceNative {
		res, err := a.mcpFileOp(sourceID, proto.FileOpPayload{Op: "hash", Path: srcPath})
		if err != nil {
			return gin.H{"ok": false, "error": "cannot inspect source: " + err.Error()}
		}
		size = res.Size
		expected = res.SHA256
	} else {
		command := fmt.Sprintf("stat -c '%%s' %s && sha256sum %s", shellSingleQuote(srcPath), shellSingleQuote(srcPath))
		result := a.runMCPCommand(ctx, sourceID, command, 60)
		lines := strings.SplitN(strings.TrimSpace(result.Output), "\n", 2)
		if result.Exit != 0 || len(lines) != 2 {
			return gin.H{"ok": false, "error": "cannot inspect source: " + result.Err + " " + result.Output}
		}
		size, err = strconv.ParseInt(strings.TrimSpace(lines[0]), 10, 64)
		fields := strings.Fields(lines[1])
		if err != nil || len(fields) == 0 {
			return gin.H{"ok": false, "error": "invalid source metadata"}
		}
		expected = fields[0]
	}

	if size < 0 || size > mcpTransferLimit {
		return gin.H{"ok": false, "error": "source exceeds 1GB limit"}
	}
	if len(expected) != 64 {
		return gin.H{"ok": false, "error": "invalid source SHA256"}
	}

	state.mu.Lock()
	state.total = size
	state.mu.Unlock()
	state.persist(id, true)

	tmp := dstPath + ".mcp-" + id + ".part"
	meta := tmp + ".sha256"
	var destination *os.File
	var offset int64

	if destLocal {
		if err := os.MkdirAll(filepath.Dir(dstPath), 0755); err != nil {
			return gin.H{"ok": false, "error": err.Error()}
		}
		if saved, err := os.ReadFile(meta); err == nil {
			savedHash, committed := parseTransferMeta(string(saved))
			if savedHash != expected {
				return gin.H{"ok": false, "error": "transfer_id belongs to a different source"}
			}
			offset = committed
		} else if _, err := os.Stat(tmp); err == nil {
			return gin.H{"ok": false, "error": "resume metadata missing"}
		}
		destination, err = os.OpenFile(tmp, os.O_CREATE|os.O_RDWR, 0600)
		if err != nil {
			return gin.H{"ok": false, "error": err.Error()}
		}
		defer destination.Close()
		info, err := destination.Stat()
		if err != nil {
			return gin.H{"ok": false, "error": err.Error()}
		}
		if info.Size() < offset {
			offset = info.Size()
		}
		if err := os.WriteFile(meta, []byte(formatTransferMeta(expected, offset)), 0600); err != nil {
			return gin.H{"ok": false, "error": err.Error()}
		}
	} else if destNative {
		metaStat, err := a.mcpFileOp(destID, proto.FileOpPayload{Op: "stat", Path: meta})
		if err != nil {
			return gin.H{"ok": false, "error": "cannot inspect destination metadata: " + err.Error()}
		}
		tmpStat, err := a.mcpFileOp(destID, proto.FileOpPayload{Op: "stat", Path: tmp})
		if err != nil {
			return gin.H{"ok": false, "error": "cannot inspect destination part file: " + err.Error()}
		}
		if metaStat.Exists {
			metaRead, err := a.mcpFileOp(destID, proto.FileOpPayload{Op: "read", Path: meta})
			if err != nil {
				return gin.H{"ok": false, "error": "cannot read resume metadata: " + err.Error()}
			}
			rawMeta, err := base64.StdEncoding.DecodeString(metaRead.ContentB64)
			if err != nil {
				return gin.H{"ok": false, "error": "corrupt resume metadata"}
			}
			savedHash, committed := parseTransferMeta(string(rawMeta))
			if savedHash != expected {
				return gin.H{"ok": false, "error": "transfer_id belongs to a different source"}
			}
			if tmpStat.Exists {
				offset = min(committed, tmpStat.Size)
			}
		} else if tmpStat.Exists {
			return gin.H{"ok": false, "error": "resume metadata missing"}
		}
		metaB64 := base64.StdEncoding.EncodeToString([]byte(formatTransferMeta(expected, offset)))
		if _, err := a.mcpFileOp(destID, proto.FileOpPayload{Op: "write_at", Path: meta, Offset: 0, ContentB64: metaB64, Mode: 0600}); err != nil {
			return gin.H{"ok": false, "error": "cannot write resume metadata: " + err.Error()}
		}
		if !tmpStat.Exists {
			if _, err := a.mcpFileOp(destID, proto.FileOpPayload{Op: "write_at", Path: tmp, Offset: 0, Mode: 0600}); err != nil {
				return gin.H{"ok": false, "error": "cannot create destination part file: " + err.Error()}
			}
		}
	} else {
		program := `import os,sys
p,m,h=sys.argv[1:]
os.umask(0o077)
os.makedirs(os.path.dirname(p),exist_ok=True)
if os.path.exists(p) and not os.path.exists(m): raise SystemExit('resume metadata missing')
if os.path.exists(m):
 lines=open(m).read().splitlines()
 if lines and lines[0].strip()!=h: raise SystemExit('transfer_id belongs to a different source')
open(m,'w').write(h+chr(10))
open(p,'ab').close()
print(os.path.getsize(p))`
		result := a.runMCPCommand(ctx, destID, "python3 -c "+shellSingleQuote(program)+" "+shellSingleQuote(tmp)+" "+shellSingleQuote(meta)+" "+shellSingleQuote(expected), 30)
		if result.Exit != 0 {
			return gin.H{"ok": false, "error": "cannot prepare destination: " + result.Err + " " + result.Output}
		}
		offset, err = strconv.ParseInt(strings.TrimSpace(result.Output), 10, 64)
		if err != nil {
			return gin.H{"ok": false, "error": "invalid resume offset"}
		}
	}

	if offset < 0 || offset > size {
		return gin.H{"ok": false, "error": "resume offset exceeds source size"}
	}
	state.mu.Lock()
	state.bytes = offset
	state.mu.Unlock()
	state.persist(id, true)

	if sourceNative && destNative {
		// Native parallel chunked transfer (2MB chunks x 4 workers, zero shell/python3 overhead)
		if offset < size {
			type chunkTask struct {
				idx    int
				offset int64
				length int
			}
			var tasks []chunkTask
			for pos := offset; pos < size; pos += mcpTransferChunk {
				l := int(min(int64(mcpTransferChunk), size-pos))
				tasks = append(tasks, chunkTask{idx: len(tasks), offset: pos, length: l})
			}

			taskCh := make(chan chunkTask, len(tasks))
			for _, t := range tasks {
				taskCh <- t
			}
			close(taskCh)

			pctx, cancel := context.WithCancel(ctx)
			defer cancel()

			var (
				firstErr     error
				errOnce      sync.Once
				doneBytes    atomic.Int64
				bitmapMu     sync.Mutex
				completed    = make([]bool, len(tasks))
				nextContig   = 0
				contigOffset = offset
				lastMetaSave = time.Now()
				metaMu       sync.Mutex
				metaSaved    = offset
			)
			doneBytes.Store(offset)

			setErr := func(e error) {
				errOnce.Do(func() {
					firstErr = e
					cancel()
				})
			}

			workers := min(mcpTransferWorkers, len(tasks))
			var wg sync.WaitGroup
			for w := 0; w < workers; w++ {
				wg.Add(1)
				go func() {
					defer wg.Done()
					var localBuf []byte
					if sourceLocal {
						localBuf = make([]byte, mcpTransferChunk)
					}
					for task := range taskCh {
						if pctx.Err() != nil {
							return
						}
						var chunk []byte
						var chunkB64 string
						if sourceLocal {
							n, rerr := source.ReadAt(localBuf[:task.length], task.offset)
							if rerr != nil && !errors.Is(rerr, io.EOF) {
								setErr(rerr)
								return
							}
							if n != task.length {
								setErr(errors.New("source changed during transfer"))
								return
							}
							chunk = localBuf[:n]
						} else {
							res, rerr := a.mcpFileOp(sourceID, proto.FileOpPayload{
								Op:     "read_chunk",
								Path:   srcPath,
								Offset: task.offset,
								Length: task.length,
							})
							if rerr != nil {
								setErr(fmt.Errorf("source chunk failed: %w", rerr))
								return
							}
							chunkB64 = res.ContentB64
							if destLocal {
								var derr error
								chunk, derr = base64.StdEncoding.DecodeString(chunkB64)
								if derr != nil {
									setErr(derr)
									return
								}
								if len(chunk) != task.length {
									setErr(errors.New("source changed during transfer"))
									return
								}
							}
						}

						if destLocal {
							if _, werr := destination.WriteAt(chunk, task.offset); werr != nil {
								setErr(werr)
								return
							}
						} else {
							if chunkB64 == "" {
								chunkB64 = base64.StdEncoding.EncodeToString(chunk)
							}
							if _, werr := a.mcpFileOp(destID, proto.FileOpPayload{
								Op:         "write_at",
								Path:       tmp,
								Offset:     task.offset,
								ContentB64: chunkB64,
								Mode:       0600,
							}); werr != nil {
								setErr(fmt.Errorf("destination chunk failed: %w", werr))
								return
							}
						}

						cur := doneBytes.Add(int64(task.length))
						state.mu.Lock()
						state.bytes = cur
						state.mu.Unlock()
						state.persist(id, false)

						bitmapMu.Lock()
						completed[task.idx] = true
						advanced := false
						for nextContig < len(tasks) && completed[nextContig] {
							contigOffset = tasks[nextContig].offset + int64(tasks[nextContig].length)
							nextContig++
							advanced = true
						}
						shouldSaveMeta := advanced && time.Since(lastMetaSave) >= time.Second
						if shouldSaveMeta {
							lastMetaSave = time.Now()
						}
						saveOff := contigOffset
						bitmapMu.Unlock()

						if shouldSaveMeta {
							// 并发 worker 捕获的 saveOff 可能乱序到达；用独立 metaMu 串行化，
							// 只写更大的连续 offset，保证 meta 单调不回退（简单锁，不引入框架）。
							metaMu.Lock()
							if saveOff > metaSaved {
								metaSaved = saveOff
								metaStr := formatTransferMeta(expected, saveOff)
								if destLocal {
									_ = os.WriteFile(meta, []byte(metaStr), 0600)
								} else {
									_, _ = a.mcpFileOp(destID, proto.FileOpPayload{
										Op:         "write_at",
										Path:       meta,
										Offset:     0,
										ContentB64: base64.StdEncoding.EncodeToString([]byte(metaStr)),
										Mode:       0600,
									})
								}
							}
							metaMu.Unlock()
						}
					}
				}()
			}
			wg.Wait()
			if firstErr != nil {
				return gin.H{"ok": false, "error": firstErr.Error()}
			}
			// firstErr==nil 且 pctx 已 cancel，只可能是父 ctx 被取消（内部失败会经 setErr
			// 写入 firstErr）。返回真实 ctx.Err()，避免把取消误报成 SHA256 校验失败。
			if cerr := ctx.Err(); cerr != nil {
				return gin.H{"ok": false, "error": cerr.Error()}
			}
		}
	} else {
		// Legacy sequential fallback when either endpoint runs an older Agent (< 0.8.2)
		buffer := make([]byte, mcpTransferLegacyChunk)
		for offset < size {
			length := int(min(int64(len(buffer)), size-offset))
			var chunk []byte
			if sourceLocal {
				n, err := source.ReadAt(buffer[:length], offset)
				if err != nil && !errors.Is(err, io.EOF) {
					return gin.H{"ok": false, "error": err.Error()}
				}
				chunk = buffer[:n]
			} else if sourceNative {
				res, err := a.mcpFileOp(sourceID, proto.FileOpPayload{Op: "read_chunk", Path: srcPath, Offset: offset, Length: length})
				if err != nil {
					return gin.H{"ok": false, "error": "source chunk failed: " + err.Error()}
				}
				chunk, err = base64.StdEncoding.DecodeString(res.ContentB64)
				if err != nil {
					return gin.H{"ok": false, "error": err.Error()}
				}
			} else {
				program := "import base64,sys; f=open(sys.argv[1],'rb'); f.seek(int(sys.argv[2])); print(base64.b64encode(f.read(int(sys.argv[3]))).decode(),end='')"
				result := a.runMCPCommand(ctx, sourceID, fmt.Sprintf("python3 -c %s %s %d %d", shellSingleQuote(program), shellSingleQuote(srcPath), offset, length), 30)
				if result.Exit != 0 || result.Truncated {
					return gin.H{"ok": false, "error": "source chunk failed: " + result.Err}
				}
				chunk, err = base64.StdEncoding.DecodeString(strings.TrimSpace(result.Output))
				if err != nil {
					return gin.H{"ok": false, "error": err.Error()}
				}
			}
			if len(chunk) != length {
				return gin.H{"ok": false, "error": "source changed during transfer"}
			}
			if destLocal {
				if _, err := destination.WriteAt(chunk, offset); err != nil {
					return gin.H{"ok": false, "error": err.Error()}
				}
			} else if destNative {
				if _, err := a.mcpFileOp(destID, proto.FileOpPayload{Op: "write_at", Path: tmp, Offset: offset, ContentB64: base64.StdEncoding.EncodeToString(chunk), Mode: 0600}); err != nil {
					return gin.H{"ok": false, "error": err.Error()}
				}
			} else {
				chunkPath := tmp + ".chunk"
				if _, err := a.mcpFileOp(destID, proto.FileOpPayload{Op: "write", Path: chunkPath, ContentB64: base64.StdEncoding.EncodeToString(chunk)}); err != nil {
					return gin.H{"ok": false, "error": err.Error()}
				}
				program := `import os,sys
p,c,offset=sys.argv[1],sys.argv[2],int(sys.argv[3])
with open(p,'ab') as out:
 if out.tell()!=offset: raise SystemExit('resume offset changed')
 with open(c,'rb') as part: out.write(part.read())
os.remove(c)`
				result := a.runMCPCommand(ctx, destID, fmt.Sprintf("python3 -c %s %s %s %d", shellSingleQuote(program), shellSingleQuote(tmp), shellSingleQuote(chunkPath), offset), 30)
				if result.Exit != 0 {
					return gin.H{"ok": false, "error": "destination chunk failed: " + result.Err + " " + result.Output}
				}
			}
			offset += int64(length)
			state.mu.Lock()
			state.bytes = offset
			state.mu.Unlock()
			state.persist(id, false)
		}
	}

	// Verify final SHA256 and atomically promote tmp -> dstPath
	if destLocal {
		if _, err := destination.Seek(0, io.SeekStart); err != nil {
			return gin.H{"ok": false, "error": err.Error()}
		}
		hash := sha256.New()
		if _, err := io.Copy(hash, destination); err != nil {
			return gin.H{"ok": false, "error": err.Error()}
		}
		if hex.EncodeToString(hash.Sum(nil)) != expected {
			return gin.H{"ok": false, "error": "destination SHA256 mismatch"}
		}
		if err := destination.Chmod(os.FileMode(fileMode)); err != nil {
			return gin.H{"ok": false, "error": err.Error()}
		}
		_ = destination.Close()
		if err := os.Rename(tmp, dstPath); err != nil {
			return gin.H{"ok": false, "error": err.Error()}
		}
		_ = os.Remove(meta)
	} else if destNative {
		hashRes, err := a.mcpFileOp(destID, proto.FileOpPayload{Op: "hash", Path: tmp})
		if err != nil || hashRes.SHA256 != expected {
			return gin.H{"ok": false, "error": "destination SHA256 verification failed"}
		}
		if _, err := a.mcpFileOp(destID, proto.FileOpPayload{Op: "chmod", Path: tmp, Mode: uint32(fileMode)}); err != nil {
			return gin.H{"ok": false, "error": "chmod failed: " + err.Error()}
		}
		if _, err := a.mcpFileOp(destID, proto.FileOpPayload{Op: "replace", Path: tmp, Path2: dstPath}); err != nil {
			return gin.H{"ok": false, "error": "finalize replace failed: " + err.Error()}
		}
		_, _ = a.mcpFileOp(destID, proto.FileOpPayload{Op: "delete", Path: meta})
	} else {
		result := a.runMCPCommand(ctx, destID, "sha256sum "+shellSingleQuote(tmp), 60)
		fields := strings.Fields(result.Output)
		if result.Exit != 0 || len(fields) == 0 || fields[0] != expected {
			return gin.H{"ok": false, "error": "destination SHA256 verification failed"}
		}
		command := fmt.Sprintf("chmod %o %s && mv -f -- %s %s && rm -f -- %s", fileMode, shellSingleQuote(tmp), shellSingleQuote(tmp), shellSingleQuote(dstPath), shellSingleQuote(meta))
		result = a.runMCPCommand(ctx, destID, command, 30)
		if result.Exit != 0 {
			return gin.H{"ok": false, "error": "finalize failed: " + result.Err + " " + result.Output}
		}
	}

	elapsedMs := max(int64(1), time.Since(started).Milliseconds())
	speedMBps := float64(size) / (1024 * 1024) / (float64(elapsedMs) / 1000.0)
	return gin.H{
		"ok":             true,
		"transfer_id":    id,
		"bytes":          size,
		"sha256":         expected,
		"duration_ms":    elapsedMs,
		"speed_mbps":     fmt.Sprintf("%.2f MB/s", speedMBps),
		"native_chunked": sourceNative && destNative,
		"src":            srcRef + ":" + srcPath,
		"dst":            dstRef + ":" + dstPath,
	}
}

func newMCPTransferID(id string) (string, error) {
	if id == "" {
		return uuid.NewString(), nil
	}
	parsed, err := uuid.Parse(id)
	if err != nil {
		return "", err
	}
	return parsed.String(), nil
}

// tarForceLocalArgs GNU tar 会把 `C:\...` 里的 `C:` 当远程主机（master 跑在 Windows
// 上时目录打包必炸）；bsdtar 无此问题且不认识 --force-local，按 tar 实现探测一次。
var (
	tarKindOnce sync.Once
	tarIsGNU    bool
)

func tarForceLocalArgs() []string {
	tarKindOnce.Do(func() {
		out, err := exec.Command("tar", "--version").CombinedOutput()
		tarIsGNU = err == nil && bytes.Contains(out, []byte("GNU tar"))
	})
	if tarIsGNU {
		return []string{"--force-local"}
	}
	return nil
}

func (a *App) runLocalTar(ctx context.Context, timeoutSec int, tarArgs ...string) error {
	tctx, cancel := context.WithTimeout(ctx, time.Duration(timeoutSec)*time.Second)
	defer cancel()
	// Windows 路径统一转 /：GNU tar 会把 `\` 当转义符，正斜杠全平台通用。
	for i := range tarArgs {
		tarArgs[i] = filepath.ToSlash(tarArgs[i])
	}
	args := append(tarForceLocalArgs(), tarArgs...)
	out, err := exec.CommandContext(tctx, "tar", args...).CombinedOutput()
	if err != nil {
		return fmt.Errorf("%w: %s", err, strings.TrimSpace(string(out)))
	}
	return nil
}
