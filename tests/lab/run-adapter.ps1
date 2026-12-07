#Requires -RunAsAdministrator
# US13 validation (feature 003 T154, quickstart Q13): the OpenVPN adapter exists only while
# connected. Run INSIDE the lab VM from an elevated PowerShell with any VPN on the host or router
# switched off, on a client installed by CustomVPNClientSetup.exe (run-installer.ps1 -InstallOnly):
#   powershell -ExecutionPolicy Bypass -File <lab>\run\us7-13\run-adapter.ps1
# Needs one OpenVPN profile (imported from the lab folder when none exists).
#   1. Disconnected: tapctl lists no CustomVPNClient-OpenVPN and no cvpn-ovpn; the driver
#      package the client recorded is in the driver store.
#   2. Five connects: the adapter is there while Connected and gone once Disconnected; time to
#      Connected compared with the 0.3.x connects in older installer-*.txt results (baseline).
#   3. Server outage with the kill switch: openvpn.exe blocked in Windows Firewall and killed;
#      the adapter stays between reconnect attempts and there is exactly one after the
#      reconnect; first request through the tunnel after Connected (T073: the ~2.9 s delay), with
#      the openvpn log lines of the reconnect.
#   4. vpnsvc.exe killed while connected: after the service restarts no adapter is left and the
#      internet works directly.
#   5. Driver package deleted with pnputil: connect fails with DRIVER_MISSING and creates no
#      adapter; the bundle's Repair puts the package back and the connect works. Skipped when the
#      package is shared with an official OpenVPN (002 FR-006).
# Writes <lab>\results\adapter-<time>.txt. No addresses or keys are written to it.
$ErrorActionPreference = 'Continue'
$started = Get-Date
$bundle = $PSScriptRoot
$lab = Split-Path (Split-Path $bundle -Parent) -Parent
$dest = Join-Path $env:ProgramFiles 'CustomVPNClient'
$data = Join-Path $env:ProgramData 'CustomVPNClient'
$tapctl = Join-Path $dest 'engines\openvpn\tapctl.exe'
$res = Join-Path $lab ("results\adapter-{0:yyyyMMdd-HHmmss}.txt" -f $started)
New-Item -ItemType Directory -Force (Split-Path $res) | Out-Null
$script:fails = 0
$fwRule = 'CVPN-US13-server-down'
$inv = [Globalization.CultureInfo]::InvariantCulture

function Log([string]$m) { $line = "[{0:HH:mm:ss}] {1}" -f (Get-Date), $m; Write-Host $line; Add-Content -Path $res -Value $line -Encoding UTF8 }
function Check([string]$what, [bool]$ok, [string]$detail) {
    if (-not $ok) { $script:fails++ }
    Log ("{0} {1}: {2}" -f $(if ($ok) { 'PASS' } else { 'FAIL' }), $what, $detail)
}
function Ip([string[]]$extra = @()) {
    $out = & curl.exe -s --max-time 6 @extra 'https://1.1.1.1/cdn-cgi/trace' 2>&1
    $hit = ($out | Select-String '^ip=').Line
    if ($hit) { return $hit.Substring(3).Trim() }
    "FAILED (exit $LASTEXITCODE)"
}
# The ovpn-dco adapters tapctl lists (present ones only, unlike Get-NetAdapter).
function DcoAdapters {
    @(& $tapctl list --hwid ovpn-dco 2>$null | ForEach-Object { $f = "$_".Trim() -split "`t"; if ($f.Count -ge 2) { $f[1].Trim() } })
}
function Own { @(DcoAdapters | Where-Object { $_ -like 'CustomVPNClient-OpenVPN*' -or $_ -eq 'cvpn-ovpn' }) }
function Block([bool]$on) {
    Remove-NetFirewallRule -DisplayName $fwRule -ErrorAction SilentlyContinue
    if ($on) { New-NetFirewallRule -DisplayName $fwRule -Direction Outbound -Program "$dest\engines\openvpn\openvpn.exe" -Action Block | Out-Null }
}
function Product { Get-ItemProperty 'HKLM:\Software\Microsoft\Windows\CurrentVersion\Uninstall\*' -ErrorAction SilentlyContinue | Where-Object { $_.DisplayName -eq 'CustomVPNClient' -and $_.BundleCachePath } | Select-Object -First 1 }
function DriverRecord { Get-ItemProperty 'HKLM:\SOFTWARE\CustomVPNClient' -ErrorAction SilentlyContinue }
function DriverInStore([string]$oem) { [bool]$oem -and (Test-Path (Join-Path $env:windir "INF\$oem")) }

# --- pipe client: the same newline-delimited JSON protocol the GUI uses
$script:pipe = $null; $script:rpcId = 0; $script:events = New-Object System.Collections.ArrayList
function Open-Pipe {
    $deadline = (Get-Date).AddSeconds(60)
    while ($true) {
        try {
            $script:pipe = New-Object IO.Pipes.NamedPipeClientStream('.', 'CustomVPNClient', [IO.Pipes.PipeDirection]::InOut)
            $script:pipe.Connect(5000)
            break
        } catch { if ((Get-Date) -gt $deadline) { throw "service pipe not reachable: $_" }; Start-Sleep 1 }
    }
    $script:pipeOut = New-Object IO.StreamWriter($script:pipe); $script:pipeOut.AutoFlush = $true
    $script:pipeIn = New-Object IO.StreamReader($script:pipe)
    $null = Rpc 'hello' @{ clientVersion = 'lab-adapter' }
}
function Rpc([string]$method, $params) {
    $script:rpcId++
    $req = [ordered]@{ v = 1; id = "r$script:rpcId"; method = $method }
    if ($null -ne $params) { $req.params = $params }
    $script:pipeOut.WriteLine(($req | ConvertTo-Json -Compress -Depth 8))
    while ($true) {
        $task = $script:pipeIn.ReadLineAsync()
        if (-not $task.Wait(60000)) { throw "no answer from the service to $method within 60 s" }
        if ($null -eq $task.Result) { throw "the service closed the pipe during $method" }
        $m = $task.Result | ConvertFrom-Json
        if ($m.event) { if ($m.event -ne 'session.traffic') { [void]$script:events.Add($m) }; continue }
        if ($m.id -eq "r$script:rpcId") { return $m }
    }
}
function WaitSession([string[]]$states, [int]$seconds) {
    $deadline = (Get-Date).AddSeconds($seconds)
    do {
        $s = (Rpc 'session.status').result
        if ($states -contains $s.state) { return $s }
        Start-Sleep -Milliseconds 200
    } while ((Get-Date) -lt $deadline)
    return $s
}
function Disconnect {
    $null = Rpc 'session.disconnect'
    $null = WaitSession @('Disconnected') 30
}
# Time to Connected for "connect after install ... [openvpn]" lines of older installer results.
function Baseline {
    $times = foreach ($f in @(Get-ChildItem (Join-Path $lab 'results') -Filter 'installer-*.txt' -ErrorAction SilentlyContinue | Where-Object { $_.Name -notlike '*-console.txt' -and $_.LastWriteTime -lt $started })) {
        foreach ($l in [IO.File]::ReadAllLines($f.FullName)) {
            if ($l -match 'PASS connect after install .*\[openvpn\].*: Connected in ([\d.,]+) s') { [double]::Parse(($Matches[1] -replace ',', '.'), $inv) }
        }
    }
    @($times)
}
function Median([double[]]$xs) {
    if ($xs.Count -eq 0) { return [double]::NaN }
    $s = @($xs | Sort-Object)
    if ($s.Count % 2) { return $s[[int][math]::Floor($s.Count / 2)] }
    ($s[$s.Count / 2 - 1] + $s[$s.Count / 2]) / 2
}

Start-Transcript -Path ($res -replace '\.txt$', '-console.txt') | Out-Null
Log "US13 adapter run on $env:COMPUTERNAME, Windows $([Environment]::OSVersion.Version)"
$ovpn = $null
try {
    Block $false
    if (-not (Get-Service CustomVPNClient -ErrorAction SilentlyContinue)) { throw 'CustomVPNClient is not installed: run run-installer.ps1 -InstallOnly first' }
    if (-not (Test-Path $tapctl)) { throw "$tapctl is missing" }
    $own = Ip
    if ($own -like 'FAILED*') { throw 'no internet in the VM before the test' }
    $ours = @('CustomVPNClient-Rules', 'CustomVPNClient-AmneziaWG', 'CustomVPNClient-OpenVPN')
    $nic = (Get-NetRoute -DestinationPrefix 0.0.0.0/0 | Where-Object { $ours -notcontains $_.InterfaceAlias } | Sort-Object { $_.RouteMetric + $_.InterfaceMetric } | Select-Object -First 1).InterfaceAlias
    $leakArgs = @('--interface', $nic)
    Start-Service CustomVPNClient
    Open-Pipe
    $profiles = @((Rpc 'profile.list').result | Where-Object { $_ })
    if (-not ($profiles | Where-Object protocol -EQ 'openvpn')) {
        foreach ($f in @(Get-ChildItem $lab -File -Filter '*.ovpn')) {
            $r = Rpc 'profile.import' @{ content = [IO.File]::ReadAllText($f.FullName); sourceName = $f.Name }
            if ($r.error) { Log "import $($f.Name): $($r.error.code) $($r.error.message)" }
        }
        $profiles = @((Rpc 'profile.list').result | Where-Object { $_ })
    }
    $ovpn = $profiles | Where-Object protocol -EQ 'openvpn' | Select-Object -First 1
    if (-not $ovpn) { throw 'need an OpenVPN profile (put a .ovpn file in the lab folder)' }
    Log "profile $($ovpn.name) [openvpn], kill switch $($ovpn.killSwitch)"
    $null = Rpc 'profile.update' @{ id = $ovpn.id; killSwitch = $true }
    Disconnect

    # --- 1: nothing while disconnected; the driver package is installed
    $rec = DriverRecord
    Check 'disconnected: no client OpenVPN adapter' (@(Own).Count -eq 0) "listed: $((DcoAdapters) -join ', ')"
    Check 'disconnected: not in Network Connections either' (@(Get-NetAdapter -Name CustomVPNClient-OpenVPN, cvpn-ovpn -ErrorAction SilentlyContinue).Count -eq 0) ''
    Check 'driver package recorded and in the driver store' (DriverInStore $rec.DcoDriver) "$($rec.DcoDriver) shared=$($rec.DcoDriverShared)"

    # --- 2: five connects
    $times = @()
    foreach ($i in 1..5) {
        $t0 = Get-Date
        $null = Rpc 'session.connect' @{ profileId = $ovpn.id }
        $s = WaitSession @('Connected', 'Disconnected', 'Failed') 45
        $secs = ((Get-Date) - $t0).TotalSeconds
        $up = (Own) -contains 'CustomVPNClient-OpenVPN'
        Check "connect $i" ($s.state -eq 'Connected' -and $up) ("{0} in {1:N1} s, adapter listed {2}{3}" -f $s.state, $secs, $up, $(if ($s.lastError) { "; $($s.lastError.code): $($s.lastError.message)" }))
        if ($s.state -eq 'Connected') { $times += $secs }
        $t1 = Get-Date
        Disconnect
        $left = @(Own)
        Check "disconnect $i removes the adapter" ($left.Count -eq 0) ("{0:N1} s to Disconnected; listed: {1}" -f ((Get-Date) - $t1).TotalSeconds, ($left -join ', '))
    }
    $base = Baseline
    $mNow, $mBase = (Median $times), (Median $base)
    Log ("time to Connected: median {0:N1} s now ({1}), baseline {2:N1} s over {3} older connects" -f $mNow, (($times | ForEach-Object { '{0:N1}' -f $_ }) -join ' '), $mBase, $base.Count)
    if ($base.Count) { Check 'creating the adapter adds at most 3 s to the connect' ($mNow -le $mBase + 3) ('{0:N1} s vs {1:N1} s' -f $mNow, $mBase) }
    else { Log 'no baseline: no older installer results with an OpenVPN connect' }
    $created = @(Get-Content (Join-Path $data 'logs\vpnsvc.log') -Tail 400 | Where-Object { $_ -match 'openvpn adapter (created|deleted)' } | Select-Object -Last 4)
    Log "service log:`n$($created -join "`n")"

    # --- 3: reconnect keeps the adapter
    $null = Rpc 'session.connect' @{ profileId = $ovpn.id }
    $s = WaitSession @('Connected', 'Disconnected') 45
    if ($s.state -ne 'Connected') { throw "connect before the outage: $($s.state) $($s.lastError.code)" }
    $script:events.Clear()
    Block $true
    Stop-Process -Name openvpn -Force -ErrorAction SilentlyContinue
    $s = WaitSession @('Reconnecting') 30
    Check 'server down -> Reconnecting' ($s.state -eq 'Reconnecting') "$($s.state) $($s.lastError.code)"
    $seen = @()
    $deadline = (Get-Date).AddSeconds(20)
    while ((Get-Date) -lt $deadline) { $seen += , @(Own).Count; Start-Sleep -Milliseconds 500 }
    $attempts = (Rpc 'session.status').result.attempt
    Check 'adapter kept between reconnect attempts' (@($seen | Where-Object { $_ -ne 1 }).Count -eq 0) "counts seen: $(($seen | Select-Object -Unique) -join ','); attempt $attempts"
    $leak = Ip $leakArgs
    Check 'reconnecting: request bound to the physical NIC blocked' ($leak -like 'FAILED*') $leak
    Block $false
    $s = WaitSession @('Connected') 90
    $tConn = Get-Date
    $first = $null
    while (((Get-Date) - $tConn).TotalSeconds -lt 20) {
        if ((Ip) -notlike 'FAILED*') { $first = ((Get-Date) - $tConn).TotalSeconds; break }
    }
    Check 'reconnected after the server came back' ($s.state -eq 'Connected') "$($s.state)"
    Log ('first request through the tunnel {0} after Connected (T073: was ~2.9 s)' -f $(if ($null -ne $first) { '{0:N1} s' -f $first } else { 'not within 20 s' }))
    Check 'exactly one client adapter after the reconnect' (@(Own).Count -eq 1) "listed: $((Own) -join ', ')"
    $ovpnLog = Join-Path $data 'run\openvpn.log'
    if (Test-Path $ovpnLog) { Log "openvpn log of the reconnect (T073):`n$((Get-Content $ovpnLog -Tail 40) -join "`n")" }
    Disconnect
    Check 'disconnect after the outage removes the adapter' (@(Own).Count -eq 0) "listed: $((Own) -join ', ')"

    # --- 4: service crash while connected
    $null = Rpc 'session.connect' @{ profileId = $ovpn.id }
    $s = WaitSession @('Connected', 'Disconnected') 45
    Check 'connected before the crash' ($s.state -eq 'Connected' -and @(Own).Count -eq 1) "$($s.state)"
    $script:pipe.Dispose(); $script:pipe = $null
    Stop-Process -Name vpnsvc -Force
    $deadline = (Get-Date).AddSeconds(90)
    do { Start-Sleep 2; $svc = Get-Service CustomVPNClient } while ($svc.Status -ne 'Running' -and (Get-Date) -lt $deadline)
    Check 'service restarted after the crash' ($svc.Status -eq 'Running') "$($svc.Status)"
    Open-Pipe
    Start-Sleep 3
    Check 'after the restart: no client OpenVPN adapter left' (@(Own).Count -eq 0) "listed: $((DcoAdapters) -join ', ')"
    Check 'after the restart: no openvpn.exe left' (@(Get-Process openvpn -ErrorAction SilentlyContinue).Count -eq 0) ''
    $direct = Ip
    Check 'after the restart: internet works directly' ($direct -eq $own) $(if ($direct -eq $own) { 'own address' } else { $direct })

    # --- 5: driver package missing, then Repair
    $rec = DriverRecord
    # Only an installed official OpenVPN counts: the shared flag can outlive its uninstall (lab
    # VM, 2026-12-07), and Repair then records the package as the client's own.
    if ((Test-Path 'HKLM:\SOFTWARE\OpenVPN') -or (Test-Path "$env:ProgramFiles\OpenVPN\bin\openvpn.exe")) {
        Log 'SKIP driver check: an official OpenVPN is installed and may use the package (002 FR-006)'
    } elseif (-not (DriverInStore $rec.DcoDriver)) {
        Check 'driver package present before the driver check' $false "$($rec.DcoDriver)"
    } else {
        $out = & pnputil.exe /delete-driver $rec.DcoDriver 2>&1
        Check "pnputil /delete-driver $($rec.DcoDriver)" (-not (DriverInStore $rec.DcoDriver)) "exit $LASTEXITCODE $(($out | Select-Object -Last 1))"
        $null = Rpc 'session.connect' @{ profileId = $ovpn.id }
        $s = WaitSession @('Failed', 'Disconnected', 'Connected') 45
        $code = $s.lastError.code
        if (-not $code) { $code = (@($script:events | Where-Object { $_.event -eq 'session.state' -and $_.data.error } | Select-Object -Last 1)).data.error.code }
        Check 'connect without the driver fails with DRIVER_MISSING' ($code -eq 'DRIVER_MISSING') "$($s.state) $code $($s.lastError.message)"
        $null = WaitSession @('Disconnected') 15
        Check 'no adapter created without the driver' (@(Own).Count -eq 0) "listed: $((Own) -join ', ')"
        $p = Product
        if (-not $p) { throw 'no Apps entry with a bundle cache path: cannot run Repair' }
        $burnLog = Join-Path $env:TEMP 'cvpn-repair.log'
        $script:pipe.Dispose(); $script:pipe = $null
        $x = Start-Process $p.BundleCachePath -ArgumentList '/repair', '/passive', '/norestart', '/log', "`"$burnLog`"" -Wait -PassThru
        Check 'setup /repair' ($x.ExitCode -in 0, 3010) "exit $($x.ExitCode)"
        if ($x.ExitCode -notin 0, 3010 -and (Test-Path $burnLog)) { Log "repair log tail:`n$((Get-Content $burnLog -Tail 40) -join "`n")" }
        $rec = DriverRecord
        Check 'Repair put the driver package back' (DriverInStore $rec.DcoDriver) "$($rec.DcoDriver)"
        Start-Service CustomVPNClient -ErrorAction SilentlyContinue
        Open-Pipe
        $null = Rpc 'session.connect' @{ profileId = $ovpn.id }
        $s = WaitSession @('Connected', 'Disconnected') 45
        Check 'connect after Repair' ($s.state -eq 'Connected' -and @(Own).Count -eq 1) "$($s.state) $($s.lastError.code)"
        Disconnect
        Check 'disconnect after Repair removes the adapter' (@(Own).Count -eq 0) ''
    }
} catch {
    $script:fails++
    Log "ABORTED: $_ (script line $($_.InvocationInfo.ScriptLineNumber))"
} finally {
    Block $false
    if ($script:pipe) { try { $null = Rpc 'session.disconnect' } catch { Log "cleanup failed: $_" } }
    Log "service: $((Get-Service CustomVPNClient -ErrorAction SilentlyContinue).Status); adapters listed: $((DcoAdapters) -join ', ')"
    $log = Join-Path $data 'logs\vpnsvc.log'
    if (Test-Path $log) { Log "service log tail:`n$((Get-Content $log -Tail 1500 | Where-Object { $_ -notmatch 'openvpn management' } | Select-Object -Last 150) -join "`n")" } else { Log 'no service log' }
    $crash = Join-Path $data 'logs\crash.log'
    if ((Test-Path $crash) -and (Get-Item $crash).LastWriteTime -ge $started) { Log "CRASH LOG:`n$((Get-Content $crash -Tail 80) -join "`n")" }
    Log "US13 adapter done: $script:fails failure(s). Results: $res"
    Stop-Transcript | Out-Null
}
