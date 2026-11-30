package agent

import (
	"archive/tar"
	"archive/zip"
	"compress/gzip"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"syscall"

	"github.com/example/server-panel/internal/proto"
)

// 二期原生文件操作：copy / move / archive / extract。
// 全部使用 Go 标准库，零 shell；所有路径沿用 cleanFilePath 的绝对+Clean 校验。
const (
	fileCopyMaxBytes    = 512 << 20 // 单次复制总字节上限 512MB
	fileArchiveMaxBytes = 256 << 20 // 打包输入总字节上限 256MB
	fileExtractMaxBytes = 256 << 20 // 解压总字节上限 256MB（防 Zip Bomb）
	fileExtractMaxCount = 5000      // 解压条目数上限
)

// walkItem 是待复制/打包的一个条目；name 是相对于目标根的斜杠路径（目录条目可为空）。
type walkItem struct {
	src  string
	name string
	info os.FileInfo
	dir  bool
}

// isPathWithin 判断 child 是否等于 parent 或位于 parent 子树内（用于阻止目录自我嵌套）。
func isPathWithin(parent, child string) bool {
	parent, child = filepath.Clean(parent), filepath.Clean(child)
	if parent == child {
		return true
	}
	rel, err := filepath.Rel(parent, child)
	if err != nil {
		return false
	}
	return rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

// isCrossDeviceErr 识别跨分区/跨卷错误。Windows 由卷名差异判定，Unix 用 EXDEV。
func isCrossDeviceErr(err error, src, dst string) bool {
	if filepath.VolumeName(src) != filepath.VolumeName(dst) {
		return true
	}
	return errors.Is(err, syscall.EXDEV)
}

// collectTree 收集 root 下的普通文件与目录，跳过一切软链接（不跟随）。
// prefix 是 root 在结果中的名字前缀；total 累加普通文件字节数并受 limit 约束。
func collectTree(root, prefix string, items *[]walkItem, total *int64, limit int64) error {
	st, err := os.Lstat(root)
	if err != nil {
		return err
	}
	if st.Mode()&os.ModeSymlink != 0 {
		return nil // 跳过软链接，绝不跟随
	}
	if !st.IsDir() {
		if !st.Mode().IsRegular() {
			return nil
		}
		if st.Size() > limit-*total {
			return errors.New("total size exceeds limit")
		}
		*total += st.Size()
		*items = append(*items, walkItem{src: root, name: prefix, info: st})
		return nil
	}
	*items = append(*items, walkItem{src: root, name: prefix, info: st, dir: true})
	return filepath.WalkDir(root, func(p string, d os.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if p == root {
			return nil
		}
		if d.Type()&os.ModeSymlink != 0 {
			return nil
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(root, p)
		if err != nil {
			return err
		}
		name := filepath.Join(prefix, rel)
		if info.IsDir() {
			*items = append(*items, walkItem{src: p, name: name, info: info, dir: true})
			return nil
		}
		if !info.Mode().IsRegular() {
			return nil
		}
		if info.Size() > limit-*total {
			return errors.New("total size exceeds limit")
		}
		*total += info.Size()
		*items = append(*items, walkItem{src: p, name: name, info: info})
		return nil
	})
}

// copyOne 复制单个普通文件；写入时再次用预算截断读取，防止扫描后被放大。
func copyOne(src, dst string, info os.FileInfo, budget *int64) error {
	if st, err := os.Lstat(dst); err == nil {
		if st.Mode()&os.ModeSymlink != 0 {
			return errors.New("refusing to overwrite a symlink")
		}
		if st.IsDir() {
			return errors.New("target is a directory")
		}
	}
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenFile(dst, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, info.Mode().Perm())
	if err != nil {
		return err
	}
	n, err := io.Copy(out, io.LimitReader(in, *budget+1))
	if cerr := out.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return err
	}
	if n > *budget {
		return errors.New("copy size limit exceeded")
	}
	*budget -= n
	return nil
}

// fileOpCopy 递归复制文件或目录；拒绝源/目标软链接与自我嵌套；总字节上限 512MB。
func fileOpCopy(srcRaw, dstRaw string) proto.FileOpResultPayload {
	src, err := cleanFilePath(srcRaw)
	if err != nil {
		return fileFail(err.Error())
	}
	dst, err := cleanFilePath(dstRaw)
	if err != nil {
		return fileFail(err.Error())
	}
	st, err := os.Lstat(src)
	if err != nil {
		return fileFail("source missing: " + err.Error())
	}
	if st.Mode()&os.ModeSymlink != 0 {
		return fileFail("refusing to copy a symlink")
	}
	if st.IsDir() && isPathWithin(src, dst) {
		return fileFail("cannot copy a directory into itself")
	}
	if ds, err := os.Lstat(dst); err == nil {
		if ds.Mode()&os.ModeSymlink != 0 {
			return fileFail("refusing to overwrite a symlink")
		}
		if ds.IsDir() != st.IsDir() {
			return fileFail("source/target type mismatch")
		}
	}

	var items []walkItem
	var total int64
	if err := collectTree(src, "", &items, &total, fileCopyMaxBytes); err != nil {
		return fileFail("copy pre-scan failed: " + err.Error())
	}
	var budget int64 = fileCopyMaxBytes
	for _, it := range items {
		target := filepath.Join(dst, it.name)
		if it.dir {
			if err := os.MkdirAll(target, 0755); err != nil {
				return fileFail("mkdir failed: " + err.Error())
			}
			continue
		}
		if err := os.MkdirAll(filepath.Dir(target), 0755); err != nil {
			return fileFail("mkdir failed: " + err.Error())
		}
		if err := copyOne(it.src, target, it.info, &budget); err != nil {
			return fileFail("copy failed: " + err.Error())
		}
	}
	return proto.FileOpResultPayload{Status: "ok", Size: total}
}

// fileOpMove 先 os.Rename；跨分区(EXDEV)失败时回退为复制后删除源。
func fileOpMove(srcRaw, dstRaw string) proto.FileOpResultPayload {
	src, err := cleanFilePath(srcRaw)
	if err != nil {
		return fileFail(err.Error())
	}
	dst, err := cleanFilePath(dstRaw)
	if err != nil {
		return fileFail(err.Error())
	}
	st, err := os.Lstat(src)
	if err != nil {
		return fileFail("source missing: " + err.Error())
	}
	if st.Mode()&os.ModeSymlink != 0 {
		return fileFail("refusing to move a symlink")
	}
	if st.IsDir() && isPathWithin(src, dst) {
		return fileFail("cannot move a directory into itself")
	}
	if err := os.Rename(src, dst); err == nil {
		return proto.FileOpResultPayload{Status: "ok", Size: st.Size()}
	} else if !isCrossDeviceErr(err, src, dst) {
		return fileFail("rename failed: " + err.Error())
	}
	// 跨分区回退：先完整复制，成功后才删除源。
	res := fileOpCopy(srcRaw, dstRaw)
	if res.Status != "ok" {
		return res
	}
	if st.IsDir() {
		err = os.RemoveAll(src)
	} else {
		err = os.Remove(src)
	}
	if err != nil {
		return fileFail("copy ok but remove source failed: " + err.Error())
	}
	return proto.FileOpResultPayload{Status: "ok", Size: st.Size()}
}

// writeZip 将条目写入 zip；目录以 '/' 结尾，软链接已在收集阶段跳过。
func writeZip(items []walkItem, w io.Writer) error {
	zw := zip.NewWriter(w)
	for _, it := range items {
		name := filepath.ToSlash(it.name)
		h := &zip.FileHeader{Name: name, Method: zip.Deflate}
		if it.dir {
			if !strings.HasSuffix(h.Name, "/") {
				h.Name += "/"
			}
		}
		h.SetMode(it.info.Mode())
		entry, err := zw.CreateHeader(h)
		if err != nil {
			_ = zw.Close()
			return err
		}
		if it.dir {
			continue
		}
		in, err := os.Open(it.src)
		if err != nil {
			_ = zw.Close()
			return err
		}
		_, err = io.Copy(entry, in)
		cerr := in.Close()
		if err == nil {
			err = cerr
		}
		if err != nil {
			_ = zw.Close()
			return err
		}
	}
	return zw.Close()
}

// writeTarGz 将条目写入 tar.gz。
func writeTarGz(items []walkItem, w io.Writer) error {
	gw := gzip.NewWriter(w)
	tw := tar.NewWriter(gw)
	for _, it := range items {
		h, err := tar.FileInfoHeader(it.info, "")
		if err != nil {
			_ = tw.Close()
			_ = gw.Close()
			return err
		}
		name := filepath.ToSlash(it.name)
		if it.dir && !strings.HasSuffix(name, "/") {
			name += "/"
		}
		h.Name = name
		if err := tw.WriteHeader(h); err != nil {
			_ = tw.Close()
			_ = gw.Close()
			return err
		}
		if it.dir {
			continue
		}
		in, err := os.Open(it.src)
		if err != nil {
			_ = tw.Close()
			_ = gw.Close()
			return err
		}
		_, err = io.Copy(tw, in)
		cerr := in.Close()
		if err == nil {
			err = cerr
		}
		if err != nil {
			_ = tw.Close()
			_ = gw.Close()
			return err
		}
	}
	if err := tw.Close(); err != nil {
		_ = gw.Close()
		return err
	}
	return gw.Close()
}

// fileOpArchive 按目标后缀选择 zip（默认）/ tar.gz；srcRaw 可为单路径或 \n 分隔的多绝对路径。
func fileOpArchive(srcRaw, dstRaw string) proto.FileOpResultPayload {
	dst, err := cleanFilePath(dstRaw)
	if err != nil {
		return fileFail(err.Error())
	}
	var roots []string
	seen := make(map[string]bool)
	for _, line := range strings.Split(srcRaw, "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		p, err := cleanFilePath(line)
		if err != nil {
			return fileFail(err.Error())
		}
		if !seen[p] {
			seen[p] = true
			roots = append(roots, p)
		}
	}
	if len(roots) == 0 {
		return fileFail("no source paths")
	}
	var items []walkItem
	var total int64
	for _, root := range roots {
		if err := collectTree(root, filepath.Base(root), &items, &total, fileArchiveMaxBytes); err != nil {
			return fileFail("archive pre-scan failed: " + err.Error())
		}
	}
	if err := os.MkdirAll(filepath.Dir(dst), 0755); err != nil {
		return fileFail("mkdir failed: " + err.Error())
	}
	mode := os.FileMode(0600)
	if st, err := os.Lstat(dst); err == nil {
		if !st.Mode().IsRegular() {
			return fileFail("archive target must be a regular file")
		}
		mode = st.Mode().Perm()
	} else if !os.IsNotExist(err) {
		return fileFail("stat archive target failed: " + err.Error())
	}
	f, err := os.CreateTemp(filepath.Dir(dst), ".panel-archive-*")
	if err != nil {
		return fileFail("create archive failed: " + err.Error())
	}
	tmp := f.Name()
	defer os.Remove(tmp)
	lower := strings.ToLower(dst)
	isTarGz := strings.HasSuffix(lower, ".tar.gz") || strings.HasSuffix(lower, ".tgz")
	if isTarGz {
		err = writeTarGz(items, f)
	} else {
		err = writeZip(items, f)
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return fileFail("archive failed: " + err.Error())
	}
	if err := os.Chmod(tmp, mode); err != nil {
		return fileFail("chmod archive failed: " + err.Error())
	}
	if err := os.Rename(tmp, dst); err != nil {
		return fileFail("replace archive failed: " + err.Error())
	}
	st, err := os.Stat(dst)
	if err != nil {
		return fileFail("stat archive failed: " + err.Error())
	}
	return proto.FileOpResultPayload{Status: "ok", Size: st.Size()}
}

// safeJoin 严格清洗归档条目名：拒绝绝对路径、盘符、UNC、任何 ".." 段，
// 并要求 Join 后仍严格落在 dstDir 子树内（防 ZipSlip，含 Windows 反斜杠变体）。
func safeJoin(dstDir, name string) (string, error) {
	if name == "" {
		return "", errors.New("empty entry name")
	}
	n := strings.ReplaceAll(name, "\\", "/")
	if strings.HasPrefix(n, "/") || filepath.IsAbs(n) || filepath.VolumeName(filepath.FromSlash(n)) != "" {
		return "", fmt.Errorf("unsafe entry path: %q", name)
	}
	for _, seg := range strings.Split(n, "/") {
		if seg == ".." {
			return "", fmt.Errorf("unsafe entry path: %q", name)
		}
	}
	target := filepath.Join(dstDir, filepath.FromSlash(filepath.Clean(n)))
	rel, err := filepath.Rel(dstDir, target)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) || filepath.IsAbs(rel) {
		return "", fmt.Errorf("unsafe entry path: %q", name)
	}
	return target, nil
}

// writeExtracted 写出单个解压文件：拒绝覆盖软链接，按 size 限额读取并核对实际字节数。
func writeExtracted(target string, r io.Reader, size, budget int64) error {
	if size > budget {
		return errors.New("extract size limit exceeded")
	}
	if st, err := os.Lstat(target); err == nil {
		if st.Mode()&os.ModeSymlink != 0 {
			return errors.New("refusing to overwrite a symlink")
		}
		if st.IsDir() {
			return errors.New("entry conflicts with an existing directory")
		}
	}
	if err := os.MkdirAll(filepath.Dir(target), 0755); err != nil {
		return err
	}
	out, err := os.OpenFile(target, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0644)
	if err != nil {
		return err
	}
	n, err := io.Copy(out, io.LimitReader(r, size))
	if cerr := out.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return err
	}
	if n != size {
		return errors.New("truncated archive entry")
	}
	return nil
}

// extractZip 先完整校验全部条目（路径安全/类型/大小/数量/总预算），再落盘。
func extractZip(f *os.File, dstDir string) proto.FileOpResultPayload {
	st, err := f.Stat()
	if err != nil {
		return fileFail("stat archive failed: " + err.Error())
	}
	zr, err := zip.NewReader(f, st.Size())
	if err != nil {
		return fileFail("open zip failed: " + err.Error())
	}
	if len(zr.File) > fileExtractMaxCount {
		return fileFail("too many entries")
	}
	if err := os.MkdirAll(dstDir, 0755); err != nil {
		return fileFail("mkdir failed: " + err.Error())
	}
	type planned struct {
		zf     *zip.File
		target string
		dir    bool
	}
	plan := make([]planned, 0, len(zr.File))
	var budget int64 = fileExtractMaxBytes
	for _, zf := range zr.File {
		name := zf.Name
		target, err := safeJoin(dstDir, name)
		if err != nil {
			return fileFail(err.Error())
		}
		mode := zf.Mode()
		if mode&os.ModeSymlink != 0 || mode&os.ModeDevice != 0 || mode&os.ModeNamedPipe != 0 || mode&os.ModeSocket != 0 {
			return fileFail("unsupported entry type: " + name)
		}
		dir := strings.HasSuffix(name, "/") || zf.FileInfo().IsDir()
		if dir {
			plan = append(plan, planned{zf: zf, target: target, dir: true})
			continue
		}
		size := int64(zf.UncompressedSize64)
		if size < 0 || size > budget {
			return fileFail("extract size limit exceeded")
		}
		budget -= size
		plan = append(plan, planned{zf: zf, target: target})
	}
	var written int64
	for _, p := range plan {
		if p.dir {
			if err := os.MkdirAll(p.target, 0755); err != nil {
				return fileFail("mkdir failed: " + err.Error())
			}
			continue
		}
		r, err := p.zf.Open()
		if err != nil {
			return fileFail("open entry failed: " + err.Error())
		}
		size := int64(p.zf.UncompressedSize64)
		err = writeExtracted(p.target, r, size, size)
		_ = r.Close()
		if err != nil {
			return fileFail("extract failed: " + err.Error())
		}
		written += size
	}
	return proto.FileOpResultPayload{Status: "ok", Size: written}
}

// extractTarGz 流式解压 tar.gz，逐条校验路径/类型/数量/预算。
func extractTarGz(f *os.File, dstDir string) proto.FileOpResultPayload {
	gz, err := gzip.NewReader(f)
	if err != nil {
		return fileFail("open gzip failed: " + err.Error())
	}
	defer gz.Close()
	tr := tar.NewReader(gz)
	if err := os.MkdirAll(dstDir, 0755); err != nil {
		return fileFail("mkdir failed: " + err.Error())
	}
	var budget int64 = fileExtractMaxBytes
	var written int64
	count := 0
	for {
		h, err := tr.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return fileFail("read tar failed: " + err.Error())
		}
		count++
		if count > fileExtractMaxCount {
			return fileFail("too many entries")
		}
		target, err := safeJoin(dstDir, h.Name)
		if err != nil {
			return fileFail(err.Error())
		}
		switch h.Typeflag {
		case tar.TypeDir:
			if err := os.MkdirAll(target, 0755); err != nil {
				return fileFail("mkdir failed: " + err.Error())
			}
			continue
		case tar.TypeReg, tar.TypeRegA:
		default:
			// 软链接、硬链接、设备、管道等一律拒绝。
			return fileFail("unsupported entry type: " + h.Name)
		}
		if h.Size < 0 {
			return fileFail("invalid entry size")
		}
		if err := writeExtracted(target, tr, h.Size, budget); err != nil {
			return fileFail("extract failed: " + err.Error())
		}
		budget -= h.Size
		written += h.Size
	}
	return proto.FileOpResultPayload{Status: "ok", Size: written}
}

// fileOpExtract 按后缀自动识别 zip / tar.gz / tgz，解压到 dstDirRaw。
func fileOpExtract(srcRaw, dstDirRaw string) proto.FileOpResultPayload {
	src, err := cleanFilePath(srcRaw)
	if err != nil {
		return fileFail(err.Error())
	}
	dstDir, err := cleanFilePath(dstDirRaw)
	if err != nil {
		return fileFail(err.Error())
	}
	f, err := os.Open(src)
	if err != nil {
		return fileFail("open archive failed: " + err.Error())
	}
	defer f.Close()
	lower := strings.ToLower(src)
	if strings.HasSuffix(lower, ".tar.gz") || strings.HasSuffix(lower, ".tgz") {
		return extractTarGz(f, dstDir)
	}
	return extractZip(f, dstDir)
}
