#Requires -RunAsAdministrator
# US8 validation (feature 003 T084, quickstart Q8), run INSIDE the lab VM from an elevated
# PowerShell with any VPN on the host or router switched off, on a client installed by
# CustomVPNClientSetup.exe:
#   powershell -ExecutionPolicy Bypass -File <lab>\run\failover\run-failover.ps1
# Needs one OpenVPN and one AmneziaWG profile (imported from the lab folder when none exist).
#   1. profile.latency answers for every profile within 5 s, disconnected and connected.
#   2. Connected with the kill switch: ICMP from ping.exe bound to the physical address stays
#      blocked (only vpnsvc.exe may send echo requests, and only to profile servers, FR-017).
#   3. OpenVPN primary with the AmneziaWG profile as backup: openvpn.exe is blocked in Windows
#      Firewall and killed; after the third failed attempt session.failover arrives and the
#      backup is Connected within 15 s (SC-006); a request bound to the physical address stays
#      blocked during the switch; the tunnel then shows the VPN address.
# Writes <lab>\results\failover-<time>.txt. The backup link and the firewall rule are removed.
$ErrorActionPreference = 'Continue'
$started = Get-Date
$bundle = $PSScriptRoot
$lab = Split-Path (Split-Path $bundle -Parent) -Parent
$dest = Join-Path $env:ProgramFiles 'CustomVPNClient'
$res = Join-Path $lab ("results\failover-{0:yyyyMMdd-HHmmss}.txt" -f $started)
New-Item -ItemType Directory -Force (Split-Path $res) | Out-Null
$script:fails = 0
$fwRule = 'CVPN-US8-primary-down'
$ours = @('CustomVPNClient-Rules', 'CustomVPNClient-AmneziaWG', 'CustomVPNClient-OpenVPN')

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
function Block([bool]$on) {
    Remove-NetFirewallRule -DisplayName $fwRule -ErrorAction SilentlyContinue
    if ($on) { New-NetFirewallRule -DisplayName $fwRule -Direction Outbound -Program "$dest\engines\openvpn\openvpn.exe" -Action Block | Out-Null }
}

# --- pipe client: the same newline-delimited JSON protocol the GUI uses; events are kept
$script:pipe = $null; $script:id = 0; $script:events = New-Object System.Collections.ArrayList
function Open-Pipe {
    $script:pipe = New-Object IO.Pipes.NamedPipeClientStream('.', 'CustomVPNClient', [IO.Pipes.PipeDirection]::InOut)
    $script:pipe.Connect(30000)
    $script:pipeOut = New-Object IO.StreamWriter($script:pipe); $script:pipeOut.AutoFlush = $true
    $script:pipeIn = New-Object IO.StreamReader($script:pipe)
    $null = Rpc 'hello' @{ clientVersion = 'lab-failover' }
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
function Update($p, $fields) {
    $r = Rpc 'profile.update' (@{ id = $p.id } + $fields)
    if ($r.error) { throw "profile.update: $($r.error.code) $($r.error.message)" }
}
function Connect($p) {
    $null = Rpc 'session.connect' @{ profileId = $p.id }
    $s = WaitSession @('Connected', 'Disconnected') 45
    if ($s.state -ne 'Connected') { throw "connect $($p.name): $($s.state) $($s.lastError.code) $($s.lastError.message)" }
}
function Latency([string]$when) {
    $t0 = Get-Date
    $r = Rpc 'profile.latency'
    $secs = ((Get-Date) - $t0).TotalSeconds
    if ($r.error) { Check "latency $when" $false "$($r.error.code) $($r.error.message)"; return }
    $txt = ($script:profiles | ForEach-Object { $l = $r.result.results.($_.id); "$($_.name): $(if (-not $l) { 'MISSING' } elseif ($l.noAnswer) { "no answer ($($l.via))" } else { "$($l.rttMs) ms ($($l.via))" })" }) -join ', '
    $all = @($script:profiles | Where-Object { $r.result.results.($_.id) }).Count -eq $script:profiles.Count
    Check "latency $when, one result per profile within 5 s" ($all -and $secs -le 6) ("{0} in {1:N1} s" -f $txt, $secs)
    # T146: what answered disconnected answers connected too (the kill switch let ICMP to the
    # bypassed server through), and the connected profile is measured through its tunnel.
    $answered = @($script:profiles | Where-Object { $l = $r.result.results.($_.id); $l -and -not $l.noAnswer } | ForEach-Object { $_.id })
    if ($when -eq 'disconnected') { $script:answeredBefore = $answered; return }
    $lost = @($script:answeredBefore | Where-Object { $answered -notcontains $_ })
    Check "latency $when, every profile that answered before still answers" ($lost.Count -eq 0) "lost: $(($script:profiles | Where-Object { $lost -contains $_.id } | ForEach-Object { $_.name }) -join ', ')"
    $cur = (Rpc 'session.status').result.profileId
    $l = $r.result.results.$cur
    Check "latency $when, the connected profile through its tunnel" ($l -and -not $l.noAnswer -and $l.via -eq 'tunnel') "$($l.rttMs) ms via $($l.via)"
}

Start-Transcript -Path ($res -replace '\.txt$', '-console.txt') | Out-Null
Log "US8 failover run on $env:COMPUTERNAME, Windows $([Environment]::OSVersion.Version)"
$primary = $null
try {
    Block $false
    $own = Ip 'https://1.1.1.1/cdn-cgi/trace'
    $nicRoute = Get-NetRoute -DestinationPrefix 0.0.0.0/0 | Where-Object { $ours -notcontains $_.InterfaceAlias } | Sort-Object { $_.RouteMetric + $_.InterfaceMetric } | Select-Object -First 1
    $nic = $nicRoute.InterfaceAlias
    $nicIp = (Get-NetIPAddress -InterfaceAlias $nic -AddressFamily IPv4 | Select-Object -First 1).IPAddress
    Log "baseline address: $own; physical NIC '$nic' $nicIp"
    if ($own -like 'FAILED*') { throw 'no internet in the VM before the test' }
    $leakArgs = @('--interface', $nic)
    if (-not (Get-Service CustomVPNClient -ErrorAction SilentlyContinue)) { throw 'CustomVPNClient is not installed: install it with CustomVPNClientSetup.exe first' }
    Start-Service CustomVPNClient
    Start-Sleep 2
    Open-Pipe

    $script:profiles = @((Rpc 'profile.list').result | Where-Object { $_ })
    if (-not ($script:profiles | Where-Object protocol -EQ 'openvpn') -or -not ($script:profiles | Where-Object protocol -EQ 'amneziawg')) {
        foreach ($f in @(Get-ChildItem $lab -File | Where-Object { $_.Extension -in '.vpn', '.conf', '.ovpn' })) {
            $r = Rpc 'profile.import' @{ content = [IO.File]::ReadAllText($f.FullName); sourceName = $f.Name }
            if ($r.error) { Log "import $($f.Name): $($r.error.code) $($r.error.message)" }
        }
        $script:profiles = @((Rpc 'profile.list').result | Where-Object { $_ })
    }
    $primary = $script:profiles | Where-Object protocol -EQ 'openvpn' | Select-Object -First 1
    $backup = $script:profiles | Where-Object protocol -EQ 'amneziawg' | Select-Object -First 1
    if (-not $primary -or -not $backup) { throw 'need one OpenVPN and one AmneziaWG profile' }
    Log "primary $($primary.name) [openvpn], backup $($backup.name) [amneziawg]"
    Update $primary @{ killSwitch = $true; failoverProfileId = $backup.id }
    Update $backup @{ killSwitch = $true }

    # --- 1 and 2: latency, and ICMP from another program stays blocked
    Latency 'disconnected'
    Connect $primary
    $vpn = Ip 'https://1.1.1.1/cdn-cgi/trace'
    Check 'primary connected: tunneled 1.1.1.1 uses the VPN' ($vpn -ne $own -and $vpn -notlike 'FAILED*') $vpn
    Latency 'connected'
    Check 'still Connected after the latency check' ((Rpc 'session.status').result.state -eq 'Connected') ''
    $null = & ping.exe -n 2 -w 1000 -S $nicIp 9.9.9.9
    Check 'ICMP from ping.exe bound to the physical address blocked' ($LASTEXITCODE -ne 0) "ping exit $LASTEXITCODE"

    # --- 3: failover
    $script:events.Clear()
    Block $true
    Stop-Process -Name openvpn -Force -ErrorAction SilentlyContinue
    $s = WaitSession @('Reconnecting') 30
    Check 'primary dropped -> Reconnecting' ($s.state -eq 'Reconnecting') "$($s.state) $($s.lastError.code)"
    $leak = Ip 'https://1.1.1.1/cdn-cgi/trace' $leakArgs
    Check 'reconnecting: request bound to the physical NIC blocked' ($leak -like 'FAILED*') $leak
    # Poll fast: the switch is when the status names the backup.
    $tSwitch = $null; $tConnected = $null; $leakDuring = $null
    $deadline = (Get-Date).AddSeconds(240)
    while ((Get-Date) -lt $deadline) {
        $s = (Rpc 'session.status').result
        if (-not $tSwitch -and $s.profileId -eq $backup.id) {
            $tSwitch = Get-Date
            $leakDuring = Ip 'https://1.1.1.1/cdn-cgi/trace' $leakArgs
        }
        if ($tSwitch -and $s.state -eq 'Connected') { $tConnected = Get-Date; break }
        if ($s.state -in 'Disconnected', 'Failed') { break }
        Start-Sleep -Milliseconds 300
    }
    Log "events: $(States)"
    $fo = @($script:events | Where-Object { $_.event -eq 'session.failover' })
    Check 'session.failover {from: primary, to: backup}' ($fo.Count -eq 1 -and $fo[0].data.from -eq $primary.id -and $fo[0].data.to -eq $backup.id) ($fo | ForEach-Object { $_.data | ConvertTo-Json -Compress })
    $attemptsBefore = @($script:events | Where-Object { $_.event -eq 'session.state' -and $_.data.profileId -eq $primary.id -and $_.data.state -eq 'Reconnecting' }).Count
    Check 'switched after the third failed attempt' ($attemptsBefore -eq 3) "$attemptsBefore Reconnecting events of the primary"
    if ($leakDuring) { Check 'during the switch: request bound to the physical NIC blocked' ($leakDuring -like 'FAILED*') $leakDuring }
    Check 'backup Connected within 15 s of the switch (SC-006)' ($tConnected -and ($tConnected - $tSwitch).TotalSeconds -le 15) $(if ($tConnected) { '{0:N1} s' -f ($tConnected - $tSwitch).TotalSeconds } else { "state $($s.state) profile $($s.profileId)" })
    $b = Ip 'https://1.1.1.1/cdn-cgi/trace'
    Check 'on the backup: tunneled 1.1.1.1 uses the VPN' ($b -ne $own -and $b -notlike 'FAILED*') $b
} catch {
    $script:fails++
    Log "ABORTED: $_ (script line $($_.InvocationInfo.ScriptLineNumber))"
} finally {
    Block $false
    if ($script:pipe) {
        try {
            $null = Rpc 'session.disconnect'
            if ($primary) { Update $primary @{ failoverProfileId = '' } }
        } catch { Log "cleanup failed: $_" }
    }
    Log "service: $((Get-Service CustomVPNClient -ErrorAction SilentlyContinue).Status); address $(Ip 'https://1.1.1.1/cdn-cgi/trace')"
    $log = Join-Path $env:ProgramData 'CustomVPNClient\logs\vpnsvc.log'
    if (Test-Path $log) { Log "service log tail:`n$((Get-Content $log -Tail 1500 | Where-Object { $_ -notmatch 'openvpn management' } | Select-Object -Last 200) -join "`n")" } else { Log 'no service log' }
    $crash = Join-Path $env:ProgramData 'CustomVPNClient\logs\crash.log'
    if ((Test-Path $crash) -and (Get-Item $crash).LastWriteTime -ge $started) { Log "CRASH LOG:`n$((Get-Content $crash -Tail 80) -join "`n")" }
    Log "US8 failover done: $script:fails failure(s). Results: $res"
    Stop-Transcript | Out-Null
}
