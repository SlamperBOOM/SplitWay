#Requires -RunAsAdministrator
# Feature 003 so far (US1 tray, installer fixes, "Keep VPN running after Quit"), run INSIDE the lab
# VM from an elevated PowerShell with any VPN on the host or router switched off, with an earlier
# CustomVPNClient installed and at least one profile imported:
#   powershell -ExecutionPolicy Bypass -File <lab>\run\003\run-003.ps1
#   ... part 1 ends by rebooting the VM; sign in again, then:
#   powershell -ExecutionPolicy Bypass -File <lab>\run\003\run-003.ps1 -AfterReboot
# Part 1, each script writing its own results file and asking the tester at its own prompts:
#   run-upgrade  setup over a running window, same setup again, uninstall keeping and deleting
#                the data, desktop shortcut, the uninstall page's checkbox (by eye)
#   run-tray     tray icon, menu and notifications per state, Quit with keepRunning on and off,
#                the app starting the stopped service without UAC
#   then turns keepRunning on and reboots.
# Part 2 (-AfterReboot): the service started with Windows on its own (start type Automatic) and
# connects; keepRunning is put back as it was before part 1 (start type follows it).
# Writes <lab>\results\003-<time>.txt with one line per run and every FAIL and ABORTED line.
param([switch]$AfterReboot, [switch]$NoReboot)
$ErrorActionPreference = 'Continue'
$started = Get-Date
$here = $PSScriptRoot
$lab = Split-Path (Split-Path $here -Parent) -Parent
$results = Join-Path $lab 'results'
$res = Join-Path $results ("003-{0:yyyyMMdd-HHmmss}.txt" -f $started)
$stateFile = Join-Path $results '003-state.json' # keepRunning before part 1, for part 2
New-Item -ItemType Directory -Force $results | Out-Null
$script:total = 0

function Log([string]$m) { $line = "[{0:HH:mm:ss}] {1}" -f (Get-Date), $m; Write-Host $line; Add-Content -Path $res -Value $line -Encoding UTF8 }
function Check([string]$what, [bool]$ok, [string]$detail) {
    if (-not $ok) { $script:total++ }
    Log ("{0} {1}: {2}" -f $(if ($ok) { 'PASS' } else { 'FAIL' }), $what, $detail)
}
function Product { Get-ItemProperty 'HKLM:\Software\Microsoft\Windows\CurrentVersion\Uninstall\*' -ErrorAction SilentlyContinue | Where-Object { $_.DisplayName -eq 'CustomVPNClient' -and $_.BundleCachePath } | Select-Object -First 1 }

# Service crash dumps written during this run and the tails of the install and service logs.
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
    $svc = Join-Path $logs 'vpnsvc.log'
    if ($script:total -and (Test-Path $svc)) { Log "vpnsvc.log tail:`n$((Get-Content $svc -Tail 30) -join "`n")" }
    $ev = Get-WinEvent -FilterHashtable @{ LogName = 'System'; ProviderName = 'Service Control Manager'; StartTime = $started } -ErrorAction SilentlyContinue |
        Where-Object { $_.Message -match 'CustomVPNClient' } | Select-Object -First 10
    foreach ($e in $ev) { Log ("SCM {0:HH:mm:ss} {1}" -f $e.TimeCreated, $e.Message) }
}

function Step([string]$script, [string]$prefix) {
    $t0 = Get-Date
    Log "--- $script"
    & powershell.exe -NoProfile -ExecutionPolicy Bypass -File (Join-Path $here $script)
    $file = Get-ChildItem $results -Filter "$prefix-*.txt" | Where-Object { $_.Name -notlike '*-console.txt' -and $_.LastWriteTime -ge $t0 } |
        Sort-Object LastWriteTime -Descending | Select-Object -First 1
    if (-not $file) { $script:total++; Log ("FAIL {0}: wrote no results file ({1:N0} s)" -f $script, ((Get-Date) - $t0).TotalSeconds); return }
    $lines = Get-Content $file.FullName -Encoding UTF8
    $summary = $lines | Where-Object { $_ -match '(\d+) failure\(s\)' } | Select-Object -Last 1
    $n = if ($summary -match '(\d+) failure\(s\)') { [int]$Matches[1] } else { 1 }
    $script:total += $n
    Log ("{0} {1}: {2} failure(s) in {3:N0} s, {4}" -f $(if ($n) { 'FAIL' } else { 'PASS' }), $script, $n, ((Get-Date) - $t0).TotalSeconds, $file.Name)
    $lines | Where-Object { $_ -match '^\[' -and $_ -match 'FAIL|ABORTED' } | ForEach-Object { Log "    $_" }
}

# --- pipe client (same protocol as the GUI)
$script:pipe = $null; $script:id = 0
function Open-Pipe {
    $script:pipe = New-Object IO.Pipes.NamedPipeClientStream('.', 'CustomVPNClient', [IO.Pipes.PipeDirection]::InOut)
    $script:pipe.Connect(30000)
    $script:pipeOut = New-Object IO.StreamWriter($script:pipe); $script:pipeOut.AutoFlush = $true
    $script:pipeIn = New-Object IO.StreamReader($script:pipe)
    $null = Rpc 'hello' @{ clientVersion = 'lab-003' }
}
function Close-Pipe { if ($script:pipe) { $script:pipe.Dispose(); $script:pipe = $null } }
function Rpc([string]$method, $params) {
    $script:id++
    $req = [ordered]@{ v = 1; id = "r$script:id"; method = $method }
    if ($null -ne $params) { $req.params = $params }
    $script:pipeOut.WriteLine(($req | ConvertTo-Json -Compress -Depth 8))
    while ($true) {
        $task = $script:pipeIn.ReadLineAsync()
        if (-not $task.Wait(45000)) { throw "no answer from the service to $method within 45 s" }
        if ($null -eq $task.Result) { throw "the service closed the pipe during $method" }
        $m = $task.Result | ConvertFrom-Json
        if ($m.event) { continue }
        if ($m.id -eq "r$script:id") { if ($m.error) { throw "${method}: $($m.error.code) $($m.error.message)" }; return $m.result }
    }
}
function WaitSession([string[]]$states, [int]$seconds) {
    $deadline = (Get-Date).AddSeconds($seconds)
    do {
        $s = Rpc 'session.status'
        if ($states -contains $s.state) { return $s }
        Start-Sleep -Milliseconds 300
    } while ((Get-Date) -lt $deadline)
    return $s
}
function EnsureService {
    if ((Get-Service CustomVPNClient -ErrorAction SilentlyContinue).Status -ne 'Running') { Start-Service CustomVPNClient -ErrorAction SilentlyContinue }
    (Get-Service CustomVPNClient).WaitForStatus('Running', [TimeSpan]::FromSeconds(30))
}

Start-Transcript -Path ($res -replace '\.txt$', '-console.txt') | Out-Null
Log "003 on $env:COMPUTERNAME, Windows $([Environment]::OSVersion.Version), part $(if ($AfterReboot) { '2 (after reboot)' } else { '1' })"
try {
    if ($AfterReboot) {
        if (-not (Test-Path $stateFile)) { throw "no ${stateFile}: run part 1 first" }
        $state = Get-Content $stateFile -Raw | ConvertFrom-Json
        $boot = (Get-CimInstance Win32_OperatingSystem).LastBootUpTime
        Check 'rebooted after part 1' ($boot -gt [datetime]$state.rebootAt) ("boot {0:HH:mm:ss}" -f $boot)
        $svc = Get-Service CustomVPNClient
        Check 'start type Automatic (keepRunning on)' ($svc.StartType -eq 'Automatic') "$($svc.StartType)"
        Check 'service running after boot without the app' ($svc.Status -eq 'Running') "$($svc.Status)"
        $sp = Get-Process vpnsvc -ErrorAction SilentlyContinue | Select-Object -First 1
        if ($sp) {
            $gui = Get-Process vpnui -ErrorAction SilentlyContinue | Select-Object -First 1
            # Started by Windows at boot, not by the app at sign-in.
            $byBoot = ($sp.StartTime - $boot).TotalSeconds -lt 180 -and (-not $gui -or $sp.StartTime -le $gui.StartTime)
            Check 'service started by Windows' $byBoot ("{0:N0} s after boot{1}" -f ($sp.StartTime - $boot).TotalSeconds, $(if ($gui) { ", app {0:N0} s after boot" -f ($gui.StartTime - $boot).TotalSeconds } else { ', app not running' }))
        }
        EnsureService
        Open-Pipe
        $p = @(Rpc 'profile.list')[0]
        $null = Rpc 'session.connect' @{ profileId = $p.id }
        $s = WaitSession @('Connected') 120
        Check "connect '$($p.name)' after the reboot" ($s.state -eq 'Connected') "$($s.state) $($s.lastError.message)"
        $null = Rpc 'session.disconnect'
        $null = WaitSession @('Disconnected') 20
        $null = Rpc 'settings.set' @{ keepRunning = [bool]$state.keepRunning }
        $want = if ($state.keepRunning) { 'Automatic' } else { 'Manual' }
        Check "keepRunning restored to $($state.keepRunning)" ((Get-Service CustomVPNClient).StartType -eq $want) "$((Get-Service CustomVPNClient).StartType)"
        Close-Pipe
        Remove-Item $stateFile -Force
        Diagnostics
        Log ("003 part 2: {0} failure(s)." -f $script:total)
        Log ("done: {0} failure(s)" -f $script:total)
        return
    }

    foreach ($f in 'CustomVPNClientSetup.exe', 'run-upgrade.ps1', 'run-tray.ps1') {
        if (-not (Test-Path (Join-Path $here $f))) { throw "$f missing next to this script" }
    }
    $before = Product
    if (-not $before) { throw 'install CustomVPNClient with an earlier CustomVPNClientSetup.exe first' }
    Log "installed $($before.DisplayVersion), setup $((Get-Item (Join-Path $here 'CustomVPNClientSetup.exe')).VersionInfo.ProductVersion)"
    # A VPN on the host or router to the same server makes the own address equal the exit
    # address, and the server drops one of the two sessions. Addresses are compared, never logged.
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
    EnsureService
    Open-Pipe
    if (-not @(Rpc 'profile.list').Count) { throw 'no profile: import one in the app first' }
    Close-Pipe

    Step 'run-upgrade.ps1' 'upgrade'
    Step 'run-tray.ps1' 'tray'

    # keepRunning on for the reboot; part 2 puts back what it was before this run (the 0.3.0
    # service reads it now, so ask after the upgrade).
    EnsureService
    Open-Pipe
    $keep = [bool](Rpc 'settings.get').keepRunning
    if (Test-Path $stateFile) { $keep = [bool](Get-Content $stateFile -Raw | ConvertFrom-Json).keepRunning } # an earlier part 1 that did not reach part 2
    $null = Rpc 'settings.set' @{ keepRunning = $true }
    Check 'start type Automatic before the reboot' ((Get-Service CustomVPNClient).StartType -eq 'Automatic') "$((Get-Service CustomVPNClient).StartType)"
    Close-Pipe
    @{ keepRunning = $keep; rebootAt = (Get-Date).ToString('o') } | ConvertTo-Json | Set-Content $stateFile -Encoding UTF8
    Diagnostics
    Log ("003 part 1: {0} failure(s) in {1:N0} min." -f $script:total, ((Get-Date) - $started).TotalMinutes)
    Log ("done: {0} failure(s)" -f $script:total)

    if ($NoReboot) { Log 'NEXT: reboot the VM yourself, sign in, and run this script with -AfterReboot.'; return }
    Log 'Rebooting in 15 s. Sign in afterwards and run this script with -AfterReboot.'
    Stop-Transcript | Out-Null
    Start-Sleep 15
    Restart-Computer -Force
} catch {
    $script:total++
    Log "ABORTED: $_ (script line $($_.InvocationInfo.ScriptLineNumber))"
    Diagnostics
    Log ("done: {0} failure(s)" -f $script:total)
} finally {
    Close-Pipe
    try { Stop-Transcript | Out-Null } catch { }
}
