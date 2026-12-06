#Requires -RunAsAdministrator
# DNS split and IPv6 validation (quickstart V8, V9; FR-014, FR-015), run INSIDE the lab VM from an
# elevated PowerShell with any VPN on the host or router switched off:
#   powershell -ExecutionPolicy Bypass -File <lab>\run\t106\run-dns.ps1
# Needs the client installed (run-installer.ps1) and at least one profile. Per profile, with the
# Default policy in blacklist mode and *.example.org listed (bypassed):
#   V8: pktmon captures DNS (port 53) to and from the physical NIC's address while the system
#       resolver looks up a fresh unlisted name (t106-<random>.example.com) and a fresh listed one
#       (t106-<random>.example.org). The unlisted name must never appear on the physical NIC; the
#       listed one must (local resolver), which also proves the capture works.
#   V9: if the VM has its own IPv6 internet address, an IPv6 probe while connected must not show it.
# The names are random, so no cache answers them; NXDOMAIN still costs a real query.
# Writes <lab>\results\dns-<time>.txt. Afterwards the policy's mode and blacklist are restored.
$ErrorActionPreference = 'Continue'
$started = Get-Date
$lab = Split-Path (Split-Path $PSScriptRoot -Parent) -Parent
$res = Join-Path $lab ("results\dns-{0:yyyyMMdd-HHmmss}.txt" -f $started)
$work = Join-Path $env:TEMP 'cvpn-dns'
New-Item -ItemType Directory -Force (Split-Path $res), $work | Out-Null
$script:fails = 0
$ours = @('CustomVPNClient-Rules', 'CustomVPNClient-AmneziaWG', 'CustomVPNClient-OpenVPN')

function Log([string]$m) { $line = "[{0:HH:mm:ss}] {1}" -f (Get-Date), $m; Write-Host $line; Add-Content -Path $res -Value $line -Encoding UTF8 }
function Check([string]$what, [bool]$ok, [string]$detail) {
    if (-not $ok) { $script:fails++ }
    Log ("{0} {1}: {2}" -f $(if ($ok) { 'PASS' } else { 'FAIL' }), $what, $detail)
}
function Ip([string]$url, [string]$family = '-4') {
    $out = & curl.exe -s --max-time 8 $family $url 2>&1
    $hit = ($out | Select-String '^ip=').Line
    if ($hit) { return $hit.Substring(3).Trim() }
    $text = "$out".Trim()
    if ($text -match '^[0-9a-fA-F.:]+$') { return $text }
    "FAILED (exit $LASTEXITCODE)"
}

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
    $script:pipeOut.WriteLine(($req | ConvertTo-Json -Compress -Depth 8))
    while ($true) {
        $task = $script:pipeIn.ReadLineAsync()
        if (-not $task.Wait(45000)) { throw "no answer from the service to $method within 45 s" }
        if ($null -eq $task.Result) { throw "the service closed the pipe during $method" }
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
function SaveList($list, $rules) {
    $r = Rpc 'rules.list.save' @{ id = $list.id; name = $list.name; rules = @($rules | ForEach-Object { @{ kind = $_.kind; value = $_.value; comment = "$($_.comment)" } }) }
    if ($r.error) { throw "rules.list.save: $($r.error.code) $($r.error.message)" }
    $r.result
}
function SetMode($pol, [string]$mode) {
    $p = [ordered]@{ id = $pol.id; name = $pol.name; mode = $mode; blacklistListId = $pol.blacklistListId; whitelistListId = $pol.whitelistListId; allowLocalNetwork = [bool]$pol.allowLocalNetwork }
    $r = Rpc 'policy.save' $p
    if ($r.error) { throw "policy.save: $($r.error.code) $($r.error.message)" }
    $r.result
}
# A DNS name as it appears on the wire (length-prefixed labels), as a Latin-1 string for searching.
function WireName([string]$name) {
    $b = New-Object System.Collections.Generic.List[byte]
    foreach ($label in $name.Split('.')) { $b.Add([byte]$label.Length); $b.AddRange([Text.Encoding]::ASCII.GetBytes($label)) }
    [Text.Encoding]::GetEncoding(28591).GetString($b.ToArray())
}
# Captures DNS packets to or from $ip while $action runs; returns the capture as a Latin-1 string.
function CaptureDns([string]$ip, [scriptblock]$action) {
    $etl = Join-Path $work 'dns.etl'; $pcap = Join-Path $work 'dns.pcapng'
    Remove-Item $etl, $pcap -ErrorAction SilentlyContinue
    pktmon stop 2>&1 | Out-Null
    pktmon filter remove 2>&1 | Out-Null
    pktmon filter add T106DNS -i $ip -p 53 | Out-Null
    $out = pktmon start --capture --pkt-size 0 -f $etl 2>&1
    if ($LASTEXITCODE) { throw "pktmon start failed: $out" }
    try { & $action } finally {
        pktmon stop 2>&1 | Out-Null
        pktmon filter remove 2>&1 | Out-Null
    }
    pktmon etl2pcap $etl -o $pcap 2>&1 | Out-Null
    if (-not (Test-Path $pcap)) { throw 'pktmon wrote no capture' }
    [Text.Encoding]::GetEncoding(28591).GetString([IO.File]::ReadAllBytes($pcap))
}
function Lookup([string]$name) {
    try { $null = Resolve-DnsName $name -Type A -DnsOnly -QuickTimeout -ErrorAction Stop; 'answered' } catch { "no answer ($($_.Exception.Message))" }
}

Start-Transcript -Path ($res -replace '\.txt$', '-console.txt') | Out-Null
Log "DNS run on $env:COMPUTERNAME, Windows $([Environment]::OSVersion.Version)"
$pol = $null; $origMode = $null; $origRules = $null; $bl = $null
try {
    $route = Get-NetRoute -DestinationPrefix 0.0.0.0/0 | Where-Object { $ours -notcontains $_.InterfaceAlias } | Sort-Object { $_.RouteMetric + $_.InterfaceMetric } | Select-Object -First 1
    $physIP = (Get-NetIPAddress -InterfaceIndex $route.ifIndex -AddressFamily IPv4).IPAddress | Select-Object -First 1
    $own6 = Ip 'https://ifconfig.me/ip' '-6'
    Log "physical NIC '$($route.InterfaceAlias)' $physIP; system DNS $((Get-DnsClientServerAddress -InterfaceIndex $route.ifIndex -AddressFamily IPv4).ServerAddresses -join ', '); own IPv6 internet address: $own6"

    Open-Pipe
    $profiles = @((Rpc 'profile.list').result | Where-Object { $_ })
    if ($profiles.Count -eq 0) { throw 'no profile: run run-installer.ps1 first' }
    $pol = (Rpc 'policy.get' @{ id = $profiles[0].policyId }).result
    $origMode = $pol.mode
    $bl = (Rpc 'rules.list.get' @{ id = $pol.blacklistListId }).result
    $origRules = @($bl.rules | Where-Object { $_ })
    $bl = SaveList $bl @(@{ kind = 'domainWildcard'; value = '*.example.org'; comment = 'V8 bypassed' })
    $pol = SetMode $pol 'blacklist'
    Log "policy $($pol.name): blacklist with *.example.org (was mode $origMode with $($origRules.Count) rules)"

    foreach ($p in $profiles) {
        if ($p.policyId -ne $pol.id) { Log "skip $($p.name): uses another policy"; continue }
        Log "=== $($p.name) [$($p.protocol)]"
        $null = Rpc 'session.connect' @{ profileId = $p.id }
        $s = WaitSession @('Connected', 'Disconnected') 40
        Check "connect $($p.protocol)" ($s.state -eq 'Connected') "$($s.state)$(if ($s.lastError) { "; $($s.lastError.code): $($s.lastError.message)" })"
        if ($s.state -ne 'Connected') { continue }

        $tag = [guid]::NewGuid().ToString('N').Substring(0, 12)
        $tunneled = "t106-$tag.example.com"; $bypassed = "t106-$tag.example.org"
        $script:res1 = $null; $script:res2 = $null
        $cap = CaptureDns $physIP { $script:res1 = Lookup $tunneled; $script:res2 = Lookup $bypassed; Start-Sleep 2 }
        $seenT = $cap.Contains((WireName $tunneled)); $seenB = $cap.Contains((WireName $bypassed))
        Log "lookups: $tunneled $script:res1; $bypassed $script:res2; capture $($cap.Length) bytes"
        Check "V8 unlisted name never on the physical NIC ($($p.protocol))" (-not $seenT) "seen: $seenT"
        Check "V8 listed name uses the local resolver ($($p.protocol))" $seenB "seen: $seenB (also proves the capture works)"

        $v6 = Ip 'https://ifconfig.me/ip' '-6'
        if ($own6 -like 'FAILED*') { Log "V9: the VM has no IPv6 internet address, so an IPv6 leak cannot be shown here; IPv6 probe while connected: $v6" }
        else { Check "V9 IPv6 probe does not show the own IPv6 ($($p.protocol))" ($v6 -ne $own6) "$v6 (own $own6)" }

        $null = Rpc 'session.disconnect'
        $null = WaitSession @('Disconnected') 15
    }
} catch {
    $script:fails++
    Log "ABORTED: $_ (script line $($_.InvocationInfo.ScriptLineNumber))"
} finally {
    if ($script:pipe -and $bl) {
        try {
            $null = SaveList $bl $origRules
            $null = SetMode $pol $origMode
            Log "policy restored: mode $origMode, $($origRules.Count) rules"
        } catch { Log "restoring the policy failed: $_" }
    }
    if ($script:pipe) { $script:pipe.Dispose() }
    pktmon stop 2>&1 | Out-Null
    try {
        $d = @(Get-MpThreatDetection -ErrorAction Stop | Where-Object { $_.InitialDetectionTime -ge $started.AddMinutes(-5) })
        Log "Defender detections: $($d.Count)"
    } catch { Log "Defender query failed: $_" }
    Log "DNS done: $script:fails failure(s). Results: $res"
    Stop-Transcript | Out-Null
}
