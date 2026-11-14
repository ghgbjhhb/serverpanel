package agent

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"os"
	"path/filepath"
	"sync"
	"testing"

	"github.com/example/server-panel/internal/proto"
)

func TestChunkedFileOpsRoundTrip(t *testing.T) {
	dir := t.TempDir()
	src := filepath.Join(dir, "source.bin")
	part := filepath.Join(dir, "sub", "dest.bin.part")
	dst := filepath.Join(dir, "sub", "dest.bin")

	data := make([]byte, 3*512*1024+123)
	for i := range data {
		data[i] = byte((i*31 + 7) & 0xff)
	}
	if err := os.WriteFile(src, data, 0644); err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(data)
	wantHash := hex.EncodeToString(sum[:])

	st := runFileOp(proto.FileOpPayload{Op: "stat", Path: src})
	if st.Status != "ok" || !st.Exists || st.Size != int64(len(data)) {
		t.Fatalf("stat failed: %+v", st)
	}
	missing := runFileOp(proto.FileOpPayload{Op: "stat", Path: dst})
	if missing.Status != "ok" || missing.Exists {
		t.Fatalf("expected missing file stat ok+!exists: %+v", missing)
	}

	hRes := runFileOp(proto.FileOpPayload{Op: "hash", Path: src})
	if hRes.Status != "ok" || hRes.SHA256 != wantHash {
		t.Fatalf("hash mismatch: got=%+v want=%s", hRes, wantHash)
	}

	const chunk = 512 * 1024
	var wg sync.WaitGroup
	errs := make(chan string, 16)
	for off := 0; off < len(data); off += chunk {
		off := off
		length := min(chunk, len(data)-off)
		wg.Add(1)
		go func() {
			defer wg.Done()
			r := runFileOp(proto.FileOpPayload{Op: "read_chunk", Path: src, Offset: int64(off), Length: length})
			if r.Status != "ok" {
				errs <- r.Error
				return
			}
			w := runFileOp(proto.FileOpPayload{Op: "write_at", Path: part, Offset: int64(off), ContentB64: r.ContentB64, Mode: 0600})
			if w.Status != "ok" {
				errs <- w.Error
			}
		}()
	}
	wg.Wait()
	close(errs)
	for e := range errs {
		t.Fatalf("parallel chunk error: %s", e)
	}

	if res := runFileOp(proto.FileOpPayload{Op: "chmod", Path: part, Mode: 0755}); res.Status != "ok" {
		t.Fatalf("chmod failed: %+v", res)
	}
	if res := runFileOp(proto.FileOpPayload{Op: "replace", Path: part, Path2: dst}); res.Status != "ok" {
		t.Fatalf("replace failed: %+v", res)
	}

	dstHash := runFileOp(proto.FileOpPayload{Op: "hash", Path: dst})
	if dstHash.Status != "ok" || dstHash.SHA256 != wantHash {
		t.Fatalf("dst hash mismatch: got=%+v want=%s", dstHash, wantHash)
	}
	_ = base64.StdEncoding
}
