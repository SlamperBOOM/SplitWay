#Requires -RunAsAdministrator
# V15 diagnosis (002 runs 8-10: the GUI was not running after logon, no crash event). Run in the
# lab VM with the client installed:
#   powershell -ExecutionPolicy Bypass -File <lab>\run\002\run-v15diag.ps1
# Tells apart "Windows does not start it" (Startup apps switch, StartupApproved) from "it starts
# and exits": starts vpnui.exe --tray and watches it for 15 s. Writes <lab>\results\v15diag-<time>.txt.
$ErrorActionPreference = 'Continue'
$lab = Split-Path (Split-Path $PSScriptRoot -Parent) -Parent
$res = Join-Path $lab ("results\v15diag-{0:yyyyMMdd-HHmmss}.txt" -f (Get-Date))
function Log([string]$m) { $line = "[{0:HH:mm:ss}] {1}" -f (Get-Date), $m; Write-Host $line; Add-Content -Path $res -Value $line -Encoding UTF8 }

$exe = Join-Path $env:ProgramFiles 'CustomVPNClient\vpnui.exe'
Log "vpnui.exe present: $(Test-Path $exe)"
Log "Run key value: $((Get-ItemProperty 'HKLM:\Software\Microsoft\Windows\CurrentVersion\Run' -ErrorAction SilentlyContinue).CustomVPNClient)"
foreach ($hive in 'HKLM', 'HKCU') {
    $k = "${hive}:\Software\Microsoft\Windows\CurrentVersion\Explorer\StartupApproved\Run"
    $v = (Get-ItemProperty $k -ErrorAction SilentlyContinue).CustomVPNClient
    # First byte 02 (or 06) = enabled, 03 (or 07) = switched off in Startup apps.
    Log "$k CustomVPNClient: $(if ($v) { ($v | ForEach-Object { '{0:X2}' -f $_ }) -join ' ' } else { 'not set' })"
}
Log "running vpnui processes: $(@(Get-Process vpnui -ErrorAction SilentlyContinue).Count)"
Get-Process vpnui -ErrorAction SilentlyContinue | Stop-Process -Force
$out = Join-Path $env:TEMP 'vpnui-out.txt'; $err = Join-Path $env:TEMP 'vpnui-err.txt'
$p = Start-Process $exe -ArgumentList '--tray' -PassThru -RedirectStandardOutput $out -RedirectStandardError $err
Start-Sleep 15
if ($p.HasExited) {
    Log "vpnui --tray EXITED after start, code $($p.ExitCode)"
    Log "stderr:`n$((Get-Content $err -ErrorAction SilentlyContinue | Select-Object -First 40) -join "`n")"
    Log "stdout:`n$((Get-Content $out -ErrorAction SilentlyContinue | Select-Object -First 20) -join "`n")"
} else {
    Log 'vpnui --tray is still running after 15 s: the GUI itself starts fine'
    Stop-Process -Id $p.Id -Force
}
$ev = @(Get-WinEvent -FilterHashtable @{ LogName = 'Application'; StartTime = (Get-Date).AddMinutes(-2) } -ErrorAction SilentlyContinue | Where-Object { $_.Message -match 'vpnui|WebView2' } | Select-Object -First 5)
Log "events: $(if ($ev) { ($ev | ForEach-Object { "[$($_.Id)] $($_.Message -replace '\s+', ' ')" }) -join ' | ' } else { 'none' })"
Log "done. Results: $res"
