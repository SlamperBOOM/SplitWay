#Requires -RunAsAdministrator
# Spike S-3 (T010), run INSIDE the CVPN-Lab VM from an elevated PowerShell, with any VPN on the
# host or router switched off:
#   powershell -ExecutionPolicy Bypass -File <lab>\run\run-s3.ps1
# Writes <lab>\results\s3-<time>.txt. Logs only state lines (no keys, no certificates).
#
# For each driver (ovpn-dco, then tap-windows6): start openvpn.exe with --route-nopull and
# --pull-filter ignore redirect-gateway, check that system routes stay unchanged and the
# adapter gets its address, then send a probe through sing-box `direct` + bind_interface to the
# OpenVPN adapter (with a metric-9000 default route on it, as learned in S-1).
param([switch]$Force)
$ErrorActionPreference = 'Continue'
$started = Get-Date
$lab  = Split-Path $PSScriptRoot -Parent
$work = Join-Path $env:TEMP 'cvpn-s3'
$res  = Join-Path $lab ("results\s3-{0:yyyyMMdd-HHmmss}.txt" -f $started)
New-Item -ItemType Directory -Force $work, (Split-Path $res) | Out-Null

function Log([string]$m) { $line = "[{0:HH:mm:ss}] {1}" -f (Get-Date), $m; Write-Host $line; Add-Content -Path $res -Value $line }
function Trace([string]$ip, [string]$proxy) {
    $a = @('-s', '--max-time', '10')
    if ($proxy) { $a += @('-x', $proxy) }
    $out = & curl.exe @a "https://$ip/cdn-cgi/trace" 2>&1
    $hit = ($out | Select-String '^ip=').Line
    if ($hit) { $hit } else { "FAILED: $($out | Select-Object -First 1)" }
}
function DefaultRoutes { Get-NetRoute -DestinationPrefix '0.0.0.0/0', '0.0.0.0/1', '128.0.0.0/1' -ErrorAction SilentlyContinue | ForEach-Object { "$($_.DestinationPrefix) via $($_.InterfaceAlias) metric $($_.RouteMetric)" } }
function DefenderReport {
    try {
        $d = @(Get-MpThreatDetection -ErrorAction Stop | Where-Object { $_.InitialDetectionTime -ge $started })
        Log "Defender detections during this run: $($d.Count)"
        foreach ($x in $d) { Log "  $((Get-MpThreat -ThreatID $x.ThreatID -ErrorAction SilentlyContinue).ThreatName) on: $($x.Resources -join '; ')" }
    } catch { Log "Defender query failed: $_" }
}
function Mgmt([string]$cmd) {
    try {
        $c = New-Object Net.Sockets.TcpClient('127.0.0.1', 7505)
        $s = $c.GetStream(); $w = New-Object IO.StreamWriter($s); $r = New-Object IO.StreamReader($s)
        $null = $r.ReadLine() # greeting
        $w.WriteLine($cmd); $w.Flush(); Start-Sleep -Milliseconds 500
        $out = @(); while ($s.DataAvailable) { $out += $r.ReadLine() }
        $c.Close(); ($out | Where-Object { $_ -and $_ -ne 'END' }) -join ' ; '
    } catch { "mgmt error: $_" }
}

Log "S-3 start on $env:COMPUTERNAME, Windows $([Environment]::OSVersion.Version)"
$msi   = Get-ChildItem "$lab\engines" -Filter 'OpenVPN-*.msi' | Select-Object -First 1
$sbZip = Get-ChildItem "$lab\engines" -Filter 'sing-box-*-windows-amd64.zip' | Select-Object -First 1
$ovpnCfg = Get-ChildItem $lab -Filter '*.ovpn' | Select-Object -First 1
foreach ($f in $msi, $sbZip) { Log "sha256 $($f.Name) $((Get-FileHash $f.FullName).Hash.ToLower())" }

$ovpnExe = 'C:\Program Files\OpenVPN\bin\openvpn.exe'
if (-not (Test-Path $ovpnExe)) {
    $localMsi = Join-Path $work $msi.Name # msiexec refuses \\tsclient (1645)
    Copy-Item $msi.FullName $localMsi -Force
    $p = Start-Process msiexec.exe -ArgumentList '/i', "`"$localMsi`"", '/qn', '/norestart', '/L*v', "`"$work\msi.log`"" -Wait -PassThru
    Log "msiexec exit $($p.ExitCode)"
}
if (-not (Test-Path $ovpnExe)) { Log 'FAIL: openvpn.exe not found after install'; DefenderReport; exit 1 }
Log "openvpn: $((& $ovpnExe --version | Select-Object -First 1))"
Log "adapters before: $((Get-NetAdapter -IncludeHidden | Where-Object InterfaceDescription -match 'OpenVPN|TAP|Wintun|ovpn' | ForEach-Object { "$($_.Name) [$($_.InterfaceDescription)] $($_.Status)" }) -join ' | ')"

$remote = (Select-String -Path $ovpnCfg.FullName -Pattern '^\s*remote\s+(\S+)' | Select-Object -First 1).Matches[0].Groups[1].Value
$serverIPs = @(try { [Net.Dns]::GetHostAddresses($remote) | ForEach-Object { $_.IPAddressToString } } catch { $remote })
Log "remote resolves to: $($serverIPs -join ', ')"
$own = Trace 1.1.1.1
Log "baseline direct 1.1.1.1: $own"
Log "baseline default routes: $((DefaultRoutes) -join ' | ')"
if ($serverIPs -contains ($own -replace '^ip=', '') -and -not $Force) { Log 'STOP: traffic already exits through the VPN server; switch that VPN off or use -Force'; exit 2 }
$routesBefore = @(Get-NetRoute -AddressFamily IPv4 | ForEach-Object { "$($_.DestinationPrefix)>$($_.InterfaceAlias)" })

Expand-Archive $sbZip.FullName "$work\sb" -Force
$sbExe = (Get-ChildItem "$work\sb" -Recurse -Filter sing-box.exe).FullName
Copy-Item $ovpnCfg.FullName "$work\lab.ovpn" -Force

foreach ($driver in 'ovpn-dco', 'tap-windows6') {
    $ov = $null; $sb = $null
    try {
        Log "--- driver $driver"
        $ovLog = "$work\ovpn-$driver.log"
        $ovArgs = @('--config', "`"$work\lab.ovpn`"", '--route-nopull', '--pull-filter', 'ignore', 'redirect-gateway',
            '--windows-driver', $driver, '--management', '127.0.0.1', '7505', '--verb', '3', '--log', "`"$ovLog`"")
        $ov = Start-Process $ovpnExe -ArgumentList $ovArgs -PassThru -WindowStyle Hidden
        $ok = $false
        for ($i = 0; $i -lt 40 -and -not $ov.HasExited; $i++) {
            Start-Sleep 1
            if ((Test-Path $ovLog) -and (Select-String -Path $ovLog -Pattern 'Initialization Sequence Completed' -Quiet)) { $ok = $true; break }
        }
        Log "connected: $ok after ${i}s (process exited: $($ov.HasExited))"
        if (Test-Path $ovLog) {
            Log "openvpn log: $((Select-String -Path $ovLog -Pattern 'DCO|tap|TUN/TAP|ERROR|error|fail|Peer Connection|ifconfig|route|AUTH|TLS: Initial|Initialization' | Select-Object -Last 14 | ForEach-Object { ($_.Line -replace '^\S+ \S+ ', '').Trim() }) -join ' | ')"
        }
        if (-not $ok) { continue }
        Log "mgmt state: $(Mgmt 'state')"
        $ad = Get-NetAdapter | Where-Object { $_.Status -eq 'Up' -and $_.InterfaceDescription -match 'OpenVPN|TAP|ovpn' } | Select-Object -First 1
        Log "adapter: $($ad.Name) [$($ad.InterfaceDescription)] address $((Get-NetIPAddress -InterfaceIndex $ad.ifIndex -AddressFamily IPv4 -ErrorAction SilentlyContinue).IPAddress)"
        $added = @(Get-NetRoute -AddressFamily IPv4 | ForEach-Object { "$($_.DestinationPrefix)>$($_.InterfaceAlias)" } | Where-Object { $routesBefore -notcontains $_ })
        Log "IPv4 routes added by openvpn (expect only on-link for its own subnet): $($added -join ', ')"
        Log "default routes (expect unchanged): $((DefaultRoutes) -join ' | ')"
        Log "direct 1.0.0.1 (expect own IP): $(Trace 1.0.0.1)"

        "{`"log`":{`"level`":`"warn`"},`"inbounds`":[{`"type`":`"mixed`",`"listen`":`"127.0.0.1`",`"listen_port`":2081}],`"outbounds`":[{`"type`":`"direct`",`"bind_interface`":`"$($ad.Name)`"}]}" |
            Set-Content "$work\sb.json" -Encoding ascii
        $sb = Start-Process $sbExe -ArgumentList 'run', '-c', "`"$work\sb.json`"" -PassThru -WindowStyle Hidden -RedirectStandardError "$work\sb-$driver.err"
        Start-Sleep 2
        Log "via bind_interface without extra route: $(Trace 1.0.0.1 'http://127.0.0.1:2081')"
        New-NetRoute -DestinationPrefix 0.0.0.0/0 -InterfaceIndex $ad.ifIndex -RouteMetric 9000 -PolicyStore ActiveStore -ErrorAction Stop | Out-Null
        Log "via bind_interface with metric-9000 default route (expect VPN IP): $(Trace 1.0.0.1 'http://127.0.0.1:2081')"
        Log "direct 1.0.0.1 with that route (expect own IP): $(Trace 1.0.0.1)"
        Log "traffic counters (adapter stats): $((Get-NetAdapterStatistics -Name $ad.Name | ForEach-Object { "rx=$($_.ReceivedBytes) tx=$($_.SentBytes)" }))"
        Remove-NetRoute -DestinationPrefix 0.0.0.0/0 -InterfaceIndex $ad.ifIndex -PolicyStore ActiveStore -Confirm:$false -ErrorAction SilentlyContinue
    } catch { Log "$driver ERROR: $_ at line $($_.InvocationInfo.ScriptLineNumber)" }
    finally {
        if ($sb -and -not $sb.HasExited) { Stop-Process -Id $sb.Id -Force }
        if ($ov -and -not $ov.HasExited) {
            Log "mgmt SIGTERM: $(Mgmt 'signal SIGTERM')"
            if (-not $ov.WaitForExit(5000)) { Stop-Process -Id $ov.Id -Force; Log 'openvpn force-killed after 5 s' } else { Log 'openvpn exited after SIGTERM' }
        }
        if (Test-Path "$work\sb-$driver.err") { Log "sing-box stderr: $((Get-Content "$work\sb-$driver.err" -Tail 3) -join ' | ')" }
    }
}
Start-Sleep 2
Log "after cleanup default routes: $((DefaultRoutes) -join ' | ')"
Log "after cleanup direct 1.1.1.1: $(Trace 1.1.1.1)"
DefenderReport
Remove-Item $work -Recurse -Force -ErrorAction SilentlyContinue
Log "S-3 done. Results: $res"
