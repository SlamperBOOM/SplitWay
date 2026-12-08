@echo off
rem Builds installer\out\SplitwaySetup.exe from a clean checkout.
rem Usage: build-installer.bat [version]      (default from installer\build.ps1)
rem Needs Go, Node.js and the .NET SDK on PATH; installs WiX 5, its Bal and Util extensions,
rem the frontend packages and the pinned engines itself when they are missing.
setlocal
set "SELF=%~nx0"
set "VERSION=%~1"
set "BAL=%USERPROFILE%\.wix\extensions\WixToolset.Bal.wixext\5.0.2\wixext5\WixToolset.BootstrapperApplications.wixext.dll"
set "PATH=%PATH%;%USERPROFILE%\.dotnet\tools"
pushd "%~dp0"

for %%T in (go node npm dotnet) do (
    where %%T >nul 2>&1 || (echo [error] %%T is not on PATH. Install it and run again.& goto :fail)
)

where wix >nul 2>&1 || (
    echo [setup] Installing WiX 5...
    dotnet tool install -g wix --version 5.0.2 || goto :fail
)
if not exist "%BAL%" (
    echo [setup] Installing the WiX Bal extension...
    wix extension add -g WixToolset.Bal.wixext/5.0.2 || goto :fail
)

if not exist "%USERPROFILE%\.wix\extensions\WixToolset.Util.wixext\5.0.2" (
    echo [setup] Installing the WiX Util extension...
    wix extension add -g WixToolset.Util.wixext/5.0.2 || goto :fail
)

if not exist "frontend\node_modules" (
    echo [setup] Installing frontend packages...
    call npm --prefix frontend ci || goto :fail
)

echo [setup] Fetching and verifying engines...
go run ./tools/fetchengines || goto :fail

echo [build] Building installer...
rem Windows PowerShell 5.1 started from pwsh inherits pwsh's PSModulePath and loses Get-FileHash.
set "PS=pwsh"
where pwsh >nul 2>&1 || (set "PS=powershell" & set "PSModulePath=")
if defined VERSION (
    %PS% -NoProfile -ExecutionPolicy Bypass -File "installer\build.ps1" -Version "%VERSION%" || goto :fail
) else (
    %PS% -NoProfile -ExecutionPolicy Bypass -File "installer\build.ps1" || goto :fail
)

echo.
echo Done: %CD%\installer\out\SplitwaySetup.exe
popd
call :pause_if_clicked
exit /b 0

:fail
echo.
echo [error] Build failed, see the output above.
popd
call :pause_if_clicked
exit /b 1

rem Keep the window open when the script was started by double-click from Explorer.
:pause_if_clicked
if defined CI exit /b
echo %CMDCMDLINE% | find /i "%SELF%" >nul && pause
exit /b
