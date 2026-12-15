#Requires -RunAsAdministrator
# Run only on a disposable Hyper-V guest with Splitway installed. The captures
# never leave the guest. The output contains counters and interface indexes.
param(
    [switch]$IPv4Only,
    [string]$LabRoot = (Split-Path (Split-Path $PSScriptRoot -Parent) -Parent),
    [string]$ResultsDirectory,
    [string]$ProfileName
)
$ErrorActionPreference = 'Stop'
if ((Get-CimInstance Win32_ComputerSystem).Model -ne 'Virtual Machine') { throw 'Requires a Hyper-V guest' }
$lab = (Resolve-Path -LiteralPath $LabRoot).ProviderPath
if (-not $ResultsDirectory) { $ResultsDirectory = Join-Path $lab 'results' }
$res = Join-Path $ResultsDirectory ("dns-{0:yyyyMMdd-HHmmss}.txt" -f (Get-Date))
$work = Join-Path $env:TEMP ('splitway-dns-' + [guid]::NewGuid().ToString('N'))
New-Item -ItemType Directory -Force $ResultsDirectory, $work | Out-Null
$script:fails = 0; $script:passed = 0; $script:incomplete = $false
$ours = @('Splitway-Rules','Splitway-AmneziaWG','Splitway-OpenVPN')
function Log([string]$m) { $line = "[{0:HH:mm:ss}] {1}" -f (Get-Date), $m; Write-Host $line; Add-Content -Path $res -Value $line -Encoding UTF8 }
function Check([string]$what, [bool]$ok, [string]$detail) {
    if ($ok) { $script:passed++ } else { $script:fails++ }
    Log ("{0} {1}: {2}" -f $(if ($ok) { 'PASS' } else { 'FAIL' }), $what, $detail)
}
function Ip([string]$target = '1.1.1.1') {
    $urlHost = if ($target.Contains(':')) { "[$target]" } else { $target }
    $out = & curl.exe -s --noproxy '*' --max-time 6 "https://$urlHost/cdn-cgi/trace"
    if ($LASTEXITCODE) { return '' }
    $hit = ($out | Select-String '^ip=').Line
    if ($hit) { return $hit.Substring(3).Trim() } else { return '' }
}

# --- pipe client: the same newline-delimited JSON protocol the GUI uses
$script:pipe = $null; $script:rid = 0
function Open-Pipe {
    $script:pipe = New-Object IO.Pipes.NamedPipeClientStream('.', 'Splitway', [IO.Pipes.PipeDirection]::InOut)
    $script:pipe.Connect(30000)
    $script:pipeOut = New-Object IO.StreamWriter($script:pipe); $script:pipeOut.AutoFlush = $true
    $script:pipeIn = New-Object IO.StreamReader($script:pipe)
    Ok 'hello' @{ clientVersion = 'lab-009-dns' }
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
    foreach ($attempt in 1,2) {
        $null = Ok 'session.connect' @{ profileId = $id }
        $s = WaitSession @('Connected', 'Disconnected', 'Failed') 45
        if ($s.state -eq 'Connected' -and $s.profileId -eq $id) { return $s }
        $code = if ($s.lastError.code -match '^[A-Z_]{1,64}$') { $s.lastError.code } else { 'UNKNOWN' }
        Log "session.connect attempt=$attempt did not reach Connected ($code)"
        # Only a resolver response timeout can be retried. Keep the capture open
        # and retain the first failure in the result even if the retry succeeds.
        if ($attempt -ne 1 -or $code -ne 'VERIFY_FAILED' -or
            $s.lastError.message -notlike 'probe: no answer from the VPN resolver *') {
            throw 'session.connect failed'
        }
        Incomplete 'VPN resolver did not answer on first attempt. Retrying once'
        Disconnect
        Start-Sleep -Seconds 2
        Clear-DnsClientCache
    }
}
function Disconnect {
    $null = Ok 'session.disconnect'
    if ((WaitSession @('Disconnected') 20).state -ne 'Disconnected') { throw 'session did not disconnect' }
}

function WireName([string]$name) {
    $b = New-Object System.Collections.Generic.List[byte]
    foreach ($label in $name.Split('.')) { $b.Add([byte]$label.Length); $b.AddRange([Text.Encoding]::ASCII.GetBytes($label)) }
    [Text.Encoding]::GetEncoding(28591).GetString($b.ToArray())
}

# Use the same keys to send, inspect and count only post-connect system lookups.
function Get-DnsBypassKeys {
    'Direct','Retry','Third','Fourth','Fifth','Sixth','Seventh','Eighth','Ninth','Tenth'
}
function New-DnsBypassNames([string]$tag) {
    $names = @{}
    foreach ($key in (Get-DnsBypassKeys)) { $names[$key] = "$($key.ToLowerInvariant())-$tag.example.org" }
    return $names
}
function Invoke-DnsBypassLookups([hashtable]$names) {
    foreach ($key in (Get-DnsBypassKeys)) {
        $null = Lookup $names[$key] $key
        Start-Sleep -Seconds 1
    }
}
function Check-DnsSession([string]$mode, $start) {
    $end = Ok 'session.status'
    # StartedAt changes even when the service reconnects to the same profile.
    if ($end.state -ne 'Connected' -or $end.profileId -ne $start.profileId -or
        !$start.startedAt -or $end.startedAt -ne $start.startedAt) {
        Check "$mode same session throughout DNS probes" $false 'session changed or not connected'
    } else { Log "$mode DNS session unchanged" }
}

# Only an outbound question can supply positive evidence. A plain wire-name
# match is still reported for protected names even if transport parsing fails.
function Test-DnsQuestion([byte[]]$bytes, [int]$header, [int]$end, [int]$etherType) {
    if ($etherType -eq 0x0800) {
        $transport = $header + 4 * ($bytes[$header] -band 15)
        $proto = $bytes[$header + 9]
    } else {
        $transport = $header + 40
        $proto = $bytes[$header + 6]
    }
    if ($transport + 8 -gt $end -or $bytes[$transport+2] -ne 0 -or $bytes[$transport+3] -ne 53) { return $false }
    if ($proto -eq 17) { $dns = $transport + 8 }
    elseif ($proto -eq 6 -and $transport + 20 -le $end) {
        $dns = $transport + 4 * ($bytes[$transport+12] -shr 4) + 2
    } else { return $false }
    return ($dns + 12 -lt $end -and ($bytes[$dns+2] -band 128) -eq 0 -and
            ($bytes[$dns+4] -ne 0 -or $bytes[$dns+5] -ne 0))
}
function Measure-Dns([string]$pcap, [hashtable]$sources, [hashtable]$labels) {
    $b = [IO.File]::ReadAllBytes($pcap); $out = @{}; $i = 0
    $frames = 0; $physical = 0; $queries = 0
    $rawBypass = 0; $exactBypass = 0; $rawProtected = 0
    $bypassKeys = @(Get-DnsBypassKeys | Where-Object { $labels.ContainsKey($_) })
    while ($i + 12 -le $b.Length) {
        $type = [BitConverter]::ToUInt32($b, $i); $len = [BitConverter]::ToUInt32($b, $i + 4)
        if ($len -lt 12 -or $i + $len -gt $b.Length) { throw 'invalid pcapng block length' }
        if ($type -eq 6 -and $len -ge 32) {
            $frames++
            $p = $i + 28; $cap = [BitConverter]::ToUInt32($b, $i + 20)
            if ($cap -ge 14 -and $cap -le ($len - 32)) {
                # Diagnostic only. Includes replies, tunnel traffic and unparsed frames.
                $frame = [Text.Encoding]::GetEncoding(28591).GetString($b, $p, $cap).ToLowerInvariant()
                foreach ($key in $bypassKeys) {
                    if ($frame.Contains($labels[$key])) {
                        $rawBypass++
                        if ($frame.Contains($labels[$key] + [char]0)) { $exactBypass++ }
                    }
                }
                foreach ($key in 'Protected','Random') {
                    if ($labels[$key] -and $frame.Contains($labels[$key])) { $rawProtected++ }
                }
                $etherType = ([int]$b[$p + 12] -shl 8) -bor $b[$p + 13]
                $header = $p + 14
                if ($cap -ge 18 -and $etherType -in 0x8100, 0x88A8) {
                    $etherType = ([int]$b[$p + 16] -shl 8) -bor $b[$p + 17]
                    $header += 4
                }
                $ipLength = $cap - ($header - $p)
                $s = ''
                if ($etherType -eq 0x0800 -and $ipLength -ge 20) {
                    $s = ($b[($header + 12)..($header + 15)]) -join '.'
                } elseif ($etherType -eq 0x86DD -and $ipLength -ge 40) {
                    $s = [Net.IPAddress]::new([byte[]]$b[($header + 8)..($header + 23)]).ToString()
                }
                if ($s) {
                    if ($sources.ContainsKey($s)) {
                        $physical++
                        $isQuestion = Test-DnsQuestion $b $header ($p + $cap) $etherType
                        if ($isQuestion) { $queries++ }
                        foreach ($label in $labels.Keys) {
                            # A suffix added by Windows must not hide a protected name.
                            if (($label -in 'Random','Protected' -and $frame.Contains($labels[$label])) -or
                                ($isQuestion -and $frame.Contains($labels[$label] + [char]0))) {
                                $key = "$($sources[$s]).$label"
                                $out[$key] = 1 + [int]$out[$key]
                            }
                        }
                    }
                }
            }
        }
        $i += $len
    }
    Log "DNS capture frames=$frames physical=$physical outgoingQuestions=$queries"
    Log "DNS all interfaces, both directions: bypass=$rawBypass exactBypass=$exactBypass protected=$rawProtected"
    $out
}

function Incomplete([string]$reason) {
    $script:incomplete = $true
    Log "INCOMPLETE $reason"
}
# Only the pre-connect controls use explicit UDP. Their purpose is to show
# that pktmon can observe an outgoing DNS question on each physical stack.
function New-DnsControl([string]$name) {
    $id = [guid]::NewGuid().ToByteArray()
    [byte[]]$header = @($id[0], $id[1], 1, 0, 0, 1, 0, 0, 0, 0, 0, 0)
    $qname = [Text.Encoding]::GetEncoding(28591).GetBytes((WireName $name))
    # Terminating root label, QTYPE=A and QCLASS=IN.
    return ,([byte[]]($header + $qname + @(0, 0, 1, 0, 1)))
}
function Send-DnsControl([string]$name, [string]$resolver) {
    $target = [Net.IPEndPoint]::new([Net.IPAddress]::Parse($resolver), 53)
    $client = [Net.Sockets.UdpClient]::new($target.AddressFamily)
    $sent = 0
    try {
        foreach ($attempt in 1..5) {
            $query = New-DnsControl $name
            try {
                if ($client.Send($query, $query.Length, $target) -eq $query.Length) { $sent++ }
            } catch [Net.Sockets.SocketException] {
                Log "Pre-connect DNS control $($target.AddressFamily) socket error $($_.Exception.SocketErrorCode)"
            }
            Start-Sleep -Milliseconds 500
        }
    } finally { $client.Dispose() }
    return $sent
}
function Lookup([string]$name, [string]$label) {
    # Query an absolute DNS name. Search suffixes would change the name under test.
    $argsDNS = @{ Name = ($name.TrimEnd('.') + '.'); Type = 'A'; DnsOnly = $true; NoHostsFile = $true; QuickTimeout = $true; ErrorAction = 'Stop' }
    $ok = $false
    try {
        $ok = [bool](@(Resolve-DnsName @argsDNS | Where-Object IPAddress).Count)
        $outcome = if ($ok) { 'ANSWER' } else { 'NO_RECORDS' }
    } catch {
        $outcome = switch -Wildcard ([string]$_.FullyQualifiedErrorId) {
            '*DNS_ERROR_RCODE_NAME_ERROR*' { 'NXDOMAIN'; break }
            '*TIMEOUT*' { 'TIMEOUT'; break }
            '*NO_RECORDS*' { 'NO_RECORDS'; break }
            '*SERVER_FAILURE*' { 'SERVFAIL'; break }
            default { 'OTHER_ERROR' }
        }
    }
    Log "System DNS $label $outcome"
    return $ok
}
function Log-ResolverState {
    try {
        $settings = Get-DnsClientServerAddress -InterfaceIndex $interfaces.V4 -AddressFamily IPv4 -ErrorAction Stop
        $local = @($settings.ServerAddresses | Where-Object { $_ })
        $vpn = @($selected.settings.dns | Where-Object { $_ })
        if (-not $vpn.Count) { $vpn = @('1.1.1.1') }
        $shared = $local.Count -gt 0 -and $local[0] -in $vpn
        Log "Physical IPv4 resolvers=$($local.Count) firstMatchesVpn=$shared"
    } catch {
        Log 'Physical IPv4 resolver settings unavailable'
    }
}
function Check-DnsCapture([string]$mode, [hashtable]$counts, [hashtable]$sent, [hashtable]$interfaces) {
    $seenDirect = 0
    $validated = @()
    foreach ($family in 'V4','V6') {
        if ($IPv4Only -and $family -eq 'V6') { continue }
        $control = [int]$counts["$family.$family"]
        $visible = 0
        foreach ($key in (Get-DnsBypassKeys)) { $visible += [int]$counts["$family.$key"] }
        $before = [int]$counts["$family.SystemBefore"]
        $publicCount = [int]$counts["$family.Public"]
        $seenDirect += $visible
        $leaked = [int]$counts["$family.Protected"] + [int]$counts["$family.Random"]
        Log "$mode physical IP$family ifIndex=$($interfaces[$family]) sent=$($sent[$family]) control=$control systemBefore=$before bypass=$visible public=$publicCount protected=$leaked"
        if ($leaked -gt 0) {
            Check "$mode IP$family no protected DNS from cold start" $false "observed=$leaked"
        } elseif (-not $interfaces[$family] -or -not $sent[$family] -or $control -eq 0) {
            Incomplete "$mode IP$family lacks a positive physical DNS control"
        } else {
            $validated += $family
        }
    }
    if (-not $seenDirect) { Incomplete "$mode no positive local lookup after connect"; return }
    foreach ($family in $validated) { Check "$mode IP$family no protected DNS from cold start" $true '' }
}
function Test-Split([string]$mode) {
    $policy = Ok 'policy.save' @{ name = "009 DNS $mode"; mode = $mode }
    $script:made += $policy.id
    $tag = [guid]::NewGuid().ToString('N').Substring(0, 12)
    $protected = 'www.example.com'
    $random = "private-$tag.example.net"
    $names = New-DnsBypassNames $tag
    $names += @{
        Protected = $protected; Random = $random; Public = 'www.example.org'
        V4 = "v4-$tag.example.org"; V6 = "v6-$tag.example.org"
        SystemBefore = "before-$tag.example.org"
    }
    $labels = @{}
    foreach ($key in $names.Keys) { $labels[$key] = WireName $names[$key] }
    $entries = @(@{ kind = 'domainWildcard'; value = '*.example.org' })
    if ($mode -eq 'whitelist') {
        $entries = @(@{ kind = 'domain'; value = $protected }, @{ kind = 'domain'; value = $random })
    }
    $snapshot = Ok 'rules.list.get' @{ id = $policy.listId }
    $null = Ok 'rules.list.save' @{ id = $policy.listId; version = [string]$snapshot.version; rules = $entries }
    $null = Ok 'profile.update' @{ id = $selected.id; policyId = $policy.id; killSwitch = $true }

    $etl = Join-Path $work "$mode.etl"; $pcap = Join-Path $work "$mode.pcapng"
    Clear-DnsClientCache
    pktmon filter remove | Out-Null
    if ($LASTEXITCODE) { throw 'cannot clear guest pktmon filters' }
    pktmon filter add SplitwayDNS -p 53 | Out-Null
    if ($LASTEXITCODE) { throw 'cannot filter guest DNS' }
    $capturing = $false
    try {
        pktmon start --capture --comp nics --pkt-size 0 --file-size 32 -f $etl | Out-Null
        if ($LASTEXITCODE) { throw 'pktmon start failed' }
        $capturing = $true
        # Wait for the capture to start. A successful send alone cannot pass the test.
        Start-Sleep -Milliseconds 1500
        $sent = @{ V4 = 0; V6 = 0 }
        $sent.V4 = Send-DnsControl $names.V4 '1.1.1.1'
        if ($route6) { $sent.V6 = Send-DnsControl $names.V6 '2606:4700:4700::1111' }
        # Exercise the same Windows resolver before Connect with a distinct name.
        # This observation can never substitute for a post-connect bypass query.
        $null = Lookup $names.SystemBefore 'SystemBefore'
        Clear-DnsClientCache
        $connectFailed = $false
        try { $start = Connect $selected.id } catch { $connectFailed = $true }
        if (-not $connectFailed) {
            $tun = Get-NetAdapter -Name 'Splitway-Rules' -ErrorAction Stop
            Log "$mode tunnel ifIndex=$($tun.ifIndex)"
            $answered = Lookup $protected 'Protected'
            $null = Lookup $random 'Random'
            Invoke-DnsBypassLookups $names
            # A common public name is diagnostic only. Unique names establish bypass.
            $null = Lookup $names.Public 'Public'
            Start-Sleep -Seconds 2
        }
    } finally {
        if ($capturing) { pktmon stop | Out-Null; $stopped = $LASTEXITCODE }
        pktmon filter remove | Out-Null
        if ($capturing -and $stopped) { throw 'pktmon stop failed' }
    }
    pktmon etl2pcap $etl -o $pcap | Out-Null
    if ($LASTEXITCODE -or -not (Test-Path -LiteralPath $pcap)) { throw 'pcapng conversion failed' }
    $counts = Measure-Dns $pcap $sources $labels
    if ($connectFailed) {
        # Capture evidence survives a failed connection, but cannot certify it.
        foreach ($family in 'V4','V6') {
            if ($IPv4Only -and $family -eq 'V6') { continue }
            $control = [int]$counts["$family.$family"]
            $leaked = [int]$counts["$family.Protected"] + [int]$counts["$family.Random"]
            Log "$mode IP$family before connection failure: sent=$($sent[$family]) control=$control protected=$leaked"
        }
        throw 'session.connect failed'
    }
    Check-DnsCapture $mode $counts $sent $interfaces
    Check-DnsSession $mode $start
    Check "$mode protected lookup answered" $answered ''
    if ($own6) {
        $via6 = Ip '2606:4700:4700::1111'
        if (-not $via6) { Incomplete "$mode no IPv6 egress result" }
        elseif ($mode -eq 'blacklist') { Check 'blacklist IPv6 egress tunneled' ($via6 -ne $own6) '' }
    } elseif (-not $IPv4Only) { Incomplete 'missing direct IPv6 egress' }
    Disconnect
}

$script:made = @()
$imported = $false; $changed = $false
try {
    $route4 = Get-NetRoute -DestinationPrefix '0.0.0.0/0' | Where-Object { $_.InterfaceAlias -notin $ours } | Sort-Object { $_.RouteMetric + $_.InterfaceMetric } | Select-Object -First 1
    $route6 = if (-not $IPv4Only) {
        Get-NetRoute -DestinationPrefix '::/0' -ErrorAction SilentlyContinue | Where-Object { $_.InterfaceAlias -notin $ours } | Sort-Object { $_.RouteMetric + $_.InterfaceMetric } | Select-Object -First 1
    }
    if (-not $route4) { throw 'no physical IPv4 route' }
    if ($IPv4Only) { Log 'SKIP physical IPv6 (IPv4-only run)' }
    elseif (-not $route6) { Incomplete 'no physical IPv6 route' }
    $interfaces = @{ V4 = $route4.InterfaceIndex; V6 = $route6.InterfaceIndex }
    $sources = @{}
    foreach ($family in 'V4','V6') {
        if (-not $interfaces[$family]) { continue }
        foreach ($addr in (Get-NetIPAddress -InterfaceIndex $interfaces[$family] -AddressFamily ("IP" + $family.ToLowerInvariant()))) {
            $ip = [Net.IPAddress]::Parse($addr.IPAddress).ToString() -replace '%\d+$', ''
            $sources[$ip] = $family
        }
    }
    Start-Service -Name 'splitway-svc'
    $version = (Open-Pipe).serviceVersion
    Log "DNS cold-start check, service $version"
    if ((Ok 'session.status').state -notin 'Disconnected','Failed') { throw 'expected a disconnected guest' }
    $own6 = if ($route6) { Ip '2606:4700:4700::1111' } else { '' }
    $selected = Ok 'profile.list' | Where-Object { $_.protocol -eq 'amneziawg' -and (-not $ProfileName -or $_.name -eq $ProfileName) } | Select-Object -First 1
    if (-not $selected -and -not $ProfileName) {
        $f = Get-ChildItem -LiteralPath $lab -File | Where-Object { $_.Extension -in '.vpn', '.conf' } | Select-Object -First 1
        if ($f) {
            $selected = (Ok 'profile.import' @{ content = [IO.File]::ReadAllText($f.FullName); sourceName = $f.Name }).profile
            $imported = $true
        }
    }
    if (-not $selected -or $selected.protocol -ne 'amneziawg') { throw 'missing AWG profile' }
    Log-ResolverState
    $changed = $true
    Test-Split 'whitelist'
    Test-Split 'blacklist'
} catch {
    $script:fails++
    Log "ABORTED at line $($_.InvocationInfo.ScriptLineNumber) ($($_.Exception.GetType().Name))"
} finally {
    if ($script:pipe -and $changed) {
        try { Disconnect } catch { Check 'cleanup disconnect' $false '' }
        try {
            if ($imported) { $null = Ok 'profile.delete' @{ id = $selected.id } }
            else { $null = Ok 'profile.update' @{ id = $selected.id; policyId = [string]$selected.policyId; killSwitch = [bool]$selected.killSwitch } }
        } catch { Check 'cleanup profile' $false '' }
        foreach ($id in $script:made) {
            try { $null = Ok 'policy.delete' @{ id = $id } } catch { Check 'cleanup policy' $false '' }
        }
    }
    Close-Pipe
    try { Remove-Item -LiteralPath $work -Recurse -Force } catch { Check 'cleanup guest captures' $false '' }
    Log "DNS done: PASS=$script:passed FAIL=$script:fails INCOMPLETE=$script:incomplete"
}
if ($script:fails) { exit 1 }
if ($script:incomplete) { exit 2 }
exit 0
