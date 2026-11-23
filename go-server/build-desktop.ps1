<#
.SYNOPSIS
    构建 auto-code-manager Windows 桌面版（Wails + WebView2）并生成安装器

.DESCRIPTION
    1. 构建前端（Vite）
    2. 把 frontend/dist 复制到 go-server/desktop/frontend/dist（供 go:embed 内嵌）
    3. wails build 生成 exe

.EXAMPLE
    .\build-desktop.ps1
    .\build-desktop.ps1 -SkipFrontend
    .\build-desktop.ps1 -SkipInstaller        # 只构建 exe，不打安装器
    .\build-desktop.ps1 -Version 2.1.0
#>
param(
    [switch]$SkipFrontend,
    [switch]$SkipInstaller,
    [string]$Version = '2.0.0',
    [switch]$Debug
)

$ErrorActionPreference = 'Stop'
$Root = $PSScriptRoot
$DesktopDir = Join-Path $Root 'desktop'
$FrontendDir = Join-Path (Split-Path $Root -Parent) 'frontend'
$FrontendDist = Join-Path $FrontendDir 'dist'
$EmbedDist = Join-Path $DesktopDir 'frontend\dist'

Write-Host "`n=== auto-code-manager 桌面版构建 ===" -ForegroundColor Cyan
Write-Host "版本: $Version"
Write-Host "输出: $DesktopDir\build\bin`n"

# ── 0. 检查 wails CLI ──
$wailsExe = Join-Path $env:USERPROFILE 'go\bin\wails.exe'
if (-not (Test-Path $wailsExe)) {
    $cmd = Get-Command wails -ErrorAction SilentlyContinue
    if ($cmd) { $wailsExe = $cmd.Source }
}
if (-not (Test-Path $wailsExe)) {
    Write-Host "✗ 未找到 wails CLI，请先执行：" -ForegroundColor Red
    Write-Host "  go install github.com/wailsapp/wails/v2/cmd/wails@v2.10.2" -ForegroundColor Yellow
    exit 1
}
Write-Host "wails: $wailsExe" -ForegroundColor Gray

# ── 1. 构建前端 ──
$totalSteps = if ($SkipInstaller) { 3 } else { 4 }
if (-not $SkipFrontend) {
    Write-Host "[1/$totalSteps] 构建前端..." -ForegroundColor Yellow
    Push-Location $FrontendDir
    try {
        if (-not (Test-Path 'node_modules')) {
            Write-Host "  安装依赖..."
            npm install --silent
        }
        npm run build
        if ($LASTEXITCODE -ne 0) { throw "前端构建失败" }
    } finally {
        Pop-Location
    }
    Write-Host "  前端构建完成" -ForegroundColor Green
} else {
    Write-Host "[1/$totalSteps] 跳过前端构建（-SkipFrontend）" -ForegroundColor DarkYellow
}

if (-not (Test-Path (Join-Path $FrontendDist 'index.html'))) {
    Write-Host "✗ 前端 dist 不存在: $FrontendDist" -ForegroundColor Red
    exit 1
}

# ── 2. 复制前端产物到 embed 目录 ──
Write-Host "[2/$totalSteps] 复制前端产物到内嵌目录..." -ForegroundColor Yellow
if (Test-Path $EmbedDist) { Remove-Item $EmbedDist -Recurse -Force }
New-Item -ItemType Directory -Path $EmbedDist -Force | Out-Null
Copy-Item (Join-Path $FrontendDist '*') $EmbedDist -Recurse -Force
$fileCount = (Get-ChildItem $EmbedDist -Recurse -File).Count
Write-Host "  已复制 $fileCount 个文件 -> $EmbedDist" -ForegroundColor Green

# ── 3. wails build ──
Write-Host "[3/$totalSteps] wails build..." -ForegroundColor Yellow
Push-Location $DesktopDir
try {
    $ldflags = "-s -w -X main.Version=$Version"
    $wailsArgs = @('build', '-clean', '-platform', 'windows/amd64', '-ldflags', $ldflags)
    if ($Debug) { $wailsArgs += '-debug' }

    & $wailsExe @wailsArgs
    if ($LASTEXITCODE -ne 0) { throw "wails build 失败" }
} finally {
    Pop-Location
}

$binDir = Join-Path $DesktopDir 'build\bin'
$exeFile = Get-ChildItem $binDir -Filter '*.exe' | Select-Object -First 1
if (-not $exeFile) {
    Write-Host "✗ wails build 未生成 exe" -ForegroundColor Red
    exit 1
}
$exeSizeMB = [math]::Round($exeFile.Length / 1MB, 2)
Write-Host "  exe: $($exeFile.Name) ($exeSizeMB MB)" -ForegroundColor Green

# ── 4. Inno Setup 安装器（可选）──
if (-not $SkipInstaller) {
    Write-Host "[4/$totalSteps] 构建安装器..." -ForegroundColor Yellow

    # 查找 Inno Setup 编译器
    $isccExe = Get-Command iscc -ErrorAction SilentlyContinue
    if (-not $isccExe) {
        $isccPath = "C:\Program Files (x86)\Inno Setup 6\ISCC.exe"
        if (Test-Path $isccPath) {
            $isccExe = $isccPath
        }
    } else {
        $isccExe = $isccExe.Source
    }

    if (-not $isccExe) {
        Write-Host "  ⚠ 未找到 Inno Setup 6，跳过安装器构建" -ForegroundColor DarkYellow
        Write-Host "  下载安装: https://jrsoftware.org/isdl.php" -ForegroundColor Gray
        Write-Host "  安装后重新运行此脚本即可生成安装程序" -ForegroundColor Gray
    } else {
        Write-Host "  ISCC: $isccExe" -ForegroundColor Gray
        $issFile = Join-Path $DesktopDir 'installer.iss'
        & $isccExe $issFile
        if ($LASTEXITCODE -ne 0) {
            Write-Host "  ✗ 安装器构建失败" -ForegroundColor Red
        } else {
            $installerDir = Join-Path $DesktopDir 'build\installer'
            $setupFile = Get-ChildItem $installerDir -Filter '*.exe' | Select-Object -First 1
            if ($setupFile) {
                $setupSizeMB = [math]::Round($setupFile.Length / 1MB, 2)
                Write-Host "  ✓ 安装器: $($setupFile.Name) ($setupSizeMB MB)" -ForegroundColor Green
            }
        }
    }
} else {
    Write-Host "[4/$totalSteps] 跳过安装器构建（-SkipInstaller）" -ForegroundColor DarkYellow
}

# ── 汇总 ──
Write-Host "`n=== 构建产物 ===" -ForegroundColor Cyan
Write-Host ("  {0,-45} {1,8} MB" -f $exeFile.Name, $exeSizeMB) -ForegroundColor Green
if (Test-Path (Join-Path $DesktopDir 'build\installer')) {
    Get-ChildItem (Join-Path $DesktopDir 'build\installer') -Filter '*.exe' | ForEach-Object {
        $sizeMB = [math]::Round($_.Length / 1MB, 2)
        Write-Host ("  {0,-45} {1,8} MB" -f $_.Name, $sizeMB) -ForegroundColor Green
    }
}
Write-Host "`n分发方式:" -ForegroundColor Cyan
Write-Host "  直接运行 exe，BGE embedding 通过 HTTP 服务配置（设置页可配置 endpoint）" -ForegroundColor Gray
Write-Host "`n数据目录: %APPDATA%\auto-code-manager" -ForegroundColor Gray
Write-Host "日志文件: %APPDATA%\auto-code-manager\logs\desktop.log`n" -ForegroundColor Gray
