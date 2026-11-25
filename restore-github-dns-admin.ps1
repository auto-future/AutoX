# Requires Administrator
param(
  [string]$InterfaceAlias = 'WLAN'
)

$ErrorActionPreference = 'Stop'

$backup = 'D:\code-project\AutoX\dns-backup-wlan.txt'
if (-not (Test-Path $backup)) { throw "Backup not found: $backup" }

function Get-Ipv4Dns($alias) {
  $item = Get-DnsClientServerAddress -InterfaceAlias $alias |
    Where-Object { $_.AddressFamily -eq 2 } |
    Select-Object -First 1
  if ($null -eq $item) { return @() }
  @($item.ServerAddresses)
}

$line = Get-Content $backup | Where-Object { $_ -like 'OldDNS=*' } | Select-Object -First 1
if ($null -eq $line) { throw "OldDNS not found in backup: $backup" }

$oldText = ($line -replace '^OldDNS=', '')
$old = @()
if (-not [string]::IsNullOrWhiteSpace($oldText)) {
  $old = @($oldText -split ',' | Where-Object { $_.Trim() -ne '' } | ForEach-Object { $_.Trim() })
}

if ($old.Count -eq 0) {
  Reset-DnsClientServerAddress -InterfaceAlias $InterfaceAlias
} else {
  Set-DnsClientServerAddress -InterfaceAlias $InterfaceAlias -ServerAddresses $old
}

Clear-DnsClientCache

Write-Output 'DNS restored:'
Get-Ipv4Dns $InterfaceAlias
