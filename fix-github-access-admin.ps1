# AutoX GitHub access fix script
param(
  [string]$InterfaceAlias = 'WLAN',
  [string]$GitHubIP = '20.205.243.166'
)

$ErrorActionPreference = 'Stop'

function Test-IsAdmin {
  $identity = [Security.Principal.WindowsIdentity]::GetCurrent()
  $principal = New-Object Security.Principal.WindowsPrincipal($identity)
  return $principal.IsInRole([Security.Principal.WindowsBuiltInRole]::Administrator)
}

if (-not (Test-IsAdmin)) {
  throw 'Run PowerShell as Administrator first.'
}

$hostsPath = Join-Path $env:SystemRoot 'System32\drivers\etc\hosts'
$hostsBackup = 'D:\code-project\AutoX\hosts-backup-github.txt'
$dnsBackup = 'D:\code-project\AutoX\dns-backup-wlan.txt'
$markerStart = 'AUTOX_GITHUB_FIX_START'
$markerEnd = 'AUTOX_GITHUB_FIX_END'

function Get-Ipv4Dns {
  param([string]$AliasName)
  $item = Get-DnsClientServerAddress -InterfaceAlias $AliasName -ErrorAction Stop |
    Where-Object { $_.AddressFamily -eq 2 } |
    Select-Object -First 1
  if ($null -eq $item) { return @() }
  return @($item.ServerAddresses)
}

Write-Output '=== Backup DNS ==='
$oldDns = @(Get-Ipv4Dns -AliasName $InterfaceAlias)
$oldDnsText = $oldDns -join ','
Set-Content -Path $dnsBackup -Value @("InterfaceAlias=$InterfaceAlias", "OldDNS=$oldDnsText") -Encoding UTF8
Write-Output ("Old DNS: " + ($oldDns -join ', '))

Write-Output '=== Set DNS ==='
$dnsServers = @('114.114.114.114', '223.5.5.5')
Set-DnsClientServerAddress -InterfaceAlias $InterfaceAlias -ServerAddresses $dnsServers -ErrorAction Stop
$newDns = @(Get-Ipv4Dns -AliasName $InterfaceAlias)
Write-Output ("New DNS: " + ($newDns -join ', '))

Write-Output '=== Backup hosts ==='
Copy-Item -Path $hostsPath -Destination $hostsBackup -Force -ErrorAction Stop
Write-Output ("hosts backup: " + $hostsBackup)

Write-Output '=== Update hosts ==='
$lines = @(Get-Content -Path $hostsPath -Encoding UTF8 -ErrorAction Stop)
$clean = New-Object 'System.Collections.Generic.List[string]'
$skip = $false
foreach ($line in $lines) {
  if ($line -match ([regex]::Escape($markerStart))) {
    $skip = $true
    continue
  }
  if ($line -match ([regex]::Escape($markerEnd))) {
    $skip = $false
    continue
  }
  if ($skip) {
    continue
  }
  $clean.Add($line)
}

$block = @(
  '',
  '# ' + $markerStart,
  ($GitHubIP + ' github.com www.github.com'),
  '# ' + $markerEnd,
  ''
)
$newLines = @($clean.ToArray()) + $block
Set-Content -Path $hostsPath -Value $newLines -Encoding UTF8 -ErrorAction Stop

Write-Output '=== Flush DNS ==='
Clear-DnsClientCache
ipconfig /flushdns

Write-Output '=== Verify resolution ==='
$resolved = @(Resolve-DnsName github.com -Type A -ErrorAction SilentlyContinue |
  Where-Object { $_.Type -eq 'A' } |
  Select-Object -ExpandProperty IPAddress -Unique)
Write-Output ("github.com resolves to: " + ($resolved -join ', '))

Write-Output '=== Verify HTTPS ==='
$curlPath = Join-Path $env:SystemRoot 'system32\curl.exe'
if (Test-Path $curlPath) {
  & $curlPath -I -L --connect-timeout 8 --max-time 20 https://github.com/
} else {
  try {
    $resp = Invoke-WebRequest -Uri 'https://github.com/' -UseBasicParsing -TimeoutSec 20
    Write-Output ("Status=" + $resp.StatusCode)
  } catch {
    Write-Output ("HTTPS_ERROR: " + $_.Exception.Message)
  }
}

Write-Output 'Done.'
