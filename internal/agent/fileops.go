package agent

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/example/server-panel/internal/proto"
	"github.com/gorilla/websocket"
)

// 文件管理（proto 0.5.0+）：浏览/读/写/建目录/改名/删除，以及 0.8.2+ 原生分块读写/哈希/原子替换。
// 安全边界：全部走 Go os 调用，不经 shell（无注入面）；路径必须绝对且
// Clean 后不升级目录层级；单次请求/分块上限 5MB（base64 传输）。

const (
	fileMaxContent = 5 << 20 // 单次读写/分块内容上限 5MB（解码后；base64 ~6.7MB < WS 8MB）
	fileMaxEntries = 2000    // 单目录列出条目上限
	fileOpTimeout  = 15 * time.Second
)

var errFileTooLarge = errors.New("file exceeds 5MB limit")
var errFileBadPath = errors.New("path must be absolute")

// fileOpSem 限制并发文件操作数，支持多 worker 并发分块传输同时防止句柄洪泛。
var fileOpSem = make(chan struct{}, 16)

// cleanFilePath 规范化并校验路径：必须绝对路径，禁止 Clean 后逃逸。
func cleanFilePath(p string) (string, error) {
	if p == "" || len(p) > 4096 || !filepath.IsAbs(p) {
		return "", errFileBadPath
	}
	clean := filepath.Clean(p)
	if clean == "." || clean == ".." || strings.HasPrefix(clean, "../") {
		return "", errFileBadPath
	}
	return clean, nil
}

// HandleFileOp 执行文件操作并经 trace 回传；由调用方 goroutine 运行，不阻塞读循环。
func HandleFileOp(w *wsConn, serverID, traceID string, p proto.FileOpPayload) {
	select {
	case fileOpSem <- struct{}{}:
		defer func() { <-fileOpSem }()
	default:
		b, _ := json.Marshal(proto.Envelope{
			Version: "1", Type: proto.MsgFileOpResult, ServerID: serverID,
			TraceID: traceID, Payload: fileFail("too many concurrent file operations"),
		})
		_ = w.write(websocket.TextMessage, b)
		return
	}
	res := runFileOp(p)
	b, err := json.Marshal(proto.Envelope{
		Version: "1", Type: proto.MsgFileOpResult, ServerID: serverID,
		TraceID: traceID, Payload: res,
	})
	if err != nil {
		return
	}
	_ = w.write(websocket.TextMessage, b)
}

func fileFail(msg string) proto.FileOpResultPayload {
	return proto.FileOpResultPayload{Status: "fail", Error: msg}
}

func runFileOp(p proto.FileOpPayload) proto.FileOpResultPayload {
	switch p.Op {
	case "project_list", "project_read":
		return projectFileOp(p)
	case "list":
		return fileOpList(p.Path)
	case "read":
		return fileOpRead(p.Path)
	case "write":
		return fileOpWrite(p.Path, p.ContentB64)
	case "mkdir":
		return fileOpMkdir(p.Path)
	case "rename":
		return fileOpRename(p.Path, p.Path2)
	case "delete":
		return fileOpDelete(p.Path)
	case "stat":
		return fileOpStat(p.Path)
	case "hash":
		return fileOpHash(p.Path)
	case "read_chunk":
		return fileOpReadChunk(p.Path, p.Offset, p.Length)
	case "write_at":
		return fileOpWriteAt(p.Path, p.ContentB64, p.Offset, p.Mode)
	case "chmod":
		return fileOpChmod(p.Path, p.Mode)
	case "replace":
		return fileOpReplace(p.Path, p.Path2)
	case "copy":
		return fileOpCopy(p.Path, p.Path2)
	case "move":
		return fileOpMove(p.Path, p.Path2)
	case "archive":
		return fileOpArchive(p.Path, p.Path2)
	case "extract":
		return fileOpExtract(p.Path, p.Path2)
	default:
		return fileFail("unknown op")
	}
}

func fileOpStat(raw string) proto.FileOpResultPayload {
	path, err := cleanFilePath(raw)
	if err != nil {
		return fileFail(err.Error())
	}
	st, err := os.Stat(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return proto.FileOpResultPayload{Status: "ok", Exists: false}
		}
		return fileFail("stat failed: " + err.Error())
	}
	mod := st.ModTime()
	return proto.FileOpResultPayload{
		Status:  "ok",
		Exists:  true,
		IsDir:   st.IsDir(),
		Size:    st.Size(),
		Mode:    st.Mode().String(),
		ModTime: &mod,
	}
}

func fileOpHash(raw string) proto.FileOpResultPayload {
	path, err := cleanFilePath(raw)
	if err != nil {
		return fileFail(err.Error())
	}
	st, err := os.Stat(path)
	if err != nil {
		return fileFail("stat failed: " + err.Error())
	}
	if st.IsDir() {
		return fileFail("not a regular file")
	}
	f, err := os.Open(path)
	if err != nil {
		return fileFail("open failed: " + err.Error())
	}
	defer f.Close()
	h := sha256.New()
	n, err := io.Copy(h, f)
	if err != nil {
		return fileFail("hash failed: " + err.Error())
	}
	return proto.FileOpResultPayload{
		Status: "ok",
		Size:   n,
		SHA256: hex.EncodeToString(h.Sum(nil)),
	}
}

func fileOpReadChunk(raw string, offset int64, length int) proto.FileOpResultPayload {
	path, err := cleanFilePath(raw)
	if err != nil {
		return fileFail(err.Error())
	}
	if offset < 0 {
		return fileFail("negative offset")
	}
	if length <= 0 || length > fileMaxContent {
		return fileFail("chunk length must be 1..5MB")
	}
	st, err := os.Stat(path)
	if err != nil {
		return fileFail("stat failed: " + err.Error())
	}
	if st.IsDir() {
		return fileFail("not a regular file")
	}
	f, err := os.Open(path)
	if err != nil {
		return fileFail("open failed: " + err.Error())
	}
	defer f.Close()
	buf := make([]byte, length)
	n, err := f.ReadAt(buf, offset)
	if err != nil && !errors.Is(err, io.EOF) {
		return fileFail("read failed: " + err.Error())
	}
	return proto.FileOpResultPayload{
		Status:     "ok",
		Size:       st.Size(),
		ContentB64: base64.StdEncoding.EncodeToString(buf[:n]),
	}
}

func fileOpWriteAt(raw, contentB64 string, offset int64, mode uint32) proto.FileOpResultPayload {
	path, err := cleanFilePath(raw)
	if err != nil {
		return fileFail(err.Error())
	}
	if offset < 0 {
		return fileFail("negative offset")
	}
	var rawBytes []byte
	if contentB64 != "" {
		rawBytes, err = base64.StdEncoding.DecodeString(contentB64)
		if err != nil {
			return fileFail("bad base64 content")
		}
		if len(rawBytes) > fileMaxContent {
			return fileFail(errFileTooLarge.Error())
		}
	}
	if st, err := os.Lstat(path); err == nil {
		if st.Mode()&os.ModeSymlink != 0 {
			return fileFail("refusing to write a symlink")
		}
		if st.IsDir() {
			return fileFail("target is a directory")
		}
	}
	if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
		return fileFail("mkdir failed: " + err.Error())
	}
	perm := os.FileMode(0600)
	if mode != 0 {
		if mode > 0777 {
			return fileFail("invalid file mode")
		}
		perm = os.FileMode(mode)
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, perm)
	if err != nil {
		return fileFail("open failed: " + err.Error())
	}
	if len(rawBytes) > 0 {
		if _, err := f.WriteAt(rawBytes, offset); err != nil {
			_ = f.Close()
			return fileFail("write failed: " + err.Error())
		}
	}
	if err := f.Close(); err != nil {
		return fileFail("close failed: " + err.Error())
	}
	return proto.FileOpResultPayload{Status: "ok", Size: int64(len(rawBytes))}
}

func fileOpChmod(raw string, mode uint32) proto.FileOpResultPayload {
	path, err := cleanFilePath(raw)
	if err != nil {
		return fileFail(err.Error())
	}
	if mode > 0777 {
		return fileFail("invalid file mode")
	}
	st, err := os.Lstat(path)
	if err != nil {
		return fileFail(err.Error())
	}
	if st.Mode()&os.ModeSymlink != 0 {
		return fileFail("refusing to chmod a symlink")
	}
	if err := os.Chmod(path, os.FileMode(mode)); err != nil {
		return fileFail("chmod failed: " + err.Error())
	}
	return proto.FileOpResultPayload{Status: "ok"}
}

func fileOpReplace(raw, raw2 string) proto.FileOpResultPayload {
	from, err := cleanFilePath(raw)
	if err != nil {
		return fileFail(err.Error())
	}
	to, err := cleanFilePath(raw2)
	if err != nil {
		return fileFail(err.Error())
	}
	st, err := os.Lstat(from)
	if err != nil {
		return fileFail("source missing: " + err.Error())
	}
	if st.IsDir() {
		return fileFail("source is a directory")
	}
	dir := filepath.Dir(to)
	if err := os.MkdirAll(dir, 0755); err != nil {
		return fileFail("mkdir failed: " + err.Error())
	}
	if err := os.Rename(from, to); err == nil {
		return proto.FileOpResultPayload{Status: "ok", Size: st.Size()}
	}
	// 跨分区/跨挂载点回退：同目录临时文件拷贝后再原子 rename
	src, err := os.Open(from)
	if err != nil {
		return fileFail("open source failed: " + err.Error())
	}
	defer src.Close()
	tmp, err := os.CreateTemp(dir, ".panel-replace-*")
	if err != nil {
		return fileFail("temp file failed: " + err.Error())
	}
	tmpName := tmp.Name()
	cleanup := func() { _ = os.Remove(tmpName) }
	if _, err := io.Copy(tmp, src); err != nil {
		_ = tmp.Close()
		cleanup()
		return fileFail("copy failed: " + err.Error())
	}
	if err := tmp.Chmod(st.Mode().Perm()); err != nil {
		_ = tmp.Close()
		cleanup()
		return fileFail("chmod failed: " + err.Error())
	}
	if err := tmp.Close(); err != nil {
		cleanup()
		return fileFail("close failed: " + err.Error())
	}
	if err := os.Rename(tmpName, to); err != nil {
		cleanup()
		return fileFail("replace rename failed: " + err.Error())
	}
	_ = os.Remove(from)
	return proto.FileOpResultPayload{Status: "ok", Size: st.Size()}
}

// buildSortedDirEntries 把目录项排序并转成 FileEntry。
// 历史签名（两参数）保留为包装，供既有调用点（project_files.go / 单测）兼容；
// dir 为空时不做 Readlink，软链接标记依赖 Mode 但仍可识别。
func buildSortedDirEntries(items []os.DirEntry, includeStat bool) ([]proto.FileEntry, bool) {
	return buildSortedDirEntriesIn(items, "", includeStat)
}

// buildSortedDirEntriesIn 增加 dir 参数：对软链接条目设置 IsSymlink 并读取
// LinkTarget（安全截断到 512 字节）。软链接即使指向目录也保持 IsSymlink=true，
// 便于前端与普通目录区分；entry.Dir 仍沿用 item.IsDir() 的语义。
func buildSortedDirEntriesIn(items []os.DirEntry, dir string, includeStat bool) ([]proto.FileEntry, bool) {
	sort.Slice(items, func(i, j int) bool {
		di, dj := items[i].IsDir(), items[j].IsDir()
		if di != dj {
			return di // 目录在前
		}
		return items[i].Name() < items[j].Name()
	})

	truncated := len(items) > fileMaxEntries
	if truncated {
		items = items[:fileMaxEntries]
	}

	entries := make([]proto.FileEntry, 0, len(items))
	for _, item := range items {
		entry := proto.FileEntry{Name: item.Name(), Dir: item.IsDir()}
		if includeStat {
			if info, err := item.Info(); err == nil {
				entry.Size = info.Size()
				entry.Mode = info.Mode().String()
				entry.ModTime = info.ModTime()
			}
		} else {
			entry.Mode = item.Type().String()
		}
		if item.Type()&os.ModeSymlink != 0 {
			entry.IsSymlink = true
			if dir != "" {
				if target, err := os.Readlink(filepath.Join(dir, item.Name())); err == nil {
					entry.LinkTarget = truncateLinkTarget(target)
				}
			}
		}
		entries = append(entries, entry)
	}
	return entries, truncated
}

// truncateLinkTarget 按字节安全截断软链接目标，避免超长路径放大 WS 包。
func truncateLinkTarget(s string) string {
	const max = 512
	if len(s) <= max {
		return s
	}
	return s[:max]
}

func fileOpList(raw string) proto.FileOpResultPayload {
	path, err := cleanFilePath(raw)
	if err != nil {
		return fileFail(err.Error())
	}
	st, err := os.Lstat(path)
	if err != nil {
		return fileFail("stat failed: " + err.Error())
	}
	if !st.IsDir() {
		return fileFail("not a directory")
	}
	dirents, err := os.ReadDir(path)
	if err != nil {
		return fileFail("readdir failed: " + err.Error())
	}
	entries, truncated := buildSortedDirEntriesIn(dirents, path, true)
	return proto.FileOpResultPayload{Status: "ok", Entries: entries, Truncated: truncated}
}

func fileOpRead(raw string) proto.FileOpResultPayload {
	path, err := cleanFilePath(raw)
	if err != nil {
		return fileFail(err.Error())
	}
	st, err := os.Stat(path)
	if err != nil {
		return fileFail("stat failed: " + err.Error())
	}
	if st.IsDir() {
		return fileFail("not a regular file")
	}
	f, err := os.Open(path)
	if err != nil {
		return fileFail("open failed: " + err.Error())
	}
	defer f.Close()
	// 多读 1 字节探测超限；超限直接拒绝（下载大文件不在本功能范围）。
	buf := make([]byte, fileMaxContent+1)
	n, err := io.ReadFull(f, buf)
	if err != nil && err != io.EOF && err != io.ErrUnexpectedEOF {
		return fileFail("read failed: " + err.Error())
	}
	if n > fileMaxContent {
		return fileFail(errFileTooLarge.Error())
	}
	mod := st.ModTime()
	return proto.FileOpResultPayload{
		Status: "ok", Size: st.Size(), Mode: st.Mode().String(), ModTime: &mod,
		ContentB64: base64.StdEncoding.EncodeToString(buf[:n]),
	}
}

func fileOpWrite(raw, contentB64 string) proto.FileOpResultPayload {
	path, err := cleanFilePath(raw)
	if err != nil {
		return fileFail(err.Error())
	}
	rawBytes, err := base64.StdEncoding.DecodeString(contentB64)
	if err != nil {
		return fileFail("bad base64 content")
	}
	if len(rawBytes) > fileMaxContent {
		return fileFail(errFileTooLarge.Error())
	}
	// 原子写：同目录临时文件 + rename，中途失败不损坏原文件。
	mode := os.FileMode(0644)
	if st, err := os.Lstat(path); err == nil {
		if st.Mode()&os.ModeSymlink != 0 {
			return fileFail("refusing to overwrite a symlink")
		}
		if st.IsDir() {
			return fileFail("target is a directory")
		}
		mode = st.Mode().Perm()
	}
	dir := filepath.Dir(path)
	tmp, err := os.CreateTemp(dir, ".panel-write-*")
	if err != nil {
		return fileFail("temp file failed: " + err.Error())
	}
	tmpName := tmp.Name()
	cleanup := func() { _ = os.Remove(tmpName) }
	if _, err = tmp.Write(rawBytes); err != nil {
		tmp.Close()
		cleanup()
		return fileFail("write failed: " + err.Error())
	}
	if err = tmp.Chmod(mode); err != nil {
		tmp.Close()
		cleanup()
		return fileFail("chmod failed: " + err.Error())
	}
	if err = tmp.Close(); err != nil {
		cleanup()
		return fileFail("close failed: " + err.Error())
	}
	if err = os.Rename(tmpName, path); err != nil {
		cleanup()
		return fileFail("rename failed: " + err.Error())
	}
	st, err := os.Lstat(path)
	if err != nil {
		return fileFail("post-stat failed: " + err.Error())
	}
	mod := st.ModTime()
	return proto.FileOpResultPayload{Status: "ok", Size: st.Size(), Mode: st.Mode().String(), ModTime: &mod}
}

func fileOpMkdir(raw string) proto.FileOpResultPayload {
	path, err := cleanFilePath(raw)
	if err != nil {
		return fileFail(err.Error())
	}
	if err := os.Mkdir(path, 0755); err != nil {
		return fileFail("mkdir failed: " + err.Error())
	}
	return proto.FileOpResultPayload{Status: "ok"}
}

func fileOpRename(raw, raw2 string) proto.FileOpResultPayload {
	from, err := cleanFilePath(raw)
	if err != nil {
		return fileFail(err.Error())
	}
	to, err := cleanFilePath(raw2)
	if err != nil {
		return fileFail(err.Error())
	}
	if _, err := os.Lstat(from); err != nil {
		return fileFail("source missing")
	}
	if _, err := os.Lstat(to); err == nil {
		return fileFail("target already exists")
	}
	if err := os.Rename(from, to); err != nil {
		return fileFail("rename failed: " + err.Error())
	}
	return proto.FileOpResultPayload{Status: "ok"}
}

// fileOpDelete 仅删文件或空目录：递归删除交给用户在终端显式执行，
// 面板按钮误触不应有能力清空整个目录树。
func fileOpDelete(raw string) proto.FileOpResultPayload {
	path, err := cleanFilePath(raw)
	if err != nil {
		return fileFail(err.Error())
	}
	if path == "/" {
		return fileFail("refusing to delete /")
	}
	if err := os.Remove(path); err != nil {
		return fileFail("delete failed: " + err.Error())
	}
	return proto.FileOpResultPayload{Status: "ok"}
}
