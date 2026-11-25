# Requires Administrator
param(
  [string]$InterfaceAlias = 'WLAN'
)

$ErrorActionPreference = 'Stop'

$dns = @('119.29.29.29', '114.114.114.114')
$backup = 'D:\code-project\AutoX\dns-backup-wlan.txt'

function Get-Ipv4Dns($alias) {
  $item = Get-DnsClientServerAddress -InterfaceAlias $alias |
    Where-Object { $_.AddressFamily -eq 2 } |
    Select-Object -First 1
  if ($null -eq $item) { return @() }
  @($item.ServerAddresses)
}

$old = Get-Ipv4Dns $InterfaceAlias
Set-Content -Path $backup -Value ("InterfaceAlias=$InterfaceAlias`nOldDNS=" + ($old -join ',')) -Encoding UTF8

Set-DnsClientServerAddress -InterfaceAlias $InterfaceAlias -ServerAddresses $dns
Clear-DnsClientCache

Write-Output 'Updated DNS to:'
Get-Ipv4Dns $InterfaceAlias
Write-Output 'github.com resolution:'
Resolve-DnsName github.com -Type A -ErrorAction SilentlyContinue |
  Select-Object Name, Type, IPAddress |
  Format-Table -AutoSize
