#Requires -RunAsAdministrator
# Feature 003 US7, US13, T145 in one go (T072, T073, T154, Hysteria2), run INSIDE the lab VM from
# an elevated PowerShell with any VPN on the host or router switched off:
#   powershell -ExecutionPolicy Bypass -File <lab>\run\us7-13\run-us7-13.ps1
# The bundle folder holds CustomVPNClientSetup.exe and the lab scripts. Runs, each writing its
# own results file:
#   run-installer -InstallOnly  installs or upgrades to the bundle's setup: no OpenVPN adapter
#                               after setup (US13), the driver package installed, one connect
#                               per profile, the adapter gone after each OpenVPN disconnect
#   run-adapter                 US13: adapter only while connected, kept between reconnect
#                               attempts, removed after a service crash, DRIVER_MISSING and Repair
#   run-mtu                     US7: NIC MTU 1492, AmneziaWG without an MTU line, 5 x 50 MB,
#                               DHCP renew under the kill switch
#   run-speed                   US7 T073: throughput and latency of every profile
#   run-proxy                   US10 + T145: every link in <lab>\proxy-links.txt; add a
#                               hysteria2:// line to test Hysteria2 (skipped without the file)
# Writes <lab>\results\us7-13-<time>.txt with one line per run and every FAIL and ABORTED line.
$ErrorActionPreference = 'Continue'
$started = Get-Date
$here = $PSScriptRoot
$lab = Split-Path (Split-Path $here -Parent) -Parent
$results = Join-Path $lab 'results'
$res = Join-Path $results ("us7-13-{0:yyyyMMdd-HHmmss}.txt" -f $started)
New-Item -ItemType Directory -Force $results | Out-Null
$script:total = 0
$script:skipped = @()

function Log([string]$m) { $line = "[{0:HH:mm:ss}] {1}" -f (Get-Date), $m; Write-Host $line; Add-Content -Path $res -Value $line -Encoding UTF8 }
function Step([string]$script, [string]$prefix, [string[]]$extra = @()) {
    $t0 = Get-Date
    Log "--- $script $($extra -join ' ')"
    & powershell.exe -NoProfile -ExecutionPolicy Bypass -File (Join-Path $here $script) @extra
    $file = Get-ChildItem $results -Filter "$prefix-*.txt" | Where-Object { $_.Name -notlike '*-console.txt' -and $_.LastWriteTime -ge $t0 } |
        Sort-Object LastWriteTime -Descending | Select-Object -First 1
    if (-not $file) { $script:total++; Log ("FAIL {0}: wrote no results file ({1:N0} s)" -f $script, ((Get-Date) - $t0).TotalSeconds); return }
    $lines = Get-Content $file.FullName -Encoding UTF8
    $summary = $lines | Where-Object { $_ -match '(\d+) failure\(s\)' } | Select-Object -Last 1
    $n = if ($summary -match '(\d+) failure\(s\)') { [int]$Matches[1] } else { 0 }
    $script:total += $n
    Log ("{0} {1}: {2} failure(s) in {3:N0} s, {4}" -f $(if ($n) { 'FAIL' } else { 'PASS' }), $script, $n, ((Get-Date) - $t0).TotalSeconds, $file.Name)
    $lines | Where-Object { $_ -match '^\[' -and $_ -match 'FAIL|ABORTED|SC-00|median|first request|time to Connected|Mbit' } | ForEach-Object { Log "    $_" }
}
function Need([string]$file, [string]$script) {
    if (Test-Path (Join-Path $lab $file)) { return $true }
    $script:skipped += "$script (no $lab\$file)"
    Log "SKIP ${script}: put the input in $lab\$file and run the script again"
    $false
}

Start-Transcript -Path ($res -replace '\.txt$', '-console.txt') | Out-Null
Log "US7/US13/Hysteria2 on $env:COMPUTERNAME, Windows $([Environment]::OSVersion.Version)"
try {
    if (-not (Test-Path (Join-Path $here 'CustomVPNClientSetup.exe'))) { throw "CustomVPNClientSetup.exe is not in $here" }
    # A VPN on the host or router to a lab server makes the own address equal that server's, and
    # the server drops one of the two sessions (run-t106.ps1). Addresses are compared, never logged.
    $own = ((& curl.exe -s --max-time 8 'https://1.1.1.1/cdn-cgi/trace' 2>&1 | Select-String '^ip=').Line -replace '^ip=', '').Trim()
    if (-not $own) { throw 'no internet in the VM before the test' }
    $hosts = @(foreach ($f in @(Get-ChildItem $lab -File | Where-Object { $_.Extension -in '.conf', '.ovpn' })) {
            foreach ($m in [regex]::Matches([IO.File]::ReadAllText($f.FullName), '(?m)^\s*(?:Endpoint\s*=\s*([^:\s]+):\d+|remote\s+(\S+))')) {
                if ($m.Groups[1].Success) { $m.Groups[1].Value } else { $m.Groups[2].Value }
            }
        })
    $linksFile = Join-Path $lab 'proxy-links.txt'
    if (Test-Path $linksFile) {
        $links = [IO.File]::ReadAllText($linksFile)
        $hosts += @([regex]::Matches($links, '@([^:/?#\[\]\s]+)(?::\d+)?') | ForEach-Object { $_.Groups[1].Value })
        if ($links -notmatch '(?im)^\s*(hysteria2|hy2)://') { Log "NOTE: $linksFile has no hysteria2:// line, so Hysteria2 (T145) is not tried on a live server" }
    }
    foreach ($h in $hosts) {
        $ips = try { @([Net.Dns]::GetHostAddresses($h) | ForEach-Object { $_.ToString() }) } catch { @() }
        if ($ips -contains $own) { throw "the VM's public address equals a lab VPN server: switch off the VPN on the host or router, then run again" }
    }
    Log 'precondition: the public address is not a lab VPN server'
    Step 'run-installer.ps1' 'installer' @('-InstallOnly')
    Step 'run-adapter.ps1' 'adapter'
    Step 'run-mtu.ps1' 'mtu'
    Step 'run-speed.ps1' 'speed'
    if (Need 'proxy-links.txt' 'run-proxy.ps1') { Step 'run-proxy.ps1' 'proxy' }
} catch {
    $script:total++
    Log "ABORTED: $_"
} finally {
    if ($script:skipped) { Log "not run: $($script:skipped -join '; ')" }
    Log "US7/US13/Hysteria2 done: $script:total failure(s). Results: $res"
    Stop-Transcript | Out-Null
}
