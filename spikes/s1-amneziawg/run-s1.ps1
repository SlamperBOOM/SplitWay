#Requires -RunAsAdministrator
# Spike S-1 (T008), run INSIDE the CVPN-Lab VM from an elevated PowerShell:
#   powershell -ExecutionPolicy Bypass -File <lab>\run\run-s1.ps1
# <lab> is CustomVPNClient-lab (for example \\tsclient\D\Projects\Vibecoded\CustomVPNClient-lab).
# Writes <lab>\results\s1-<time>.txt. Prints no keys. Removes every tunnel it creates.
# No helper executables: the Amnezia export is decoded here, so only pinned engines run.
#
# B1: amneziawg-windows tunnel with AllowedIPs = 1.1.1.1/32 only (handshake + one routed probe).
# B2: same tunnel with Table = off and AllowedIPs = 0.0.0.0/0; upstream sing-box sends a probe
#     through it with bind_interface (the planned fallback design, research R3).
param([switch]$Force) # -Force: run even if this machine already exits through the VPN server
$ErrorActionPreference = 'Continue'
$started = Get-Date
$lab  = Split-Path $PSScriptRoot -Parent
$work = Join-Path $env:TEMP 'cvpn-s1'
$res  = Join-Path $lab ("results\s1-{0:yyyyMMdd-HHmmss}.txt" -f $started)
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

# Decode an Amnezia vpn:// export: base64url of (4-byte length + zlib(JSON)). Returns the
# embedded AmneziaWG config text with DNS placeholders filled.
function Get-AwgConfig([string]$path) {
    $s = (Get-Content $path -Raw).Trim()
    if (-not $s.StartsWith('vpn://')) { return $s }
    $b64 = $s.Substring(6).TrimEnd('=').Replace('-', '+').Replace('_', '/')
    switch ($b64.Length % 4) { 2 { $b64 += '==' } 3 { $b64 += '=' } }
    $raw = [Convert]::FromBase64String($b64)
    $ms = New-Object IO.MemoryStream(, $raw)
    $ms.Position = 6 # skip 4-byte length and 2-byte zlib header
    $sr = New-Object IO.StreamReader((New-Object IO.Compression.DeflateStream($ms, [IO.Compression.CompressionMode]::Decompress)), [Text.Encoding]::UTF8)
    $exp = $sr.ReadToEnd() | ConvertFrom-Json
    $last = $exp.containers[0].awg.last_config | ConvertFrom-Json
    $last.config.Replace('$PRIMARY_DNS', $exp.dns1).Replace('$SECONDARY_DNS', $exp.dns2)
}

# Write a test variant: no DNS line, AllowedIPs replaced, optional Table = off.
function Write-TestConf([string]$conf, [string]$out, [string]$allowed, [switch]$TableOff) {
    $lines = foreach ($l in ($conf -split "`r?`n")) {
        $k = ($l -split '=', 2)[0].Trim()
        if ($k -eq 'DNS' -or $k -eq 'Table') { continue }
        if ($k -eq 'AllowedIPs') { "AllowedIPs = $allowed"; continue }
        $l
        if ($TableOff -and $l.Trim() -eq '[Interface]') { 'Table = off' }
    }
    Set-Content -Path $out -Value ($lines -join "`r`n") -Encoding ascii
    Log "wrote $(Split-Path $out -Leaf): keys $((($lines | ForEach-Object { ($_ -split '=', 2)[0].Trim() }) | Where-Object { $_ }) -join ',')"
}

function DefenderReport {
    try {
        $d = @(Get-MpThreatDetection -ErrorAction Stop | Where-Object { $_.InitialDetectionTime -ge $started.AddHours(-3) })
        Log "Defender detections in the last 3 h: $($d.Count)"
        foreach ($x in $d) {
            $name = (Get-MpThreat -ThreatID $x.ThreatID -ErrorAction SilentlyContinue).ThreatName
            Log "  $($x.InitialDetectionTime) $name action=$($x.CleaningActionID) success=$($x.ActionSuccess) on: $($x.Resources -join '; ')"
        }
    } catch { Log "Defender query failed: $_" }
}

Log "S-1 start on $env:COMPUTERNAME, Windows $([Environment]::OSVersion.Version)"
$sbZip = Get-ChildItem "$lab\engines" -Filter 'sing-box-*-windows-amd64.zip' | Select-Object -First 1
$msi   = Get-ChildItem "$lab\engines" -Filter 'amneziawg-*.msi' | Select-Object -First 1
foreach ($f in $sbZip, $msi) { Log "sha256 $($f.Name) $((Get-FileHash $f.FullName).Hash.ToLower())" }

# --- install amneziawg-windows
$awgDir = Get-ChildItem 'C:\Program Files' -Directory -Filter '*mnezia*' | Where-Object { Test-Path "$($_.FullName)\amneziawg.exe" } | Select-Object -First 1
if (-not $awgDir) {
    Log "installing $($msi.Name)"
    # msiexec refuses packages on a Remote Desktop redirected drive (\\tsclient, exit 1645).
    $localMsi = Join-Path $work $msi.Name
    Copy-Item $msi.FullName $localMsi -Force
    $msiLog = Join-Path $work 'msi.log'
    $p = Start-Process msiexec.exe -ArgumentList '/i', "`"$localMsi`"", '/qn', '/norestart', '/L*v', "`"$msiLog`"" -Wait -PassThru
    Log "msiexec exit $($p.ExitCode)"
    $awgDir = Get-ChildItem 'C:\Program Files' -Directory -Filter '*mnezia*' | Where-Object { Test-Path "$($_.FullName)\amneziawg.exe" } | Select-Object -First 1
}
if (-not $awgDir) { Log 'FAIL: amneziawg.exe not found after install'; DefenderReport; exit 1 }
$awgExe = "$($awgDir.FullName)\amneziawg.exe"
$awgCli = "$($awgDir.FullName)\awg.exe"
Log "amneziawg $((Get-Item $awgExe).VersionInfo.ProductVersion) in $($awgDir.FullName)"

function WaitHandshake([string]$name) {
    for ($i = 0; $i -lt 25; $i++) {
        Start-Sleep 1
        $ts = (& $awgCli show $name latest-handshakes 2>$null) -split "`t" | Select-Object -Last 1
        if ($ts -and [long]$ts -gt 0) { return "handshake after ${i}s" }
    }
    return 'NO HANDSHAKE in 25s'
}
# awg show without key lines: listening port, endpoint, allowed ips, handshake, transfer.
function ShowTunnel([string]$name) {
    $o = & $awgCli show $name 2>&1
    ($o | Where-Object { $_ -and $_ -notmatch 'key|^peer:' } | ForEach-Object { "$_".Trim() }) -join ' ; '
}
function Transfer([string]$name) {
    $f = (& $awgCli show $name transfer 2>$null) -split "`t"
    if ($f.Count -ge 3) { "rx=$($f[1]) tx=$($f[2])" } else { 'no transfer data' }
}
function RemoveTunnel([string]$name) {
    & $awgExe /uninstalltunnelservice $name 2>&1 | Out-Null
    Start-Sleep 3
    Remove-Item "$work\$name.conf" -Force -ErrorAction SilentlyContinue
    $svc = Get-Service "AmneziaWGTunnel`$$name" -ErrorAction SilentlyContinue
    Log "removed tunnel $name (service left: $([bool]$svc), adapter left: $([bool](Get-NetAdapter -Name $name -ErrorAction SilentlyContinue)))"
}

$conf = Get-AwgConfig "$lab\amnezia_config.vpn"
$endpoint = (($conf -split "`r?`n" | Where-Object { $_ -match '^\s*Endpoint\s*=' }) -split '=', 2)[1].Trim()
Log "endpoint host: $($endpoint.Substring(0, $endpoint.LastIndexOf(':')))"
Log "baseline direct 1.1.1.1: $(Trace 1.1.1.1)"
Log "baseline direct 1.0.0.1: $(Trace 1.0.0.1)"
Log "baseline default routes: $((DefaultRoutes) -join ' | ')"
$serverHost = $endpoint.Substring(0, $endpoint.LastIndexOf(':'))
if ((Trace 1.1.1.1) -eq "ip=$serverHost" -and -not $Force) {
    Log "STOP: this machine already reaches the internet with the VPN server's address ($serverHost)."
    Log "      Its traffic goes through that server already (VPN active on the host or router), so a"
    Log "      tunnel cannot be told apart from direct traffic and the handshake runs through itself."
    Log "      Disconnect that VPN for the test, or run with -Force."
    DefenderReport; exit 2
}

# --- B1
try {
    Log '--- B1: AllowedIPs 1.1.1.1/32'
    Write-TestConf $conf "$work\awgs1.conf" '1.1.1.1/32'
    $o = & $awgExe /installtunnelservice "$work\awgs1.conf" 2>&1
    Log "installtunnelservice: exit $LASTEXITCODE $o"
    Log (WaitHandshake awgs1)
    Log "awg show: $(ShowTunnel awgs1)"
    Log "tunnel adapter: $((Get-NetIPAddress -InterfaceAlias awgs1 -ErrorAction SilentlyContinue | ForEach-Object { "$($_.IPAddress)/$($_.PrefixLength)" }) -join ', ')"
    Log "tunnel 1.1.1.1 (expect VPN IP): $(Trace 1.1.1.1)"
    Log "direct 1.0.0.1 (expect own IP): $(Trace 1.0.0.1)"
    Log "transfer: $(Transfer awgs1)"
    Log "default routes: $((DefaultRoutes) -join ' | ')"
} catch { Log "B1 ERROR: $_ at line $($_.InvocationInfo.ScriptLineNumber)" }
finally { RemoveTunnel awgs1 }

# --- B2
$sb = $null
try {
    Log '--- B2: Table = off, AllowedIPs 0.0.0.0/0, sing-box bind_interface'
    Write-TestConf $conf "$work\awgs2.conf" '0.0.0.0/0, ::/0' -TableOff
    $o = & $awgExe /installtunnelservice "$work\awgs2.conf" 2>&1
    Log "installtunnelservice: exit $LASTEXITCODE $o"
    Log (WaitHandshake awgs2)
    Log "awg show: $(ShowTunnel awgs2)"
    Log "default routes with Table=off (expect unchanged): $((DefaultRoutes) -join ' | ')"
    Log "direct 1.0.0.1 without proxy (expect own IP): $(Trace 1.0.0.1)"

    Expand-Archive $sbZip.FullName "$work\sb" -Force
    $sbExe = (Get-ChildItem "$work\sb" -Recurse -Filter sing-box.exe).FullName
    Log "sing-box.exe present after extract: $([bool]$sbExe)"
    '{"log":{"level":"warn"},"inbounds":[{"type":"mixed","tag":"in","listen":"127.0.0.1","listen_port":2080}],"outbounds":[{"type":"direct","tag":"awg","bind_interface":"awgs2"}]}' |
        Set-Content "$work\sb.json" -Encoding ascii
    $sb = Start-Process $sbExe -ArgumentList 'run', '-c', "`"$work\sb.json`"" -PassThru -WindowStyle Hidden -RedirectStandardError "$work\sb.err"
    Start-Sleep 2
    Log "sing-box running: $(-not $sb.HasExited)"
    Log "via bind_interface WITHOUT any route on awgs2: $(Trace 1.0.0.1 'http://127.0.0.1:2080')"
    # Windows needs a route on the interface for bound sockets (IP_UNICAST_IF). A default route
    # with a huge metric serves bound sockets only; normal traffic keeps the Ethernet route.
    New-NetRoute -DestinationPrefix 0.0.0.0/0 -InterfaceAlias awgs2 -RouteMetric 9000 -PolicyStore ActiveStore -ErrorAction Stop | Out-Null
    Log "added 0.0.0.0/0 metric 9000 on awgs2; default routes: $((DefaultRoutes) -join ' | ')"
    Log "direct 1.0.0.1 with that route (expect own IP): $(Trace 1.0.0.1)"
    Log "via sing-box bind_interface 1.0.0.1 (expect VPN IP): $(Trace 1.0.0.1 'http://127.0.0.1:2080')"
    Log "transfer: $(Transfer awgs2)"
} catch { Log "B2 ERROR: $_ at line $($_.InvocationInfo.ScriptLineNumber)" }
finally {
    if ($sb -and -not $sb.HasExited) { Stop-Process -Id $sb.Id -Force }
    if (Test-Path "$work\sb.err") { Log "sing-box stderr: $((Get-Content "$work\sb.err" -Tail 5) -join ' | ')" }
    RemoveTunnel awgs2
}
Log "after cleanup default routes: $((DefaultRoutes) -join ' | ')"
Log "after cleanup direct 1.1.1.1: $(Trace 1.1.1.1)"
DefenderReport
Remove-Item $work -Recurse -Force -ErrorAction SilentlyContinue
Log "S-1 done. Results: $res"
