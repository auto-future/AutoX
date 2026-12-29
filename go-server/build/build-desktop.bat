@echo off
setlocal enabledelayedexpansion
set LOG=D:\code-project\AutoX\go-server\build\build-log.txt
set PROJECT=D:\code-project\AutoX

echo ======================================== > %LOG%
echo   AutoX Desktop Build Log >> %LOG%
echo   %date% %time% >> %LOG%
echo ======================================== >> %LOG%

echo. >> %LOG%
echo [1/3] Building frontend... >> %LOG%
cd /d %PROJECT%\frontend
call npm run build >> %LOG% 2>&1
if %ERRORLEVEL% neq 0 (
    echo FRONTEND BUILD FAILED >> %LOG%
    exit /b 1
)
echo Frontend build OK >> %LOG%

echo. >> %LOG%
echo [2/3] Copying frontend dist... >> %LOG%
set DEST=%PROJECT%\go-server\desktop\frontend\dist
if exist "%DEST%" rmdir /s /q "%DEST%"
mkdir "%DEST%"
xcopy /e /y "%PROJECT%\frontend\dist\*" "%DEST%\" >> %LOG% 2>&1
echo Copy OK >> %LOG%

echo. >> %LOG%
echo [2.5/3] Generating Windows icon... >> %LOG%
cd /d %PROJECT%\go-server\desktop
call python generate_ico.py >> %LOG% 2>&1
if %ERRORLEVEL% neq 0 (
    echo ICON GENERATION FAILED >> %LOG%
    exit /b 1
)
echo Icon generation OK >> %LOG%


echo. >> %LOG%
echo [3/3] Wails build... >> %LOG%
cd /d %PROJECT%\go-server\desktop
call wails build -clean -platform windows/amd64 >> %LOG% 2>&1
if %ERRORLEVEL% neq 0 (
    echo WAILS BUILD FAILED >> %LOG%
    exit /b 1
)
echo Wails build OK >> %LOG%

echo. >> %LOG%
echo ======================================== >> %LOG%
echo   BUILD SUCCESS >> %LOG%
echo   %date% %time% >> %LOG%
echo ======================================== >> %LOG%