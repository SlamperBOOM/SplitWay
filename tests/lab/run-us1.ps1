#Requires -RunAsAdministrator
# US1 validation (T053: quickstart V1, V2, plus kill-switch leak and crash recovery), run INSIDE
# the lab VM from an elevated PowerShell with any VPN on the host or router switched off:
#   powershell -ExecutionPolicy Bypass -File <lab>\run\us1\run-us1.ps1 [-Uninstall]
# Installs the engines and the service, drives the service over its named pipe exactly like the
# GUI does, and writes <lab>\results\us1-<time>.txt. No keys are logged: profile responses are
# reduced to name and protocol. The service stays installed afterwards (with the imported
# profiles) so the GUI can be tried; -Uninstall removes it instead of testing.
param([switch]$Uninstall)
$ErrorActionPreference = 'Continue'
$started = Get-Date
$bundle = $PSScriptRoot
$lab = Split-Path (Split-Path $bundle -Parent) -Parent
$dest = Join-Path $env:ProgramFiles 'CustomVPNClient'
# T106: a client installed by CustomVPNClientSetup.exe is tested as installed and never replaced.
$setupInstalled = [bool](Get-ItemProperty 'HKLM:\Software\Microsoft\Windows\CurrentVersion\Uninstall\*' -ErrorAction SilentlyContinue | Where-Object { $_.DisplayName -eq 'CustomVPNClient' -and $_.BundleCachePath })
$res = Join-Path $lab ("results\us1-{0:yyyyMMdd-HHmmss}.txt" -f $started)
New-Item -ItemType Directory -Force (Split-Path $res) | Out-Null

$script:fails = 0
function Check([string]$what, [bool]$ok, [string]$detail) {
    if (-not $ok) { $script:fails++ }
    Log ("{0} {1}: {2}" -f $(if ($ok) { 'PASS' } else { 'FAIL' }), $what, $detail)
}
function Log([string]$m) { $line = "[{0:HH:mm:ss}] {1}" -f (Get-Date), $m; Write-Host $line; Add-Content -Path $res -Value $line -Encoding UTF8 }
function Trace([string]$extra) {
    $a = @('-s', '--max-time', '8')
    if ($extra) { $a += $extra -split ' ' }
    $out = & curl.exe @a 'https://1.1.1.1/cdn-cgi/trace' 2>&1
    $hit = ($out | Select-String '^ip=').Line
    if ($hit) { $hit } else { "FAILED (curl exit $LASTEXITCODE)" }
}
function DefaultRoutes { (Get-NetRoute -DestinationPrefix '0.0.0.0/0', '0.0.0.0/1', '128.0.0.0/1' -ErrorAction SilentlyContinue | ForEach-Object { "$($_.DestinationPrefix) via $($_.InterfaceAlias) m$($_.RouteMetric)" }) -join ' | ' }
function Leftovers {
    $p = @(Get-Process sing-box, openvpn -ErrorAction SilentlyContinue).Count
    $tun = [bool](Get-NetAdapter -Name cvpn-tun -ErrorAction SilentlyContinue)
    $awg = [bool](Get-Service 'AmneziaWGTunnel$cvpn-awg' -ErrorAction SilentlyContinue)
    "engine processes $p, TUN $tun, awg tunnel service $awg, default routes: $(DefaultRoutes)"
}
function StopService {
    if ($setupInstalled) { Stop-Service CustomVPNClient -Force -ErrorAction SilentlyContinue; return }
    if (Get-Service CustomVPNClient -ErrorAction SilentlyContinue) {
        Stop-Service CustomVPNClient -Force -ErrorAction SilentlyContinue
        & "$dest\vpnsvc.exe" uninstall 2>&1 | Out-Null
        Start-Sleep 2
    }
}

# --- pipe client: the same newline-delimited JSON protocol the GUI uses
$script:pipe = $null; $script:id = 0
function Open-Pipe {
    $script:pipe = New-Object IO.Pipes.NamedPipeClientStream('.', 'CustomVPNClient', [IO.Pipes.PipeDirection]::InOut)
    $script:pipe.Connect(10000)
    $script:pipeOut = New-Object IO.StreamWriter($script:pipe); $script:pipeOut.AutoFlush = $true
    $script:pipeIn = New-Object IO.StreamReader($script:pipe)
}
function Rpc([string]$method, $params) {
    $script:id++
    $req = [ordered]@{ v = 1; id = "r$script:id"; method = $method }
    if ($null -ne $params) { $req.params = $params }
    $script:pipeOut.WriteLine(($req | ConvertTo-Json -Compress -Depth 6))
    while ($true) {
        $task = $script:pipeIn.ReadLineAsync()
        if (-not $task.Wait(45000)) { throw "no answer from the service to $method within 45 s" }
        if ($null -eq $task.Result) { throw "the service closed the pipe during $method (service: $((Get-Service CustomVPNClient).Status))" }
        $m = $task.Result | ConvertFrom-Json
        if ($m.event) { continue }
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
function Brief($p) { "$($p.name) [$($p.protocol)] killSwitch=$($p.killSwitch)" }
# Engine-side logs after a failed connect: openvpn's own --log (verb 3, no keys) and the
# AmneziaWG ring log (amneziawg.exe /dumplog prints it to stdout).
function EngineLogs([string]$protocol) {
    if ($protocol -eq 'openvpn') {
        $f = Join-Path $env:ProgramData 'CustomVPNClient\run\openvpn.log'
        if (Test-Path $f) { Log "openvpn.log tail:`n$((Get-Content $f -Tail 25) -join "`n")" } else { Log 'no openvpn.log' }
    } else {
        $out = & "$env:ProgramFiles\AmneziaWG\amneziawg.exe" /dumplog 2>&1 | Where-Object { "$_" -match 'cvpn-awg|handshake|Handshake|error|Error' } | Select-Object -Last 25
        Log "amneziawg log tail:`n$($out -join "`n")"
    }
}

Start-Transcript -Path ($res -replace '\.txt$', '-console.txt') | Out-Null
Log "US1 run on $env:COMPUTERNAME, Windows $([Environment]::OSVersion.Version)"
if ($Uninstall -and $setupInstalled) { Log 'installed by CustomVPNClientSetup.exe: remove it in Apps or with run-installer.ps1 -Uninstall'; exit 1 }
if ($Uninstall) { StopService; Remove-Item $dest -Recurse -Force -ErrorAction SilentlyContinue; Log "uninstalled. $(Leftovers)"; exit 0 }

try {
$own = Trace
Log "baseline: $own; $(Leftovers)"

# --- engines: pinned MSIs from <lab>\engines (local copy: msiexec refuses \\tsclient)
foreach ($pair in @(@('OpenVPN-*.msi', "$env:ProgramFiles\OpenVPN\bin\openvpn.exe"), @('amneziawg-*.msi', "$env:ProgramFiles\AmneziaWG\amneziawg.exe"))) {
    if (Test-Path $pair[1]) { continue }
    $msi = Get-ChildItem "$lab\engines" -Filter $pair[0] | Select-Object -First 1
    $local = Join-Path $env:TEMP $msi.Name
    Copy-Item $msi.FullName $local -Force
    $p = Start-Process msiexec.exe -ArgumentList '/i', "`"$local`"", '/qn', '/norestart' -Wait -PassThru
    Log "installed $($msi.Name): exit $($p.ExitCode)"
}

# --- service: copy bundle locally, (re)install, start
if ($setupInstalled) { Log "using the client installed by CustomVPNClientSetup.exe" } else {
    StopService
    New-Item -ItemType Directory -Force $dest | Out-Null
    Copy-Item "$bundle\vpnsvc.exe", "$bundle\vpnui.exe" $dest -Force
    Copy-Item "$bundle\engines" $dest -Recurse -Force
    Log "install: $((& "$dest\vpnsvc.exe" install 2>&1) -join ' ') exit $LASTEXITCODE"
}
Start-Service CustomVPNClient
Start-Sleep 2
Log "service: $((Get-Service CustomVPNClient).Status)"
Open-Pipe # throws into the catch below when the service does not listen
$h = Rpc 'hello' @{ clientVersion = 'lab-us1' }
Log "hello: service $($h.result.serviceVersion) protocol $($h.result.protocol)"

# --- profiles (V2 first: a bad import stores nothing)
$before = @((Rpc 'profile.list').result).Count
$bad = "client`ndev tun`nremote vpn.example.com 1194`nup C:\evil.bat`n<ca>`nx`n</ca>`n"
$r = Rpc 'profile.import' @{ content = $bad; sourceName = 'evil.ovpn' }
$after = @((Rpc 'profile.list').result).Count
Check 'V2 bad import rejected, nothing stored' ([bool]$r.error -and $after -eq $before) "$($r.error.code) '$($r.error.message)'; profiles before $before after $after"
$ids = @{}
# A rerun reuses the profiles imported last time instead of creating "name (2)" copies.
foreach ($p in @((Rpc 'profile.list').result)) { if ($p) { $ids[$p.name] = $p; Log "existing profile: $(Brief $p)" } }
$fresh = $ids.Count -eq 0
foreach ($f in @(Get-ChildItem $lab -File | Where-Object { $_.Extension -in '.vpn', '.conf', '.ovpn' })) {
    if (-not $fresh) { break }
    # ReadAllText, not Get-Content -Raw: PS 5.1 attaches PSPath etc. and ConvertTo-Json sends an object
    $r = Rpc 'profile.import' @{ content = [IO.File]::ReadAllText($f.FullName); sourceName = $f.Name }
    if ($r.error) { Log "import $($f.Name): $($r.error.code) $($r.error.message)"; continue }
    $ids[$f.Name] = $r.result.profile
    Log "imported $($f.Name): $(Brief $r.result.profile)"
}
if ($ids.Count -eq 0) { throw 'no profile could be imported; nothing to connect' }

# --- V1 per profile: connect, check exit address and DNS, leak attempt, disconnect
$phys = Get-NetRoute -DestinationPrefix 0.0.0.0/0 | Sort-Object RouteMetric | Select-Object -First 1
$physIP = (Get-NetIPAddress -InterfaceIndex $phys.ifIndex -AddressFamily IPv4).IPAddress | Select-Object -First 1
foreach ($name in $ids.Keys) {
    $p = $ids[$name]
    Log "=== V1 $(Brief $p)"
    $t0 = Get-Date
    $r = Rpc 'session.connect' @{ profileId = $p.id }
    if ($r.error) { Log "connect refused: $($r.error.code) $($r.error.message)"; continue }
    $s = WaitSession @('Connected', 'Disconnected') 40
    $secs = ((Get-Date) - $t0).TotalSeconds
    Log ("state {0} after {1:N1} s (SC-007 target <= 10 s){2}" -f $s.state, $secs, $(if ($s.lastError) { "; lastError $($s.lastError.code): $($s.lastError.message)" }))
    Check "V1 connect $($p.protocol)" ($s.state -eq 'Connected') $s.state
    Check "SC-007 connected within 10 s ($($p.protocol))" ($s.state -eq 'Connected' -and $secs -le 10) ("{0:N1} s" -f $secs)
    if ($s.state -ne 'Connected') { EngineLogs $p.protocol }
    if ($s.state -eq 'Connected') {
        $via = Trace
        Check 'V1 exit address is not the own address' ($via -ne $own -and $via -notlike 'FAILED*') "$via (own $own)"
        $dns = try { (Resolve-DnsName example.com -Type A -DnsOnly -ErrorAction Stop | Where-Object Type -eq 'A' | Select-Object -First 1).IPAddress } catch { "FAILED $_" }
        Check 'V1 DNS works while connected' ($dns -and $dns -notlike 'FAILED*') "$dns"
        $leak = Trace "--interface $physIP"
        if ($p.killSwitch) { Check "leak attempt bound to $physIP blocked" ($leak -like 'FAILED*') $leak } else { Log "leak attempt bound to $physIP (kill switch off): $leak" }
        Log "while connected: $(Leftovers)"
        Start-Sleep 2
        Log "traffic: $(((Rpc 'session.status').result | ForEach-Object { "down $($_.bytesDown) up $($_.bytesUp)" }))"
        $r = Rpc 'session.disconnect'
        $s = WaitSession @('Disconnected') 15
        $addr = Trace; $left = Leftovers
        Check 'V1 after disconnect: own address, nothing left' ($s.state -eq 'Disconnected' -and $addr -eq $own -and $left -match 'engine processes 0, TUN False, awg tunnel service False') "state $($s.state); address $addr; $left"
    }
}

# --- V13-lite: service crash while connected -> automatic restart -> recovery cleans up
$first = $ids.Values | Select-Object -First 1
if ($first) {
    Log "=== crash recovery with $(Brief $first)"
    $null = Rpc 'session.connect' @{ profileId = $first.id }
    $s = WaitSession @('Connected', 'Disconnected') 40
    Log "connected: $($s.state); $(Leftovers)"
    $svcPid = (Get-CimInstance Win32_Service -Filter "Name='CustomVPNClient'").ProcessId
    Stop-Process -Id $svcPid -Force
    Log "killed vpnsvc (pid $svcPid); right after: $(Leftovers); address $(Trace)"
    for ($i = 0; $i -lt 30 -and (Get-Service CustomVPNClient).Status -ne 'Running'; $i++) { Start-Sleep 1 }
    Start-Sleep 3
    $addr = Trace
    Check 'V13 service restarted after a crash' ((Get-Service CustomVPNClient).Status -eq 'Running') "after ~${i} s; $(Leftovers)"
    Check 'V13 direct internet after recovery' ($addr -eq $own) "address $addr"
}

} catch {
    $script:fails++
    Log "ABORTED: $_ (script line $($_.InvocationInfo.ScriptLineNumber))"
} finally {
    Log "service: $((Get-Service CustomVPNClient -ErrorAction SilentlyContinue).Status); vpnsvc.exe present: $(Test-Path "$dest\vpnsvc.exe"); $(Leftovers)"
    $scm = Get-WinEvent -FilterHashtable @{ LogName = 'System'; ProviderName = 'Service Control Manager'; StartTime = $started } -ErrorAction SilentlyContinue |
        Where-Object { $_.Message -match 'CustomVPNClient' } | Select-Object -First 6
    foreach ($e in $scm) { Log "SCM event $($e.Id): $($e.Message -replace '\s+', ' ')" }
    $crash = Get-WinEvent -FilterHashtable @{ LogName = 'Application'; Id = 1000, 1026; StartTime = $started } -ErrorAction SilentlyContinue |
        Where-Object { $_.Message -match 'vpnsvc' } | Select-Object -First 2
    foreach ($e in $crash) { Log "app crash event $($e.Id): $(($e.Message -split "`n" | Select-Object -First 8) -join ' ')" }
    $log = Join-Path $env:ProgramData 'CustomVPNClient\logs\vpnsvc.log'
    if (Test-Path $log) { Log "service log tail:`n$((Get-Content $log -Tail 40) -join "`n")" } else { Log 'no service log' }
    try {
        $d = @(Get-MpThreatDetection -ErrorAction Stop | Where-Object { $_.InitialDetectionTime -ge $started.AddMinutes(-5) })
        Log "Defender detections: $($d.Count) $(($d | ForEach-Object { "$((Get-MpThreat -ThreatID $_.ThreatID).ThreatName) on $($_.Resources -join ';')" }) -join ' | ')"
    } catch { Log "Defender query failed: $_" }
    Log "US1 done: $script:fails failure(s). Results: $res"
    Stop-Transcript | Out-Null
}
