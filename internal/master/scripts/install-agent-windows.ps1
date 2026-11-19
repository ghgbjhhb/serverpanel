[CmdletBinding()]
param(
    [Parameter(Mandatory=$true)][string]$Master,
    [Parameter(Mandatory=$true)][string]$Token,
    [Parameter(Mandatory=$true)][string]$ServerId
)
$ErrorActionPreference = 'Stop'
if (-not ([Security.Principal.WindowsPrincipal][Security.Principal.WindowsIdentity]::GetCurrent()).IsInRole([Security.Principal.WindowsBuiltInRole]::Administrator)) {
    throw 'Run this installer from an elevated PowerShell session.'
}
$uri = $null
if (-not [Uri]::TryCreate($Master, [UriKind]::Absolute, [ref]$uri) -or $uri.Scheme -notin @('http','https') -or $uri.UserInfo -or $uri.Query -or $uri.Fragment -or ($uri.AbsolutePath -ne '/')) {
    throw 'Master must be an HTTP(S) origin without a path, credentials, query, or fragment.'
}
if ([string]::IsNullOrWhiteSpace($Token) -or [string]::IsNullOrWhiteSpace($ServerId)) { throw 'Token and ServerId are required.' }
$arch = switch ([System.Runtime.InteropServices.RuntimeInformation]::OSArchitecture.ToString()) {
    'X64' { 'amd64' }
    'Arm64' { 'arm64' }
    default { throw 'Only Windows amd64 and arm64 are supported.' }
}
$dir = Join-Path $env:ProgramData 'ServerPanelAgent'
$exe = Join-Path $dir 'agent.exe'
$config = Join-Path $dir 'config.json'
$tokenPath = Join-Path $dir 'token'
$download = Join-Path $dir 'agent.download.exe'
$serviceName = 'ServerPanelAgent'
$existing = Get-CimInstance Win32_Service -Filter "Name='$serviceName'"
if ($existing -and $existing.PathName -notlike "`"$exe`"*") { throw 'An unrelated ServerPanelAgent service already exists.' }
[System.IO.Directory]::CreateDirectory($dir) | Out-Null
# Protect credentials before writing them. LocalSystem and built-in administrators only.
$acl = New-Object System.Security.AccessControl.DirectorySecurity
$acl.SetAccessRuleProtection($true, $false)
$inherit = [System.Security.AccessControl.InheritanceFlags]'ContainerInherit,ObjectInherit'
foreach ($sid in @('S-1-5-18', 'S-1-5-32-544')) {
    $identity = New-Object System.Security.Principal.SecurityIdentifier($sid)
    $rule = New-Object System.Security.AccessControl.FileSystemAccessRule($identity, 'FullControl', $inherit, 'None', 'Allow')
    $acl.AddAccessRule($rule)
}
Set-Acl -LiteralPath $dir -AclObject $acl
try {
    [Net.ServicePointManager]::SecurityProtocol = [Net.ServicePointManager]::SecurityProtocol -bor [Net.SecurityProtocolType]::Tls12
    Invoke-WebRequest -UseBasicParsing -Uri ($uri.GetLeftPart([UriPartial]::Authority) + "/dl/agent-windows-$arch.exe") -OutFile $download
    if ((Get-Item -LiteralPath $download).Length -lt 1024) { throw 'Downloaded Agent is unexpectedly small.' }
    if ($existing -and $existing.State -ne 'Stopped') {
        Stop-Service -Name $serviceName
        (Get-Service -Name $serviceName).WaitForStatus('Stopped', [TimeSpan]::FromSeconds(30))
    }
    Move-Item -LiteralPath $download -Destination $exe -Force
    $utf8 = New-Object System.Text.UTF8Encoding($false)
    [IO.File]::WriteAllText($tokenPath, $Token, $utf8)
    $json = @{ master = $uri.GetLeftPart([UriPartial]::Authority); server_id = $ServerId; token_file = $tokenPath } | ConvertTo-Json -Compress
    [IO.File]::WriteAllText($config, $json, $utf8)
    $binPath = '"' + $exe + '" -config "' + $config + '"'
    if (-not $existing) {
        New-Service -Name $serviceName -BinaryPathName $binPath -DisplayName 'Server Panel Agent' -StartupType Automatic | Out-Null
    } else {
        & sc.exe config $serviceName binPath= $binPath start= auto | Out-Null
        if ($LASTEXITCODE -ne 0) { throw 'Failed to configure the Agent service.' }
    }
    & sc.exe failure $serviceName reset= 86400 actions= restart/5000/restart/15000/restart/60000 | Out-Null
    if ($LASTEXITCODE -ne 0) { throw 'Failed to configure Agent service recovery.' }
    Start-Service -Name $serviceName
    (Get-Service -Name $serviceName).WaitForStatus('Running', [TimeSpan]::FromSeconds(30))
    Write-Host "ServerPanelAgent installed and running from $dir"
} finally {
    Remove-Item -LiteralPath $download -Force -ErrorAction SilentlyContinue
}
