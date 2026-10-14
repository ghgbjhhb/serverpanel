package agent

import (
	"encoding/base64"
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

// 文件管理（proto 0.5.0）：浏览/读/写/建目录/改名/删除。
// 安全边界：全部走 Go os 调用，不经 shell（无注入面）；路径必须绝对且
// Clean 后不升级目录层级；单文件内容上限 2MB（base64 传输）。
// 授权模型与 exec 通道一致——Agent 本就以 root 跑 Master 下发的任意脚本，
// 文件管理是同一信任级别下的便捷界面，不引入新的提权面。

const (
	fileMaxContent = 2 << 20  // 单文件内容上限 2MB（解码后）
	fileMaxEntries = 2000     // 单目录列出条目上限
	fileOpTimeout  = 15 * time.Second
)

var errFileTooLarge = errors.New("file exceeds 2MB limit")
var errFileBadPath = errors.New("path must be absolute")

// fileOpSem 限制并发文件操作数（file op 可能因 Stat/Read 阻塞），避免单条
// 长连接下洪泛的 trace 在 Agent 侧累积成百上千的句柄/buffer。
var fileOpSem = make(chan struct{}, 8)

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

// HandleFileOp 执行文件操作并经 trace 回传；同步执行（操作都很轻），
// 由调用方 goroutine 运行，不阻塞读循环。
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
	default:
		return fileFail("unknown op")
	}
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
	sort.Slice(dirents, func(i, j int) bool {
		di, dj := dirents[i].IsDir(), dirents[j].IsDir()
		if di != dj {
			return di // 目录在前
		}
		return dirents[i].Name() < dirents[j].Name()
	})
	truncated := false
	if len(dirents) > fileMaxEntries {
		dirents = dirents[:fileMaxEntries]
		truncated = true
	}
	entries := make([]proto.FileEntry, 0, len(dirents))
	for _, de := range dirents {
		info, err := de.Info()
		size, mod := int64(0), time.Time{}
		if err == nil {
			size, mod = info.Size(), info.ModTime()
		}
		entries = append(entries, proto.FileEntry{
			Name: de.Name(), Size: size, Dir: de.IsDir(), ModTime: mod,
		})
	}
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
