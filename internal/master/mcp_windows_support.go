package master

import (
	"fmt"
	"path"
	"strings"
)

// Validate paths for the remote filesystem, not the OS running Master.
func mcpAbsolutePath(p string) bool {
	return strings.HasPrefix(p, "/") || mcpWindowsPath(p)
}

func mcpWindowsPath(p string) bool {
	return len(p) >= 3 && ((p[0] >= 'a' && p[0] <= 'z') || (p[0] >= 'A' && p[0] <= 'Z')) && p[1] == ':' && (p[2] == '/' || p[2] == '\\')
}

func mcpParent(p string) string {
	if mcpWindowsPath(p) {
		dir := path.Dir(strings.ReplaceAll(p, "\\", "/"))
		if len(dir) == 2 {
			return dir + "/"
		}
		return dir
	}
	return path.Dir(p)
}

func psLiteral(s string) string {
	return "'" + strings.ReplaceAll(s, "'", "''") + "'"
}

func (a *App) mcpWindows(serverID string) bool {
	var s Server
	return a.DB.Select("os").Where("id = ?", serverID).First(&s).Error == nil &&
		strings.HasPrefix(strings.ToLower(strings.TrimSpace(s.OS)), "windows")
}

func mcpWindowsCommandCwd(command, cwd string) string {
	if cwd == "" {
		return command
	}
	return "Set-Location -LiteralPath " + psLiteral(cwd) + " -ErrorAction Stop\n" + command
}

const mcpWindowsWalk = `
function Get-ProjectFiles($dir, $depth) {
    foreach ($item in Get-ChildItem -LiteralPath $dir -Force -ErrorAction Stop) {
        if ($item.Name -in @('.git','node_modules','__pycache__','.venv','venv','dist','build','.next')) { continue }
        $item
        if ($item.PSIsContainer -and $depth -gt 1 -and -not ($item.Attributes -band [IO.FileAttributes]::ReparsePoint)) {
            Get-ProjectFiles $item.FullName ($depth - 1)
        }
    }
}
`

func mcpWindowsOverview(dir string, depth int) string {
	return "$ErrorActionPreference = 'Stop'\n$root = " + psLiteral(dir) + "\n" + mcpWindowsWalk + fmt.Sprintf(`
Set-Location -LiteralPath $root
Write-Output '=== FILE TREE (depth <= %d) ==='
Get-ProjectFiles $root %d | Select-Object -First 250 | ForEach-Object { $_.FullName.Substring($root.TrimEnd('\','/').Length + 1) }
Write-Output '=== GIT STATUS & RECENT COMMITS ==='
if (Get-Command git -ErrorAction SilentlyContinue) {
    git -C $root rev-parse --is-inside-work-tree
    if ($LASTEXITCODE -eq 0) {
        git -C $root -c core.quotepath=false status -s
        git -C $root log -n 5 --oneline
        exit $LASTEXITCODE
    }
}
`, depth, depth)
}

func mcpWindowsSearch(dir, query string, isRegex bool, glob string, contextLines int) string {
	if glob == "" {
		glob = "*"
	}
	mode := " -SimpleMatch"
	if isRegex {
		mode = ""
	}
	return "$ErrorActionPreference = 'Stop'\n$root = " + psLiteral(dir) + "\n" + mcpWindowsWalk + fmt.Sprintf(`
$glob = %s
$pattern = %s
Get-ProjectFiles $root 2147483647 | Where-Object { -not $_.PSIsContainer -and $_.Name -like $glob } |
    ForEach-Object { Select-String -LiteralPath $_.FullName -Pattern $pattern%s -CaseSensitive -Context %d -ErrorAction SilentlyContinue } |
    Select-Object -First 80 | ForEach-Object { $s = $_.ToString(); if ($s.Length -gt 300) { $s.Substring(0,300) } else { $s } }
`, psLiteral(glob), psLiteral(query), mode, contextLines)
}

func mcpWindowsGit(dir, action, message string) string {
	prefix := "$ErrorActionPreference = 'Stop'\nSet-Location -LiteralPath " + psLiteral(dir) + "\n"
	switch action {
	case "status":
		return prefix + "git -c core.quotepath=false status -s\nif ($LASTEXITCODE -ne 0) { exit $LASTEXITCODE }\nWrite-Output '---'\ngit log -n 5 --oneline\nexit $LASTEXITCODE"
	case "diff":
		return prefix + "git -c core.quotepath=false diff | Select-Object -First 400\nexit $LASTEXITCODE"
	case "checkpoint":
		return prefix + "git add -A\nif ($LASTEXITCODE -ne 0) { exit $LASTEXITCODE }\ngit diff --cached --quiet\nif ($LASTEXITCODE -eq 0) { Write-Output 'Nothing to commit, working tree clean'; exit 0 }\nif ($LASTEXITCODE -ne 1) { exit $LASTEXITCODE }\ngit commit -m " + psLiteral(message) + "\nexit $LASTEXITCODE"
	case "rollback":
		return prefix + "git reset --hard HEAD\nif ($LASTEXITCODE -ne 0) { exit $LASTEXITCODE }\ngit status -s\nexit $LASTEXITCODE"
	}
	return ""
}

func mcpWindowsInspect(target string) string {
	return "$target = " + psLiteral(target) + `
if ($target -match '^\d{1,5}$') {
    $port = [int]$target
    if ($port -lt 1 -or $port -gt 65535) { throw 'Invalid port' }
    Write-Output "=== TCP $port ==="
    Get-NetTCPConnection -LocalPort $port -ErrorAction SilentlyContinue | Select-Object LocalAddress,LocalPort,State,OwningProcess | Format-Table -AutoSize
    Write-Output "=== UDP $port ==="
    Get-NetUDPEndpoint -LocalPort $port -ErrorAction SilentlyContinue | Select-Object LocalAddress,LocalPort,OwningProcess | Format-Table -AutoSize
    exit 0
}
$services = @(Get-Service | Where-Object { $_.Name -eq $target -or $_.DisplayName -eq $target })
if ($services.Count) { $services | Select-Object Name,DisplayName,Status,StartType | Format-List; exit 0 }
Get-Process | Where-Object { $_.ProcessName -eq $target } | Select-Object Id,ProcessName,CPU,WorkingSet | Format-Table -AutoSize
exit 0`
}
