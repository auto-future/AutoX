# Requires Administrator
$ErrorActionPreference = 'Stop'

function Test-IsAdmin {
  $id = [Security.Principal.WindowsIdentity]::GetCurrent()
  $p = New-Object Security.Principal.WindowsPrincipal($id)
  return $p.IsInRole([Security.Principal.WindowsBuiltInRole]::Administrator)
}

if (-not (Test-IsAdmin)) {
  throw '请以管理员身份运行 PowerShell 后再执行本脚本。'
}

$hostsPath = 'C:\Windows\System32\drivers\etc\hosts'
$hostsBackup = 'D:\code-project\AutoX\hosts-backup-github.txt'

if (-not (Test-Path $hostsBackup)) {
  throw "备份文件不存在：$hostsBackup"
}

Copy-Item -Path $hostsBackup -Destination $hostsPath -Force
Clear-DnsClientCache
ipconfig /flushdns | Out-String | Write-Output
Write-Output ('Restored hosts from: ' + $hostsBackup)
