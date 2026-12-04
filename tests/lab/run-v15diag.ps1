#Requires -RunAsAdministrator
# V15 diagnosis (002 runs 8-10: the GUI was not running after logon, no crash event; started by
# hand it keeps running). Run in the lab VM with the client installed, in two steps:
#   powershell -ExecutionPolicy Bypass -File <lab>\run\002\run-v15diag.ps1 -Arm
#   (reboot, log on, wait 2 minutes)
#   powershell -ExecutionPolicy Bypass -File <lab>\run\002\run-v15diag.ps1 -Read
# -Arm points the HKLM Run value at a wrapper that starts vpnui.exe --tray the way the logon entry
# does and logs to %LOCALAPPDATA%\CVPN-diag\logon.log: who ran it, other vpnui processes, the exit
# code and stderr. -Read prints that log and the Shell-Core events for the Run key (did Windows
# start the command at all), then removes the Run value and the wrapper. Writes
# <lab>\results\v15diag-<time>.txt.
# -Arm -Real writes the product's own command instead of the wrapper (no log; -Read then shows
# whether Explorer started it and whether vpnui runs). -History (no reboot) prints, for the last
# 3 days, boots, logons, sessions, Run key events and vpnui crash events.
param([switch]$Arm, [switch]$Read, [switch]$Real, [switch]$History)
$ErrorActionPreference = 'Continue'
if ((@($Arm, $Read, $History) | Where-Object { $_ }).Count -ne 1) { throw 'pass -Arm (before the reboot), -Read (after it) or -History' }
$lab = Split-Path (Split-Path $PSScriptRoot -Parent) -Parent
$res = Join-Path $lab ("results\v15diag-{0:yyyyMMdd-HHmmss}.txt" -f (Get-Date))
function Log([string]$m) { $line = "[{0:HH:mm:ss}] {1}" -f (Get-Date), $m; Write-Host $line; Add-Content -Path $res -Value $line -Encoding UTF8 }

$exe = Join-Path $env:ProgramFiles 'CustomVPNClient\vpnui.exe'
$runKey = 'HKLM:\Software\Microsoft\Windows\CurrentVersion\Run'
$dir = Join-Path $env:ProgramData 'CVPN-diag' # admin-owned: the logon user can read, not change it
$wrapper = Join-Path $dir 'logon.ps1'
$userLog = Join-Path $env:LOCALAPPDATA 'CVPN-diag\logon.log'

function Procs { @(Get-CimInstance Win32_Process -Filter "Name='vpnui.exe'" | ForEach-Object { "pid $($_.ProcessId) session $($_.SessionId) started $($_.CreationDate): $($_.CommandLine)" }) -join '; ' }
function Events([hashtable]$f, [string]$title) {
    $ev = @(Get-WinEvent -FilterHashtable $f -ErrorAction SilentlyContinue | Sort-Object TimeCreated)
    Log "${title}: $($ev.Count)"
    $ev | ForEach-Object { Log ("  {0:MM-dd HH:mm:ss} [{1}] {2}" -f $_.TimeCreated, $_.Id, (($_.Message -replace '\s+', ' ') -replace '^(.{300}).*', '$1')) }
}

if ($History) {
    $since = (Get-Date).AddDays(-3)
    Log "vpnui running now: $(Procs)"
    Log "Run value now: $((Get-ItemProperty $runKey -ErrorAction SilentlyContinue).CustomVPNClient)"
    Events @{ LogName = 'System'; ProviderName = 'Microsoft-Windows-Kernel-General'; Id = 12, 13; StartTime = $since } 'OS start (12) / shutdown (13)'
    Events @{ LogName = 'System'; ProviderName = 'Microsoft-Windows-Winlogon'; Id = 7001, 7002; StartTime = $since } 'Winlogon logon (7001) / logoff (7002)'
    Events @{ LogName = 'Microsoft-Windows-TerminalServices-LocalSessionManager/Operational'; Id = 21, 23, 24, 25; StartTime = $since } 'sessions: logon 21, logoff 23, disconnect 24, reconnect 25'
    Events @{ LogName = 'Microsoft-Windows-Shell-Core/Operational'; Id = 9705, 9706, 9707, 9708; StartTime = $since } 'Shell-Core Run key events'
    $crash = @(Get-WinEvent -FilterHashtable @{ LogName = 'Application'; Id = 1000, 1001, 1002, 1026; StartTime = $since } -ErrorAction SilentlyContinue | Where-Object { $_.Message -match 'vpnui' })
    Log "Application crash/hang events about vpnui: $($crash.Count)"
    $crash | ForEach-Object { Log ("  {0:MM-dd HH:mm:ss} [{1}] {2}" -f $_.TimeCreated, $_.Id, (($_.Message -replace '\s+', ' ') -replace '^(.{400}).*', '$1')) }
    Log "done. Results: $res"
    return
}

if ($Arm) {
    if (-not (Test-Path $exe)) { throw "the client is not installed: $exe missing" }
    New-Item -ItemType Directory -Force $dir | Out-Null
    Set-Content -Path $wrapper -Encoding UTF8 -Value @'
$log = Join-Path $env:LOCALAPPDATA 'CVPN-diag\logon.log'
New-Item -ItemType Directory -Force (Split-Path $log) | Out-Null
function L([string]$m) { Add-Content -Path $log -Value ("[{0:HH:mm:ss.fff}] {1}" -f (Get-Date), $m) }
try {
    $me = [Security.Principal.WindowsIdentity]::GetCurrent()
    $admin = ([Security.Principal.WindowsPrincipal]$me).IsInRole([Security.Principal.WindowsBuiltInRole]::Administrator)
    L "wrapper started: $($me.Name), session $((Get-Process -Id $PID).SessionId), elevated $admin, boot $((Get-CimInstance Win32_OperatingSystem).LastBootUpTime)"
    L "explorer: $(@(Get-Process explorer -ErrorAction SilentlyContinue | ForEach-Object { "pid $($_.Id) session $($_.SessionId) started $($_.StartTime)" }) -join '; ')"
    L "vpnui before start: $(@(Get-CimInstance Win32_Process -Filter "Name='vpnui.exe'" | ForEach-Object { "pid $($_.ProcessId) session $($_.SessionId): $($_.CommandLine)" }) -join '; ')"
    $exe = Join-Path $env:ProgramFiles 'CustomVPNClient\vpnui.exe'
    $out = Join-Path (Split-Path $log) 'vpnui-out.txt'; $err = Join-Path (Split-Path $log) 'vpnui-err.txt'
    $p = Start-Process $exe -ArgumentList '--tray' -PassThru -RedirectStandardOutput $out -RedirectStandardError $err
    L "vpnui started: pid $($p.Id)"
    foreach ($s in 5, 30, 120) {
        if ($p.WaitForExit($s * 1000)) { L "vpnui EXITED, code $($p.ExitCode)"; break }
        L "vpnui alive after $s s more"
    }
    L "stderr: $((Get-Content $err -ErrorAction SilentlyContinue | Select-Object -First 40) -join ' | ')"
    L "stdout: $((Get-Content $out -ErrorAction SilentlyContinue | Select-Object -First 20) -join ' | ')"
} catch { L "wrapper error: $_" }
L 'wrapper done'
'@
    Log "Run value before: $((Get-ItemProperty $runKey -ErrorAction SilentlyContinue).CustomVPNClient)"
    foreach ($hive in 'HKLM', 'HKCU') {
        $v = (Get-ItemProperty "${hive}:\Software\Microsoft\Windows\CurrentVersion\Explorer\StartupApproved\Run" -ErrorAction SilentlyContinue).CustomVPNClient
        # First byte 02 (or 06) = enabled, 03 (or 07) = switched off in Startup apps.
        Log "$hive StartupApproved\Run CustomVPNClient: $(if ($v) { ($v | ForEach-Object { '{0:X2}' -f $_ }) -join ' ' } else { 'not set' })"
    }
    Remove-Item $userLog -ErrorAction SilentlyContinue
    $cmd = if ($Real) { "`"$exe`" --tray" } else { "powershell.exe -NoProfile -ExecutionPolicy Bypass -WindowStyle Hidden -File `"$wrapper`"" }
    Set-ItemProperty $runKey -Name CustomVPNClient -Value $cmd
    Log "Run value now: $((Get-ItemProperty $runKey).CustomVPNClient)"
    Log "vpnui running now: $(Procs)"
    $sc = Get-WinEvent -ListLog 'Microsoft-Windows-Shell-Core/Operational' -ErrorAction SilentlyContinue
    Log "Shell-Core/Operational log enabled: $($sc.IsEnabled)"
    Log 'armed. Reboot, log on as usual, wait 2 minutes, then run this script with -Read'
    Log "done. Results: $res"
    return
}

$boot = (Get-CimInstance Win32_OperatingSystem).LastBootUpTime
Log "booted $boot"
Log "vpnui running now: $(Procs)"
Log "Run value: $((Get-ItemProperty $runKey -ErrorAction SilentlyContinue).CustomVPNClient)"
Log "wrapper log ($userLog):"
if (Test-Path $userLog) { Get-Content $userLog | ForEach-Object { Log "  $_" } } else { Log '  missing (expected after -Arm -Real; after -Arm: Windows did not run the wrapper, or ran it as another user)' }
# 9705/9706 start/finish of the Run key, 9707/9708 start/finish of each command in it.
$ev = @(Get-WinEvent -FilterHashtable @{ LogName = 'Microsoft-Windows-Shell-Core/Operational'; Id = 9705, 9706, 9707, 9708; StartTime = $boot } -ErrorAction SilentlyContinue | Sort-Object TimeCreated)
Log "Shell-Core Run events since boot: $($ev.Count)"
$ev | ForEach-Object { Log ("  {0:HH:mm:ss} [{1}] {2}" -f $_.TimeCreated, $_.Id, ($_.Message -replace '\s+', ' ')) }
Remove-ItemProperty $runKey -Name CustomVPNClient -ErrorAction SilentlyContinue
Remove-Item $dir -Recurse -Force -ErrorAction SilentlyContinue
Log 'Run value and wrapper removed (the client setting "start with Windows" is off; turn it on again in the GUI if needed)'
Log "done. Results: $res"
