<#
.SYNOPSIS
    Build auto-code-manager Windows desktop (Wails + WebView2)

.DESCRIPTION
    1. Build frontend (Vite)
    2. Copy frontend/dist to go-server/desktop/frontend/dist (for go:embed)
    3. wails build to generate exe

.EXAMPLE
    .\build-desktop.ps1
    .\build-desktop.ps1 -SkipFrontend
    .\build-desktop.ps1 -SkipInstaller
    .\build-desktop.ps1 -Version 3.0.0
#>
param(
    [switch]$SkipFrontend,
    [switch]$SkipInstaller,
    [string]$Version = '4.0.0',
    [switch]$Debug
)

$ErrorActionPreference = 'Stop'
$Root = $PSScriptRoot
$DesktopDir = Join-Path $Root 'desktop'
$FrontendDir = Join-Path (Split-Path $Root -Parent) 'frontend'
$FrontendDist = Join-Path $FrontendDir 'dist'
$EmbedDist = Join-Path $DesktopDir 'frontend\dist'

Write-Host "`n=== auto-code-manager Desktop Build ===" -ForegroundColor Cyan
Write-Host "Version: $Version"
Write-Host "Output: $DesktopDir\build\bin`n"

# -- 0. Check wails CLI --
$wailsExe = Join-Path $env:USERPROFILE 'go\bin\wails.exe'
if (-not (Test-Path $wailsExe)) {
    $cmd = Get-Command wails -ErrorAction SilentlyContinue
    if ($cmd) { $wailsExe = $cmd.Source }
}
if (-not (Test-Path $wailsExe)) {
    Write-Host "X wails CLI not found, please run:" -ForegroundColor Red
    Write-Host "  go install github.com/wailsapp/wails/v2/cmd/wails@v2.10.2" -ForegroundColor Yellow
    exit 1
}
Write-Host "wails: $wailsExe" -ForegroundColor Gray

# -- 1. Build frontend --
$totalSteps = if ($SkipInstaller) { 3 } else { 4 }
if (-not $SkipFrontend) {
    Write-Host "[1/$totalSteps] Building frontend..." -ForegroundColor Yellow
    Push-Location $FrontendDir
    try {
        if (-not (Test-Path 'node_modules')) {
            Write-Host "  Installing dependencies..."
            npm install --silent
        }
        npm run build
        if ($LASTEXITCODE -ne 0) { throw "Frontend build failed" }
    } finally {
        Pop-Location
    }
    Write-Host "  Frontend build complete" -ForegroundColor Green
} else {
    Write-Host "[1/$totalSteps] Skip frontend build (-SkipFrontend)" -ForegroundColor DarkYellow
}

if (-not (Test-Path (Join-Path $FrontendDist 'index.html'))) {
    Write-Host "X frontend dist not found: $FrontendDist" -ForegroundColor Red
    exit 1
}

# -- 2. Copy frontend dist to embed directory --
Write-Host "[2/$totalSteps] Copying frontend dist to embed directory..." -ForegroundColor Yellow
if (Test-Path $EmbedDist) { Remove-Item $EmbedDist -Recurse -Force }
New-Item -ItemType Directory -Path $EmbedDist -Force | Out-Null
Copy-Item (Join-Path $FrontendDist '*') $EmbedDist -Recurse -Force
$fileCount = (Get-ChildItem $EmbedDist -Recurse -File).Count
Write-Host "  Copied $fileCount files -> $EmbedDist" -ForegroundColor Green

# -- 2.5 generate Windows icon (icon.ico) --
Write-Host "  Generating Windows icon..." -ForegroundColor Yellow
Push-Location $DesktopDir
try {
    python generate_ico.py
    if ($LASTEXITCODE -ne 0) { throw "icon generation failed" }
} finally {
    Pop-Location
}
Write-Host "  Icon generated" -ForegroundColor Green


# -- 3. wails build --
Write-Host "[3/$totalSteps] wails build..." -ForegroundColor Yellow
Push-Location $DesktopDir
try {
    $ldflags = "-s -w -X main.Version=$Version"
    $wailsArgs = @('build', '-clean', '-platform', 'windows/amd64', '-ldflags', $ldflags)
    if ($Debug) { $wailsArgs += '-debug' }

    & $wailsExe @wailsArgs
    if ($LASTEXITCODE -ne 0) { throw "wails build failed" }
} finally {
    Pop-Location
}

$binDir = Join-Path $DesktopDir 'build\bin'
$exeFile = Get-ChildItem $binDir -Filter '*.exe' | Select-Object -First 1
if (-not $exeFile) {
    Write-Host "X wails build did not generate exe" -ForegroundColor Red
    exit 1
}
$exeSizeMB = [math]::Round($exeFile.Length / 1MB, 2)
$exeName = $exeFile.Name
Write-Host "  exe: $exeName - $exeSizeMB MB" -ForegroundColor Green

# -- 4. Inno Setup installer (optional) --
if (-not $SkipInstaller) {
    Write-Host "[4/$totalSteps] Building installer..." -ForegroundColor Yellow

    # Find Inno Setup compiler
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
        Write-Host "  ! Inno Setup 6 not found, skipping installer" -ForegroundColor DarkYellow
        Write-Host "  Download: https://jrsoftware.org/isdl.php" -ForegroundColor Gray
        Write-Host "  Install and re-run this script to generate installer" -ForegroundColor Gray
    } else {
        Write-Host "  ISCC: $isccExe" -ForegroundColor Gray
        $issFile = Join-Path $DesktopDir 'installer.iss'
        & $isccExe $issFile
        if ($LASTEXITCODE -ne 0) {
            Write-Host "  X Installer build failed" -ForegroundColor Red
        } else {
            $installerDir = Join-Path $DesktopDir 'build\installer'
            $setupFile = Get-ChildItem $installerDir -Filter '*.exe' | Select-Object -First 1
            if ($setupFile) {
                $setupSizeMB = [math]::Round($setupFile.Length / 1MB, 2)
                $setupName = $setupFile.Name
                Write-Host "  Installer: $setupName - $setupSizeMB MB" -ForegroundColor Green
            }
        }
    }
} else {
    Write-Host "[4/$totalSteps] Skip installer build (-SkipInstaller)" -ForegroundColor DarkYellow
}

# -- Summary --
Write-Host "`n=== Build Artifacts ===" -ForegroundColor Cyan
Write-Host "  exe: $exeName - $exeSizeMB MB" -ForegroundColor Green
if (Test-Path (Join-Path $DesktopDir 'build\installer')) {
    Get-ChildItem (Join-Path $DesktopDir 'build\installer') -Filter '*.exe' | ForEach-Object {
        $sizeMB = [math]::Round($_.Length / 1MB, 2)
        Write-Host "  installer: $($_.Name) - $sizeMB MB" -ForegroundColor Green
    }
}
Write-Host "`nDistribution:" -ForegroundColor Cyan
Write-Host "  Run exe directly, BGE embedding via HTTP service (configurable in settings)" -ForegroundColor Gray
Write-Host "`nData dir: %APPDATA%\auto-code-manager" -ForegroundColor Gray
Write-Host "Log file: %APPDATA%\auto-code-manager\logs\desktop.log`n" -ForegroundColor Gray