#Requires -RunAsAdministrator
# Spike S-2 (T009), run INSIDE the CVPN-Lab VM from an elevated PowerShell, host VPN off:
#   powershell -ExecutionPolicy Bypass -File <lab>\run\run-s2.ps1
# Writes <lab>\results\s2-<time>.txt. No keys are logged.
#
# Data plane exactly as planned: sing-box TUN (auto_route, strict_route) -> rule-set of app rules
# -> `bypass` (direct) or `vpn` (direct + bind_interface to an AmneziaWG tunnel with Table=off and
# a metric-9000 default route, both proven in S-1). Checks:
#   1. a listed app bypasses, an unlisted app tunnels;
#   2. a CHILD process started by the listed app follows its parent (FR-008a);
#   3. editing the local rule-set file takes effect within 5 s (SC-004);
#   4. auto_detect_interface still picks Ethernet despite the extra default route.
param([switch]$Force)
$ErrorActionPreference = 'Continue'
$started = Get-Date
$lab  = Split-Path $PSScriptRoot -Parent
$work = 'C:\cvpn-s2' # fixed local path: rules match these exact executable paths
$res  = Join-Path $lab ("results\s2-{0:yyyyMMdd-HHmmss}.txt" -f $started)
Remove-Item $work -Recurse -Force -ErrorAction SilentlyContinue
New-Item -ItemType Directory -Force $work, "$work\app", (Split-Path $res) | Out-Null

function Log([string]$m) { $line = "[{0:HH:mm:ss.fff}] {1}" -f (Get-Date), $m; Write-Host $line; Add-Content -Path $res -Value $line }
function TraceWith([string]$exe, [string]$ip) {
    $out = & $exe -s --max-time 8 "https://$ip/cdn-cgi/trace" 2>&1
    $hit = ($out | Select-String '^ip=').Line
    if ($hit) { $hit } else { "FAILED: $($out | Select-Object -First 1)" }
}
# The child test: launcher.exe (a copy of cmd.exe) starts the system curl.exe as its child.
function TraceChild([string]$ip) {
    $out = & "$work\app\launcher.exe" /c "C:\Windows\System32\curl.exe -s --max-time 8 https://$ip/cdn-cgi/trace" 2>&1
    $hit = ($out | Select-String '^ip=').Line
    if ($hit) { $hit } else { "FAILED: $($out | Select-Object -First 1)" }
}
function DefaultRoutes { Get-NetRoute -DestinationPrefix '0.0.0.0/0', '0.0.0.0/1', '128.0.0.0/1' -ErrorAction SilentlyContinue | ForEach-Object { "$($_.DestinationPrefix) via $($_.InterfaceAlias) metric $($_.RouteMetric)" } }
function Get-AwgConfig([string]$path) {
    $s = (Get-Content $path -Raw).Trim()
    if (-not $s.StartsWith('vpn://')) { return $s }
    $b64 = $s.Substring(6).TrimEnd('=').Replace('-', '+').Replace('_', '/')
    switch ($b64.Length % 4) { 2 { $b64 += '==' } 3 { $b64 += '=' } }
    $ms = New-Object IO.MemoryStream(, [Convert]::FromBase64String($b64)); $ms.Position = 6
    $exp = (New-Object IO.StreamReader((New-Object IO.Compression.DeflateStream($ms, [IO.Compression.CompressionMode]::Decompress)), [Text.Encoding]::UTF8)).ReadToEnd() | ConvertFrom-Json
    (($exp.containers[0].awg.last_config | ConvertFrom-Json).config).Replace('$PRIMARY_DNS', $exp.dns1).Replace('$SECONDARY_DNS', $exp.dns2)
}
function RulesFile([string[]]$apps) {
    $paths = ($apps | ForEach-Object { '"' + $_.Replace('\', '\\') + '"' }) -join ','
    $json = "{`"version`":3,`"rules`":[{`"process_path`":[$paths]}]}"
    # write-then-rename so sing-box never reads a half-written file
    Set-Content "$work\rules.tmp" $json -Encoding ascii; Move-Item "$work\rules.tmp" "$work\rules.json" -Force
}

Log "S-2 start on $env:COMPUTERNAME"
$own = TraceWith curl.exe 1.1.1.1
Log "baseline direct: $own"
$conf = Get-AwgConfig "$lab\amnezia_config.vpn"
$endpoint = (($conf -split "`r?`n" | Where-Object { $_ -match '^\s*Endpoint\s*=' }) -split '=', 2)[1].Trim()
$server = $endpoint.Substring(0, $endpoint.LastIndexOf(':'))
if ($own -eq "ip=$server" -and -not $Force) { Log 'STOP: traffic already exits through the VPN server; switch it off or use -Force'; exit 2 }
$awgExe = 'C:\Program Files\AmneziaWG\amneziawg.exe'
if (-not (Test-Path $awgExe)) { Log 'FAIL: run run-s1.ps1 first (installs AmneziaWG)'; exit 1 }

Copy-Item C:\Windows\System32\curl.exe "$work\app\appcurl.exe"
Copy-Item C:\Windows\System32\curl.exe "$work\app\appcurl2.exe"
Copy-Item C:\Windows\System32\cmd.exe "$work\app\launcher.exe"
$sbZip = Get-ChildItem "$lab\engines" -Filter 'sing-box-*-windows-amd64.zip' | Select-Object -First 1
Expand-Archive $sbZip.FullName "$work\sb" -Force
$sbExe = (Get-ChildItem "$work\sb" -Recurse -Filter sing-box.exe).FullName

$sb = $null
try {
    # --- exit: AmneziaWG with Table=off + high-metric default route (S-1 design)
    $lines = foreach ($l in ($conf -split "`r?`n")) {
        $k = ($l -split '=', 2)[0].Trim()
        if ($k -eq 'DNS' -or $k -eq 'Table') { continue }
        if ($k -eq 'AllowedIPs') { 'AllowedIPs = 0.0.0.0/0'; continue }
        $l
        if ($l.Trim() -eq '[Interface]') { 'Table = off' }
    }
    Set-Content "$work\awgs3.conf" ($lines -join "`r`n") -Encoding ascii
    & $awgExe /installtunnelservice "$work\awgs3.conf" | Out-Null
    for ($i = 0; $i -lt 15 -and -not (Get-NetAdapter -Name awgs3 -ErrorAction SilentlyContinue); $i++) { Start-Sleep 1 }
    Remove-Item "$work\awgs3.conf" -Force
    New-NetRoute -DestinationPrefix 0.0.0.0/0 -InterfaceAlias awgs3 -RouteMetric 9000 -PolicyStore ActiveStore -ErrorAction Stop | Out-Null
    Start-Sleep 3
    Log "exit up; default routes: $((DefaultRoutes) -join ' | ')"

    # --- data plane
    RulesFile @("$work\app\appcurl.exe", "$work\app\launcher.exe")
    @"
{
  "log": {"level": "info", "timestamp": true},
  "inbounds": [{"type": "tun", "tag": "tun-in", "interface_name": "cvpn-tun",
                "address": ["172.19.0.1/30"], "auto_route": true, "strict_route": true,
                "route_exclude_address": ["$server/32"]}],
  "outbounds": [{"type": "direct", "tag": "vpn", "bind_interface": "awgs3"},
                {"type": "direct", "tag": "bypass"}],
  "route": {"auto_detect_interface": true, "find_process": true, "final": "vpn",
            "rule_set": [{"type": "local", "tag": "apps", "format": "source", "path": "$($work.Replace('\','\\'))\\rules.json"}],
            "rules": [{"rule_set": "apps", "outbound": "bypass"}]}
}
"@ | Set-Content "$work\sb.json" -Encoding ascii
    Log "sing-box check: $((& $sbExe check -c "$work\sb.json" 2>&1) -join ' | ')"
    $sb = Start-Process $sbExe -ArgumentList 'run', '-c', "`"$work\sb.json`"" -PassThru -WindowStyle Hidden -RedirectStandardError "$work\sb.err"
    for ($i = 0; $i -lt 15 -and -not (Get-NetAdapter -Name cvpn-tun -ErrorAction SilentlyContinue); $i++) { Start-Sleep 1 }
    Start-Sleep 2
    Log "tun up: $([bool](Get-NetAdapter -Name cvpn-tun -ErrorAction SilentlyContinue)); sing-box alive: $(-not $sb.HasExited)"
    Log "default routes with TUN: $((DefaultRoutes) -join ' | ')"

    Log "1. listed app appcurl.exe (expect own $own): $(TraceWith "$work\app\appcurl.exe" 1.1.1.1)"
    Log "1. unlisted system curl.exe (expect VPN ip=$server): $(TraceWith curl.exe 1.1.1.1)"
    Log "2. child curl.exe of listed launcher.exe (FR-008a wants own IP): $(TraceChild 1.1.1.1)"
    Log "3. unlisted appcurl2.exe before edit (expect VPN): $(TraceWith "$work\app\appcurl2.exe" 1.0.0.1)"

    RulesFile @("$work\app\appcurl.exe", "$work\app\launcher.exe", "$work\app\appcurl2.exe")
    $edit = Get-Date; $applied = $null
    while (((Get-Date) - $edit).TotalSeconds -lt 15) {
        if ((TraceWith "$work\app\appcurl2.exe" 1.0.0.1) -eq $own) { $applied = ((Get-Date) - $edit).TotalSeconds; break }
        Start-Sleep -Milliseconds 300
    }
    Log ("3. rule-set edit applied after: {0} (SC-004 target <= 5 s)" -f $(if ($applied) { '{0:N1} s' -f $applied } else { 'NOT within 15 s' }))
    Log "3. listed apps still bypass after edit: $(TraceWith "$work\app\appcurl.exe" 1.1.1.1)"
} catch { Log "ERROR: $_ at line $($_.InvocationInfo.ScriptLineNumber)" }
finally {
    if ($sb -and -not $sb.HasExited) { Stop-Process -Id $sb.Id -Force }
    if (Test-Path "$work\sb.err") {
        Log "sing-box log (process lines and errors): $((Select-String -Path "$work\sb.err" -Pattern 'process|ERROR|FATAL|rule-set|ruleset|reload' | Select-Object -Last 12 | ForEach-Object { ($_.Line -replace '\x1b\[[0-9;]*m', '').Trim() }) -join ' | ')"
    }
    & $awgExe /uninstalltunnelservice awgs3 2>&1 | Out-Null
    Start-Sleep 3
}
Log "after cleanup: tun left $([bool](Get-NetAdapter -Name cvpn-tun -ErrorAction SilentlyContinue)), awg left $([bool](Get-NetAdapter -Name awgs3 -ErrorAction SilentlyContinue)); default routes: $((DefaultRoutes) -join ' | ')"
Log "after cleanup direct: $(TraceWith curl.exe 1.1.1.1)"
Remove-Item $work -Recurse -Force -ErrorAction SilentlyContinue
Log "S-2 done. Results: $res"
