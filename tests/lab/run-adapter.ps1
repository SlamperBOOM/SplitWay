#Requires -RunAsAdministrator
# OpenVPN adapter lifecycle. Run inside the lab VM from an elevated PowerShell with the host VPN
# switched off. -Install installs the setup next to this script. -Uninstall removes the
# installed bundle, keeps user data, and checks that its adapter and service are gone.
#   powershell -ExecutionPolicy Bypass -File <lab>\run\us7-13\run-adapter.ps1 -Install -ReuseOnly
# Needs one OpenVPN profile (imported from the lab folder when none exists).
#   1. Disconnected: one Splitway-OpenVPN device is present before the first connection.
#   2. Five connects: the same adapter name and GUID across connect and disconnect.
#      After disconnect, the adapter has no tunnel addresses or default route.
#   3. Server outage with the kill switch: openvpn.exe blocked in Windows Firewall and killed;
#      the adapter stays between reconnect attempts and there is exactly one after the
#      reconnect; first request through the tunnel after Connected (T073: the ~2.9 s delay), with
#      the openvpn log lines of the reconnect.
#   4. splitway-svc.exe killed while connected: the service restarts, resets the same adapter, and
#      direct internet access works.
#   5. Driver package deleted with pnputil: connect fails with DRIVER_MISSING and creates no
#      adapter; the bundle's Repair puts the package back and the connect works. Skipped when the
#      package is shared with an official OpenVPN (002 FR-006).
# Writes <lab>\results\adapter-<time>.txt.
param([switch]$ReuseOnly, [switch]$Install, [switch]$Uninstall)
$ErrorActionPreference = 'Continue'
$started = Get-Date
$bundle = $PSScriptRoot
$lab = Split-Path (Split-Path $bundle -Parent) -Parent
$dest = Join-Path $env:ProgramFiles 'Splitway'
$data = Join-Path $env:ProgramData 'Splitway'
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
    if (-not (Test-Path -LiteralPath $tapctl)) { return }
    @(& $tapctl list --hwid ovpn-dco 2>$null | ForEach-Object { $f = "$_".Trim() -split "`t"; if ($f.Count -ge 2) { $f[1].Trim() } })
}
function Own { @(DcoAdapters | Where-Object { $_ -like 'Splitway-OpenVPN*' -or $_ -eq 'cvpn-ovpn' }) }
function ClientAdapter { Get-NetAdapter -Name Splitway-OpenVPN -ErrorAction SilentlyContinue }
function AdapterIsIdle($adapter) {
    if (-not $adapter) { return $false }
    $routes = @(Get-NetRoute -InterfaceIndex $adapter.ifIndex -ErrorAction SilentlyContinue | Where-Object { $_.DestinationPrefix -in '0.0.0.0/0', '::/0' })
    $addresses = @(Get-NetIPAddress -InterfaceIndex $adapter.ifIndex -ErrorAction SilentlyContinue | Where-Object { $_.IPAddress -notmatch '^(fe80:|169\.254\.)' })
    $routes.Count -eq 0 -and $addresses.Count -eq 0
}
function Block([bool]$on) {
    Remove-NetFirewallRule -DisplayName $fwRule -ErrorAction SilentlyContinue
    if ($on) { New-NetFirewallRule -DisplayName $fwRule -Direction Outbound -Program "$dest\engines\openvpn\openvpn.exe" -Action Block | Out-Null }
}
function Product { Get-ItemProperty 'HKLM:\Software\Microsoft\Windows\CurrentVersion\Uninstall\*' -ErrorAction SilentlyContinue | Where-Object { $_.DisplayName -eq 'Splitway' -and $_.BundleCachePath } | Select-Object -First 1 }
function DriverRecord { Get-ItemProperty 'HKLM:\SOFTWARE\Splitway' -ErrorAction SilentlyContinue }
function DriverInStore([string]$oem) { [bool]$oem -and (Test-Path (Join-Path $env:windir "INF\$oem")) }

function RunSetup([string]$file, [string[]]$action) {
    $temp = Join-Path $env:TEMP ('splitway-adapter-' + [guid]::NewGuid().ToString('N'))
    New-Item -ItemType Directory -Path $temp -ErrorAction Stop | Out-Null
    $exe = Join-Path $temp 'SplitwaySetup.exe'
    $log = Join-Path $temp 'setup.log'
    Copy-Item -LiteralPath $file -Destination $exe -ErrorAction Stop
    try {
        $process = Start-Process -FilePath $exe -ArgumentList ($action + @('/quiet', '/norestart', '/log', "`"$log`"")) -WindowStyle Hidden -Wait -PassThru -ErrorAction Stop
    } finally {
        if (Test-Path -LiteralPath $log) { Copy-Item -LiteralPath $log -Destination ($res -replace '\.txt$', '-setup.txt') }
        Remove-Item -LiteralPath $exe, $log -ErrorAction SilentlyContinue
        if (-not (Get-ChildItem -LiteralPath $temp -Force | Select-Object -First 1)) { Remove-Item -LiteralPath $temp -ErrorAction SilentlyContinue }
    }
    if ($process.ExitCode -ne 0) { throw "setup exit $($process.ExitCode); see the setup log next to the report" }
}

# --- pipe client: the same newline-delimited JSON protocol the GUI uses
$script:pipe = $null; $script:rpcId = 0; $script:events = New-Object System.Collections.ArrayList
function Open-Pipe {
    $deadline = (Get-Date).AddSeconds(60)
    while ($true) {
        try {
            $script:pipe = New-Object IO.Pipes.NamedPipeClientStream('.', 'Splitway', [IO.Pipes.PipeDirection]::InOut)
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
    if ($Install -and $Uninstall) { throw 'Choose -Install or -Uninstall' }
    if ($Uninstall) {
        $product = Product
        if (-not $product) { throw 'Splitway is not installed' }
        $hadProfiles = Test-Path -LiteralPath (Join-Path $data 'profiles.json')
        RunSetup $product.BundleCachePath @('/uninstall')
        Check 'adapter removed' (-not (ClientAdapter)) ''
        Check 'service removed' (-not (Get-Service splitway-svc -ErrorAction SilentlyContinue)) ''
        Check 'both executables removed' (-not (Test-Path "$dest\splitway-ui.exe") -and -not (Test-Path "$dest\splitway-svc.exe")) ''
        if ($hadProfiles) { Check 'uninstall preserved the profiles file' (Test-Path -LiteralPath (Join-Path $data 'profiles.json')) '' }
        exit ([int]($script:fails -gt 0))
    }
    if (-not $ReuseOnly) { Block $false }
    if ($Install) {
        if (Get-Service Splitway -ErrorAction SilentlyContinue) { throw 'Uninstall the previous Splitway from Settings > Apps before running -Install' }
        $setup = Join-Path $bundle 'SplitwaySetup.exe'
        $expectedVersion = (Get-Item -LiteralPath $setup -ErrorAction Stop).VersionInfo.ProductVersion
        $priorAdapter = ClientAdapter
        RunSetup $setup @()
        Check 'expected version installed' ((Product).DisplayVersion -eq $expectedVersion) $expectedVersion
        if ($priorAdapter) {
            Check 'setup preserved the existing adapter' ((ClientAdapter).InterfaceGuid -eq $priorAdapter.InterfaceGuid) "GUID $($priorAdapter.InterfaceGuid)"
        }
    }
    if (-not (Get-Service splitway-svc -ErrorAction SilentlyContinue)) { throw 'The splitway-svc service is missing; rerun with -Install' }
    $svcImage = (Get-ItemProperty 'HKLM:\SYSTEM\CurrentControlSet\Services\splitway-svc' -Name ImagePath -ErrorAction Stop).ImagePath
    Check 'service uses the renamed executable' ($svcImage -match 'splitway-svc\.exe"?\s+run$') ''
    Check 'both renamed executables are installed' ((Test-Path "$dest\splitway-ui.exe") -and (Test-Path "$dest\splitway-svc.exe")) ''
    Check 'old service and executable names are gone' (-not (Get-Service Splitway -ErrorAction SilentlyContinue) -and -not (Test-Path "$dest\vpnui.exe") -and -not (Test-Path "$dest\vpnsvc.exe")) ''
    if (-not (Test-Path $tapctl)) { throw "$tapctl is missing" }
    Start-Service splitway-svc
    Open-Pipe
    Disconnect
    $profiles = @((Rpc 'profile.list').result | Where-Object { $_ })
    $rec = DriverRecord
    $initial = @(Own)
    $stable = ClientAdapter
    Check 'setup prepared one idle Splitway-OpenVPN adapter' ($initial.Count -eq 1 -and $initial[0] -eq 'Splitway-OpenVPN' -and (AdapterIsIdle $stable)) "GUID $($stable.InterfaceGuid)"
    Check 'driver package recorded and in the driver store' (DriverInStore $rec.DcoDriver) "$($rec.DcoDriver) shared=$($rec.DcoDriverShared)"
    $own = Ip
    if ($own -like 'FAILED*') { throw 'no internet in the VM before the test' }
    $ours = @('Splitway-Rules', 'Splitway-AmneziaWG', 'Splitway-OpenVPN')
    $nic = (Get-NetRoute -DestinationPrefix 0.0.0.0/0 | Where-Object { $ours -notcontains $_.InterfaceAlias } | Sort-Object { $_.RouteMetric + $_.InterfaceMetric } | Select-Object -First 1).InterfaceAlias
    $leakArgs = @('--interface', $nic)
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

    # --- 2: five connects
    $times = @()
    foreach ($i in 1..5) {
        $t0 = Get-Date
        $null = Rpc 'session.connect' @{ profileId = $ovpn.id }
        $s = WaitSession @('Connected', 'Disconnected', 'Failed') 45
        $secs = ((Get-Date) - $t0).TotalSeconds
        $up = (Own) -contains 'Splitway-OpenVPN'
        Check "connect $i" ($s.state -eq 'Connected' -and $up) ("{0} in {1:N1} s, adapter listed {2}{3}" -f $s.state, $secs, $up, $(if ($s.lastError) { "; $($s.lastError.code): $($s.lastError.message)" }))
        if ($s.state -eq 'Connected') { $times += $secs }
        $connected = ClientAdapter
        Check "connect $i uses the same adapter" ($connected -and $connected.InterfaceGuid -eq $stable.InterfaceGuid) "GUID $($connected.InterfaceGuid), ifIndex $($connected.ifIndex)"
        if ($s.state -eq 'Connected' -and $connected) {
            $deadline = (Get-Date).AddSeconds(16)
            do {
                $profile = Get-NetConnectionProfile -InterfaceIndex $connected.ifIndex -ErrorAction SilentlyContinue
                if ($profile.Name -eq 'Splitway-OpenVPN') { break }
                Start-Sleep -Milliseconds 250
            } while ((Get-Date) -lt $deadline)
            Check "connect $i displays a stable network name" ($profile.Name -eq 'Splitway-OpenVPN') "Name '$($profile.Name)'"
        }
        Disconnect
        $idle = ClientAdapter
        Check "disconnect $i keeps the same adapter and clears the tunnel" ((AdapterIsIdle $idle) -and $idle.InterfaceGuid -eq $stable.InterfaceGuid) "GUID $($idle.InterfaceGuid), ifIndex $($idle.ifIndex)"
    }
    if ($ReuseOnly) {
        $script:pipe.Dispose(); $script:pipe = $null
        try {
            Stop-Service splitway-svc -ErrorAction Stop
            $idle = ClientAdapter
            Check 'service stop keeps the same adapter' ((AdapterIsIdle $idle) -and $idle.InterfaceGuid -eq $stable.InterfaceGuid) "GUID $($idle.InterfaceGuid)"
        } finally {
            Start-Service splitway-svc -ErrorAction Stop
            Open-Pipe
        }
        exit ([int]($script:fails -gt 0))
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
    if (-not $ReuseOnly -and -not $Uninstall) { Block $false }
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
    $idle = ClientAdapter
    Check 'disconnect after the outage keeps the same idle adapter' ((AdapterIsIdle $idle) -and $idle.InterfaceGuid -eq $stable.InterfaceGuid) "GUID $($idle.InterfaceGuid)"

    # --- 4: service crash while connected
    $null = Rpc 'session.connect' @{ profileId = $ovpn.id }
    $s = WaitSession @('Connected', 'Disconnected') 45
    Check 'connected before the crash' ($s.state -eq 'Connected' -and @(Own).Count -eq 1) "$($s.state)"
    $script:pipe.Dispose(); $script:pipe = $null
    Stop-Process -Name splitway-svc -Force
    $deadline = (Get-Date).AddSeconds(90)
    do { Start-Sleep 2; $svc = Get-Service splitway-svc } while ($svc.Status -ne 'Running' -and (Get-Date) -lt $deadline)
    Check 'service restarted after the crash' ($svc.Status -eq 'Running') "$($svc.Status)"
    Open-Pipe
    Start-Sleep 3
    $idle = ClientAdapter
    Check 'after the restart: same adapter and tunnel cleared' ((AdapterIsIdle $idle) -and $idle.InterfaceGuid -eq $stable.InterfaceGuid) "GUID $($idle.InterfaceGuid)"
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
        & $tapctl delete Splitway-OpenVPN | Out-Null
        for ($i = 0; $i -lt 50 -and ((Own) -contains 'Splitway-OpenVPN'); $i++) { Start-Sleep -Milliseconds 200 }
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
        Start-Service splitway-svc -ErrorAction SilentlyContinue
        Open-Pipe
        $null = Rpc 'session.connect' @{ profileId = $ovpn.id }
        $s = WaitSession @('Connected', 'Disconnected') 45
        Check 'connect after Repair' ($s.state -eq 'Connected' -and @(Own).Count -eq 1) "$($s.state) $($s.lastError.code)"
        Disconnect
        Check 'disconnect after Repair leaves an idle adapter' (AdapterIsIdle (ClientAdapter)) ''
    }
} catch {
    $script:fails++
    Log "ABORTED: $_ (script line $($_.InvocationInfo.ScriptLineNumber))"
} finally {
    Block $false
    if ($script:pipe) {
        try {
            Disconnect
            if ($ovpn) { $null = Rpc 'profile.update' @{ id = $ovpn.id; killSwitch = [bool]$ovpn.killSwitch } }
        } catch { Log "cleanup failed: $_" }
    }
    Log "service: $((Get-Service splitway-svc -ErrorAction SilentlyContinue).Status); adapters listed: $((DcoAdapters) -join ', ')"
    $log = Join-Path $data 'logs\vpnsvc.log'
    if (Test-Path $log) { Log "service log tail:`n$((Get-Content $log -Tail 1500 | Where-Object { $_ -notmatch 'openvpn management' } | Select-Object -Last 150) -join "`n")" } else { Log 'no service log' }
    $crash = Join-Path $data 'logs\crash.log'
    if ((Test-Path $crash) -and (Get-Item $crash).LastWriteTime -ge $started) { Log "CRASH LOG:`n$((Get-Content $crash -Tail 80) -join "`n")" }
    Log "US13 adapter done: $script:fails failure(s). Results: $res"
    Stop-Transcript | Out-Null
}
if ($script:fails -gt 0) { exit 1 }
