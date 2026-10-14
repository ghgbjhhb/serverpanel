# 单二进制面板启动脚本：直接运行 master 二进制（免 Docker/本机可用）。
# 已在运行时直接退出，避免重复起进程抢端口。
Set-Location $PSScriptRoot
$port = 18080
try {
  $tcp = New-Object Net.Sockets.TcpClient
  $iar = $tcp.BeginConnect('127.0.0.1', $port, $null, $null)
  if ($iar.AsyncWaitHandle.WaitOne(1500) -and $tcp.Connected) { $tcp.Close(); exit 0 }
  $tcp.Close()
} catch { }
if (Get-Process server-panel-master -ErrorAction SilentlyContinue) { exit 0 }
$env:JWT_SECRET = (Get-Content "$PSScriptRoot\JWT_SECRET.txt" -Raw).Trim()
$env:DATA_DIR = "$PSScriptRoot\data"
if (Test-Path "$PSScriptRoot\PUBLIC_BASE.txt") {
  $env:PUBLIC_BASE = (Get-Content "$PSScriptRoot\PUBLIC_BASE.txt" -Raw).Trim()
}
$exe = Join-Path $PSScriptRoot "server-panel-master.exe"
Start-Process -FilePath $exe `
  -ArgumentList '--listen', ":$port", '--data', (Join-Path $PSScriptRoot "data") `
  -WorkingDirectory $PSScriptRoot `
  -WindowStyle Hidden `
  -RedirectStandardOutput (Join-Path $PSScriptRoot "master.log") `
  -RedirectStandardError (Join-Path $PSScriptRoot "master.err.log")
