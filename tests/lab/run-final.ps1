#Requires -RunAsAdministrator
# Final check before a release: every lab run in one go, on the build installed by
# SplitwaySetup.exe. Run INSIDE the lab VM from an elevated PowerShell with any VPN on the host or
# router switched off:
#   powershell -ExecutionPolicy Bypass -File <lab>\run\final\run-final.ps1
#   ... part 1 ends by killing the service and the GUI mid-session and rebooting (V13); sign in
#   again, wait until the desktop has settled, then:
#   powershell -ExecutionPolicy Bypass -File <lab>\run\final\run-final.ps1 -AfterReboot
# Part 1, each run writing its own results file:
#   rename        CustomVPNClient (the old name) blocks the Splitway setup; removing it leaves no
#                 service, adapter, driver package, files or logon entry behind
#   run-installer -InstallOnly   install, service, files, shortcut, one connect per profile
#   run-us1..us5, run-dns        001 quickstart V1-V13 (T106), with Q12 in run-us2
#   run-adapter, run-mtu         003 US13 and US7
#   run-failover                 003 US8 (latency, failover, leak during the switch)
#   run-proxy, run-subscription  003 US10, US11 (skipped without proxy-links.txt or
#                                subscription-url.txt in the lab folder)
#   run-idle                     SC-004: nothing sent while idle (-IdleMinutes, default 20)
#   run-installer -Final         V14 over everything logged so far, both startup settings on
# Part 2 (-AfterReboot): run-installer -AfterReboot (V15, V13), run-backup (US9: export,
# uninstall, reinstall, restore), run-installer -Uninstall and -InstallOnly.
# Left to a person, listed at the end. Writes <lab>\results\final-<time>.txt with one line per
# run and every FAIL, ABORTED and measurement line from the runs.
param([switch]$AfterReboot, [switch]$NoReboot, [int]$IdleMinutes = 20)
$ErrorActionPreference = 'Continue'
$started = Get-Date
$here = $PSScriptRoot
$lab = Split-Path (Split-Path $here -Parent) -Parent
$results = Join-Path $lab 'results'
$res = Join-Path $results ("final-{0:yyyyMMdd-HHmmss}.txt" -f $started)
New-Item -ItemType Directory -Force $results | Out-Null
$script:total = 0
$script:skipped = @()

function Log([string]$m) { $line = "[{0:HH:mm:ss}] {1}" -f (Get-Date), $m; Write-Host $line; Add-Content -Path $res -Value $line -Encoding UTF8 }
function Check([string]$what, [bool]$ok, [string]$detail = '') {
    if (-not $ok) { $script:total++ }
    Log ("{0} {1}{2}" -f $(if ($ok) { 'PASS' } else { 'FAIL' }), $what, $(if ($detail) { ": $detail" }))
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
    $lines | Where-Object { $_ -match '^\[' -and $_ -match 'FAIL|ABORTED|SKIP|SC-00|Q12|V5 add rule|V6|state \S+ after|connect after install' } | ForEach-Object { Log "    $_" }
}
function Need([string]$file, [string]$script) {
    if (Test-Path (Join-Path $lab $file)) { return $true }
    $script:skipped += "$script (no $lab\$file)"
    Log "SKIP ${script}: put the input in $lab\$file to run it"
    $false
}
function Diagnostics {
    $logs = Join-Path $env:ProgramData 'Splitway\logs'
    $crash = Join-Path $logs 'crash.log'
    if ((Test-Path $crash) -and (Get-Item $crash).LastWriteTime -ge $started) {
        $l = @(Get-Content $crash)
        $heads = @(for ($k = 0; $k -lt $l.Count; $k++) { if ($l[$k] -match '^(panic|fatal error|Exception)') { $k } })
        foreach ($h in ($heads | Select-Object -Last 3)) { Log "CRASH DUMP:`n$(($l[$h..([Math]::Min($h + 50, $l.Count - 1))]) -join "`n")" }
        if (-not $heads) { Log "crash.log changed but has no panic line; last lines:`n$(($l | Select-Object -Last 40) -join "`n")" }
    }
}
function Apps([string]$name) {
    @(Get-ItemProperty 'HKLM:\Software\Microsoft\Windows\CurrentVersion\Uninstall\*' -ErrorAction SilentlyContinue |
            Where-Object { $_.DisplayName -eq $name -and $_.BundleCachePath })
}

# The client was called CustomVPNClient up to 0.3.4. Setup must refuse while it is installed, and
# removing it the normal way must leave nothing that would clash with Splitway.
function OldName {
    $setup = Join-Path $here 'SplitwaySetup.exe'
    $old = Apps 'CustomVPNClient' | Select-Object -First 1
    if (-not $old) { Log 'rename: CustomVPNClient is not installed; the block and the removal are not checked'; $script:skipped += 'rename checks (CustomVPNClient not installed)'; return }
    if (-not (Apps 'Splitway')) {
        $log = Join-Path $results ("final-blocked-{0:yyyyMMdd-HHmmss}.log" -f (Get-Date))
        $x = Start-Process $setup -ArgumentList '/quiet', '/norestart', '/log', "`"$log`"" -Wait -PassThru
        Check 'rename: Splitway setup refuses while CustomVPNClient is installed' ($x.ExitCode -ne 0 -and -not (Apps 'Splitway') -and -not (Get-Service splitway-svc -ErrorAction SilentlyContinue)) "exit $($x.ExitCode)"
        # Burn writes the MSI log beside its own, named <log>_000_<package>.log.
        $msg = Select-String -Path ($log -replace '\.log$', '*.log') -Pattern 'previous name' -SimpleMatch -ErrorAction SilentlyContinue | Select-Object -First 1
        Check 'rename: the refusal names the old program' ([bool]$msg)
    }
    $x = Start-Process $old.BundleCachePath -ArgumentList '/uninstall', '/quiet', '/norestart' -Wait -PassThru
    Check 'rename: CustomVPNClient uninstalls' ($x.ExitCode -in 0, 3010) "exit $($x.ExitCode)"
    Start-Sleep 3
    Check 'rename: no CustomVPNClient entry in Apps' (-not (Apps 'CustomVPNClient'))
    Check 'rename: no CustomVPNClient service' (-not (Get-Service CustomVPNClient -ErrorAction SilentlyContinue))
    $ad = @(Get-NetAdapter -IncludeHidden -ErrorAction SilentlyContinue | Where-Object { $_.Name -like 'CustomVPNClient*' -or $_.Name -eq 'cvpn-ovpn' } | ForEach-Object Name)
    Check 'rename: no CustomVPNClient adapters' ($ad.Count -eq 0) ($ad -join ', ')
    Check 'rename: no program folder' (-not (Test-Path (Join-Path $env:ProgramFiles 'CustomVPNClient\vpnsvc.exe')))
    $run = @('HKLM:\Software\Microsoft\Windows\CurrentVersion\Run', 'HKCU:\Software\Microsoft\Windows\CurrentVersion\Run') |
        ForEach-Object { (Get-ItemProperty $_ -ErrorAction SilentlyContinue).PSObject.Properties | Where-Object { "$($_.Value)" -like '*CustomVPNClient*' } | ForEach-Object Name }
    Check 'rename: no logon entry' (-not $run) "$run"
    $dco = @(Get-WindowsDriver -Online -ErrorAction SilentlyContinue | Where-Object { $_.OriginalFileName -like '*ovpn-dco.inf' })
    Log "rename: ovpn-dco packages in the driver store after the removal: $($dco.Count) (0 unless another OpenVPN uses it)"
    Log "rename: data left in %ProgramData%\CustomVPNClient: $(Test-Path (Join-Path $env:ProgramData 'CustomVPNClient')) (kept by design unless deleted at uninstall)"
}

Start-Transcript -Path ($res -replace '\.txt$', '-console.txt') | Out-Null
Log "final check on $env:COMPUTERNAME, Windows $([Environment]::OSVersion.Version), part $(if ($AfterReboot) { '2 (after reboot)' } else { '1' })"
try {
    if ($AfterReboot) {
        Step 'run-installer.ps1' 'installer' @('-AfterReboot')
        Step 'run-backup.ps1' 'backup'
        Step 'run-installer.ps1' 'installer' @('-Uninstall')
        Step 'run-installer.ps1' 'installer' @('-InstallOnly')
        Diagnostics
        Log "final check part 2: $script:total failure(s)."
        Log 'Left to a person (record the outcome in the chat):'
        Log '  V12 sleep/wake: connect in the window; from the host save the VM (Hyper-V Manager: Save) and start it again; the window shows Reconnecting or stays Connected, then Connected, and https://1.1.1.1/cdn-cgi/trace shows the VPN address.'
        Log '  SC-001: time a first connect in the window: Import profile, select it, Connect; under 2 minutes to Connected.'
        Log '  Tray (Q1): connect, switch profile and disconnect from the tray menu; the icon follows the state.'
        Log '  Look (Q2): every tab in light and dark, at 100% and 150% display scaling; English and Russian.'
        return
    }

    if (-not (Test-Path (Join-Path $here 'SplitwaySetup.exe'))) { throw 'SplitwaySetup.exe missing next to this script' }
    # A VPN on the host or router to a lab server makes the own address equal that server's, and the
    # server drops one of the two sessions (run-t106.ps1). Addresses are compared, never logged.
    $own = ((& curl.exe -s --max-time 8 'https://1.1.1.1/cdn-cgi/trace' 2>&1 | Select-String '^ip=').Line -replace '^ip=', '').Trim()
    if (-not $own) { throw 'no internet in the VM before the test' }
    $hosts = @(foreach ($f in @(Get-ChildItem $lab -File | Where-Object { $_.Extension -in '.conf', '.ovpn' })) {
            foreach ($m in [regex]::Matches([IO.File]::ReadAllText($f.FullName), '(?m)^\s*(?:Endpoint\s*=\s*([^:\s]+):\d+|remote\s+(\S+))')) {
                if ($m.Groups[1].Success) { $m.Groups[1].Value } else { $m.Groups[2].Value }
            }
        })
    $linksFile = Join-Path $lab 'proxy-links.txt'
    if (Test-Path $linksFile) { $hosts += @([regex]::Matches([IO.File]::ReadAllText($linksFile), '@([^:/?#\[\]\s]+):\d+') | ForEach-Object { $_.Groups[1].Value }) }
    foreach ($h in $hosts) {
        $ips = try { @([Net.Dns]::GetHostAddresses($h) | ForEach-Object { $_.ToString() }) } catch { @() }
        if ($ips -contains $own) { throw "the VM's public address equals a lab VPN server: switch off the VPN on the host or router, then run again" }
    }
    Log 'precondition: the public address is not a lab VPN server'

    OldName
    Step 'run-installer.ps1' 'installer' @('-InstallOnly')
    Step 'run-us1.ps1' 'us1'
    Step 'run-us2.ps1' 'us2'
    Step 'run-us3.ps1' 'us3'
    Step 'run-us4.ps1' 'us4'
    Step 'run-us5.ps1' 'us5'
    Step 'run-dns.ps1' 'dns'
    Step 'run-adapter.ps1' 'adapter'
    Step 'run-mtu.ps1' 'mtu'
    Step 'run-failover.ps1' 'failover'
    if (Need 'proxy-links.txt' 'run-proxy.ps1') { Step 'run-proxy.ps1' 'proxy' }
    if (Need 'subscription-url.txt' 'run-subscription.ps1') { Step 'run-subscription.ps1' 'subscription' }
    Step 'run-idle.ps1' 'idle' @('-Minutes', "$IdleMinutes")
    Step 'run-installer.ps1' 'installer' @('-Final')
    Diagnostics
    if ($script:skipped) { Log "not run: $($script:skipped -join '; ')" }
    Log ("final check part 1: {0} failure(s) in {1:N0} min." -f $script:total, ((Get-Date) - $started).TotalMinutes)

    if ($NoReboot) { Log 'NEXT: reboot the VM yourself, sign in, and run this script with -AfterReboot.'; return }
    Log 'V13: killing vpnsvc and vpnui while connected and rebooting at once. Sign in afterwards and run this script with -AfterReboot.'
    Stop-Process -Name splitway-ui, splitway-svc -Force -ErrorAction SilentlyContinue
    Stop-Transcript | Out-Null
    Restart-Computer -Force
} catch {
    $script:total++
    Log "ABORTED: $_ (script line $($_.InvocationInfo.ScriptLineNumber))"
} finally {
    try { Stop-Transcript | Out-Null } catch { }
}
