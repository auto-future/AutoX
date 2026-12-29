# AutoX 桌面端打包编译脚本
$ErrorActionPreference = "Stop"
$projectRoot = "D:\code-project\AutoX"

Write-Host "========================================" -ForegroundColor Cyan
Write-Host "  AutoX 桌面端打包编译" -ForegroundColor Cyan
Write-Host "========================================" -ForegroundColor Cyan

# 步骤 1：构建前端
Write-Host "[1/3] 构建前端 (npm run build)..." -ForegroundColor Yellow
Set-Location "$projectRoot\frontend"
$result = npm run build 2>&1
Write-Host $result
if ($LASTEXITCODE -ne 0) {
    Write-Host "前端构建失败!" -ForegroundColor Red
    exit 1
}
Write-Host "前端构建完成!" -ForegroundColor Green

# 步骤 2：复制前端产物
Write-Host "[2/3] 复制前端产物到 desktop/frontend/dist/..." -ForegroundColor Yellow
$destDir = "$projectRoot\go-server\desktop\frontend\dist"
if (Test-Path $destDir) {
    Remove-Item -Recurse -Force $destDir
}
New-Item -ItemType Directory -Force -Path $destDir | Out-Null
Copy-Item -Recurse -Force "$projectRoot\frontend\dist\*" $destDir
Write-Host "前端产物已复制到: $destDir" -ForegroundColor Green

# 步骤 2.5：生成 Windows 图标 (icon.ico)
Write-Host "[2.5/3] 生成 Windows 图标..." -ForegroundColor Yellow
Set-Location "$projectRoot\go-server\desktop"
$result = python generate_ico.py 2>&1
Write-Host $result
if ($LASTEXITCODE -ne 0) {
    Write-Host "图标生成失败!" -ForegroundColor Red
    exit 1
}
Write-Host "图标生成完成!" -ForegroundColor Green


# 步骤 3：Wails 构建
Write-Host "[3/3] Wails 构建桌面端..." -ForegroundColor Yellow
Set-Location "$projectRoot\go-server\desktop"
$result = wails build -clean -platform windows/amd64 2>&1
Write-Host $result
if ($LASTEXITCODE -ne 0) {
    Write-Host "Wails 构建失败!" -ForegroundColor Red
    exit 1
}

Write-Host "========================================" -ForegroundColor Green
Write-Host "  构建完成!" -ForegroundColor Green
Write-Host "  产物: $projectRoot\go-server\desktop\build\bin\AutoX.exe" -ForegroundColor Green
Write-Host "========================================" -ForegroundColor Green