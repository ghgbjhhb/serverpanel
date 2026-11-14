package master

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"strconv"
	"strings"
	"sync"

	"github.com/example/server-panel/internal/proto"
	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
)

const mcpTransferChunk = 128 << 10
const mcpTransferLimit = 100 << 20

type mcpTransferState struct {
	mu sync.Mutex
	state string
	bytes int64
	total int64
	result gin.H
}

func (s *mcpTransferState) snapshot(id string) gin.H {
	s.mu.Lock()
	defer s.mu.Unlock()
	return gin.H{"job_id": "transfer." + id, "transfer_id": id, "state": s.state, "bytes": s.bytes, "total": s.total, "result": s.result}
}

func (a *App) mcpTransferStatus(id string) gin.H {
	a.mcpTransferMu.Lock()
	state := a.mcpTransfers[id]
	a.mcpTransferMu.Unlock()
	if state == nil { return gin.H{"ok": false, "error": "transfer not found; resubmit with the same transfer_id to resume"} }
	return state.snapshot(id)
}

func (a *App) mcpTransfer(ctx context.Context, srcRef, srcPath, dstRef, dstPath, mode, id string, state *mcpTransferState) gin.H {
	fileMode := uint64(0644)
	if mode != "" {
		parsed, err := strconv.ParseUint(mode, 8, 32)
		if err != nil || parsed > 0777 { return gin.H{"ok": false, "error": "invalid destination mode"} }
		fileMode = parsed
	}
	isLocal := func(ref string) bool { return strings.EqualFold(strings.TrimSpace(ref), "master") || strings.EqualFold(strings.TrimSpace(ref), "local") }
	sourceLocal, destLocal := isLocal(srcRef), isLocal(dstRef)
	var sourceID, destID string
	var err error
	if !sourceLocal {
		sourceID, _, err = a.resolveMCPServer(srcRef)
		if err != nil { return gin.H{"ok": false, "error": err.Error()} }
	}
	if !destLocal {
		destID, _, err = a.resolveMCPServer(dstRef)
		if err != nil { return gin.H{"ok": false, "error": err.Error()} }
	}
	var source *os.File
	var size int64
	var expected string
	if sourceLocal {
		source, err = os.Open(srcPath)
		if err != nil { return gin.H{"ok": false, "error": err.Error()} }
		defer source.Close()
		info, err := source.Stat()
		if err != nil || !info.Mode().IsRegular() { return gin.H{"ok": false, "error": "source is not a regular file"} }
		size = info.Size()
		if size > mcpTransferLimit { return gin.H{"ok": false, "error": "source exceeds 100MB limit"} }
		hash := sha256.New()
		if _, err = io.Copy(hash, source); err != nil { return gin.H{"ok": false, "error": err.Error()} }
		expected = hex.EncodeToString(hash.Sum(nil))
	}
	if !sourceLocal {
		command := fmt.Sprintf("stat -c '%%s' %s && sha256sum %s", shellSingleQuote(srcPath), shellSingleQuote(srcPath))
		result := a.runMCPCommand(ctx, sourceID, command, 60)
		lines := strings.SplitN(strings.TrimSpace(result.Output), "\n", 2)
		if result.Exit != 0 || len(lines) != 2 { return gin.H{"ok": false, "error": "cannot inspect source: " + result.Err + " " + result.Output} }
		size, err = strconv.ParseInt(strings.TrimSpace(lines[0]), 10, 64)
		fields := strings.Fields(lines[1])
		if err != nil || len(fields) == 0 { return gin.H{"ok": false, "error": "invalid source metadata"} }
		expected = fields[0]
	}
	if size < 0 || size > mcpTransferLimit { return gin.H{"ok": false, "error": "source exceeds 100MB limit"} }
	if len(expected) != 64 { return gin.H{"ok": false, "error": "invalid source SHA256"} }
	state.mu.Lock(); state.total = size; state.mu.Unlock()
	tmp := dstPath + ".mcp-" + id + ".part"
	meta := tmp + ".sha256"
	var destination *os.File
	var offset int64
	if destLocal {
		if err := os.MkdirAll(path.Dir(dstPath), 0755); err != nil { return gin.H{"ok": false, "error": err.Error()} }
		if saved, err := os.ReadFile(meta); err == nil && string(saved) != expected { return gin.H{"ok": false, "error": "transfer_id belongs to a different source"} }
		if _, err := os.Stat(tmp); err == nil {
			if _, err := os.Stat(meta); err != nil { return gin.H{"ok": false, "error": "resume metadata missing"} }
		}
		if err := os.WriteFile(meta, []byte(expected), 0600); err != nil { return gin.H{"ok": false, "error": err.Error()} }
		destination, err = os.OpenFile(tmp, os.O_CREATE|os.O_RDWR, 0600)
		if err != nil { return gin.H{"ok": false, "error": err.Error()} }
		defer destination.Close()
		info, err := destination.Stat()
		if err != nil { return gin.H{"ok": false, "error": err.Error()} }
		offset = info.Size()
	}
	if !destLocal {
		program := `import os,sys
p,m,h=sys.argv[1:]
os.umask(0o077)
os.makedirs(os.path.dirname(p),exist_ok=True)
if os.path.exists(p) and not os.path.exists(m): raise SystemExit('resume metadata missing')
if os.path.exists(m) and open(m).read()!=h: raise SystemExit('transfer_id belongs to a different source')
open(m,'w').write(h)
open(p,'ab').close()
print(os.path.getsize(p))`
		result := a.runMCPCommand(ctx, destID, "python3 -c "+shellSingleQuote(program)+" "+shellSingleQuote(tmp)+" "+shellSingleQuote(meta)+" "+shellSingleQuote(expected), 30)
		if result.Exit != 0 { return gin.H{"ok": false, "error": "cannot prepare destination: " + result.Err + " " + result.Output} }
		offset, err = strconv.ParseInt(strings.TrimSpace(result.Output), 10, 64)
		if err != nil { return gin.H{"ok": false, "error": "invalid resume offset"} }
	}
	if offset < 0 || offset > size { return gin.H{"ok": false, "error": "resume offset exceeds source size"} }
	state.mu.Lock(); state.bytes = offset; state.mu.Unlock()
	buffer := make([]byte, mcpTransferChunk)
	for offset < size {
		length := int(min(int64(len(buffer)), size-offset))
		var chunk []byte
		if sourceLocal {
			n, err := source.ReadAt(buffer[:length], offset)
			if err != nil && !errors.Is(err, io.EOF) { return gin.H{"ok": false, "error": err.Error()} }
			chunk = buffer[:n]
		}
		if !sourceLocal {
			program := "import base64,sys; f=open(sys.argv[1],'rb'); f.seek(int(sys.argv[2])); print(base64.b64encode(f.read(int(sys.argv[3]))).decode(),end='')"
			result := a.runMCPCommand(ctx, sourceID, fmt.Sprintf("python3 -c %s %s %d %d", shellSingleQuote(program), shellSingleQuote(srcPath), offset, length), 30)
			if result.Exit != 0 || result.Truncated { return gin.H{"ok": false, "error": "source chunk failed: " + result.Err} }
			chunk, err = base64.StdEncoding.DecodeString(strings.TrimSpace(result.Output))
			if err != nil { return gin.H{"ok": false, "error": err.Error()} }
		}
		if len(chunk) != length { return gin.H{"ok": false, "error": "source changed during transfer"} }
		if destLocal {
			if _, err := destination.WriteAt(chunk, offset); err != nil { return gin.H{"ok": false, "error": err.Error()} }
		}
		if !destLocal {
			chunkPath := tmp + ".chunk"
			if _, err := a.mcpFileOp(destID, proto.FileOpPayload{Op: "write", Path: chunkPath, ContentB64: base64.StdEncoding.EncodeToString(chunk)}); err != nil { return gin.H{"ok": false, "error": err.Error()} }
			program := `import os,sys
p,c,offset=sys.argv[1],sys.argv[2],int(sys.argv[3])
with open(p,'ab') as out:
 if out.tell()!=offset: raise SystemExit('resume offset changed')
 with open(c,'rb') as part: out.write(part.read())
os.remove(c)`
			result := a.runMCPCommand(ctx, destID, fmt.Sprintf("python3 -c %s %s %s %d", shellSingleQuote(program), shellSingleQuote(tmp), shellSingleQuote(chunkPath), offset), 30)
			if result.Exit != 0 { return gin.H{"ok": false, "error": "destination chunk failed: " + result.Err + " " + result.Output} }
		}
		offset += int64(length)
		state.mu.Lock(); state.bytes = offset; state.mu.Unlock()
	}
	if destLocal {
		if _, err := destination.Seek(0, io.SeekStart); err != nil { return gin.H{"ok": false, "error": err.Error()} }
		hash := sha256.New()
		if _, err := io.Copy(hash, destination); err != nil { return gin.H{"ok": false, "error": err.Error()} }
		if hex.EncodeToString(hash.Sum(nil)) != expected { return gin.H{"ok": false, "error": "destination SHA256 mismatch"} }
		if err := destination.Chmod(os.FileMode(fileMode)); err != nil { return gin.H{"ok": false, "error": err.Error()} }
		if err := os.Rename(tmp, dstPath); err != nil { return gin.H{"ok": false, "error": err.Error()} }
		_ = os.Remove(meta)
	}
	if !destLocal {
		result := a.runMCPCommand(ctx, destID, "sha256sum "+shellSingleQuote(tmp), 60)
		fields := strings.Fields(result.Output)
		if result.Exit != 0 || len(fields) == 0 || fields[0] != expected { return gin.H{"ok": false, "error": "destination SHA256 verification failed"} }
		command := fmt.Sprintf("chmod %o %s && mv -f -- %s %s && rm -f -- %s", fileMode, shellSingleQuote(tmp), shellSingleQuote(tmp), shellSingleQuote(dstPath), shellSingleQuote(meta))
		result = a.runMCPCommand(ctx, destID, command, 30)
		if result.Exit != 0 { return gin.H{"ok": false, "error": "finalize failed: " + result.Err + " " + result.Output} }
	}
	return gin.H{"ok": true, "transfer_id": id, "bytes": size, "sha256": expected, "src": srcRef + ":" + srcPath, "dst": dstRef + ":" + dstPath}
}

func newMCPTransferID(id string) (string, error) {
	if id == "" { return uuid.NewString(), nil }
	parsed, err := uuid.Parse(id)
	if err != nil { return "", err }
	return parsed.String(), nil
}
