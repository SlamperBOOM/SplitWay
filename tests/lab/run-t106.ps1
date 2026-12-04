#Requires -RunAsAdministrator
# T106: the full quickstart V1-V15 on the build installed by CustomVPNClientSetup.exe, run INSIDE
# the lab VM from an elevated PowerShell with any VPN on the host or router switched off:
#   powershell -ExecutionPolicy Bypass -File <lab>\run\t106\run-t106.ps1
#   ... the script ends by killing the service and the GUI mid-session and rebooting (V13); sign
#   in again, then:
#   powershell -ExecutionPolicy Bypass -File <lab>\run\t106\run-t106.ps1 -AfterReboot
# Part 1 runs, each writing its own results file:
#   run-installer -InstallOnly  install or upgrade, service, files, shortcut, one connect
#   run-us1                     V1 per protocol (SC-007), V2 bad import, crash recovery
#   run-us2                     V3 blacklist, V5 live edit (SC-004)
#   run-us3                     V4 whitelist
#   run-us4                     V6 5,000-line import (SC-005), V7 explain, per-profile policies
#   run-us5                     V10/V11 kill switch on/off, V12 network change, V13 crash
#   run-dns                     V8 DNS split (pktmon), V9 IPv6
#   run-installer -Final        connect, V14 over everything logged so far, both settings on
# Part 2 (-AfterReboot): run-installer -AfterReboot for V15 and V13 (internet after the reboot),
# then -RemoveOfficial (uninstalls the official OpenVPN and AmneziaWG, connects every profile),
# -Uninstall (Q6), and -InstallOnly again (reinstall keeps the profiles).
# Left to a person, listed at the end: V12 sleep/wake and SC-001 (first connect within 2 minutes).
# Writes <lab>\results\t106-<time>.txt with one line per run and every FAIL, ABORTED, and
# measurement line from the runs.
param([switch]$AfterReboot, [switch]$NoReboot)
$ErrorActionPreference = 'Continue'
$started = Get-Date
$here = $PSScriptRoot
$lab = Split-Path (Split-Path $here -Parent) -Parent
$results = Join-Path $lab 'results'
$res = Join-Path $results ("t106-{0:yyyyMMdd-HHmmss}.txt" -f $started)
New-Item -ItemType Directory -Force $results | Out-Null
$script:total = 0

function Log([string]$m) { $line = "[{0:HH:mm:ss}] {1}" -f (Get-Date), $m; Write-Host $line; Add-Content -Path $res -Value $line -Encoding UTF8 }
# Service crash dumps written during this run, from each panic line, and the install log (002:
# per-script diagnostics printed only tails, which never showed the panic).
function Diagnostics {
    $logs = Join-Path $env:ProgramData 'CustomVPNClient\logs'
    $crash = Join-Path $logs 'crash.log'
    if ((Test-Path $crash) -and (Get-Item $crash).LastWriteTime -ge $started) {
        $l = @(Get-Content $crash)
        $heads = @(for ($k = 0; $k -lt $l.Count; $k++) { if ($l[$k] -match '^(panic|fatal error|Exception)') { $k } })
        foreach ($h in ($heads | Select-Object -Last 3)) { Log "CRASH DUMP:`n$(($l[$h..([Math]::Min($h + 50, $l.Count - 1))]) -join "`n")" }
        if (-not $heads) { Log "crash.log changed but has no panic line; last lines:`n$(($l | Select-Object -Last 40) -join "`n")" }
    }
    $inst = Join-Path $logs 'install.log'
    if (Test-Path $inst) { Log "install.log:`n$((Get-Content $inst -Tail 10) -join "`n")" }
}
function Step([string]$script, [string]$prefix, [string[]]$extra = @()) {
    $t0 = Get-Date
    Log "--- $script $($extra -join ' ')"
    & powershell.exe -NoProfile -ExecutionPolicy Bypass -File (Join-Path $here $script) @extra
    $file = Get-ChildItem $results -Filter "$prefix-*.txt" | Where-Object { $_.Name -notlike '*-console.txt' -and $_.LastWriteTime -ge $t0 } |
        Sort-Object LastWriteTime -Descending | Select-Object -First 1
    if (-not $file) { $script:total++; Log ("FAIL {0}: wrote no results file ({1:N0} s)" -f $script, ((Get-Date) - $t0).TotalSeconds); return }
    $lines = Get-Content $file.FullName -Encoding UTF8
    $summary = $lines | Where-Object { $_ -match '(\d+) failure\(s\)' } | Select-Object -Last 1
    $n = if ($summary -match '(\d+) failure\(s\)') { [int]$Matches[1] } else { 1 }
    $script:total += $n
    Log ("{0} {1}: {2} failure(s) in {3:N0} s, {4}" -f $(if ($n) { 'FAIL' } else { 'PASS' }), $script, $n, ((Get-Date) - $t0).TotalSeconds, $file.Name)
    # Failures and the measurements T106 records (SC-001/004/005/007), without the service log tail.
    $lines | Where-Object { $_ -match '^\[' -and $_ -match 'FAIL|ABORTED|SC-00|V5 add rule|V6|state \S+ after|connect after install' } | ForEach-Object { Log "    $_" }
}

Start-Transcript -Path ($res -replace '\.txt$', '-console.txt') | Out-Null
Log "T106 on $env:COMPUTERNAME, Windows $([Environment]::OSVersion.Version), part $(if ($AfterReboot) { '2 (after reboot)' } else { '1' })"
try {
    if ($AfterReboot) {
        Step 'run-installer.ps1' 'installer' @('-AfterReboot')
        # Feature 002: the client without the official programs (US2), removal (US4, Q6), and a
        # reinstall that finds the profiles again (US4 scenario 3).
        Step 'run-installer.ps1' 'installer' @('-RemoveOfficial')
        Step 'run-installer.ps1' 'installer' @('-Uninstall')
        Step 'run-installer.ps1' 'installer' @('-InstallOnly')
        Diagnostics
        Log "T106 part 2: $script:total failure(s)."
        Log 'Left to a person (record the outcome in the chat):'
        Log '  V12 sleep/wake: connect in the window; from the host save the VM (Hyper-V Manager: Save), start it again; the window must show Reconnecting or stay Connected, then Connected, and https://1.1.1.1/cdn-cgi/trace must show the VPN address.'
        Log '  SC-001: time a first connect in the window: Import profile (choose a lab .conf/.ovpn), select it, Connect; under 2 minutes to Connected. Delete the extra copy afterwards.'
        return
    }

    if (-not (Test-Path (Join-Path $here 'CustomVPNClientSetup.exe'))) { throw 'CustomVPNClientSetup.exe missing next to this script' }
    # A VPN on the host or router to the same server makes the own address equal the exit
    # address, and the server drops one of the two sessions (lab run 2026-11-29 21:46). Addresses
    # are compared, never written to the results.
    $own = ((& curl.exe -s --max-time 8 'https://1.1.1.1/cdn-cgi/trace' 2>&1 | Select-String '^ip=').Line -replace '^ip=', '').Trim()
    if (-not $own) { throw 'no internet in the VM before the test' }
    foreach ($f in @(Get-ChildItem $lab -File | Where-Object { $_.Extension -in '.conf', '.ovpn' })) {
        foreach ($m in [regex]::Matches([IO.File]::ReadAllText($f.FullName), '(?m)^\s*(?:Endpoint\s*=\s*([^:\s]+):\d+|remote\s+(\S+))')) {
            $h = if ($m.Groups[1].Success) { $m.Groups[1].Value } else { $m.Groups[2].Value }
            $ips = try { @([Net.Dns]::GetHostAddresses($h) | ForEach-Object { $_.ToString() }) } catch { @() }
            if ($ips -contains $own) { throw "the VM's public address equals the server of $($f.Name): switch off the VPN on the host or router, then run again" }
        }
    }
    Log 'precondition: the public address is not a lab VPN server'
    Step 'run-installer.ps1' 'installer' @('-InstallOnly')
    Step 'run-us1.ps1' 'us1'
    Step 'run-us2.ps1' 'us2'
    Step 'run-us3.ps1' 'us3'
    Step 'run-us4.ps1' 'us4'
    Step 'run-us5.ps1' 'us5'
    Step 'run-dns.ps1' 'dns'
    Step 'run-installer.ps1' 'installer' @('-Final')
    Diagnostics
    Log ("T106 part 1: {0} failure(s) in {1:N0} min." -f $script:total, ((Get-Date) - $started).TotalMinutes)

    if ($NoReboot) { Log 'NEXT: reboot the VM yourself, sign in, and run this script with -AfterReboot.'; return }
    # V13 second half: the service and the GUI die mid-session, then the machine restarts.
    Log 'V13: killing vpnsvc and vpnui while connected and rebooting at once. Sign in afterwards and run this script with -AfterReboot.'
    Stop-Process -Name vpnui, vpnsvc -Force -ErrorAction SilentlyContinue
    Stop-Transcript | Out-Null
    Restart-Computer -Force
} catch {
    $script:total++
    Log "ABORTED: $_ (script line $($_.InvocationInfo.ScriptLineNumber))"
} finally {
    try { Stop-Transcript | Out-Null } catch { }
}
