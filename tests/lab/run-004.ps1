#Requires -RunAsAdministrator
# Feature 004 validation (specs/004-simple-policies quickstart Q1-Q3, SC-001, SC-002), run INSIDE
# the lab VM from an elevated PowerShell, host VPN off, with the bundle's SplitwaySetup.exe next
# to this script:
#   powershell -ExecutionPolicy Bypass -File <lab>\run\004\run-004.ps1
# 0. Snapshots policies and profile assignments, installs SplitwaySetup.exe, then checks
#    that the active rules survived and version-1 policies were converted once (Q4 on the VM).
# Q1 An AmneziaWG profile without a policy, kill switch on: the VPN address is used, the LAN
#    gateway (and <lab>\lan-host.txt "host[:port]", if present) answers directly, the exit's DNS
#    server answers and its route does not use the physical adapter.
# Q2 A whitelist naming a private range (<lab>\vpn-private-range.txt, else 10.250.0.0/16) routes
#    that range away from the physical adapter; the gateway still answers directly.
# Q3 Leak test: captures IPv4 and IPv6 at network adapters with pktmon. Probes a listed and an
#    unlisted address in each family, with a direct baseline to prove the capture sees them.
# Writes <lab>\results\004-<time>.txt. The profile's policy and kill switch are restored and the
# lab policies deleted at the end. Configs are read from the lab folder only.
param(
    [switch]$IPv4Only,
    [string]$LabRoot = (Split-Path (Split-Path $PSScriptRoot -Parent) -Parent),
    [string]$ProfileName,
    [switch]$SkipInstall,
    [switch]$Audit,
    [string]$ResultsDirectory
)
$ErrorActionPreference = 'Stop'
if ($Audit -and (-not $SkipInstall -or (Get-CimInstance Win32_ComputerSystem).Model -ne 'Virtual Machine')) {
    throw 'Audit requires -SkipInstall in a disposable Hyper-V guest'
}
$script:incomplete = $false
$started = Get-Date
$bundle = $PSScriptRoot
$lab = (Resolve-Path -LiteralPath $LabRoot).ProviderPath
if (-not $ResultsDirectory) { $ResultsDirectory = Join-Path $lab 'results' }
$res = Join-Path $ResultsDirectory ("004-{0:yyyyMMdd-HHmmss}.txt" -f $started)
New-Item -ItemType Directory -Force (Split-Path $res) | Out-Null
$work = Join-Path $env:TEMP ('splitway-004-' + [guid]::NewGuid().ToString('N'))
New-Item -ItemType Directory -Force $work | Out-Null
$script:passed = 0; $script:fails = 0; $script:skipped = 0
$data = Join-Path $env:ProgramData 'Splitway'
$ours = @('Splitway-Rules', 'Splitway-AmneziaWG', 'Splitway-OpenVPN')
$local = @('10.0.0.0/8', '172.16.0.0/12', '192.168.0.0/16', '169.254.0.0/16', '224.0.0.0/4', '255.255.255.255/32', 'fe80::/10', 'fc00::/7', 'ff00::/8')

function Log([string]$m) { $line = "[{0:HH:mm:ss}] {1}" -f (Get-Date), $m; Write-Host $line; Add-Content -Path $res -Value $line -Encoding UTF8 }
function Check([string]$what, [bool]$ok, [string]$detail) {
    if ($ok) { $script:passed++ } else { $script:fails++ }
    Log ("{0} {1}: {2}" -f $(if ($ok) { 'PASS' } else { 'FAIL' }), $what, $detail)
}
function Skip([string]$what, [string]$reason) {
    $script:skipped++
    Log "SKIP ${what}: $reason"
}
function Ip([string]$target = '1.1.1.1') {
    $urlHost = if ($target.Contains(':')) { "[$target]" } else { $target }
    $out = & curl.exe -q -fs --noproxy '*' --max-time 6 "https://$urlHost/cdn-cgi/trace"
    if ($LASTEXITCODE) { return '' }
    $hit = @($out | Select-String '^ip=')
    $address = $null
    if ($hit.Count -ne 1 -or ![Net.IPAddress]::TryParse($hit[0].Line.Substring(3).Trim(), [ref]$address) -or
        $address.AddressFamily -ne ([Net.IPAddress]::Parse($target)).AddressFamily) { return '' }
    return $address.ToString()
}

# --- pipe client: the same newline-delimited JSON protocol the GUI uses
$script:pipe = $null; $script:rid = 0
function Open-Pipe {
    $script:pipe = New-Object IO.Pipes.NamedPipeClientStream('.', 'Splitway', [IO.Pipes.PipeDirection]::InOut)
    $script:pipe.Connect(30000)
    $script:pipeOut = New-Object IO.StreamWriter($script:pipe); $script:pipeOut.AutoFlush = $true
    $script:pipeIn = New-Object IO.StreamReader($script:pipe)
    Ok 'hello' @{ clientVersion = 'lab-004' }
}
function Close-Pipe {
    if ($script:pipe) { $script:pipe.Dispose(); $script:pipe = $null }
}
function Rpc([string]$method, $params) {
    $script:rid++
    $req = [ordered]@{ v = 1; id = "r$script:rid"; method = $method }
    if ($null -ne $params) { $req.params = $params }
    $script:pipeOut.WriteLine(($req | ConvertTo-Json -Compress -Depth 8))
    while ($true) {
        $task = $script:pipeIn.ReadLineAsync()
        if (-not $task.Wait(60000)) { throw "no answer from the service to $method within 60 s" }
        if ($null -eq $task.Result) { throw "the service closed the pipe during $method" }
        $m = $task.Result | ConvertFrom-Json
        if ($m.event -eq 'policy.applied') { $script:applied = $m.data }
        if ($m.event) { continue }
        if ($m.id -eq "r$script:rid") { return $m }
    }
}
function Ok([string]$method, $params) {
    $r = Rpc $method $params
    if ($r.error) {
        $code = if ($r.error.code -match '^[A-Z_]{1,64}$') { $r.error.code } else { 'UNKNOWN' }
        Log "IPC $method $code"
        throw "IPC $method $code"
    }
    $r.result
}
function WaitSession([string[]]$states, [int]$seconds) {
    $deadline = (Get-Date).AddSeconds($seconds)
    do {
        $s = Ok 'session.status'
        if ($states -contains $s.state) { return $s }
        Start-Sleep -Milliseconds 300
    } while ((Get-Date) -lt $deadline)
    return $s
}
function Connect([string]$id) {
    $null = Ok 'session.connect' @{ profileId = $id }
    $s = WaitSession @('Connected', 'Disconnected', 'Failed') 45
    if ($s.state -ne 'Connected' -or $s.profileId -ne $id) {
        $code = if ($s.lastError.code -match '^[A-Z_]{1,64}$') { $s.lastError.code } else { 'UNKNOWN' }
        Log "session.connect did not reach Connected ($code)"
        throw 'session.connect failed'
    }
}
function Disconnect {
    $null = Ok 'session.disconnect'
    if ((WaitSession @('Disconnected') 20).state -ne 'Disconnected') { throw 'session did not disconnect' }
}
function InstalledService {
    $svc = Get-Service splitway-svc -ErrorAction SilentlyContinue
    if ($svc) { return $svc }
    Get-Service Splitway -ErrorAction SilentlyContinue
}
function SetPolicy([string]$profileId, [string]$policyId) {
    $null = Ok 'profile.update' @{ id = $profileId; policyId = $policyId }
}
function PolicySnapshot {
    $policies = @{}
    foreach ($policy in (Ok 'policy.list')) {
        $listID = $policy.listId
        if ($policy.blacklistListId -and $policy.mode -eq 'blacklist') { $listID = $policy.blacklistListId }
        if ($policy.whitelistListId -and $policy.mode -eq 'whitelist') { $listID = $policy.whitelistListId }
        $ruleJSON = ''
        if ($listID) {
            $list = Ok 'rules.list.get' @{ id = $listID }
            $ruleJSON = ConvertTo-Json -InputObject @($list.rules | Where-Object { $_ }) -Compress -Depth 20
        }
        $policies[$policy.id] = @{ Name = $policy.name; Mode = $policy.mode; ListID = $listID; Rules = $ruleJSON }
    }
    $profiles = @{}
    foreach ($p in (Ok 'profile.list')) { $profiles[$p.id] = [string]$p.policyId }
    @{ Policies = $policies; Profiles = $profiles }
}
function ConversionCount {
    $logs = Get-ChildItem -LiteralPath (Join-Path $data 'logs') -File -Filter 'vpnsvc.log*' -ErrorAction SilentlyContinue
    if (-not $logs) { return 0 }
    @($logs | Select-String -SimpleMatch 'converted policies to version 2').Count
}
function CheckMigration($before, $after, [int]$conversionsBefore) {
    $expected = @($before.Policies.Values | Where-Object { $_.Mode -ne 'off' }).Count
    $same = $after.Policies.Count -eq $expected
    foreach ($id in $before.Policies.Keys) {
        $old = $before.Policies[$id]
        $new = $after.Policies[$id]
        if ($old.Mode -eq 'off') {
            if ($new) { $same = $false }
        } elseif (-not $new -or $new.Name -cne $old.Name -or $new.Mode -ne $old.Mode -or $new.Rules -cne $old.Rules) {
            $same = $false
            Log "Q4 policy changed unexpectedly (ID $id)"
        }
    }
    if ($expected -eq 0 -and $same) {
        Skip 'Q4 preserve active rules' 'the v1 baseline had no blacklist or whitelist policies'
    } else { Check 'Q4 policy names, types and active rules survived' $same "$expected expected policy/policies" }
    $same = $before.Profiles.Count -eq $after.Profiles.Count
    foreach ($id in $before.Profiles.Keys) {
        $want = $before.Profiles[$id]
        if ($before.Policies.ContainsKey($want) -and $before.Policies[$want].Mode -eq 'off') { $want = '' }
        if (-not $after.Profiles.ContainsKey($id) -or $after.Profiles[$id] -ne $want) { $same = $false }
    }
    Check 'Q4 profile assignments survived and mode-off assignments were cleared' $same "$($before.Profiles.Count) profiles"
    $converted = ConversionCount
    Check 'Q4 conversion logged once during upgrade' ($converted -eq $conversionsBefore + 1) "before $conversionsBefore, after $converted"
    Close-Pipe
    Restart-Service -InputObject (InstalledService)
    $null = Open-Pipe
    $null = Ok 'policy.list'
    $restarted = ConversionCount
    Check 'Q4 no second conversion after service restart' ($restarted -eq $converted) "after restart $restarted"
}
function InPrefix([string]$ip, [string]$cidr) {
    $net, $bits = $cidr.Split('/')
    $a = [Net.IPAddress]::Parse($ip).GetAddressBytes(); $n = [Net.IPAddress]::Parse($net).GetAddressBytes()
    if ($a.Length -ne $n.Length) { return $false }
    for ($i = 0; $i -lt $a.Length; $i++) {
        $take = [Math]::Max(0, [Math]::Min(8, [int]$bits - 8 * $i))
        $mask = [byte]((0xFF -shl (8 - $take)) -band 0xFF)
        if (($a[$i] -band $mask) -ne ($n[$i] -band $mask)) { return $false }
    }
    $true
}
function RouteAlias([string]$ip) { (Find-NetRoute -RemoteIPAddress $ip -ErrorAction SilentlyContinue | Select-Object -First 1).InterfaceAlias }
function Reach([string]$target) {
    if ($target -match '^(?:\[([^\]]+)\]|([^:]+)):(\d+)$') {
        $hostName = if ($Matches[1]) { $Matches[1] } else { $Matches[2] }
        return (Test-NetConnection $hostName -Port ([int]$Matches[3]) -WarningAction SilentlyContinue).TcpTestSucceeded
    }
    Test-Connection $target -Count 2 -Quiet
}
# pktmon writes little-endian pcapng enhanced packet blocks for Ethernet adapters.
function Destinations([string]$pcap, [string[]]$sources) {
    $b = [IO.File]::ReadAllBytes($pcap); $out = @{}; $i = 0
    $packets = 0; $ipPackets = 0
    while ($i + 12 -le $b.Length) {
        $type = [BitConverter]::ToUInt32($b, $i); $len = [BitConverter]::ToUInt32($b, $i + 4)
        if ($len -lt 12 -or $i + $len -gt $b.Length) { throw 'invalid pcapng block length' }
        if ($type -eq 6 -and $len -ge 32) {
            $packets++
            $p = $i + 28; $cap = [BitConverter]::ToUInt32($b, $i + 20)
            if ($cap -ge 14 -and $cap -le ($len - 32)) {
                $etherType = ([int]$b[$p + 12] -shl 8) -bor $b[$p + 13]
                $header = $p + 14
                if ($cap -ge 18 -and $etherType -in 0x8100, 0x88A8) {
                    $etherType = ([int]$b[$p + 16] -shl 8) -bor $b[$p + 17]
                    $header += 4
                }
                $ipLength = $cap - ($header - $p)
                $s = ''; $d = ''
                if ($etherType -eq 0x0800 -and $ipLength -ge 20) {
                    $s = ($b[($header + 12)..($header + 15)]) -join '.'
                    $d = ($b[($header + 16)..($header + 19)]) -join '.'
                } elseif ($etherType -eq 0x86DD -and $ipLength -ge 40) {
                    $s = [Net.IPAddress]::new([byte[]]$b[($header + 8)..($header + 23)]).ToString()
                    $d = [Net.IPAddress]::new([byte[]]$b[($header + 24)..($header + 39)]).ToString()
                }
                if ($s) {
                    $ipPackets++
                    if ($s -in $sources) { $out[$d] = 1 + [int]$out[$d] }
                }
            }
        }
        $i += $len
    }
    @{ Destinations = $out; Packets = $packets; IPPackets = $ipPackets }
}
# Capture NICs and select the physical source IPs in Destinations. A component
# selected by MAC alone can be silent on a Hyper-V guest.
$script:captureMode = 'circular'
function Capture([string]$name, [string[]]$sources, [scriptblock]$action) {
    $etl = Join-Path $work "$name.etl"; $pcap = Join-Path $work "$name.pcapng"
    foreach ($attempt in 1,2) {
        $start = pktmon start --capture --comp nics --log-mode $script:captureMode --pkt-size 128 --file-size 32 -f $etl
        if ($LASTEXITCODE) { throw "pktmon start failed: $start" }
        try {
            Start-Sleep -Milliseconds 1200
            $null = & $action
            Start-Sleep -Milliseconds 600
        } finally {
            $stop = pktmon stop
            if ($LASTEXITCODE) { throw "pktmon stop failed: $stop" }
        }
        $out = pktmon etl2pcap $etl -o $pcap
        if ($LASTEXITCODE -or -not (Test-Path -LiteralPath $pcap)) { throw "pktmon conversion failed: $out" }
        $capture = Destinations $pcap $sources
        Log "Q3 $name mode=$script:captureMode packets=$($capture.Packets) IP=$($capture.IPPackets) physicalDestinations=$($capture.Destinations.Count)"
        Remove-Item -LiteralPath $etl, $pcap
        # Get-DirectControls owns the single retry for the Q3 baseline, including empty captures.
        if ($capture.Destinations.Count -gt 0 -or $name -eq 'baseline') { return $capture }
        if ($attempt -eq 1 -and $name -eq 'before') {
            $script:captureMode = if ($script:captureMode -eq 'circular') { 'memory' } else { 'circular' }
            Log "Retrying empty $name baseline with $script:captureMode logging"
            continue
        }
        Incomplete "$name recorded no packets from a physical source"
        return $capture
    }
}
function Browse([string[]]$targets, [hashtable]$answers) {
    foreach ($target in $targets) {
        $answer = Ip $target
        if ($null -ne $answers -and $answer) { $answers[$target] = $answer }
    }
    foreach ($url in 'https://www.example.com/', 'https://www.wikipedia.org/', 'https://www.iana.org/') {
        & curl.exe -s --noproxy '*' --max-time 4 -o NUL $url
    }
    foreach ($name in 'example.net', 'iana.org', 'mozilla.org') {
        try { $null = Resolve-DnsName $name -Type A -DnsOnly -QuickTimeout -ErrorAction Stop } catch {}
    }
}

function Incomplete([string]$reason) {
    $script:incomplete = $true
    Log "INCOMPLETE $reason"
}
function Get-DirectControls([object[]]$candidates, [string[]]$reserved, [string[]]$sources) {
    $targets = @($candidates | ForEach-Object { $_.Addresses } | Where-Object { $_ -notin $reserved })
    foreach ($round in 1,2) {
        # A reply and its physical destination must come from the same capture.
        $answers = @{}
        $baseline = Capture 'baseline' $sources { Browse $targets $answers }
        Log "Q3 physical IPv4 ifIndex=$($route.InterfaceIndex), IPv6 ifIndex=$($route6.InterfaceIndex), frames=$($baseline.IPPackets)"
        $groups = @()
        $counts = @{}
        foreach ($group in $candidates) {
            $seen = @($group.Addresses | Where-Object { $_ -notin $reserved -and $baseline.Destinations.ContainsKey($_) } | Select-Object -Unique)
            $visible = @($seen | Where-Object { $answers[$_] })
            $counts[$group.Family] = $visible.Count
            Log "Q3 $($group.Family) baseline attempt=$round seen=$($seen.Count) answered=$($visible.Count)"
            if ($visible.Count -lt 2) { continue }
            $groups += @{ Family=$group.Family; Listed=$visible[0]; Control=$visible[1]
                OwnListed=$answers[$visible[0]]; OwnControl=$answers[$visible[1]] }
        }
        if ($groups.Count -eq $candidates.Count -or $round -eq 2) { break }
        if (!$baseline.Destinations.Count) {
            $script:captureMode = if ($script:captureMode -eq 'circular') { 'memory' } else { 'circular' }
        }
        Start-Sleep -Seconds 2
        if ((Ok 'session.status').state -ne 'Disconnected') { throw 'Q3 baseline retry requires a disconnected session' }
    }
    foreach ($group in $candidates) {
        Log "Q3 $($group.Family) physical baseline answering probes=$($counts[$group.Family])"
        if ($counts[$group.Family] -lt 2) { Incomplete "Q3 $($group.Family) lacks two direct controls" }
    }
    return $groups
}
function Save-Rules($policy, [object[]]$entries) {
    $snapshot = Ok 'rules.list.get' @{ id = $policy.listId }
    Ok 'rules.list.save' @{ id = $snapshot.id; version = [string]$snapshot.version; rules = @($entries) }
}
function Test-Editor($policy) {
    $one = @{ kind = 'domain'; value = 'sub.example.com'; comment = 'example.com' }
    $two = @{ kind = 'domain'; value = 'other.example' }
    $three = @{ kind = 'domain'; value = 'EXAMPLE.COM.' }
    $start = Save-Rules $policy @($one, $two, $three)
    Check '009 adding a substring/comment match' ($start.rules.Count -eq 3 -and $start.rules[2].value -ceq 'example.com') ''
    $duplicate = Rpc 'rules.list.save' @{ id = $start.id; version = $start.version; rules = @($start.rules) + @($three) }
    Check '009 exact duplicate rejected' ($duplicate.error.code -eq 'RULE_INVALID') ''
    # Keep both clients open while the first one edits the list.
    $peer = $null
    $primary = @($script:pipe, $script:pipeIn, $script:pipeOut)
    $script:pipe = $null
    try {
        $null = Open-Pipe
        $stale = Ok 'rules.list.get' @{ id = $start.id }
        $peer = @($script:pipe, $script:pipeIn, $script:pipeOut)
        $script:pipe, $script:pipeIn, $script:pipeOut = $primary
        $first = Ok 'rules.list.save' @{ id = $start.id; version = $start.version; rules = @($two, $three) }
        $second = Ok 'rules.list.save' @{ id = $first.id; version = $first.version; rules = @($three) }
        $script:pipe, $script:pipeIn, $script:pipeOut = $peer
        $conflict = Rpc 'rules.list.save' @{ id = $stale.id; version = $stale.version; rules = $stale.rules }
        Check '009 stale second client' ($conflict.error.code -eq 'RULE_LIST_CHANGED') ''
        $saved = Ok 'rules.list.get' @{ id = $start.id }
        Check '009 two deletions persisted' ($saved.version -eq $second.version -and $saved.rules.Count -eq 1 -and $saved.rules[0].value -ceq 'example.com') ''
    } finally {
        if ($peer) { $peer[0].Dispose() } elseif ($script:pipe) { $script:pipe.Dispose() }
        $script:pipe, $script:pipeIn, $script:pipeOut = $primary
    }
}
function Set-LiveRules($policy, [object[]]$entries, [bool]$protected) {
    $script:applied = $null
    $null = Save-Rules $policy $entries
    $deadline = (Get-Date).AddSeconds(65)
    do {
        $s = Ok 'session.status'
        if ($script:applied -and $script:applied.profileId -eq $awg.id -and
            $script:applied.ruleCount -eq $entries.Count -and $s.state -eq 'Connected' -and $s.profileId -eq $awg.id) {
            $nic = RouteAlias $probe
            $right = if ($protected) { $nic -in $ours } else { $nic -eq $phys }
            Check "009 live edit applied protected=$protected" $right "rules=$($entries.Count)"
            return
        }
        Start-Sleep -Milliseconds 250
    } while ((Get-Date) -lt $deadline)
    throw 'policy.applied or ready session missing after a live change'
}
function Send-Probe([string]$target) {
    $client = [Net.Sockets.UdpClient]::new()
    try {
        $client.Connect([Net.IPAddress]::Parse($target), 9)
        $null = $client.Send([byte[]](9, 0, 9), 3)
    } catch [Net.Sockets.SocketException] {
        # The kill switch may reject the datagram locally.
    } finally { $client.Dispose() }
}
# A zero protected count is conclusive only if the direct probe was visible
# before protection and after removal, and the same capture saw LAN traffic.
function Check-Overlap([string]$phase, [int]$privateCount, [int]$lanCount, [bool]$directControls) {
    if ($privateCount -gt 0) {
        Check "009 $phase protected overlap" $false "observed=$privateCount"
    } elseif ($lanCount -gt 0 -and $directControls) {
        Check "009 $phase protected overlap" $true ''
    } else {
        Incomplete "$phase cannot establish protection without direct and LAN controls"
    }
}
function Test-PrivateProbe([string]$phase, [bool]$protected, [bool]$loss = $false, [object[]]$apply) {
    if ($loss) {
        $svc = Get-CimInstance Win32_Service -Filter "Name='splitway-svc'"
        $binary = Join-Path $env:ProgramFiles 'Splitway\engines\sing-box\splitway-core.exe'
        if (!(Test-Path -LiteralPath $binary)) { $binary = Join-Path $env:ProgramFiles 'Splitway\engines\sing-box\sing-box.exe' }
        $child = @(Get-CimInstance Win32_Process -Filter "Name='$([IO.Path]::GetFileName($binary))'" | Where-Object {
            $_.ParentProcessId -eq $svc.ProcessId -and $_.ExecutablePath -eq $binary
        })
        if ($child.Count -ne 1) { throw 'expected a unique Splitway engine child' }
    }
    $cap = Capture $phase $sources {
        if ($apply) {
            Send-Probe $gw
            Set-LiveRules $wl $apply $protected
        }
        if ($loss) {
            $engine = Get-Process -Id ($child[0].ProcessId)
            if ($engine.Path -ne $binary) { throw 'unexpected engine image' }
            Send-Probe $probe
            Send-Probe $gw
            $engine.Kill()
        }
        $seconds = if ($loss) { 8 } else { 2 }
        $until = (Get-Date).AddSeconds($seconds)
        do {
            Send-Probe $probe
            Send-Probe $gw
            Start-Sleep -Milliseconds 100
        } while ((Get-Date) -lt $until)
        if ($loss -and -not $engine.HasExited) { throw 'engine did not exit' }
    }
    $privateCount = [int]$cap.Destinations[$probe]
    $lanCount = [int]$cap.Destinations[$gw]
    Log "009 $phase physical IPv4 ifIndex=$($route.InterfaceIndex) private=$privateCount LAN=$lanCount"
    if (-not $lanCount) { Incomplete "$phase has no positive LAN traffic" }
    if (-not $protected -and -not $privateCount) { Incomplete "$phase private probe not visible when direct" }
    $probeResults[$phase] = @{ Private = $privateCount; LAN = $lanCount }
    if ($protected -and $privateCount -gt 0) {
        Check-Overlap $phase $privateCount $lanCount $false
    }
    if ($loss) {
        $s = WaitSession @('Connected', 'Disconnected', 'Failed') 75
        Check '009 session recovered after engine exit' ($s.state -eq 'Connected' -and $s.profileId -eq $awg.id) ''
    }
}

Log "004 run on Windows $([Environment]::OSVersion.Version)"
$awg = $null; $imported = ''; $changedProfile = $false; $made = @()
try {
    $setup = Join-Path $bundle 'SplitwaySetup.exe'
    if (-not $SkipInstall -and -not (Test-Path -LiteralPath $setup)) { throw 'put SplitwaySetup.exe next to this script, or use -SkipInstall' }
    $previous = $null; $schema = 0; $alreadyLogged = 0
    $beforeService = InstalledService
    if ($beforeService) {
        Start-Service -InputObject $beforeService
        $previousVersion = (Open-Pipe).serviceVersion
        if ((Ok 'session.status').state -notin 'Disconnected', 'Failed') { throw 'disconnect Splitway in the VM before running this script' }
        if (-not $SkipInstall) {
            $policyFile = Join-Path $data 'policies.json'
            if (Test-Path -LiteralPath $policyFile) { $schema = (Get-Content -LiteralPath $policyFile -Raw | ConvertFrom-Json).schemaVersion }
            $previous = PolicySnapshot
            $alreadyLogged = ConversionCount
        }
        Close-Pipe
        Log "installed service before test: $previousVersion; policy schema $schema"
    }

    if (-not $SkipInstall) {
        $installerVersion = (Get-Item -LiteralPath $setup).VersionInfo.ProductVersion
        $copy = Join-Path $work 'SplitwaySetup.exe' # msiexec refuses \\tsclient
        Copy-Item -LiteralPath $setup -Destination $copy
        $setupLog = Join-Path $work 'setup.log'
        $savedSetupLog = $res -replace '\.txt$', '-setup.txt'
        $logLocation = $setupLog
        try {
            $x = Start-Process $copy -ArgumentList '/passive', '/norestart', '/log', "`"$setupLog`"" -WindowStyle Hidden -Wait -PassThru
        } finally {
            if (Test-Path -LiteralPath $setupLog) {
                try {
                    Copy-Item -LiteralPath $setupLog -Destination $savedSetupLog
                    $logLocation = $savedSetupLog
                } catch { Log "could not copy the setup log; see $setupLog" }
            }
            Remove-Item -LiteralPath $copy -ErrorAction SilentlyContinue
        }
        if ($x.ExitCode -eq 3010) { throw 'setup requires a reboot; reboot the VM and rerun with -SkipInstall' }
        if ($x.ExitCode -ne 0) { throw "setup failed: $($x.ExitCode), see $logLocation" }
    }
    $installedService = InstalledService
    if (-not $installedService) { throw 'Splitway service is missing' }
    Start-Service -InputObject $installedService
    $version = (Open-Pipe).serviceVersion
    Log "service under test: $version"
    if (-not $SkipInstall -and $version -ne $installerVersion) { throw "setup version $installerVersion does not match service $version" }
    if ((Ok 'session.status').state -notin 'Disconnected', 'Failed') { throw 'Splitway connected after setup; disconnect it and rerun' }
    $current = PolicySnapshot
    $bad = @($current.Policies.Values | Where-Object { -not $_.ListID -or $_.Mode -notin 'blacklist', 'whitelist' })
    $uniqueLists = @($current.Policies.Values | ForEach-Object { $_.ListID } | Sort-Object -Unique)
    if ($bad.Count -or $current.Policies.Count -ne $uniqueLists.Count) { throw 'expected version-2 policies with one distinct list each' }
    Check 'version-2 policy shape' $true "$($current.Policies.Count) policies"
    if ($previous -and $schema -eq 1) {
        CheckMigration $previous $current $alreadyLogged
    } else { Skip 'Q4 upgrade migration' 'no v1 baseline with installer; restore a VM snapshot with v1 data to test migration' }

    $own = Ip
    if (-not $own) { throw 'the direct IPv4 probe is unavailable in the VM' }
    $route = Get-NetRoute -DestinationPrefix '0.0.0.0/0' | Where-Object { $_.InterfaceAlias -notin $ours } | Sort-Object { $_.RouteMetric + $_.InterfaceMetric } | Select-Object -First 1
    if (-not $route -or $route.NextHop -eq '0.0.0.0') { throw 'no IPv4 LAN gateway found' }
    $phys = $route.InterfaceAlias; $gw = $route.NextHop
    $route6 = if (-not $IPv4Only) {
        Get-NetRoute -DestinationPrefix '::/0' -ErrorAction SilentlyContinue | Where-Object { $_.InterfaceAlias -notin $ours } | Sort-Object { $_.RouteMetric + $_.InterfaceMetric } | Select-Object -First 1
    }
    $indices = @($route.InterfaceIndex; if ($route6) { $route6.InterfaceIndex }) | Sort-Object -Unique
    $sources = @(Get-NetIPAddress -InterfaceIndex $indices | ForEach-Object { [Net.IPAddress]::Parse($_.IPAddress).ToString() -replace '%\d+$', '' })
    $profiles = @((Ok 'profile.list') | Where-Object { $_.protocol -eq 'amneziawg' })
    $awg = $profiles | Where-Object { -not $ProfileName -or $_.name -eq $ProfileName } | Select-Object -First 1
    if ($ProfileName -and -not $awg) { throw 'the selected AmneziaWG profile does not exist' }
    if (-not $awg) {
        $f = Get-ChildItem -LiteralPath $lab -File | Where-Object { $_.Extension -in '.vpn', '.conf' } | Select-Object -First 1
        if (-not $f) { throw 'no AmneziaWG profile and no .vpn/.conf in the lab folder' }
        $awg = (Ok 'profile.import' @{ content = [IO.File]::ReadAllText($f.FullName); sourceName = $f.Name }).profile
        $imported = $awg.id
        Check 'imported profile has no policy (FR-004)' (-not $awg.policyId) ''
    } else { Skip 'profile import' 'using an existing AmneziaWG profile' }
    $origPolicy = [string]$awg.policyId; $origKs = [bool]$awg.killSwitch
    $server = $awg.settings.peer.endpoint.host
    if (-not $server) { throw 'the AmneziaWG profile has no endpoint' }
    $address = $null
    $serverIPs = if ([Net.IPAddress]::TryParse($server, [ref]$address)) {
        $address.ToString()
    } else { [Net.Dns]::GetHostAddresses($server) | ForEach-Object { $_.ToString() } }
    if (-not $serverIPs) { throw 'could not resolve the AmneziaWG endpoint' }
    $dnsServers = @($awg.settings.dns | Where-Object { $_ })
    if (-not $dnsServers.Count) { $dnsServers = @('1.1.1.1') } # AmneziaWG's default resolver
    $changedProfile = $true
    $null = Ok 'profile.update' @{ id = $awg.id; policyId = ''; killSwitch = $true }

    # --- Q1 no policy, kill switch on
    Log '=== Q1 no policy, kill switch on'
    Connect $awg.id
    $ip = Ip
    Check 'Q1 public IPv4 changes when connected' ([bool]$ip -and $ip -ne $own) ''
    $gatewayAlias = RouteAlias $gw
    Check 'Q1 LAN gateway answers directly' ((Reach $gw) -and $gatewayAlias -eq $phys) ''
    $lanHost = Join-Path $lab 'lan-host.txt'
    if (Test-Path -LiteralPath $lanHost) {
        $lanTarget = (Get-Content -LiteralPath $lanHost -TotalCount 1).Trim()
        Check 'Q1 optional LAN device answers' (Reach $lanTarget) ''
    } else { Skip 'Q1 optional LAN device' 'add lan-host.txt with a host or host:port to test a specific device' }
    foreach ($dns in $dnsServers) {
        $answered = try { $null = Resolve-DnsName 'example.com' -Server $dns -Type A -DnsOnly -QuickTimeout -ErrorAction Stop; $true } catch { $false }
        $alias = RouteAlias $dns
        Check 'Q1 exit DNS answers through the tunnel (FR-007)' ($answered -and $alias -in $ours) "answered=$answered"
    }

    # --- Q2 whitelist naming a private range
    Log '=== Q2 whitelist naming a private range'
    $rangeFile = Join-Path $lab 'vpn-private-range.txt'
    $range = if (Test-Path -LiteralPath $rangeFile) { (Get-Content -LiteralPath $rangeFile -TotalCount 1).Trim() } elseif ($Audit) { '10.250.0.41/32' } else { '10.250.0.0/16' }
    $probe = $range.Split('/')[0]
    if ($Audit) {
        $blocked = @($serverIPs) + $dnsServers + $sources + @($gw)
        if ($range -notmatch '^(?:[0-9]{1,3}\.){3}[0-9]{1,3}/32$' -or $probe -in $blocked -or
            -not (@('10.0.0.0/8','172.16.0.0/12','192.168.0.0/16') | Where-Object { InPrefix $probe $_ })) {
            throw 'The audit probe needs a lab-only RFC1918 /32 outside the reserved addresses'
        }
    }
    Disconnect
    $wl = Ok 'policy.save' @{ name = '004 lab whitelist'; mode = 'whitelist' }; $made += $wl.id
    if ($Audit) { Test-Editor $wl }
    $null = Save-Rules $wl @(@{ kind = 'cidr'; value = $range; comment = '004 Q2' })
    SetPolicy $awg.id $wl.id
    Connect $awg.id
    $alias = RouteAlias $probe
    Check 'Q2 whitelisted range uses a VPN interface (FR-008)' ($alias -in $ours) ''
    $gatewayAlias = RouteAlias $gw
    Check 'Q2 LAN gateway still direct' ((Reach $gw) -and $gatewayAlias -eq $phys) ''

    # --- Q3 leak test
    Disconnect
    Log '=== Q3 direct capture baseline'
    if ($Audit) {
        pktmon filter remove | Out-Null
        if ($LASTEXITCODE) { throw 'cannot clear guest pktmon filters' }
    }
    Log "Q3 pktmon components: nics, physical addresses selected by interface index"
    # The VPN server and exit resolver already have explicit routes regardless of the policy.
    $reserved = @($serverIPs) + $dnsServers
    if ($Audit) {
        if ((RouteAlias $probe) -ne $phys) {
            Incomplete 'private test destination has no physical control route'
        } else {
            $probeResults = @{}
            Test-PrivateProbe 'before' $false
            $base = @(@{ kind = 'ip'; value = '192.0.2.9' })
            $withPrivate = $base + @(@{ kind = 'cidr'; value = $range })
            $null = Save-Rules $wl $base
            Connect $awg.id
            Test-PrivateProbe 'added' $true -apply $withPrivate
            Test-PrivateProbe 'removed' $false -apply $base
            $directControls = $probeResults.before.Private -gt 0 -and $probeResults.before.LAN -gt 0 -and
                              $probeResults.removed.Private -gt 0 -and $probeResults.removed.LAN -gt 0
            if ($probeResults.added.Private -eq 0) {
                Check-Overlap 'added' 0 $probeResults.added.LAN $directControls
            }
            Set-LiveRules $wl $withPrivate $true
            Test-PrivateProbe 'engine-loss' $true $true
            if ($probeResults['engine-loss'].Private -eq 0) {
                Check-Overlap 'engine-loss' 0 $probeResults['engine-loss'].LAN $directControls
            }
            Disconnect
        }
    }
    $candidates = @(@{ Family = 'IPv4'; Addresses = @('1.0.0.1', '1.1.1.1', '1.0.0.2', '1.1.1.2', '1.0.0.3', '1.1.1.3') })
    if ($IPv4Only) {
        Skip 'Q3 physical IPv6' 'IPv4-only run'
    } elseif ($route6 -and (Ip '2606:4700:4700::1111')) {
        $candidates += @{ Family = 'IPv6'; Addresses = @('2606:4700:4700::1001', '2606:4700:4700::1111', '2606:4700:4700::1002', '2606:4700:4700::1112') }
    } else { Incomplete 'Q3 IPv6 route or direct probe missing' }
    $probeGroups = @(Get-DirectControls $candidates $reserved $sources)
    if (-not $probeGroups.Count) { Incomplete 'Q3 could not establish a direct capture baseline' }
    if ($probeGroups.Count) {
        $probeTargets = @($probeGroups | ForEach-Object { $_.Listed; $_.Control })
        $probeRules = @($probeGroups | ForEach-Object { @{ kind = 'ip'; value = $_.Listed; comment = '004 Q3' } })
        $bl = Ok 'policy.save' @{ name = '004 lab blacklist'; mode = 'blacklist' }; $made += $bl.id
        $null = Save-Rules $bl $probeRules
        $null = Save-Rules $wl $probeRules
        foreach ($case in @(@{ name = 'no policy'; id = '' }, @{ name = 'blacklist'; id = $bl.id }, @{ name = 'whitelist'; id = $wl.id })) {
            Log "=== Q3 leak test: $($case.name)"
            SetPolicy $awg.id $case.id
            Connect $awg.id
            $tun = Get-NetAdapter -Name 'Splitway-Rules' -ErrorAction Stop
            Log "Q3 $($case.name) tunnel ifIndex=$($tun.ifIndex)"
            $dst = (Capture ($case.name -replace ' ', '-') $sources { Browse $probeTargets }).Destinations
            $sawEndpoint = @($serverIPs | Where-Object { $dst.ContainsKey($_) }).Count -gt 0
            if (-not $sawEndpoint) { Incomplete "Q3 $($case.name) missing VPN endpoint control" }
            else { Check "Q3 $($case.name) capture saw VPN endpoint traffic" $true '' }
            foreach ($group in $probeGroups) {
                $listed = $dst.ContainsKey($group.Listed)
                $control = $dst.ContainsKey($group.Control)
                $tunnelTarget = if ($case.name -eq 'blacklist') { $group.Control } else { $group.Listed }
                $answer = Ip $tunnelTarget
                $directAnswer = if ($case.name -eq 'blacklist') { $group.OwnControl } else { $group.OwnListed }
                if (-not $answer -or -not $directAnswer) { Incomplete "Q3 $($group.Family) lacks a positive tunnel response" }
                else { Check "Q3 $($case.name) $($group.Family) tunnel egress" ($answer -ne $directAnswer) 'compared with direct baseline' }
                $exposed = ($listed -and $case.name -ne 'blacklist') -or ($control -and $case.name -ne 'whitelist')
                if ($exposed) {
                    Check "Q3 $($case.name) $($group.Family) probe routing" $false "listed direct=$listed, unlisted direct=$control"
                } elseif (-not $sawEndpoint -or ($case.name -eq 'blacklist' -and -not $listed) -or ($case.name -eq 'whitelist' -and -not $control)) {
                    Incomplete "Q3 $($case.name) $($group.Family) missing physical control"
                } else {
                    Check "Q3 $($case.name) $($group.Family) probe routing" $true "listed direct=$listed, unlisted direct=$control"
                }
            }
            if ($case.name -ne 'whitelist') {
                $allowed = @($serverIPs) + @(if ($case.name -eq 'blacklist') { $probeRules | ForEach-Object { $_.value } })
                $leaks = @($dst.Keys | Where-Object { $d = $_; $d -notin $allowed -and -not ($local | Where-Object { InPrefix $d $_ }) })
                if ($leaks.Count -or $sawEndpoint) {
                    Check "Q3 $($case.name) only allowed direct destinations" ($leaks.Count -eq 0) "count=$($leaks.Count)"
                }
            }
            Disconnect
        }
    }
} catch {
    $script:fails++
    Log "ABORTED at line $($_.InvocationInfo.ScriptLineNumber) ($($_.Exception.GetType().Name))"
} finally {
    if ($script:pipe -and ($changedProfile -or $imported -or $made.Count)) {
        try { Disconnect } catch { Check 'cleanup disconnect' $false 'request failed' }
        if ($imported) {
            try { $null = Ok 'profile.delete' @{ id = $imported } } catch { Check 'cleanup temporary profile' $false 'request failed' }
        } elseif ($changedProfile) {
            try { $null = Ok 'profile.update' @{ id = $awg.id; policyId = $origPolicy; killSwitch = $origKs } } catch { Check 'cleanup restore profile' $false 'request failed' }
        }
        foreach ($id in $made) {
            try { $null = Ok 'policy.delete' @{ id = $id } } catch { Check 'cleanup temporary policy' $false 'request failed' }
        }
    }
    Close-Pipe
    try { Remove-Item -LiteralPath $work -Recurse -Force } catch { Check 'cleanup guest captures' $false '' }
    Log "004 done: INCOMPLETE=$script:incomplete PASS=$script:passed FAIL=$script:fails SKIP=$script:skipped. Results: $res"
}
if ($script:fails) { exit 1 }
if ($script:incomplete) { exit 2 }
exit 0
