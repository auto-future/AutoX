# 修改 WLAN 网卡 DNS 为国内公共 DNS
# 需要以管理员身份运行
Write-Host "当前 WLAN DNS 配置：" -ForegroundColor Cyan
Get-DnsClientServerAddress -InterfaceAlias "WLAN" -AddressFamily IPv4 | Select-Object InterfaceAlias, ServerAddresses | Format-List

Write-Host ""
Write-Host "正在修改 WLAN DNS 为 223.5.5.5（阿里）和 119.29.29.29（腾讯）..." -ForegroundColor Yellow
Set-DnsClientServerAddress -InterfaceAlias "WLAN" -ServerAddresses @("223.5.5.5", "119.29.29.29")

Write-Host ""
Write-Host "修改后 WLAN DNS 配置：" -ForegroundColor Green
Get-DnsClientServerAddress -InterfaceAlias "WLAN" -AddressFamily IPv4 | Select-Object InterfaceAlias, ServerAddresses | Format-List

Write-Host ""
Write-Host "刷新 DNS 缓存..." -ForegroundColor Yellow
Clear-DnsClientCache

Write-Host ""
Write-Host "✅ DNS 修改完成！" -ForegroundColor Green
Write-Host "按任意键退出..."
$null = $Host.UI.RawUI.ReadKey("NoEcho,IncludeKeyDown")