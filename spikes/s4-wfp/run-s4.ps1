#Requires -RunAsAdministrator
# Spike S-4 (T011), run INSIDE the CVPN-Lab VM from an elevated PowerShell, host VPN off:
#   powershell -ExecutionPolicy Bypass -File <lab>\run\run-s4.ps1
# Writes <lab>\results\s4-<time>.txt. No keys are logged.
#
# Full data plane from S-2 (sing-box TUN + rule-set + exit via bind_interface), then the kill
# switch from wfp.Plan applied by s4.exe in a DYNAMIC WFP session (removed by Windows when
# s4.exe ends, crash included; s4 also removes them after -hold). For each exit (AmneziaWG,
# OpenVPN DCO) it checks: tunneled and bypassed apps still work with filters on; a process that
# binds straight to the physical NIC is blocked; after killing sing-box nothing leaks; after
# killing s4.exe (crash) the filters are gone. Sleep/wake is not tested (Hyper-V VM).
param([switch]$Force)
$ErrorActionPreference = 'Continue'
$started = Get-Date
$lab  = Split-Path $PSScriptRoot -Parent
$work = 'C:\cvpn-s4'
$res  = Join-Path $lab ("results\s4-{0:yyyyMMdd-HHmmss}.txt" -f $started)
Get-Process sing-box, s4 -ErrorAction SilentlyContinue | Stop-Process -Force
Remove-Item $work -Recurse -Force -ErrorAction SilentlyContinue
New-Item -ItemType Directory -Force $work, "$work\app", (Split-Path $res) | Out-Null

function Log([string]$m) { $line = "[{0:HH:mm:ss}] {1}" -f (Get-Date), $m; Write-Host $line; Add-Content -Path $res -Value $line }
function Probe([string]$exe, [string]$extra) {
    $a = @('-s', '--max-time', '6')
    if ($extra) { $a += $extra -split ' ' }
    $out = & $exe @a 'https://1.1.1.1/cdn-cgi/trace' 2>&1
    $hit = ($out | Select-String '^ip=').Line
    if ($hit) { $hit } else { "FAILED (exit $LASTEXITCODE)" }
}
function Get-AwgConfig([string]$path) {
    $s = (Get-Content $path -Raw).Trim()
    if (-not $s.StartsWith('vpn://')) { return $s }
    $b64 = $s.Substring(6).TrimEnd('=').Replace('-', '+').Replace('_', '/')
    switch ($b64.Length % 4) { 2 { $b64 += '==' } 3 { $b64 += '=' } }
    $ms = New-Object IO.MemoryStream(, [Convert]::FromBase64String($b64)); $ms.Position = 6
    $exp = (New-Object IO.StreamReader((New-Object IO.Compression.DeflateStream($ms, [IO.Compression.CompressionMode]::Decompress)), [Text.Encoding]::UTF8)).ReadToEnd() | ConvertFrom-Json
    (($exp.containers[0].awg.last_config | ConvertFrom-Json).config).Replace('$PRIMARY_DNS', $exp.dns1).Replace('$SECONDARY_DNS', $exp.dns2)
}

$awgExe  = 'C:\Program Files\AmneziaWG\amneziawg.exe'
$ovpnExe = 'C:\Program Files\OpenVPN\bin\openvpn.exe'
if (-not (Test-Path $awgExe) -or -not (Test-Path $ovpnExe)) { Log 'FAIL: run run-s1.ps1 and run-s3.ps1 first (they install the engines)'; exit 1 }
Copy-Item "$PSScriptRoot\s4.exe" "$work\s4.exe"
Copy-Item C:\Windows\System32\curl.exe "$work\app\appcurl.exe"
$sbZip = Get-ChildItem "$lab\engines" -Filter 'sing-box-*-windows-amd64.zip' | Select-Object -First 1
Expand-Archive $sbZip.FullName "$work\sb" -Force
$sbExe = (Get-ChildItem "$work\sb" -Recurse -Filter sing-box.exe).FullName
'{"version":3,"rules":[{"process_path":["C:\\cvpn-s4\\app\\appcurl.exe"]}]}' | Set-Content "$work\rules.json" -Encoding ascii

$conf = Get-AwgConfig "$lab\amnezia_config.vpn"
$ep = (($conf -split "`r?`n" | Where-Object { $_ -match '^\s*Endpoint\s*=' }) -split '=', 2)[1].Trim()
$server = $ep.Substring(0, $ep.LastIndexOf(':'))
$own = Probe curl.exe
Log "S-4 start on $env:COMPUTERNAME; own address $own; VPN server $server"
if ($own -eq "ip=$server" -and -not $Force) { Log 'STOP: traffic already exits through the VPN server; switch it off or use -Force'; exit 2 }
$phys = Get-NetRoute -DestinationPrefix 0.0.0.0/0 | Sort-Object RouteMetric | Select-Object -First 1
$physIP = (Get-NetIPAddress -InterfaceIndex $phys.ifIndex -AddressFamily IPv4).IPAddress | Select-Object -First 1
Log "physical NIC: $($phys.InterfaceAlias) $physIP"
$leak = "--interface $physIP"

function StartSingBox([string]$exitAlias) {
    @"
{"log":{"level":"warn"},
 "inbounds":[{"type":"tun","interface_name":"cvpn-tun","address":["172.19.0.1/30"],"auto_route":true,"strict_route":true,"route_exclude_address":["$server/32"]}],
 "outbounds":[{"type":"direct","tag":"vpn","bind_interface":"$exitAlias"},{"type":"direct","tag":"bypass"}],
 "route":{"auto_detect_interface":true,"find_process":true,"final":"vpn",
  "rule_set":[{"type":"local","tag":"apps","format":"source","path":"C:\\cvpn-s4\\rules.json"}],
  "rules":[{"rule_set":"apps","outbound":"bypass"}]}}
"@ | Set-Content "$work\sb.json" -Encoding ascii
    $p = Start-Process $sbExe -ArgumentList 'run', '-c', "`"$work\sb.json`"" -PassThru -WindowStyle Hidden -RedirectStandardError "$work\sb.err"
    for ($i = 0; $i -lt 15 -and -not (Get-NetAdapter -Name cvpn-tun -ErrorAction SilentlyContinue); $i++) { Start-Sleep 1 }
    Start-Sleep 2
    $p
}
function StartKillSwitch([string]$sidecar, [string]$tag) {
    $a = @('-apps', "`"$sbExe;$sidecar`"", '-tun', 'cvpn-tun', '-local', '-hold', '120s')
    $p = Start-Process "$work\s4.exe" -ArgumentList $a -PassThru -WindowStyle Hidden -RedirectStandardOutput "$work\s4-$tag.out" -RedirectStandardError "$work\s4-$tag.err"
    for ($i = 0; $i -lt 20; $i++) {
        Start-Sleep -Milliseconds 500
        if ((Test-Path "$work\s4-$tag.out") -and (Select-String -Path "$work\s4-$tag.out" -Pattern 'applied' -Quiet)) { break }
        if ($p.HasExited) { break }
    }
    Log "s4 ($tag): $((Get-Content "$work\s4-$tag.out", "$work\s4-$tag.err" -ErrorAction SilentlyContinue) -join ' | ')"
    $p
}
function Checks([string]$label) {
    Log "  [$label] unlisted curl.exe (tunnel, expect ip=$server): $(Probe curl.exe)"
    Log "  [$label] listed appcurl.exe (bypass, expect $own): $(Probe "$work\app\appcurl.exe")"
    Log "  [$label] curl bound to $physIP (leak attempt): $(Probe curl.exe $leak)"
}

foreach ($exit in 'amneziawg', 'openvpn') {
    $sb = $null; $ks = $null; $ov = $null
    try {
        Log "=== exit $exit"
        if ($exit -eq 'amneziawg') {
            $lines = foreach ($l in ($conf -split "`r?`n")) {
                $k = ($l -split '=', 2)[0].Trim()
                if ($k -eq 'DNS' -or $k -eq 'Table') { continue }
                if ($k -eq 'AllowedIPs') { 'AllowedIPs = 0.0.0.0/0'; continue }
                $l
                if ($l.Trim() -eq '[Interface]') { 'Table = off' }
            }
            Set-Content "$work\awgs4.conf" ($lines -join "`r`n") -Encoding ascii
            & $awgExe /installtunnelservice "$work\awgs4.conf" | Out-Null
            for ($i = 0; $i -lt 15 -and -not (Get-NetAdapter -Name awgs4 -ErrorAction SilentlyContinue); $i++) { Start-Sleep 1 }
            Remove-Item "$work\awgs4.conf" -Force
            $alias = 'awgs4'; $sidecar = $awgExe
        } else {
            $cfg = Get-ChildItem $lab -Filter '*.ovpn' | Select-Object -First 1
            Copy-Item $cfg.FullName "$work\lab.ovpn"
            $ov = Start-Process $ovpnExe -ArgumentList '--config', "`"$work\lab.ovpn`"", '--route-nopull', '--pull-filter', 'ignore', 'redirect-gateway', '--windows-driver', 'ovpn-dco', '--management', '127.0.0.1', '7505', '--verb', '3', '--log', "`"$work\ovpn.log`"" -PassThru -WindowStyle Hidden
            for ($i = 0; $i -lt 30 -and -not ((Test-Path "$work\ovpn.log") -and (Select-String -Path "$work\ovpn.log" -Pattern 'Initialization Sequence Completed' -Quiet)); $i++) { Start-Sleep 1 }
            $alias = 'OpenVPN Data Channel Offload'; $sidecar = $ovpnExe
            $remoteHost = (Select-String -Path "$work\lab.ovpn" -Pattern '^\s*remote\s+(\S+)').Matches[0].Groups[1].Value
            $server = ([Net.Dns]::GetHostAddresses($remoteHost) | Select-Object -First 1).IPAddressToString
        }
        New-NetRoute -DestinationPrefix 0.0.0.0/0 -InterfaceAlias $alias -RouteMetric 9000 -PolicyStore ActiveStore -ErrorAction Stop | Out-Null
        Start-Sleep 2
        $sb = StartSingBox $alias
        Log "data plane up (tun: $([bool](Get-NetAdapter -Name cvpn-tun -ErrorAction SilentlyContinue)))"
        Checks 'no filters'

        $ks = StartKillSwitch $sidecar $exit
        Checks 'filters'

        Stop-Process -Id $sb.Id -Force; Start-Sleep 3
        Log "  sing-box killed (tun left: $([bool](Get-NetAdapter -Name cvpn-tun -ErrorAction SilentlyContinue)))"
        Checks 'data plane dead, filters on (expect all FAILED)'

        Stop-Process -Id $ks.Id -Force; Start-Sleep 3
        Log "  s4.exe killed (crash): unlisted curl.exe (expect own $own): $(Probe curl.exe)"
    } catch { Log "$exit ERROR: $_ at line $($_.InvocationInfo.ScriptLineNumber)" }
    finally {
        foreach ($p in $ks, $sb) { if ($p -and -not $p.HasExited) { Stop-Process -Id $p.Id -Force } }
        if ($ov -and -not $ov.HasExited) { Stop-Process -Id $ov.Id -Force }
        if ($exit -eq 'amneziawg') { & $awgExe /uninstalltunnelservice awgs4 2>&1 | Out-Null }
        Start-Sleep 3
    }
}
Log "after cleanup: default routes $((Get-NetRoute -DestinationPrefix 0.0.0.0/0, 0.0.0.0/1, 128.0.0.0/1 -ErrorAction SilentlyContinue | ForEach-Object { "$($_.DestinationPrefix) via $($_.InterfaceAlias)" }) -join ' | '); direct $(Probe curl.exe)"
try {
    $d = @(Get-MpThreatDetection -ErrorAction Stop | Where-Object { $_.InitialDetectionTime -ge $started })
    Log "Defender detections during this run: $($d.Count) $(($d | ForEach-Object { "$((Get-MpThreat -ThreatID $_.ThreatID).ThreatName) on $($_.Resources -join ';')" }) -join ' | ')"
} catch { Log "Defender query failed: $_" }
Remove-Item $work -Recurse -Force -ErrorAction SilentlyContinue
Log "S-4 done. Results: $res"
