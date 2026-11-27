package agent

import (
	"encoding/base64"
	"io"
	"os"
	"path/filepath"
	"sort"

	"github.com/example/server-panel/internal/proto"
)

// The project credential can only read files through an OS-enforced root.
// Never resolve the requested path and reopen it outside the root.
func projectFileOp(p proto.FileOpPayload) proto.FileOpResultPayload {
	rootPath, err := cleanFilePath(p.Path)
	if err != nil || !filepath.IsLocal(p.Path2) {
		return fileFail("invalid project path")
	}
	root, err := os.OpenRoot(rootPath)
	if err != nil {
		return fileFail("open project root: " + err.Error())
	}
	defer root.Close()
	st, err := root.Stat(p.Path2)
	if err != nil {
		return fileFail(err.Error())
	}
	if !st.IsDir() && !st.Mode().IsRegular() {
		return fileFail("project entry is not a regular file or directory")
	}
	f, err := root.Open(p.Path2)
	if err != nil {
		return fileFail("open project entry: " + err.Error())
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return fileFail(err.Error())
	}
	switch p.Op {
	case "project_list":
		if !info.IsDir() {
			return fileFail("not a directory")
		}
		items, err := f.ReadDir(fileMaxEntries + 1)
		if err != nil && err != io.EOF {
			return fileFail(err.Error())
		}
		truncated := len(items) > fileMaxEntries
		if truncated {
			items = items[:fileMaxEntries]
		}
		sort.Slice(items, func(i, j int) bool {
			if items[i].IsDir() != items[j].IsDir() {
				return items[i].IsDir()
			}
			return items[i].Name() < items[j].Name()
		})
		entries := make([]proto.FileEntry, 0, len(items))
		for _, entry := range items {
			entries = append(entries, proto.FileEntry{Name: entry.Name(), Dir: entry.IsDir(), Mode: entry.Type().String()})
		}
		return proto.FileOpResultPayload{Status: "ok", Entries: entries, Truncated: truncated}
	case "project_read":
		if !info.Mode().IsRegular() || info.Size() > fileMaxContent {
			return fileFail("project reads require a regular file up to 5 MiB")
		}
		raw, err := io.ReadAll(io.LimitReader(f, fileMaxContent+1))
		if err != nil {
			return fileFail(err.Error())
		}
		if len(raw) > fileMaxContent {
			return fileFail(errFileTooLarge.Error())
		}
		return proto.FileOpResultPayload{Status: "ok", ContentB64: base64.StdEncoding.EncodeToString(raw), Size: int64(len(raw))}
	}
	return fileFail("unsupported project operation")
}
