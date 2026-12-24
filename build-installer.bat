@echo off
rem Builds installer\out\SplitwaySetup-X.Y.Z.exe and the SplitwaySetup.exe update copy.
rem Usage: build-installer.bat [version]      (default from installer\VERSION)
setlocal
set "SELF=%~nx0"
rem Windows PowerShell 5.1 started from pwsh inherits pwsh's PSModulePath and loses Get-FileHash.
set "PS=pwsh"
where pwsh >nul 2>&1 || (set "PS=powershell" & set "PSModulePath=")
if "%~1"=="" (
    %PS% -NoProfile -ExecutionPolicy Bypass -File "%~dp0installer\bootstrap.ps1" || goto :fail
) else (
    %PS% -NoProfile -ExecutionPolicy Bypass -File "%~dp0installer\bootstrap.ps1" -Version "%~1" || goto :fail
)

call :pause_if_clicked
exit /b 0

:fail
echo.
echo [error] Build failed, see the output above.
call :pause_if_clicked
exit /b 1

rem Keep the window open when the script was started by double-click from Explorer.
:pause_if_clicked
if defined CI exit /b
echo %CMDCMDLINE% | find /i "%SELF%" >nul && pause
exit /b
