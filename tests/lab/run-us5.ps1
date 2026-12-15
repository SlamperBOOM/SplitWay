#Requires -RunAsAdministrator
# US5 validation (T100/T101: quickstart V10-V13), run INSIDE the lab VM from an elevated
# PowerShell with any VPN on the host or router switched off:
#   powershell -ExecutionPolicy Bypass -File <lab>\run\us5\run-us5.ps1
# Per profile, with the Default policy in blacklist mode and 1.0.0.0/24 listed (bypassed):
#   V10 kill switch on: the server becomes unreachable (firewall block on the engine binary plus
#       an engine kill) -> Reconnecting; bypassed 1.0.0.1 still works, tunneled 1.1.1.1 and a
#       request bound to the physical NIC never leave directly; unblock -> Connected again.
#   V11 kill switch off: same drop -> Reconnecting with direct routing (1.1.1.1 = own address).
#   V12 network change: restart the physical adapter -> Reconnecting, then Connected.
#   V13 crash: kill splitway-svc.exe while connected -> no direct traffic meanwhile; the service
#       manager restarts it and recovery restores direct internet; `splitway-svc --repair` exits 0.
# Sleep/wake (V12 second half) and reboot (V13 second half) need a person: see the notes at the end.
# Writes <lab>\results\us5-<time>.txt. Afterwards the policy and blacklist are restored.
$ErrorActionPreference = 'Continue'
$started = Get-Date
$bundle = $PSScriptRoot
$lab = Split-Path (Split-Path $bundle -Parent) -Parent
$dest = Join-Path $env:ProgramFiles 'Splitway'
# T106: a client installed by SplitwaySetup.exe is tested as installed and never replaced.
$setupInstalled = [bool](Get-ItemProperty 'HKLM:\Software\Microsoft\Windows\CurrentVersion\Uninstall\*' -ErrorAction SilentlyContinue | Where-Object { $_.DisplayName -eq 'Splitway' -and $_.BundleCachePath })
$res = Join-Path $lab ("results\us5-{0:yyyyMMdd-HHmmss}.txt" -f $started)
New-Item -ItemType Directory -Force (Split-Path $res) | Out-Null
$script:fails = 0
$fwRule = 'CVPN-US5-server-down'
# Processes that own the VPN sockets (feature 002): private openvpn.exe, and splitway-svc.exe for the
# in-process AmneziaWG exit.
$engineBins = @("$dest\engines\openvpn\openvpn.exe", "$dest\splitway-svc.exe")
$ours = @('Splitway-Rules', 'Splitway-AmneziaWG', 'Splitway-OpenVPN')

function Log([string]$m) { $line = "[{0:HH:mm:ss}] {1}" -f (Get-Date), $m; Write-Host $line; Add-Content -Path $res -Value $line -Encoding UTF8 }
function Ip([string]$url, [string[]]$extra = @()) {
    $out = & curl.exe -s --max-time 6 @extra $url 2>&1
    $hit = ($out | Select-String '^ip=').Line
    if ($hit) { return $hit.Substring(3).Trim() }
    "FAILED (exit $LASTEXITCODE)"
}
function Check([string]$what, [bool]$ok, [string]$detail) {
    if (-not $ok) { $script:fails++ }
    Log ("{0} {1}: {2}" -f $(if ($ok) { 'PASS' } else { 'FAIL' }), $what, $detail)
}
function Leftovers {
    $p = @(Get-Process splitway-core, sing-box, openvpn -ErrorAction SilentlyContinue).Count
    $tun = [bool](Get-NetAdapter -Name Splitway-Rules -ErrorAction SilentlyContinue)
    "engine processes $p, TUN $tun"
}
function StopService {
    if ($setupInstalled) { Stop-Service splitway-svc -Force -ErrorAction SilentlyContinue; return }
    if (Get-Service splitway-svc -ErrorAction SilentlyContinue) {
        Stop-Service splitway-svc -Force -ErrorAction SilentlyContinue
        & "$dest\splitway-svc.exe" uninstall 2>&1 | Out-Null
        Start-Sleep 2
    }
}
function Block([bool]$on) {
    Remove-NetFirewallRule -DisplayName $fwRule -ErrorAction SilentlyContinue
    if ($on) {
        foreach ($b in $engineBins) { New-NetFirewallRule -DisplayName $fwRule -Direction Outbound -Program $b -Action Block | Out-Null }
    }
}
# DropEngine ends the running exit the way a dead server would surface: the engine goes away.
function DropEngine([string]$protocol) {
    if ($protocol -eq 'openvpn') { Stop-Process -Name openvpn -Force -ErrorAction SilentlyContinue }
    # Disabling the Wintun adapter fails the device's reads, so it stops (the firewall rule on
    # splitway-svc.exe alone would surface as a silent server after 90 s).
    else { Disable-NetAdapter -Name Splitway-AmneziaWG -Confirm:$false -ErrorAction SilentlyContinue }
}

# --- pipe client: the same newline-delimited JSON protocol the GUI uses; events are kept
$script:pipe = $null; $script:id = 0; $script:events = New-Object System.Collections.ArrayList
function Open-Pipe {
    $script:pipe = New-Object IO.Pipes.NamedPipeClientStream('.', 'Splitway', [IO.Pipes.PipeDirection]::InOut)
    $script:pipe.Connect(30000)
    $script:pipeOut = New-Object IO.StreamWriter($script:pipe); $script:pipeOut.AutoFlush = $true
    $script:pipeIn = New-Object IO.StreamReader($script:pipe)
    $null = Rpc 'hello' @{ clientVersion = 'lab-us5' }
}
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
        if ($m.event) { if ($m.event -ne 'session.traffic') { [void]$script:events.Add($m) }; continue }
        if ($m.id -eq "r$script:id") { return $m }
    }
}
function WaitSession([string[]]$states, [int]$seconds) {
    $deadline = (Get-Date).AddSeconds($seconds)
    do {
        $s = (Rpc 'session.status').result
        if ($states -contains $s.state) { return $s }
        Start-Sleep -Milliseconds 300
    } while ((Get-Date) -lt $deadline)
    return $s
}
function States { ($script:events | Where-Object { $_.event -eq 'session.state' } | ForEach-Object { "$($_.data.state)#$($_.data.attempt)" }) -join ',' }
function SetKillSwitch($p, [bool]$on) {
    $r = Rpc 'profile.update' @{ id = $p.id; killSwitch = $on }
    if ($r.error) { throw "profile.update: $($r.error.code) $($r.error.message)" }
}
function SetPolicy($pol, [string]$mode) {
    $p = [ordered]@{ id = $pol.id; name = $pol.name; mode = $mode; blacklistListId = $pol.blacklistListId; whitelistListId = $pol.whitelistListId; allowLocalNetwork = [bool]$pol.allowLocalNetwork }
    $r = Rpc 'policy.save' $p
    if ($r.error) { throw "policy.save: $($r.error.code) $($r.error.message)" }
    $r.result
}
function SaveList($list, $rules) {
    $snapshot = Rpc 'rules.list.get' @{ id = $list.id }
    if ($snapshot.error) { throw "rules.list.get: $($snapshot.error.code)" }
    $r = Rpc 'rules.list.save' @{ id = $list.id; version = [string]$snapshot.result.version; name = $list.name; rules = @($rules) }
    if ($r.error) { throw "rules.list.save: $($r.error.code) $($r.error.message)" }
}
function Connect($p) {
    $null = Rpc 'session.connect' @{ profileId = $p.id }
    $s = WaitSession @('Connected', 'Disconnected') 45
    if ($s.state -ne 'Connected') { throw "connect $($p.name): $($s.state) $($s.lastError.code) $($s.lastError.message)" }
}

Start-Transcript -Path ($res -replace '\.txt$', '-console.txt') | Out-Null
Log "US5 run on $env:COMPUTERNAME, Windows $([Environment]::OSVersion.Version)"
$pol = $null; $origMode = $null; $bl = $null; $origRules = $null
try {
    Block $false
    $own = Ip 'https://1.1.1.1/cdn-cgi/trace'
    $nic = (Get-NetRoute -DestinationPrefix 0.0.0.0/0 | Where-Object { $ours -notcontains $_.InterfaceAlias } | Sort-Object { $_.RouteMetric + $_.InterfaceMetric } | Select-Object -First 1).InterfaceAlias
    Log "baseline address: $own; physical NIC '$nic'; $(Leftovers)"
    if ($own -like 'FAILED*') { throw 'no internet in the VM before the test' }
    $leakArgs = @('--interface', $nic)

    if ($setupInstalled) { Log "using the client installed by SplitwaySetup.exe" } else {
        StopService
        New-Item -ItemType Directory -Force $dest | Out-Null
        Copy-Item "$bundle\splitway-svc.exe", "$bundle\splitway-ui.exe", "$bundle\wintun.dll" $dest -Force
        Copy-Item "$bundle\engines" $dest -Recurse -Force
        Log "install: $((& "$dest\splitway-svc.exe" install 2>&1) -join ' ') exit $LASTEXITCODE"
    }
    Start-Service splitway-svc
    Start-Sleep 2
    Open-Pipe

    $profiles = @((Rpc 'profile.list').result | Where-Object { $_ })
    if ($profiles.Count -eq 0) {
        foreach ($f in @(Get-ChildItem $lab -File | Where-Object { $_.Extension -in '.vpn', '.conf', '.ovpn' })) {
            $r = Rpc 'profile.import' @{ content = [IO.File]::ReadAllText($f.FullName); sourceName = $f.Name }
            if ($r.error) { Log "import $($f.Name): $($r.error.code) $($r.error.message)" } else { $profiles += $r.result.profile }
        }
    }
    if ($profiles.Count -eq 0) { throw 'no profile to connect' }
    Log "profiles: $(($profiles | ForEach-Object { "$($_.name) [$($_.protocol)] killSwitch=$($_.killSwitch)" }) -join ', ')"

    $pol = (Rpc 'policy.get' @{ id = $profiles[0].policyId }).result
    $origMode = $pol.mode
    $bl = (Rpc 'rules.list.get' @{ id = $pol.blacklistListId }).result
    $origRules = @($bl.rules | Where-Object { $_ })
    SaveList $bl @(@{ kind = 'cidr'; value = '1.0.0.0/24'; comment = 'US5 bypass' })
    $pol = SetPolicy $pol 'blacklist'
    Log "policy $($pol.name): blacklist with 1.0.0.0/24 bypassed (was mode $origMode, $($origRules.Count) rules)"

    foreach ($p in $profiles) {
        # --- V10 kill switch on
        Log "=== V10 kill switch on: $($p.name) [$($p.protocol)]"
        SetKillSwitch $p $true
        Connect $p
        $vpn = Ip 'https://1.1.1.1/cdn-cgi/trace'
        Check 'connected: tunneled 1.1.1.1 uses the VPN' ($vpn -ne $own -and $vpn -notlike 'FAILED*') $vpn
        Check 'connected: bypassed 1.0.0.1 direct' ((Ip 'https://1.0.0.1/cdn-cgi/trace') -eq $own) 'own address'
        $leak = Ip 'https://1.1.1.1/cdn-cgi/trace' $leakArgs
        Check 'connected: request bound to the physical NIC blocked' ($leak -like 'FAILED*') $leak
        $script:events.Clear()
        Block $true
        DropEngine $p.protocol
        $s = WaitSession @('Reconnecting') 30
        Check 'drop -> Reconnecting' ($s.state -eq 'Reconnecting') "$($s.state); $($s.lastError.code) $($s.lastError.message)"
        Start-Sleep 3
        $t = Ip 'https://1.1.1.1/cdn-cgi/trace'
        Check 'reconnecting: tunneled 1.1.1.1 never direct' ($t -ne $own) $t
        $b = Ip 'https://1.0.0.1/cdn-cgi/trace'
        Check 'reconnecting: bypassed 1.0.0.1 still works (US5 scenario 1)' ($b -eq $own) $b
        $leak = Ip 'https://1.1.1.1/cdn-cgi/trace' $leakArgs
        Check 'reconnecting: request bound to the physical NIC blocked' ($leak -like 'FAILED*') $leak
        Start-Sleep 20
        $s = (Rpc 'session.status').result
        Log "after 20 s blocked: state $($s.state), attempt $($s.attempt); events $(States)"
        Check 'still Reconnecting while the server is unreachable' ($s.state -eq 'Reconnecting') $s.state
        $t0 = Get-Date
        Block $false
        $s = WaitSession @('Connected', 'Disconnected') 90
        Check 'server back -> Connected' ($s.state -eq 'Connected') ("{0} after {1:N0} s" -f $s.state, ((Get-Date) - $t0).TotalSeconds)
        # How long after "Connected" the first tunneled request works (002 run 5: it failed once
        # right away with a kept data plane); the own address is never accepted.
        $t1 = Get-Date
        do { $r = Ip 'https://1.1.1.1/cdn-cgi/trace'; if ($r -eq $vpn -or $r -eq $own) { break }; Start-Sleep -Milliseconds 300 } while (((Get-Date) - $t1).TotalSeconds -lt 5)
        Check 'reconnected: tunneled 1.1.1.1 uses the VPN' ($r -eq $vpn) ("{0} after {1:N1} s" -f $(if ($r -eq $vpn) { 'VPN address' } elseif ($r -eq $own) { 'OWN ADDRESS' } else { $r }), ((Get-Date) - $t1).TotalSeconds)

        # --- V12 network change (adapter restart); the drop is seen by the watcher or the engine
        Log "=== V12 network change: $($p.name)"
        $script:events.Clear()
        Restart-NetAdapter -Name $nic -Confirm:$false
        $s = WaitSession @('Reconnecting') 30
        Check 'adapter restart -> Reconnecting' ($s.state -eq 'Reconnecting' -or (States) -match 'Reconnecting') (States)
        $s = WaitSession @('Connected', 'Disconnected') 120
        Check 'adapter restart -> Connected again' ($s.state -eq 'Connected') "$($s.state); events $(States)"

        # --- V13 crash while connected (kill switch on)
        Log "=== V13 service crash: $($p.name)"
        Stop-Process -Name splitway-svc -Force
        $script:pipe.Dispose(); $script:pipe = $null
        $c = Ip 'https://1.1.1.1/cdn-cgi/trace'
        Check 'service dead: 1.1.1.1 not direct' ($c -ne $own) $c
        $deadline = (Get-Date).AddSeconds(60)
        do { Start-Sleep 2; $c = Ip 'https://1.1.1.1/cdn-cgi/trace' } while ($c -ne $own -and (Get-Date) -lt $deadline)
        Check 'service restarted by SCM, recovery restored direct internet' ($c -eq $own) "$c; service $((Get-Service splitway-svc).Status); $(Leftovers)"
        Open-Pipe
        $s = (Rpc 'session.status').result
        Check 'after recovery: Disconnected' ($s.state -eq 'Disconnected') $s.state

        # --- V11 kill switch off
        Log "=== V11 kill switch off: $($p.name)"
        SetKillSwitch $p $false
        Connect $p
        $script:events.Clear()
        Block $true
        DropEngine $p.protocol
        $s = WaitSession @('Reconnecting') 30
        Check 'drop -> Reconnecting' ($s.state -eq 'Reconnecting') $s.state
        Start-Sleep 3
        $d = Ip 'https://1.1.1.1/cdn-cgi/trace'
        Check 'reconnecting, kill switch off: direct routing restored' ($d -eq $own) $d
        $null = Rpc 'session.cancelReconnect'
        $s = WaitSession @('Disconnected') 20
        Check 'cancelReconnect -> Disconnected' ($s.state -eq 'Disconnected') "$($s.state); events $(States)"
        Block $false
        SetKillSwitch $p $true
        Log "after V11: $(Leftovers)"
    }

    # --- repair works with nothing to repair
    StopService
    $out = & "$dest\splitway-svc.exe" --repair 2>&1
    Check 'splitway-svc --repair' ($LASTEXITCODE -eq 0) "exit $LASTEXITCODE $out"
    if (-not $setupInstalled) { & "$dest\splitway-svc.exe" install 2>&1 | Out-Null }
    Start-Service splitway-svc
    Start-Sleep 2
    Open-Pipe
} catch {
    $script:fails++
    Log "ABORTED: $_ (script line $($_.InvocationInfo.ScriptLineNumber))"
} finally {
    Block $false
    # A fresh pipe: the old one is broken when the service died mid-run (lab run 2 left the
    # test blacklist behind that way).
    if ($pol) { try { Open-Pipe } catch { Log "reopening the pipe for the restore failed: $_" } }
    if ($script:pipe -and $pol) {
        try {
            $null = Rpc 'session.disconnect'
            if ($origRules) { SaveList $bl $origRules }
            $pol = SetPolicy $pol $origMode
            Log "policy back to mode $($pol.mode), blacklist $($origRules.Count) rules"
        } catch { Log "restoring the policy failed: $_" }
    }
    Log "service: $((Get-Service splitway-svc -ErrorAction SilentlyContinue).Status); $(Leftovers); address $(Ip 'https://1.1.1.1/cdn-cgi/trace')"
    $log = Join-Path $env:ProgramData 'Splitway\logs\vpnsvc.log'
    if (Test-Path $log) { Log "service log tail:`n$((Get-Content $log -Tail 1500 | Where-Object { $_ -notmatch 'openvpn management' } | Select-Object -Last 250) -join "`n")" } else { Log 'no service log' }
    $crash = Join-Path $env:ProgramData 'Splitway\logs\crash.log'
    if ((Test-Path $crash) -and (Get-Item $crash).LastWriteTime -ge $started) { Log "CRASH LOG:`n$((& { $l = @(Get-Content $crash); $i = 0; for ($k = $l.Count - 1; $k -ge 0; $k--) { if ($l[$k] -match '^(panic|fatal error|Exception)') { $i = $k; break } }; $l[$i..([Math]::Min($i + 60, $l.Count - 1))] }) -join "`n")" }
    try {
        $ev = Get-WinEvent -FilterHashtable @{ LogName = 'System'; ProviderName = 'Service Control Manager'; StartTime = $started } -ErrorAction Stop | Where-Object { $_.Message -match 'Splitway' }
        Log "SCM events:`n$(($ev | ForEach-Object { "$($_.TimeCreated.ToString('HH:mm:ss')) $($_.Message)" }) -join "`n")"
    } catch { Log "SCM events: none ($_)" }
    try {
        $d = @(Get-MpThreatDetection -ErrorAction Stop | Where-Object { $_.InitialDetectionTime -ge $started.AddMinutes(-5) })
        Log "Defender detections: $($d.Count) $(($d | ForEach-Object { "$((Get-MpThreat -ThreatID $_.ThreatID).ThreatName) on $($_.Resources -join ';')" }) -join ' | ')"
    } catch { Log "Defender query failed: $_" }
    Log 'Manual checks left: sleep/wake while connected (V12) and a reboot right after killing splitway-svc.exe (V13).'
    Log "US5 done: $script:fails failure(s). Results: $res"
    Stop-Transcript | Out-Null
}
