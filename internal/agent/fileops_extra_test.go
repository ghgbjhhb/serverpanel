package agent

import (
	"archive/zip"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/example/server-panel/internal/proto"
)

// 辅助：断言操作成功
func mustOK(t *testing.T, res proto.FileOpResultPayload, action string) {
	t.Helper()
	if res.Status != "ok" {
		t.Fatalf("%s failed: %+v", action, res)
	}
}

func TestFileOpCopyFile(t *testing.T) {
	dir := t.TempDir()
	src := filepath.Join(dir, "src.txt")
	dst := filepath.Join(dir, "dst.txt")
	if err := os.WriteFile(src, []byte("hello copy"), 0644); err != nil {
		t.Fatal(err)
	}
	mustOK(t, fileOpCopy(src, dst), "copy file")
	got, err := os.ReadFile(dst)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != "hello copy" {
		t.Fatalf("unexpected content: %q", got)
	}
}

func TestFileOpCopyDirRecursive(t *testing.T) {
	dir := t.TempDir()
	src := filepath.Join(dir, "src")
	dst := filepath.Join(dir, "dst")
	if err := os.MkdirAll(filepath.Join(src, "sub"), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(src, "a.txt"), []byte("A"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(src, "sub", "b.txt"), []byte("BB"), 0644); err != nil {
		t.Fatal(err)
	}
	mustOK(t, fileOpCopy(src, dst), "copy dir")
	for path, want := range map[string]string{
		filepath.Join(dst, "a.txt"):        "A",
		filepath.Join(dst, "sub", "b.txt"): "BB",
	} {
		got, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		if string(got) != want {
			t.Fatalf("%s: got %q want %q", path, got, want)
		}
	}
}

func TestFileOpCopyIntoItselfRejected(t *testing.T) {
	dir := t.TempDir()
	src := filepath.Join(dir, "src")
	if err := os.MkdirAll(src, 0755); err != nil {
		t.Fatal(err)
	}
	res := fileOpCopy(src, filepath.Join(src, "child"))
	if res.Status != "fail" {
		t.Fatalf("expected failure, got %+v", res)
	}
}

func TestFileOpCopySkipsSymlink(t *testing.T) {
	if err := os.Symlink("nonexistent", filepath.Join(t.TempDir(), "dummy")); err != nil {
		t.Skip("symlinks not supported")
	}
	dir := t.TempDir()
	src := filepath.Join(dir, "src")
	if err := os.MkdirAll(src, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(src, "real.txt"), []byte("ok"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(src, "real.txt"), filepath.Join(src, "link.txt")); err != nil {
		t.Fatal(err)
	}
	dst := filepath.Join(dir, "dst")
	mustOK(t, fileOpCopy(src, dst), "copy dir with symlink")
	if _, err := os.Lstat(filepath.Join(dst, "link.txt")); !os.IsNotExist(err) {
		t.Fatalf("symlink should be skipped, lstat err=%v", err)
	}
}

func TestFileOpMove(t *testing.T) {
	dir := t.TempDir()
	src := filepath.Join(dir, "m.txt")
	dst := filepath.Join(dir, "m2.txt")
	if err := os.WriteFile(src, []byte("move me"), 0644); err != nil {
		t.Fatal(err)
	}
	mustOK(t, fileOpMove(src, dst), "move file")
	if _, err := os.Stat(src); !os.IsNotExist(err) {
		t.Fatal("source should be gone")
	}
	got, err := os.ReadFile(dst)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != "move me" {
		t.Fatalf("unexpected content: %q", got)
	}
}

func TestFileOpArchiveZipAndExtract(t *testing.T) {
	dir := t.TempDir()
	src := filepath.Join(dir, "data")
	if err := os.MkdirAll(filepath.Join(src, "sub"), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(src, "f.txt"), []byte("zip-content"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(src, "sub", "g.txt"), []byte("nested"), 0644); err != nil {
		t.Fatal(err)
	}
	archive := filepath.Join(dir, "out.zip")
	mustOK(t, fileOpArchive(src, archive), "archive zip")
	out := filepath.Join(dir, "unzipped")
	mustOK(t, fileOpExtract(archive, out), "extract zip")
	for path, want := range map[string]string{
		filepath.Join(out, "data", "f.txt"):        "zip-content",
		filepath.Join(out, "data", "sub", "g.txt"): "nested",
	} {
		got, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		if string(got) != want {
			t.Fatalf("%s: got %q want %q", path, got, want)
		}
	}
}

func TestFileOpArchiveMultiPathAndTarGz(t *testing.T) {
	dir := t.TempDir()
	a := filepath.Join(dir, "a.txt")
	b := filepath.Join(dir, "b.txt")
	if err := os.WriteFile(a, []byte("AAA"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(b, []byte("BBB"), 0644); err != nil {
		t.Fatal(err)
	}
	archive := filepath.Join(dir, "multi.tgz")
	mustOK(t, fileOpArchive(a+"\n"+b, archive), "archive multi tar.gz")
	out := filepath.Join(dir, "untar")
	mustOK(t, fileOpExtract(archive, out), "extract tar.gz")
	for path, want := range map[string]string{
		filepath.Join(out, "a.txt"): "AAA",
		filepath.Join(out, "b.txt"): "BBB",
	} {
		got, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		if string(got) != want {
			t.Fatalf("%s: got %q want %q", path, got, want)
		}
	}
}

func TestFileOpExtractZipSlipRejected(t *testing.T) {
	dir := t.TempDir()
	archive := filepath.Join(dir, "evil.zip")
	f, err := os.Create(archive)
	if err != nil {
		t.Fatal(err)
	}
	zw := zip.NewWriter(f)
	w, err := zw.Create("../../evil.txt")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := w.Write([]byte("pwned")); err != nil {
		t.Fatal(err)
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	out := filepath.Join(dir, "out")
	res := fileOpExtract(archive, out)
	if res.Status != "fail" {
		t.Fatalf("ZipSlip should be rejected, got %+v", res)
	}
	// 攻击文件不得出现在目标目录之外（目标的上两级）。
	evil := filepath.Join(filepath.Dir(filepath.Dir(out)), "evil.txt")
	if _, err := os.Stat(evil); !os.IsNotExist(err) {
		t.Fatalf("evil file was created at %s", evil)
	}
}

func TestFileOpExtractAbsoluteRejected(t *testing.T) {
	dir := t.TempDir()
	archive := filepath.Join(dir, "abs.zip")
	f, err := os.Create(archive)
	if err != nil {
		t.Fatal(err)
	}
	zw := zip.NewWriter(f)
	if _, err := zw.Create("/etc/evil-abs"); err != nil {
		t.Fatal(err)
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	_ = f.Close()
	res := fileOpExtract(archive, filepath.Join(dir, "out"))
	if res.Status != "fail" {
		t.Fatalf("absolute entry should be rejected, got %+v", res)
	}
}

func TestSafeJoinRejectsTraversal(t *testing.T) {
	base := filepath.Join(string(filepath.Separator), "tmp", "safe")
	for _, name := range []string{"../x", "a/../../b", "C:\\evil\\x", "/abs", ""} {
		if _, err := safeJoin(base, name); err == nil {
			t.Fatalf("safeJoin accepted unsafe name %q", name)
		}
	}
	got, err := safeJoin(base, "sub/a.txt")
	if err != nil {
		t.Fatal(err)
	}
	want := filepath.Join(base, "sub", "a.txt")
	if got != want {
		t.Fatalf("safeJoin got %q want %q", got, want)
	}
}

func TestRunFileOpDispatch(t *testing.T) {
	dir := t.TempDir()
	src := filepath.Join(dir, "s.txt")
	dst := filepath.Join(dir, "d.txt")
	if err := os.WriteFile(src, []byte("dispatch"), 0644); err != nil {
		t.Fatal(err)
	}
	res := runFileOp(proto.FileOpPayload{Op: "copy", Path: src, Path2: dst})
	if res.Status != "ok" {
		t.Fatalf("copy dispatch failed: %+v", res)
	}
	if got := strings.TrimSpace(string(mustRead(t, dst))); got != "dispatch" {
		t.Fatalf("unexpected content: %q", got)
	}
	res = runFileOp(proto.FileOpPayload{Op: "move", Path: dst, Path2: filepath.Join(dir, "m.txt")})
	mustOK(t, res, "move dispatch")
	res = runFileOp(proto.FileOpPayload{Op: "unknown"})
	if res.Status != "fail" {
		t.Fatal("unknown op should fail")
	}
}

func mustRead(t *testing.T, path string) []byte {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func TestArchiveReplacesExistingOnlyOnSuccess(t *testing.T) {
	dir := t.TempDir()
	src := filepath.Join(dir, "source.txt")
	dst := filepath.Join(dir, "out.zip")
	if err := os.WriteFile(dst, []byte("previous archive"), 0600); err != nil {
		t.Fatal(err)
	}
	if res := fileOpArchive(src, dst); res.Status != "fail" {
		t.Fatalf("expected failure: %+v", res)
	}
	if got, err := os.ReadFile(dst); err != nil || string(got) != "previous archive" {
		t.Fatalf("old archive lost: %q %v", got, err)
	}
	if err := os.WriteFile(src, []byte("new payload"), 0600); err != nil {
		t.Fatal(err)
	}
	mustOK(t, fileOpArchive(src, dst), "replace archive")
	z, err := zip.OpenReader(dst)
	if err != nil {
		t.Fatal(err)
	}
	defer z.Close()
	if len(z.File) != 1 || z.File[0].Name != "source.txt" {
		t.Fatal("invalid archive")
	}
}

func TestArchiveAndChmodRejectSymlink(t *testing.T) {
	dir := t.TempDir()
	src := filepath.Join(dir, "source.txt")
	target := filepath.Join(dir, "target.txt")
	link := filepath.Join(dir, "link.zip")
	if err := os.WriteFile(src, []byte("payload"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(target, []byte("keep me"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, link); err != nil {
		t.Skip("symlinks not supported: " + err.Error())
	}
	before, err := os.Stat(target)
	if err != nil {
		t.Fatal(err)
	}
	if res := fileOpArchive(src, link); res.Status != "fail" {
		t.Fatalf("archive followed symlink: %+v", res)
	}
	if res := fileOpChmod(link, 0600); res.Status != "fail" {
		t.Fatalf("chmod followed symlink: %+v", res)
	}
	after, err := os.Stat(target)
	if err != nil || after.Mode().Perm() != before.Mode().Perm() {
		t.Fatalf("target mode changed: %v", err)
	}
	if got, err := os.ReadFile(target); err != nil || string(got) != "keep me" {
		t.Fatalf("target changed: %q %v", got, err)
	}
}
