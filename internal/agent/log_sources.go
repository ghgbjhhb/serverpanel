package agent

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"time"

	"github.com/example/server-panel/internal/proto"
)

// 日志源自动发现：总超时 8 秒，所有外部命令均使用固定参数（无 shell 拼接），
// 解析函数为纯函数，便于单测覆盖注入与边界情况。

const (
	logSourcesTimeout       = 8 * time.Second
	logSourcesCommandLimit  = 512 << 10 // 单个命令输出上限
	logSourcesMaxServices   = 200
	logSourcesMaxFiles      = 200
	logSourcesMaxContainers = 100
	logSourcesMaxChannels   = 100
)

// parseSystemdUnits 从 systemctl list-units --all --no-legend 的输出里提取单元名。
// 只接受 service 类型单元，按 logsNameAllow 过滤，去重排序并限量。
func parseSystemdUnits(output string) []string {
	seen := map[string]struct{}{}
	for _, line := range strings.Split(output, "\n") {
		fields := strings.Fields(line)
		if len(fields) < 4 {
			continue
		}
		name := fields[0]
		if !strings.HasSuffix(name, ".service") || !logsNameAllow.MatchString(name) {
			continue
		}
		seen[name] = struct{}{}
	}
	return sortedLimitedNames(seen, logSourcesMaxServices)
}

// parseDockerNames 从 docker ps -a --format {{.Names}} 的输出中提取容器名。
// 每个名字独立成行，严格白名单过滤，去重排序并限量。
func parseDockerNames(output string) []string {
	seen := map[string]struct{}{}
	for _, line := range strings.Split(output, "\n") {
		name := strings.TrimSpace(line)
		if name == "" || !logsNameAllow.MatchString(name) {
			continue
		}
		seen[name] = struct{}{}
	}
	return sortedLimitedNames(seen, logSourcesMaxContainers)
}

// parseEventChannels 从 wevtutil.exe el 的输出里提取事件通道名，把
// System/Application/Security 三个常见通道排在最前，其余按字典序，限量。
func parseEventChannels(output string) []string {
	seen := map[string]struct{}{}
	for _, line := range strings.Split(output, "\n") {
		name := strings.TrimSpace(line)
		if name == "" || len(name) > 128 || strings.ContainsAny(name, "\r\n\t;|&$`'\"<>\\/") {
			continue
		}
		seen[name] = struct{}{}
	}
	priority := []string{"System", "Application", "Security"}
	result := make([]string, 0, len(seen))
	for _, p := range priority {
		for name := range seen {
			if strings.EqualFold(name, p) {
				result = append(result, p)
				delete(seen, name)
				break
			}
		}
	}
	rest := make([]string, 0, len(seen))
	for name := range seen {
		rest = append(rest, name)
	}
	sort.Strings(rest)
	result = append(result, rest...)
	if len(result) > logSourcesMaxChannels {
		result = result[:logSourcesMaxChannels]
	}
	return result
}

func sortedLimitedNames(seen map[string]struct{}, limit int) []string {
	names := make([]string, 0, len(seen))
	for name := range seen {
		names = append(names, name)
	}
	sort.Strings(names)
	if len(names) > limit {
		names = names[:limit]
	}
	return names
}

// runLogSourcesCommand 执行固定参数的发现命令，输出截断至上限；失败/超时返回错误。
func runLogSourcesCommand(ctx context.Context, name string, args ...string) (string, error) {
	cmd := exec.CommandContext(ctx, name, args...)
	out, err := cmd.Output()
	if len(out) > logSourcesCommandLimit {
		out = out[:logSourcesCommandLimit]
	}
	return string(out), err
}

// DiscoverLogSources 采集本机可用日志源，总耗时不超过 logSourcesTimeout。
// Linux：systemd 单元 + /var/log 常规文件（限两层）+ docker 容器；
// Windows：wevtutil 事件通道（常见通道优先）。
func DiscoverLogSources() proto.LogSourcesResult {
	ctx, cancel := context.WithTimeout(context.Background(), logSourcesTimeout)
	defer cancel()
	if runtime.GOOS == "windows" {
		return discoverWindowsEventChannels(ctx)
	}
	return discoverLinuxLogSources(ctx)
}

func discoverLinuxLogSources(ctx context.Context) proto.LogSourcesResult {
	res := proto.LogSourcesResult{}
	if out, err := runLogSourcesCommand(ctx, "systemctl", "list-units", "--type=service", "--all", "--no-pager", "--no-legend"); err == nil {
		res.Services = parseSystemdUnits(out)
	} else {
		res.Error = "systemctl: " + err.Error()
	}
	res.Files = scanVarLogFiles()
	if _, err := exec.LookPath("docker"); err == nil {
		if out, err := runLogSourcesCommand(ctx, "docker", "ps", "-a", "--format", "{{.Names}}"); err == nil {
			res.Containers = parseDockerNames(out)
		}
	}
	return res
}

// scanVarLogFiles 扫描 /var/log 一层及常见子目录（深度<=2）的常规日志，
// 跳过目录、软链接与白名单外的文件名，最多返回 200 项。
func scanVarLogFiles() []string {
	root := "/var/log"
	entries, err := os.ReadDir(root)
	if err != nil {
		return nil
	}
	seen := map[string]struct{}{}
	for _, entry := range entries {
		full := filepath.Join(root, entry.Name())
		if entry.IsDir() {
			// 限定一层常见日志子目录（深度<=2），不递归到其他目录。
			switch entry.Name() {
			case "nginx", "apache2", "httpd", "mysql", "postgresql", "audit", "journal", "syslog", "packages", "apt", "cups", "samba":
			default:
				continue
			}
			sub, err := os.ReadDir(full)
			if err != nil {
				continue
			}
			for _, child := range sub {
				collectVarLogFile(full, child, seen)
				if len(seen) >= logSourcesMaxFiles {
					return sortedLimitedNames(seen, logSourcesMaxFiles)
				}
			}
			continue
		}
		collectVarLogFile(root, entry, seen)
		if len(seen) >= logSourcesMaxFiles {
			return sortedLimitedNames(seen, logSourcesMaxFiles)
		}
	}
	return sortedLimitedNames(seen, logSourcesMaxFiles)
}

func collectVarLogFile(dir string, entry os.DirEntry, seen map[string]struct{}) {
	if entry.IsDir() || entry.Type()&os.ModeSymlink != 0 {
		return
	}
	if !logsNameAllow.MatchString(entry.Name()) {
		return
	}
	full := filepath.Join(dir, entry.Name())
	info, err := os.Lstat(full)
	if err != nil || !info.Mode().IsRegular() {
		return
	}
	seen[full] = struct{}{}
}

func discoverWindowsEventChannels(ctx context.Context) proto.LogSourcesResult {
	res := proto.LogSourcesResult{}
	name, err := resolveWevtutilPath()
	if err != nil {
		res.Error = "wevtutil: " + err.Error()
		return res
	}
	out, err := runLogSourcesCommand(ctx, name, "el")
	if err != nil {
		res.Error = "wevtutil: " + err.Error()
		return res
	}
	res.Channels = parseEventChannels(out)
	return res
}
