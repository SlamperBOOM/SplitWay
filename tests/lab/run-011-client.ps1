# Windows PowerShell 5.1, elevated in a disposable Windows 11 guest.
[CmdletBinding(DefaultParameterSetName='Install')]
param(
    [switch]$VM,
    [switch]$Sharing015,
    [Parameter(ParameterSetName='Retest')][switch]$Update016,
    [Parameter(ParameterSetName='Retest')][switch]$Failover027,
    [Parameter(ParameterSetName='Retest')][ValidatePattern('\A(?:[0-9]{8}T[0-9]{9}Z-[0-9a-f]{8,32}|[0-9a-f]{32})\z')][Alias('ParentRunId')][string]$Run016Id,
    [Parameter(ParameterSetName='Retest')][switch]$StartIfStopped,
    [Parameter(Mandatory)][string]$LabRoot,
    [Parameter(Mandatory,ParameterSetName='Install')][string]$InstallerPath,
    [Parameter(Mandatory,ParameterSetName='Retest')][switch]$UseInstalled,
    [Parameter(ParameterSetName='Retest')][switch]$ProxyOnFetchFailure,
    [Parameter(ParameterSetName='Retest')][switch]$RoutesOnly,
    [Parameter(ParameterSetName='Retest')][switch]$TraceTun,
    [Parameter(ParameterSetName='Retest')][ValidateSet('vless','vmess','trojan','shadowsocks','hysteria2')][string]$RouteProtocol,
    [Parameter(ParameterSetName='Retest')][ValidatePattern('^\d{8}T\d{9}Z-[0-9a-f]{8}$')][string]$AfterSubscriptionRun,
    [ValidateSet('Auto','Subscription','Proxy')][string]$InputKind='Auto'
)
$ErrorActionPreference = 'Stop'
if ($StartIfStopped -and (!$Sharing015 -or !$UseInstalled)) { throw 'Use -StartIfStopped only on 015 retests' }
$kitFolder = '011-client-1.0.12'
$kitVersion = '1.0.12'
if ($Sharing015) {
    if ($InputKind -ne 'Subscription' -or $ProxyOnFetchFailure -or $AfterSubscriptionRun) { throw '015 requires a test subscription' }
    $kitFolder = '015-r3'
    $kitVersion = '1.2.16'
    $RoutesOnly = $true
    $TraceTun = $true
}
$nestedRoutes = $Update016 -or $Failover027
if ($Update016 -and $Failover027) { throw 'Choose one parent suite' }
if ($nestedRoutes) {
    if ($Sharing015 -or !$UseInstalled -or !$RoutesOnly -or !$TraceTun -or !$Run016Id) {
        throw 'Nested routes require -UseInstalled -RoutesOnly -TraceTun and a parent run ID'
    }
    if ($Failover027) {
        $kitFolder = '027-028'
        $kitVersion = '1.4.270'
    } else {
        $kitFolder = '016'
        $kitVersion = '1.3.161'
    }
} elseif ($Run016Id) { throw 'Parent ID requires a nested route test' }
if (!$VM -or $LabRoot -match '["\r\n]' -or $LabRoot -notmatch '^\\\\tsclient\\[A-Za-z]\\' -or
    [IO.Path]::GetFullPath("$LabRoot\run\$kitFolder") -ne $PSScriptRoot) { throw 'Use -VM and staged UNC paths' }

if ($TraceTun -and !$RoutesOnly) { throw 'Use -TraceTun with -RoutesOnly' }
if ($RoutesOnly -and ($ProxyOnFetchFailure -or $AfterSubscriptionRun)) { throw 'Use -RoutesOnly independently' }
if ($RouteProtocol -and (!$RoutesOnly -or $InputKind -ne 'Subscription')) {
    throw 'Use -RouteProtocol with -RoutesOnly -InputKind Subscription'
}

$id = [datetime]::UtcNow.ToString('yyyyMMddTHHmmssfffZ') + '-' + [guid]::NewGuid().ToString('N').Substring(0,8)
$out = [IO.Path]::Combine($PSScriptRoot,'runs',$id)
if ($nestedRoutes) {
    # Never reuse the parent ID for local temporary storage or capture ownership.
    $out = [IO.Path]::Combine($PSScriptRoot,'runs',$Run016Id,'routes')
    if (![IO.Directory]::Exists([IO.Path]::GetDirectoryName($out)) -or [IO.Directory]::Exists($out)) {
        throw 'Expected a fresh routes folder in an existing parent run'
    }
}
[void][IO.Directory]::CreateDirectory($out)
$protocols = @('vless','vmess','trojan','shadowsocks','hysteria2')
$report = [ordered]@{
    run=$id; mode='VM'; suite='011-client'; revision=10; installRequested=[bool]$InstallerPath; scope='Installed service IPC and IPv4 HTTPS'
    excluded=@('IPv6','UDP','Source access and forced sampling gap','GUI and AWG/OpenVPN graphs')
    skippedProtocols=$protocols; build=@{}; checks=@(); result='incomplete'
}
$report.policyMode = 'blacklist'
if ($RoutesOnly) {
    $report.scope = 'IPv4 HTTPS routes only'
    $report.traceTun = [bool]$TraceTun
    $report.policyMode = 'whitelist'
    if ($RouteProtocol) { $report.routeProtocol = $RouteProtocol.ToLowerInvariant() }
    $report.excluded += @('Live policy edit','Reconnect','Switch profile')
}
if ($nestedRoutes) {
    $report.run = $Run016Id
    $report.suite = if ($Failover027) { '027-routes' } else { '016-routes' }
    $report.revision = 1
}
$logMark = $null
if ($Sharing015) {
    $report.suite = '015-sharing'
    $report.revision = 3
    $startedForTest = $false
    $report.scope = 'Installed client, access controls, new service log bytes and IPv4 HTTPS routes'
    $report.excluded += @('Interactive UAC and clipboard','QR display and phone scan','Other logs and unobserved values')
    $report.probeExit = @{}
}
if ($AfterSubscriptionRun) { $report.afterSubscriptionRun = $AfterSubscriptionRun }
$stage = 'guest'
$state = 'unknown'
$owned = $subId = $importId = $policyId = ''
$pipe = $traffic = $applied = $null
$cleanup = $false
$work = $activeEtl = ''

function Get-Verdict([int[]]$Codes) {
    if ($Codes -contains 1) { return 1 }
    if (!$Codes.Count -or $Codes -contains 2) { return 2 }
    return 0
}
function Record-Step([string]$Name,[int]$Code,$Evidence=@{}) {
    $entry = [ordered]@{name=$Name;exitCode=$Code;evidence=$Evidence}
    $report.checks += $entry
    [IO.File]::WriteAllText("$out\$Name.log",($entry | ConvertTo-Json -Compress -Depth 4))
    Write-Host "$Name $Code"
}
function Assert-Owned([string]$Key,$Original) {
    if (!$Key -or $Key -in $Original) { throw 'NOT_OWNED' }
}
function Test-Sample($S) {
    return ($S.trafficState -eq 'available' -and $S.trafficEpoch -and
        $S.sampledAt -match '^\d{4}-\d\d-\d\dT\d\d:\d\d:\d\d(\.\d{1,9})?Z$' -and
        $S.bytesUp -match '^\d+$' -and $S.bytesDown -match '^\d+$')
}
function Compare-Samples($Before,$After) {
    $elapsed = [datetimeoffset]$After.sampledAt - [datetimeoffset]$Before.sampledAt
    if ($Before.trafficEpoch -cne $After.trafficEpoch -or $elapsed.Ticks -lt 0 -or
        $After.bytesUp -lt $Before.bytesUp -or $After.bytesDown -lt $Before.bytesDown) { throw 'DISCONTINUITY' }
    return $elapsed.Ticks -gt 0
}
function Test-Transfer($Before,$After,[int]$Received) {
    if ($Received -le 0) { return 2 }
    if ($After.bytesUp -le $Before.bytesUp -or $After.bytesDown - $Before.bytesDown -lt $Received) { return 1 }
    return 0
}
function Read-Event($Message) {
    if ($Message.event -eq 'session.traffic') { $script:traffic = $Message.data }
    if ($Message.event -eq 'policy.applied' -and $Message.data.profileId -eq $owned) {
        $script:applied = $Message.data
    }
}
function Test-FreshEvent($Before,$S) {
    return ((Test-Sample $traffic) -and $traffic.trafficEpoch -ceq $S.trafficEpoch -and
        $traffic.sampledAt -eq $S.sampledAt -and $traffic.bytesUp -eq $S.bytesUp -and
        $traffic.bytesDown -eq $S.bytesDown -and (!$Before -or (Compare-Samples $Before $S)))
}

# Keep the event stream on the same connection. Never log request bodies, service
# messages, trace output or exception text. The deadline covers intervening events.
function Open-Channel {
    $script:pipe = [IO.Pipes.NamedPipeClientStream]::new('.', 'Splitway',[IO.Pipes.PipeDirection]::InOut,
        [IO.Pipes.PipeOptions]::Asynchronous,[Security.Principal.TokenImpersonationLevel]::Identification)
    $pipe.Connect(15000)
    $server = 0
    if (![Splitway011Pipe]::GetNamedPipeServerProcessId($pipe.SafePipeHandle,[ref]$server) -or
        $server -ne $servicePid) { $pipe.Dispose(); $script:pipe=$null; throw 'PIPE_OWNER' }
    $utf8 = [Text.UTF8Encoding]::new($false)
    $script:writer = [IO.StreamWriter]::new($pipe,$utf8,1024,$true)
    $writer.AutoFlush = $true
    $script:reader = [IO.StreamReader]::new($pipe,$utf8,$false,1024,$true)
    $clientVersion = if ($Sharing015) { '1.2.16-lab.015' } else { '1.0.12-lab.011' }
    if ($Update016) { $clientVersion = "$kitVersion-lab.016" }
    if ($Failover027) { $clientVersion = "$kitVersion-lab.027" }
    $hello = Invoke-Rpc 'hello' @{clientVersion=$clientVersion}
    if ($hello.protocol -ne 1 -or $hello.serviceVersion -notmatch '^[a-zA-Z0-9._+-]{1,60}$') { throw 'HELLO' }
    if ($expectedVersion -and $hello.serviceVersion -ne $expectedVersion) { throw 'VERSION' }
    $report.build.version = $hello.serviceVersion
}
# Match 008's diagnostic labels without logging a subscription URL, host or error text.
function Get-FetchDiagnostic([string]$Message) {
    # Match the errors in internal/subscription/{fetch,parse,sync}.go.
    switch -Regex ($Message) {
        '^the server answered HTTP 401$' { return 'HTTP_401' }
        '^the server answered HTTP 403$' { return 'HTTP_403' }
        '^the server answered HTTP 404$' { return 'HTTP_404' }
        '^the server answered HTTP 429$' { return 'HTTP_429' }
        '^the server answered HTTP 5[0-9]{2}$' { return 'HTTP_5XX' }
        '^the server answered HTTP [0-9]{3}$' { return 'HTTP_OTHER' }
        '^no answer within [0-9]+s$' { return 'TIMEOUT' }
        '^the subscription URL is invalid$' { return 'INVALID_URL' }
        '^the subscription cannot be fetched: only https:// subscription URLs are supported$' { return 'HTTPS_REDIRECT' }
        '^the subscription cannot be fetched: (dial tcp[46]?: )?lookup ' { return 'DNS' }
        '^the subscription cannot be fetched: (tls:|x509:|net/http: TLS )' { return 'TLS' }
        '^the subscription cannot be fetched: ' { return 'NETWORK' }
        '^the subscription cannot be read$' { return 'READ' }
        '^the subscription exceeds 1 MiB$' { return 'TOO_LARGE' }
        '^the subscription is not text$' { return 'NON_TEXT' }
        '^the subscription holds no share links ' { return 'NO_SHARE_LINKS' }
        '^the subscription contains no usable profiles ' { return 'NO_USABLE_PROFILES' }
        '^the provider requested weaker TLS verification' { return 'TLS_REVIEW_REQUIRED' }
        default { return 'UNKNOWN' }
    }
}

# Only a failed subscription import followed by a verified restore permits a
# separate proxy test. Never repeat an installation or hide the original error.
function Test-ProxyFollowUp($Run) {
    if ($Run.installRequested -or $Run.inputKind -ne 'Subscription' -or
        $Run.exitCode -ne 1 -or $Run.rpcCode -cne 'SUBSCRIPTION_FETCH_FAILED') { return $false }
    $failed = @($Run.checks | Where-Object { $_.exitCode -ne 0 })
    $restored = @($Run.checks | Where-Object { $_.name -eq 'cleanup' -and $_.exitCode -eq 0 })
    return ($failed.Count -eq 1 -and $failed[0].name -eq 'input' -and
        $failed[0].evidence.operation -eq 'subscription.add' -and $restored.Count -eq 1)
}

function Invoke-Rpc([string]$Method,$Params=@{}) {
    $script:operation = $Method
    $request = @{v=1; id=[guid]::NewGuid().ToString('N'); method=$Method; params=$Params}
    $timer = [Diagnostics.Stopwatch]::StartNew()
    $limit = if ($Method -in 'subscription.add','session.disconnect') { 35000 } else { 12000 }
    try {
        $send = $writer.WriteLineAsync(($request | ConvertTo-Json -Depth 8 -Compress))
        if (!$send.Wait(5000)) { throw 'WRITE_TIMEOUT' }
        do {
            $ms = [int]($limit - $timer.ElapsedMilliseconds)
            if ($ms -le 0) { throw 'RPC_TIMEOUT' }
            $line = $reader.ReadLineAsync()
            if (!$line.Wait($ms) -or !$line.Result) { throw 'READ_TIMEOUT' }
            $msg = $line.Result | ConvertFrom-Json
            if ($msg.event) { Read-Event $msg }
        } until ($msg.id -eq $request.id)
    } catch { $pipe.Dispose(); $script:pipe=$null; throw 'CHANNEL' }
    if ($msg.error -or $msg.v -ne 1) {
        if ($msg.error.code -cmatch '^[A-Z_]{2,40}$') { $report.rpcCode=$msg.error.code }
        if ($Method -eq 'subscription.add' -and $msg.error.code -ceq 'SUBSCRIPTION_FETCH_FAILED') {
            $report.fetchDiagnostic = Get-FetchDiagnostic $msg.error.message
        }
        throw 'RPC_REJECTED'
    }
    $script:operation = ''
    return $msg.result
}
function Get-Session {
    $s = Invoke-Rpc 'session.status'
    if ($s.state -cnotin 'Connected','Connecting','Disconnected','Failed','Reconnecting') { throw 'STATE' }
    $script:state = $s.state
    if ($state -ne 'Disconnected' -and (!$owned -or $owned -ne $s.profileId)) { throw 'FOREIGN_SESSION' }
    return $s
}
function Disconnect-Test {
    if (!$owned) { return }
    if ((Get-Session).state -ne 'Disconnected') { $null = Invoke-Rpc 'session.disconnect' }
    $s = Get-Session
    if ($s.state -ne 'Disconnected' -or $s.trafficEpoch -or $s.trafficState -eq 'available') { throw 'DISCONNECT' }
    $script:owned = ''
}
function Wait-Sample($Before,[switch]$Policy) {
    $timer = [Diagnostics.Stopwatch]::StartNew()
    do {
        $s = Get-Session
        if ($state -ne 'Connected') { throw 'DROPPED' }
        if ((Test-Sample $s) -and (Test-FreshEvent $Before $s) -and (!$Policy -or $applied)) { return $s }
        Start-Sleep -Milliseconds 150
    } while ($timer.ElapsedMilliseconds -lt 12000)
    throw 'SAMPLE_TIMEOUT'
}
# session.status may include remote endpoints in lastError.message. Only export a label.
function Get-VerifyDiagnostic([string]$Message) {
    switch -Regex ($Message) {
        '^probe: route to the VPN resolver does not go through the TUN' { return 'DNS_ROUTE' }
        '^probe: route to the VPN server .* goes through the TUN' { return 'SERVER_LOOP' }
        '^probe: protected destination outside the TUN$' { return 'PROTECTED_ROUTE' }
        '^(probe: exit has no DNS server|missing proxy DNS)$' { return 'DNS_MISSING' }
        '^invalid proxy DNS response$' { return 'DNS_RESPONSE' }
        '^data plane exited during verification$' { return 'ENGINE_EXIT' }
        '^connection ended during verification$' { return 'VERIFY_ENDED' }
        '(i/o timeout|context deadline exceeded)$' { return 'TIMEOUT' }
        '^dial tcp[46]? ' { return 'TCP_DIAL' }
        '^write tcp[46]? ' { return 'TCP_WRITE' }
        '^read tcp[46]? ' { return 'TCP_READ' }
        default { return 'UNKNOWN' }
    }
}
# Only choose among the profiles just imported by this run. An explicit
# protocol never silently falls back to another one.
function Select-TestProfile($Candidates,[string]$Protocol) {
    if (!$Candidates.Count) { throw 'NO_PROXY_PROFILES' }
    foreach ($candidate in $Candidates) {
        if (!$Protocol -or $candidate.protocol -eq $Protocol) { return $candidate }
    }
    throw 'ROUTE_PROTOCOL_MISSING'
}
function Connect-Test($Profile) {
    if ((Get-Session).state -ne 'Disconnected') { throw 'BUSY' }
    $script:owned = $Profile.id
    $script:traffic = $null
    $null = Invoke-Rpc 'session.connect' @{profileId=$owned}
    $timer = [Diagnostics.Stopwatch]::StartNew()
    do {
        $s = Get-Session
        if ($state -eq 'Connected') { return Wait-Sample $null }
        if ($state -in 'Failed','Disconnected') {
            if ($s.lastError.code -cmatch '^[A-Z_]{2,40}$') { $report.connectCode=$s.lastError.code }
            if ($report.connectCode -ceq 'VERIFY_FAILED') {
                $report.verifyDiagnostic = Get-VerifyDiagnostic $s.lastError.message
            }
            if ($Profile.protocol -cin $protocols) { $report.connectProtocol = $Profile.protocol }
            throw 'CONNECT'
        }
        Start-Sleep -Milliseconds 250
    } while ($timer.ElapsedMilliseconds -lt 55000)
    throw 'CONNECT_TIMEOUT'
}

# Match outbound TCP connection attempts or segments carrying data. A capture
# can miss the SYN. Do not treat a bare ACK, reset or Ethernet padding as data.
function Measure-Routes([byte[]]$Bytes,[string[]]$Physical,[string[]]$Tun,[string]$TunnelIP,[string]$BypassIP,
                        [hashtable]$ProbePorts,[switch]$Connected) {
    $counts = @{physicalTunnel=0;physicalBypass=0;tunTunnel=0;tunBypass=0}
    $counts.tunSourceIPv4 = 0
    $counts.data443 = $counts.targetData = $counts.otherSocket = 0
    $counts.frames = $counts.unknownLink = $counts.ipv4 = $counts.syn443 = $counts.targetSyn = 0
    $links = @{}
    for ($i=0; $i -lt $Bytes.Length; $i+=$len) {
        if ($i+12 -gt $Bytes.Length) { throw 'TRUNCATED' }
        $type = [BitConverter]::ToUInt32($Bytes,$i)
        $len = [BitConverter]::ToUInt32($Bytes,$i+4)
        if ($len -lt 12 -or $len -gt $Bytes.Length-$i -or [BitConverter]::ToUInt32($Bytes,$i+$len-4) -ne $len) { throw 'BLOCK' }
        if ($type -eq 0x0A0D0D0A) { $links = @{} }
        if ($type -eq 1 -and $len -ge 20) { $links[$links.Count] = [BitConverter]::ToUInt16($Bytes,$i+8) }
        if ($type -ne 6 -or $len -lt 32) { continue }
        $counts.frames++
        $link = $links[[int][BitConverter]::ToUInt32($Bytes,$i+8)]
        if ($link -notin 1,101,228) { $counts.unknownLink++; continue }
        $cap = [BitConverter]::ToUInt32($Bytes,$i+20)
        if ($cap -lt 20 -or $cap -gt $len-32) { continue }
        $p = $i+28
        $end = $p+$cap
        if ($link -eq 1) {
            $ether = ([int]$Bytes[$p+12] -shl 8) + $Bytes[$p+13]
            $p += 14
            if ($ether -in 0x8100,0x88A8) {
                $ether = ([int]$Bytes[$p+2] -shl 8) + $Bytes[$p+3]
                $p += 4
            }
            if ($ether -ne 0x0800) { continue }
        }
        if ($p+20 -gt $end -or ($Bytes[$p] -shr 4) -ne 4) { continue }
        $counts.ipv4++
        if ($Connected -and $Tun.Count -and ($Bytes[($p+12)..($p+15)] -join '.') -in $Tun) { $counts.tunSourceIPv4++ }
        if ($p+40 -gt $end -or $Bytes[$p+9] -ne 6) { continue }
        $tcp = $p + 4*($Bytes[$p] -band 15)
        if ($tcp -lt $p+20 -or $tcp+20 -gt $end -or $Bytes[$tcp+2] -ne 1 -or $Bytes[$tcp+3] -ne 187) { continue }
        if (($Bytes[$p+6] -band 0x3f) -or $Bytes[$p+7]) { continue } # IPv4 fragments
        $total = 256 * [int]$Bytes[$p+2] + $Bytes[$p+3]
        $hlen = 4 * ($Bytes[$tcp+12] -shr 4)
        if ($hlen -lt 20 -or $tcp+$hlen -gt $end -or $tcp+$hlen -gt $p+$total) { continue }
        $flags = $Bytes[$tcp+13]
        $syn = ($flags -band 0x17) -eq 2
        if ($syn) { $counts.syn443++ }
        elseif (($flags -band 0x17) -eq 0x10 -and $tcp+$hlen -lt $p+$total -and $tcp+$hlen -lt $end) {
            $counts.data443++
        } else { continue }
        $src = $Bytes[($p+12)..($p+15)] -join '.'
        $dst = $Bytes[($p+16)..($p+19)] -join '.'
        if ($dst -ne $TunnelIP -and $dst -ne $BypassIP) { continue }
        if ($syn) { $counts.targetSyn++ } else { $counts.targetData++ }
        # The guest's curl socket is visible before connection and at TUN ingress.
        # The core opens its own outbound socket. Check all physical traffic to
        # the protected destination while connected, even on a different port.
        if (!$Connected -or $src -notin $Physical) {
            $port = 256 * [int]$Bytes[$tcp] + $Bytes[$tcp+1]
            if (!$ProbePorts -or $port -notin $ProbePorts[$dst]) { $counts.otherSocket++; continue }
        }
        if ($src -in $Physical) {
            if ($dst -eq $TunnelIP) { $counts.physicalTunnel++ }
            if ($dst -eq $BypassIP) { $counts.physicalBypass++ }
        } elseif ($src -in $Tun) {
            if ($dst -eq $TunnelIP) { $counts.tunTunnel++ }
            if ($dst -eq $BypassIP) { $counts.tunBypass++ }
        }
    }
    return $counts
}
function Get-ObservationStatus($Counts) {
    if (!$Counts.frames) { return 'empty' }
    if ($Counts.frames -eq $Counts.unknownLink) { return 'unsupported-link' }
    if (!$Counts.ipv4) { return 'no-ipv4' }
    if (!$Counts.syn443 -and !$Counts.data443) { return 'no-https-request' }
    if (!$Counts.targetSyn -and !$Counts.targetData) { return 'no-target' }
    if ($Counts.otherSocket -eq ($Counts.targetSyn + $Counts.targetData)) { return 'no-socket-match' }
    if (!$Counts.physicalTunnel -and !$Counts.physicalBypass -and !$Counts.tunTunnel -and !$Counts.tunBypass) {
        return 'no-source-match'
    }
    return 'measured'
}
function Test-MissingControl($Capture) {
    return ($null -ne $Capture.counts -and (!$Capture.counts.physicalTunnel -or !$Capture.counts.physicalBypass))
}
function Get-RouteVerdict($Baseline,$Active,$SocketEvidence=$null) {
    if ($Active.physicalTunnel -gt 0) { return 1 }
    # Source addresses can disqualify an apparent match. They cannot replace packets.
    if ($null -ne $SocketEvidence -and (!$SocketEvidence.tunnelOnTun -or !$SocketEvidence.bypassOnTun)) { return 2 }
    if (!$Baseline.physicalTunnel -or !$Baseline.physicalBypass -or !$Active.physicalBypass -or
        !$Active.tunTunnel -or !$Active.tunBypass) { return 2 }
    return 0
}

# No filter, counter or adapter changes. Keep ETL and pcapng on the guest.
function Invoke-Monitor([string]$Tool,[string]$Options) {
    $exe = [IO.Path]::Combine([Environment]::SystemDirectory,$Tool)
    $info = [Diagnostics.ProcessStartInfo]::new($exe,$Options)
    $info.UseShellExecute = $false
    $info.CreateNoWindow = $true
    $info.RedirectStandardOutput = $info.RedirectStandardError = $true
    $proc = [Diagnostics.Process]::Start($info)
    try {
        $stdout = $proc.StandardOutput.ReadToEndAsync()
        $stderr = $proc.StandardError.ReadToEndAsync()
        if (!$proc.WaitForExit(20000)) { $proc.Kill(); throw 'MONITOR_TIMEOUT' }
        if (!$stdout.Wait(2000) -or !$stderr.Wait(2000)) { throw 'MONITOR_IO' }
        return @{code=$proc.ExitCode;output=$stdout.Result}
    } finally { $proc.Dispose() }
}
function Start-Observation([string]$Name) {
    if ($activeEtl) { throw 'CAPTURE_PENDING' }
    $script:observation = @{status='unavailable';mode='circular'}
    if (!$work) { return }
    try {
        # A stopped session can remain in the ETW list briefly. Only poll the list.
        # Never stop an unknown session or start when the list cannot be read.
        for ($query=1; $query -le 3; $query++) {
            $sessions = Invoke-Monitor 'logman.exe' 'query -ets'
            $observation.queries = $query
            $observation.queryExit = $sessions.code
            if ($sessions.code -ne 0 -or [string]::IsNullOrWhiteSpace($sessions.output)) {
                $observation.status = 'query-failed'
            } elseif ($sessions.output -match '(?im)^[ \t]*PktMon(?:[ \t]|\r?$)') {
                $observation.status = 'busy'
            } else { break }
            if ($query -eq 1) { $observation.firstStatus=$observation.status; $observation.firstQueryExit=$sessions.code }
            if ($query -eq 3) { return }
            Start-Sleep -Milliseconds 750
        }
        $etl = "$work\$Name-$id.etl"
        # A file-backed session exposes the per-run name used by Assert-CaptureOwner.
        # A virtual adapter may be absent from the NIC group. In the opt-in guest
        # diagnostic, keep the direct baseline intact and include other components
        # only for the connected probes. A packet can be observed at multiple layers.
        $components = if ($TraceTun -and $Name -eq 'active') { 'all' } else { 'nics' }
        $observation.components = $components
        $start = Invoke-Monitor 'pktmon.exe' ('start --capture --comp {1} --log-mode circular --pkt-size 128 --file-size 32 -f "{0}"' -f $etl,$components)
        if ($start.code -ne 0) { $observation.status='start-rejected'; $observation.startExit=$start.code; return }
        $script:activeEtl = $etl
        $observation.status='recording'
        Start-Sleep -Milliseconds 1200
    } catch { $observation.status='unavailable' }
    if ($activeEtl) { Assert-CaptureOwner }
}
function Assert-CaptureOwner {
    # Never infer ownership from a successful start or the session name alone.
    if (!$activeEtl) { throw 'CAPTURE_OWNER' }
    $name = [IO.Path]::GetFileName($activeEtl)
    $pattern = '(?i)(?:^|[\\/\s":])' + [regex]::Escape($name) + '(?=$|[\s"])'
    foreach ($tool in 'pktmon.exe','logman.exe') {
        $options = if ($tool -eq 'pktmon.exe') { 'status' } else { 'query PktMon -ets' }
        try { $owner = Invoke-Monitor $tool $options } catch { continue }
        if ($owner.code -eq 0 -and $owner.output -match $pattern) { return }
    }
    throw 'CAPTURE_OWNER'
}
function Start-CheckedObservation([string]$Name) {
    Start-Observation $Name
    # In particular, never send test requests into a pre-existing, unowned capture.
    if (!$activeEtl) {
        $report.captureUnavailable = $observation
        if ($observation.status -eq 'busy') { throw 'CAPTURE_BUSY' }
        throw 'CAPTURE_UNAVAILABLE'
    }
}
function Stop-Observation {
    if (!$activeEtl) { return }
    Assert-CaptureOwner
    $stop = Invoke-Monitor 'pktmon.exe' 'stop'
    if ($stop.code -ne 0) { throw 'CAPTURE_STOP' }
    $script:activeEtl = ''
}
# Only export classifications. Names, addresses and component lists stay in the guest.
function Get-TunComponentMatch($Listing,$Nic) {
    if ($Listing.code -ne 0 -or [string]::IsNullOrWhiteSpace($Listing.output)) { return 'unavailable' }
    $guid = [string]$Nic.InterfaceGuid
    if ($guid -and $Listing.output.IndexOf($guid.Trim('{}'),[StringComparison]::OrdinalIgnoreCase) -ge 0) { return 'guid' }
    if ($Listing.output -match '(?i)"Splitway-Rules"') { return 'name' }
    return 'unmatched'
}
function Get-TunSocketEvidence([string[]]$Addresses,[string]$TunnelSource,[string]$BypassSource) {
    return @{tunnelOnTun=[bool]($TunnelSource -and $TunnelSource -in $Addresses)
             bypassOnTun=[bool]($BypassSource -and $BypassSource -in $Addresses)}
}
function Complete-Observation([hashtable]$ProbePorts,[switch]$Connected,[string]$TunnelSource,[string]$BypassSource) {
    if (!$activeEtl) { return $observation }
    Start-Sleep -Milliseconds 1500
    $etl = $activeEtl
    Stop-Observation
    try {
        $pcap = "$etl.pcapng"
        $convert = Invoke-Monitor 'pktmon.exe' ('etl2pcap "{0}" -o "{1}"' -f $etl,$pcap)
        if ($convert.code -ne 0 -or ![IO.File]::Exists($pcap) -or [IO.FileInfo]::new($pcap).Length -gt 48MB) {
            $observation.status='conversion'; return $observation
        }
        $tun = @()
        if ($Connected) {
            $nic = Get-NetAdapter -Name 'Splitway-Rules' -ErrorAction Stop
            $observation.tunIndex = [int]$nic.ifIndex
            $tun = @((Get-NetIPAddress -InterfaceIndex $nic.ifIndex -AddressFamily IPv4).IPAddress)
            if ($TraceTun) {
                $observation.sockets = Get-TunSocketEvidence $tun $TunnelSource $BypassSource
                try {
                    $listing = Invoke-Monitor 'pktmon.exe' 'list --json'
                    $observation.componentMatch = Get-TunComponentMatch $listing $nic
                } catch { $observation.componentMatch = 'unavailable' }
            }
        }
        $observation.physicalIndex = [int]$physicalIndex
        $observation.counts = Measure-Routes ([IO.File]::ReadAllBytes($pcap)) $physical $tun '1.1.1.1' $control.destination $ProbePorts -Connected:$Connected
        $observation.status = Get-ObservationStatus $observation.counts
        if ($Connected -and ($Sharing015 -or $nestedRoutes)) {
            $observation.etl = Get-EtlTunEvidence $etl $tun '1.1.1.1' $control.destination $ProbePorts
        }
    } catch { $observation.status='unreadable' }
    return $observation
}
function Initialize-Observation {
    try {
        $route = Get-NetRoute -DestinationPrefix '0.0.0.0/0' | Where-Object InterfaceAlias -NotLike 'Splitway*' |
            Sort-Object { $_.RouteMetric + $_.InterfaceMetric } | Select-Object -First 1
        $script:physicalIndex = $route.InterfaceIndex
        $script:physical = @((Get-NetIPAddress -InterfaceIndex $physicalIndex -AddressFamily IPv4).IPAddress)
        if (!$physical.Count -or ![IO.File]::Exists([IO.Path]::Combine([Environment]::SystemDirectory,'pktmon.exe'))) { return }
        $acl = [Security.AccessControl.DirectorySecurity]::new()
        $acl.SetSecurityDescriptorSddlForm('D:P(A;OICI;FA;;;BA)(A;OICI;FA;;;SY)')
        $folder = [IO.Path]::Combine([Environment]::SystemDirectory,'..\Temp',"sw-$id")
        $script:work = [IO.Directory]::CreateDirectory([IO.Path]::GetFullPath($folder),$acl).FullName
    } catch { $script:work = '' }
}

# Keep both target IPs stable across the direct and connected captures.
function Read-TraceSocket([string]$Value,[string]$Pin) {
    if ($Value -notmatch '^([0-9]{1,3}(?:\.[0-9]{1,3}){3}):([0-9]{1,5})(?::([0-9]{1,3}(?:\.[0-9]{1,3}){3}))?$') { throw 'DESTINATION' }
    $destination = $Matches[1]
    $port = [int]$Matches[2]
    if ($port -lt 1 -or $port -gt 65535 -or ($Pin -and $destination -ne $Pin)) { throw 'DESTINATION' }
    return @{destination=$destination;port=$port;source=[string]$Matches[3]}
}
function Get-Trace([switch]$Bypass,[string]$Pin) {
    $target = if ($Bypass) { 'www.cloudflare.com' } else { '1.1.1.1' }
    $psi = [Diagnostics.ProcessStartInfo]::new([IO.Path]::Combine([Environment]::SystemDirectory,'curl.exe'))
    $psi.UseShellExecute = $false
    $psi.CreateNoWindow = $true
    $psi.RedirectStandardOutput = $psi.RedirectStandardError = $true
    $resolve = ''
    if ($Pin) {
        if (!$Bypass -or $Pin -notmatch '^\d{1,3}(\.\d{1,3}){3}$') { throw 'INVALID_TARGET' }
        $resolve = "--resolve www.cloudflare.com:443:$Pin"
    }
    $format = '\n%{remote_ip}:%{local_port}'
    if ($TraceTun) { $format += ':%{local_ip}' }
    $psi.Arguments = "-q -4 -s --noproxy * --fail --max-time 10 $resolve -w $format https://$target/cdn-cgi/trace"
    $proc = [Diagnostics.Process]::Start($psi)
    try {
        $body = $proc.StandardOutput.ReadToEndAsync()
        $errors = $proc.StandardError.ReadToEndAsync()
        if (!$proc.WaitForExit(12000)) { $proc.Kill(); throw 'CURL_TIMEOUT' }
        if ($proc.ExitCode -ne 0 -or !$body.Wait(2000) -or !$errors.Wait(2000) -or
            $body.Result -notmatch '(?m)^ip=([a-fA-F0-9.:]+)\s*$') { throw 'TRACE' }
        $address = [ipaddress]$Matches[1]
        $separator = $body.Result.LastIndexOf([char]10)
        $socket = Read-TraceSocket $body.Result.Substring($separator+1) $Pin
        return @{address=$address;destination=$socket.destination;port=$socket.port;source=$socket.source
            bytes=[Text.Encoding]::UTF8.GetByteCount($body.Result.Substring(0,$separator))}
    } finally { $proc.Dispose() }
}
# Use fresh TCP connections in both orders within the same disconnected capture.
# Every request must succeed and the second pair must use the same destinations.
function Get-DirectControls {
    $first = Get-Trace
    $second = Get-Trace -Bypass
    if ($first.destination -ne '1.1.1.1' -or $second.destination -eq $first.destination) { throw 'TARGETS' }
    if ($second.address -ne $first.address) { throw 'BASELINE' }
    $reverse = Get-Trace -Bypass -Pin $second.destination
    $last = Get-Trace
    if ($reverse.destination -ne $second.destination -or $last.destination -ne $first.destination) { throw 'TARGETS' }
    if ($reverse.address -ne $first.address -or $last.address -ne $first.address) { throw 'BASELINE' }
    $ports = @{}
    $ports[$first.destination] = @($first.port,$last.port)
    $ports[$second.destination] = @($second.port,$reverse.port)
    return @{direct=$first;control=$second;ports=$ports}
}
function Read-Fixture([string]$Path) {
    $file = [IO.FileInfo]::new($Path)
    if (!$file.Exists -or $file.Length -gt 1048576) { throw 'INPUT' }
    [IO.File]::ReadAllLines($Path) | ForEach-Object { $_.Trim() } | Where-Object { $_ -and !$_.StartsWith('#') }
}
function Assert-CleanGuest {
    # Never run the MSI's upgrade or taskkill actions on an existing client.
    if ([Diagnostics.Process]::GetProcessesByName('splitway-ui').Count -or
        [Diagnostics.Process]::GetProcessesByName('splitway-svc').Count) { throw 'CLIENT_RUNNING' }
    if ([IO.Directory]::Exists("$env:ProgramFiles\Splitway") -or
        (Get-CimInstance Win32_Service -Filter "Name='splitway-svc' OR Name='Splitway'" -OperationTimeoutSec 5)) {
        throw 'CLEAN_GUEST_REQUIRED'
    }
    foreach ($subkey in 'SOFTWARE\Microsoft\Windows\CurrentVersion\Uninstall',
        'SOFTWARE\WOW6432Node\Microsoft\Windows\CurrentVersion\Uninstall') {
        $base = [Microsoft.Win32.Registry]::LocalMachine.OpenSubKey($subkey)
        if (!$base) { continue }
        try {
            foreach ($name in $base.GetSubKeyNames()) {
                $entry = $base.OpenSubKey($name)
                if (!$entry) { continue }
                try {
                    if ($entry.GetValue('DisplayName') -match '^(Splitway|CustomVPNClient)(\s|$)') {
                        throw 'CLEAN_GUEST_REQUIRED'
                    }
                } finally { $entry.Dispose() }
            }
        } finally { $base.Dispose() }
    }
}

function Assert-InstallerPath([string]$Path) {
    if ($Path -notmatch '^\\\\tsclient\\[A-Za-z]\\(?:[^\\/:*?"<>|\r\n]+\\)+SplitwaySetup\.exe$' -or
        [IO.Path]::GetFullPath($Path) -ne $Path) { throw 'INSTALLER_PATH' }
}

function Assert-Installer([string]$Product,[string]$Hash,$Kit) {
    $requiredVersion = if ($Sharing015) { '1.2.16' } else { '1.0.12' }
    if ($Kit.version -ne $requiredVersion -or $Product -notin @($Kit.version, "$($Kit.version).0")) {
        throw 'INSTALLER_VERSION'
    }
    if ($Kit.installerSha256 -notmatch '^[0-9a-fA-F]{64}$' -or $Hash -ne $Kit.installerSha256) {
        throw 'INSTALLER_HASH'
    }
}

function Install-LabClient($Kit) {
    Assert-InstallerPath $InstallerPath
    Assert-CleanGuest
    $dir = [IO.Path]::Combine($env:SystemRoot,'Temp',"SplitwaySetup-$id")
    if ([IO.Directory]::Exists($dir) -or $dir -notmatch '^[A-Za-z]:\\') { throw 'LOCAL_STAGE' }
    $acl = [Security.AccessControl.DirectorySecurity]::new()
    $acl.SetSecurityDescriptorSddlForm('D:P(A;OICI;FA;;;BA)(A;OICI;FA;;;SY)')
    [void][IO.Directory]::CreateDirectory($dir,$acl)
    try {
        $exe = [IO.Path]::Combine($dir,'SplitwaySetup.exe')
        [IO.File]::Copy($InstallerPath,$exe,$false)
        $product = [Diagnostics.FileVersionInfo]::GetVersionInfo($exe).ProductVersion
        $digest = (Get-FileHash -LiteralPath $exe -Algorithm SHA256).Hash
        Assert-Installer $product $digest $Kit
        $report.build.installerSha256 = $digest
        $report.build.installerVersion = $product
        Write-Host "Installing SplitWay $product in the guest..."
        $setup = [Diagnostics.ProcessStartInfo]::new()
        $setup.FileName = $exe
        $setup.WorkingDirectory = $dir
        $setup.UseShellExecute = $false
        $setup.Arguments = '/quiet /norestart /log "' + $dir + '\setup.log"'
        $proc = [Diagnostics.Process]::Start($setup)
        try {
            if (!$proc.WaitForExit(600000)) {
                $proc.Kill()
                [void]$proc.WaitForExit(10000)
                throw 'SETUP_TIMEOUT_RESET_GUEST'
            }
            $report.installCode = $proc.ExitCode
            if ($proc.ExitCode -eq 3010) { throw 'SETUP_RESTART_REQUIRED' }
            if ($proc.ExitCode -ne 0) { throw 'SETUP_FAILED' }
        } finally { $proc.Dispose() }
    } finally { [IO.Directory]::Delete($dir,$true) }
    Record-Step 'install' 0 @{version=$product;installerSha256=$digest;exitCode=$report.installCode}
}

function Wait-ClientService([int]$TimeoutMs=60000) {
    $timer = [Diagnostics.Stopwatch]::StartNew()
    do {
        $svc = Get-CimInstance Win32_Service -Filter "Name='splitway-svc'" -OperationTimeoutSec 5
        if ($svc.State -eq 'Running' -and $svc.ProcessId) { return $svc }
        Start-Sleep -Milliseconds 500
    } while ($timer.ElapsedMilliseconds -lt $TimeoutMs)
    throw 'SERVICE_TIMEOUT'
}

function Assert-Guest {
    $machine = Get-CimInstance Win32_ComputerSystem -OperationTimeoutSec 10
    $os = Get-CimInstance Win32_OperatingSystem -OperationTimeoutSec 10
    $principal = [Security.Principal.WindowsPrincipal]::new([Security.Principal.WindowsIdentity]::GetCurrent())
    if ($machine.Model -ne 'Virtual Machine' -or $machine.Manufacturer -ne 'Microsoft Corporation' -or
        $machine.PartOfDomain -or $os.ProductType -ne 1 -or [int]$os.BuildNumber -lt 22000 -or
        $env:PROCESSOR_ARCHITECTURE -ne 'AMD64' -or $PSVersionTable.PSVersion.Major -ne 5 -or
        $PSVersionTable.PSVersion.Minor -ne 1 -or !$principal.IsInRole([Security.Principal.WindowsBuiltInRole]::Administrator)) {
        throw 'GUEST'
    }
    $report.osBuild = $os.BuildNumber
    if (Get-Process splitway-ui -ErrorAction SilentlyContinue) { throw 'CLOSE_UI' }
    if (!(Get-NetRoute -DestinationPrefix '0.0.0.0/0' | Where-Object InterfaceAlias -NotLike 'Splitway*')) { throw 'NO_ROUTE' }
    $script:stage = 'build'
    $meta = [IO.File]::ReadAllText("$PSScriptRoot\build.json") | ConvertFrom-Json
    if ($meta.version -ne $kitVersion) { throw 'WRONG_KIT' }
    if ($Sharing015) {
        Assert-SharingKit $meta
        Assert-SharingGuest
        $script:shareKit = $meta
        $report.build.runnerSha256 = $meta.scripts.'run-015.ps1'
        $report.build.sharedRunnerSha256 = $meta.scripts.'run-011-client.ps1'
        $report.build.automatedTests = $meta.automatedTests
        Record-Step 'preflight' 0 @{version=$meta.version;hashesVerified=$true}
    }
    $script:expectedVersion = $meta.version
    $script:stage = 'input-check'
    # Fail before touching the guest if the requested lab input is missing.
    $subscription = $InputKind -eq 'Subscription' -or
        ($InputKind -eq 'Auto' -and [IO.File]::Exists("$LabRoot\subscription-url.txt"))
    if ($subscription) {
        $items = @(Read-Fixture "$LabRoot\subscription-url.txt")
        if ($items.Count -ne 1 -or $items[0] -notmatch '^https://') { throw 'SUBSCRIPTION_INPUT' }
        if ($Sharing015) {
            Assert-LabUrl $items[0]
            $script:checkedSubscriptionUrl = $items[0]
        }
    } elseif (!@(Read-Fixture "$LabRoot\proxy-links.txt").Count) { throw 'PROXY_INPUT' }
    if ($InstallerPath) {
        $script:stage = 'install'
        Install-LabClient $meta
    }
    $script:stage = 'build'
    if ($Sharing015 -and $UseInstalled) { Initialize-RetestService $meta }
    $svc = Wait-ClientService
    $script:servicePid = [int]$svc.ProcessId
    $exe = (Get-CimInstance Win32_Process -Filter "ProcessId=$servicePid" -OperationTimeoutSec 10).ExecutablePath
    if ([IO.Path]::GetFileName($exe) -ne 'splitway-svc.exe' -or $svc.PathName -ne ('"{0}" run' -f $exe)) { throw 'PATH' }
    if (($Sharing015 -or $nestedRoutes) -and $exe -ne "$env:ProgramFiles\Splitway\splitway-svc.exe") { throw 'PATH' }
    $folder = [IO.Path]::GetDirectoryName($exe)
    $files = @{serviceSha256=$exe;uiSha256="$folder\splitway-ui.exe";coreSha256="$folder\engines\sing-box\splitway-core.exe"}
    if ($nestedRoutes) { $files.helperSha256 = "$folder\splitway-update.exe" }
    foreach ($key in $files.Keys) {
        $digest = (Get-FileHash -LiteralPath $files[$key] -Algorithm SHA256).Hash
        if (!$digest -or $meta.$key -ne $digest) { throw 'BUILD' }
        $report.build[$key] = $digest
    }
    Add-Type -TypeDefinition @'
using System.Runtime.InteropServices;
using Microsoft.Win32.SafeHandles;
public static class Splitway011Pipe {
    [DllImport("kernel32.dll", SetLastError=true)]
    public static extern bool GetNamedPipeServerProcessId(SafePipeHandle pipe, out int pid);
}
'@
}
function Get-IDs([string]$Method) {
    Invoke-Rpc $Method | ForEach-Object { $_.id } | Sort-Object
}
function Remove-TestData {
    if (!$pipe) { Open-Channel }
    Disconnect-Test
    if ($subId) { $null = Invoke-Rpc 'subscription.delete' @{id=$subId;deleteProfiles=$true} }
    if ($importId) { $null = Invoke-Rpc 'profile.delete' @{id=$importId} }
    if ($policyId) { $null = Invoke-Rpc 'policy.delete' @{id=$policyId} }
    if (((Get-IDs 'profile.list') -join ',') -ne ($original -join ',') -or
        ((Get-IDs 'policy.list') -join ',') -ne ($policies -join ',') -or
        ((Get-IDs 'subscription.list') -join ',') -ne ($subs -join ',') -or
        (Get-Session).state -ne 'Disconnected') { throw 'RESTORE' }
}
# In the explicit routes-only test, send only the test IP and mandatory traffic
# through the proxy. The temporary guest policy is removed with the test profile.
function Set-RouteControl($List) {
    $rule = @{kind='ip';value='1.1.1.1';comment='011 temporary'}
    $null = Invoke-Rpc 'rules.list.save' @{id=$List.id;version=[string]$List.version;rules=@($rule)}
    $readback = Invoke-Rpc 'rules.list.get' @{id=$List.id}
    if ($readback.rules.Count -ne 1 -or $readback.rules[0].kind -ne 'ip' -or
        $readback.rules[0].value -ne $rule.value) { throw 'RULE' }
}
function Record-Failure($Failure) {
    $reason = $Failure.Exception.Message
    if ($reason -cnotmatch '^[A-Z_]{2,30}$') { $reason = 'EXECUTION' }
    $evidence = @{category=$reason;operation=$operation;state=$state;line=$Failure.InvocationInfo.ScriptLineNumber}
    if ($stage -eq 'input' -and $report.fetchDiagnostic) { $evidence.fetchDiagnostic=$report.fetchDiagnostic }
    if ($reason -eq 'CONNECT' -and $report.verifyDiagnostic) {
        $evidence.verifyDiagnostic = $report.verifyDiagnostic
    }
    Record-Step $stage 1 $evidence
}
try {
    if ($Sharing015) {
        . "$PSScriptRoot\checks-015.ps1"
        . "$PSScriptRoot\etl-015.ps1"
        [IO.File]::WriteAllText("$out\start.log",'015-sharing')
    }
    if ($nestedRoutes) {
        [IO.File]::WriteAllText("$out\start.log",$report.suite)
        . "$PSScriptRoot\etl-015.ps1"
    }
    Assert-Guest
    $stage = 'service'
    Open-Channel
    if ((Get-Session).state -ne 'Disconnected' -or (Invoke-Rpc 'settings.get').connectOnStart) { throw 'BUSY' }
    $original = @(Get-IDs 'profile.list')
    $policies = @(Get-IDs 'policy.list')
    $subs = @(Get-IDs 'subscription.list')
    if ($Sharing015) { $logMark = Get-ServiceLogMark }
    Record-Step $stage 0
    $stage = 'baseline'
    Initialize-Observation
    # Retry a missing direct control once, before creating any profiles or VPN session.
    $baselineEvidence = @{}
    foreach ($attempt in 1,2) {
        if ($attempt -eq 2) {
            $report.firstCapture = $baselineRoute
            Start-Sleep -Seconds 2
            if ((Get-Session).state -ne 'Disconnected') { throw 'BUSY' }
        }
        Start-CheckedObservation "before-$attempt"
        $pair = Get-DirectControls
        $direct = $pair.direct
        $control = $pair.control
        $baselineRoute = Complete-Observation -ProbePorts $pair.ports
        if (!(Test-MissingControl $baselineRoute)) { break }
    }
    $baselineEvidence.bytes = $direct.bytes
    $baselineEvidence.capture = $baselineRoute
    $baselineEvidence.bothTargetsSeen = [bool]($baselineRoute.counts.physicalTunnel -and $baselineRoute.counts.physicalBypass)
    Record-Step $stage 0 $baselineEvidence
    $stage = 'input'
    if ($InputKind -eq 'Auto') {
        $InputKind = if ([IO.File]::Exists("$LabRoot\subscription-url.txt")) { 'Subscription' } else { 'Proxy' }
    }
    $report.inputKind = $InputKind
    if ($InputKind -eq 'Subscription') {
        if ($Sharing015) { $lines = @($script:checkedSubscriptionUrl) }
        else { $lines = @(Read-Fixture "$LabRoot\subscription-url.txt") }
        if ($lines.Count -ne 1 -or $lines[0] -notmatch '^https://') { throw 'SUBSCRIPTION_INPUT' }
        $cleanup = $true
        $sub = (Invoke-Rpc 'subscription.add' @{url=$lines[0]}).subscription
        Assert-Owned $sub.id $subs
        if (@($sub.profileIds | Where-Object { $_ -in $original }).Count) { throw 'PROFILE_CONFLICT' }
        $subId = $sub.id
        $profiles = @(Invoke-Rpc 'profile.list' | Where-Object {
            $_.subscriptionId -eq $subId -and $_.id -in $sub.profileIds -and $_.protocol -in $protocols
        })
    } else {
        $links = @(Read-Fixture "$LabRoot\proxy-links.txt")
        if (!$links.Count) { throw 'PROXY_INPUT' }
        $cleanup = $true
        $profile = (Invoke-Rpc 'profile.import' @{content=$links[0];sourceName='proxy-link-011.txt'}).profile
        Assert-Owned $profile.id $original
        $importId = $profile.id
        $profiles = @($profile)
    }
    $profile = Select-TestProfile $profiles $RouteProtocol
    Assert-Owned $profile.id $original
    if ($profile.protocol -notin $protocols) { throw 'PROTOCOL' }
    Record-Step $stage 0 @{profiles=$profiles.Count;protocol=$profile.protocol}
    if ($Sharing015) {
        $stage = 'access'
        Invoke-SharingChecks $shareKit $lines[0]
    }
    $stage = 'policy'
    $policy = Invoke-Rpc 'policy.save' @{name="011 $id";mode=$report.policyMode}
    Assert-Owned $policy.id $policies
    $policyId = $policy.id
    $edited = (Invoke-Rpc 'profile.update' @{id=$profile.id;policyId=$policyId;killSwitch=$true}).profile
    if (!$edited.killSwitch -or $edited.policyId -ne $policyId) { throw 'PROFILE_UPDATE' }
    $list = Invoke-Rpc 'rules.list.get' @{id=$policy.listId}
    if ($RoutesOnly) {
        if ($policy.mode -ne 'whitelist' -or !$list.id -or $list.id -ne $policy.listId) { throw 'CONTROL_POLICY' }
        Set-RouteControl $list
    }
    Record-Step $stage 0 @{mode=$report.policyMode}
    $stage = 'connect'
    $first = Connect-Test $profile
    Record-Step $stage 0 @{up=$first.bytesUp;down=$first.bytesDown}
    $stage = 'closed-tcp'
    Start-CheckedObservation 'active'
    $trace = Get-Trace
    $after = Wait-Sample $first
    $held = Wait-Sample $after
    $code = Test-Transfer $first $held $trace.bytes
    if ($code -eq 1) { throw 'COUNTERS' }
    if ($trace.address -eq $direct.address) { $code=2 }
    Record-Step $stage $code @{distinctExit=($trace.address -ne $direct.address);responseBytes=$trace.bytes
        up=$held.bytesUp-$first.bytesUp;down=$held.bytesDown-$first.bytesDown}
    $report.skippedProtocols = @($protocols | Where-Object { $_ -ne $profile.protocol })

    if ($RoutesOnly) {
        $before = $held
    } else {
        $stage = 'live-policy'
        $applied = $null
        $rule = @{kind='ip';value=$control.destination;comment='011 temporary'}
        $null = Invoke-Rpc 'rules.list.save' @{id=$list.id;version=[string]$list.version;rules=@($rule)}
        $readback = Invoke-Rpc 'rules.list.get' @{id=$list.id}
        if ($readback.rules.Count -ne 1 -or $readback.rules[0].value -ne $rule.value) { throw 'RULE' }
        $before = Wait-Sample $held -Policy
        if ($applied.ruleCount -ne 1) { throw 'APPLIED' }
        Record-Step $stage 0 @{sameEpoch=$true;up=$before.bytesUp;down=$before.bytesDown}
    }

    # Rule files reload asynchronously after policy.applied. Start the control
    # window only after two further one-second observations in the same epoch.
    $stage = 'bypass'
    # Observe background transfer before the single direct request. Never retry
    # a failed observation or subtract background traffic from the result.
    $idleStart = $before
    $quiet = 0
    for ($i = 0; $i -lt 6 -and $quiet -lt 2; $i++) {
        $sample = Wait-Sample $before
        if ($sample.bytesUp -eq $before.bytesUp -and $sample.bytesDown -eq $before.bytesDown) {
            $quiet++
        } else { $quiet = 0 }
        $before = $sample
    }
    $bypass = Get-Trace -Bypass -Pin $control.destination
    $later = Wait-Sample $before
    $end = Wait-Sample $later
    $activePorts = @{}
    $activePorts[$trace.destination] = @($trace.port)
    $activePorts[$bypass.destination] = @($bypass.port)
    $activeRoute = Complete-Observation -Connected -ProbePorts $activePorts -TunnelSource $trace.source -BypassSource $bypass.source
    # Public egress corroborates routing but cannot attribute simultaneous background bytes.
    $code = 0
    if ($bypass.address -ne $control.address) {
        $report.activeCapture = $activeRoute
        throw 'BYPASS_EXIT'
    }
    if ($trace.address -eq $direct.address -or $end.bytesUp -ne $before.bytesUp -or $end.bytesDown -ne $before.bytesDown) { $code=2 }
    Record-Step $stage $code @{directExit=$true;responseBytes=$bypass.bytes;up=$end.bytesUp-$before.bytesUp;down=$end.bytesDown-$before.bytesDown
        quietIntervals=$quiet;priorUp=$before.bytesUp-$idleStart.bytesUp;priorDown=$before.bytesDown-$idleStart.bytesDown}

    $stage = 'interfaces'
    $code = if ($Sharing015 -or $nestedRoutes) {
        Get-VerifiedRouteVerdict $baselineRoute.counts $activeRoute.counts $activeRoute.sockets $activeRoute.etl
    } else { Get-RouteVerdict $baselineRoute.counts $activeRoute.counts $activeRoute.sockets }
    Record-Step $stage $code @{before=$baselineRoute;active=$activeRoute}
    if ($code -eq 1) { $stage='protected-egress'; throw 'PHYSICAL_TUNNEL' }

    if (!$RoutesOnly) {
        $stage = 'reconnect'
        Disconnect-Test
        $again = Connect-Test $profile
        if ($again.trafficEpoch -ceq $first.trafficEpoch) { throw 'EPOCH_REUSED' }
        Record-Step $stage 0 @{newEpoch=$true;up=$again.bytesUp;down=$again.bytesDown}
        $stage = 'switch'
        if ($profiles.Count -gt 1) {
            Disconnect-Test
            $other = $profiles[1]
            Assert-Owned $other.id $original
            if ($other.id -eq $profile.id) { throw 'SAME_PROFILE' }
            $changed = Connect-Test $other
            if ($changed.trafficEpoch -cin @($first.trafficEpoch,$again.trafficEpoch)) { throw 'EPOCH_REUSED' }
            Record-Step $stage 0 @{newEpoch=$true;protocol=$other.protocol}
        } else { $report.excluded += 'Switch profile (one profile)' }
    }
} catch { Record-Failure $_ }
finally {
    if ($activeEtl) {
        $stage = 'capture-stop'
        try {
            Stop-Observation
            Record-Step $stage 0
        } catch {
            $report.manualCaptureCheck = $true
            Record-Failure $_
        }
    }
    if ($work) {
        $stage = 'capture-cleanup'
        try {
            [IO.Directory]::Delete($work,$true)
            Record-Step $stage 0 @{tempFilesRemoved=$true;stopUnconfirmed=[bool]$activeEtl}
        } catch { Record-Failure $_ }
    }
    if ($cleanup) {
        $stage = 'cleanup'
        try { Remove-TestData; Record-Step $stage 0 } catch { Record-Failure $_ }
    }
    if ($pipe) { $pipe.Dispose() }
    if ($Sharing015 -and $cleanup) {
        $stage = 'service-log'
        try {
            $sample = Read-LogEvidence $logMark $lines[0]
            Record-Step $stage $sample.code $sample
        } catch { Record-Failure $_ }
    }
    if ($Sharing015 -and $startedForTest) {
        $stage = 'service-restore'
        try { Restore-RetestService; Record-Step $stage 0 @{state='Stopped'} } catch { Record-Failure $_ }
    }
    $report.exitCode = Get-Verdict $report.checks.exitCode
    $report.result = @('pass','fail','incomplete')[$report.exitCode]
    [IO.File]::WriteAllText("$out\report.json",($report | ConvertTo-Json -Depth 6))
    Write-Host "$($report.result) $out\report.json"
    if ($report.manualCaptureCheck) { Write-Warning 'Capture stop unconfirmed. Check pktmon status in this VM before another run.' }
}
if ($ProxyOnFetchFailure -and (Test-ProxyFollowUp $report)) {
    Write-Host "Subscription check failed ($($report.fetchDiagnostic)). Running an independent proxy check."
    $runner = [IO.Path]::Combine($PSScriptRoot,'run-011-client.ps1')
    $info = [Diagnostics.ProcessStartInfo]::new()
    $info.FileName = "$PSHOME\powershell.exe"
    $info.UseShellExecute = $false
    $info.Arguments = '-NoProfile -NonInteractive -ExecutionPolicy Bypass -File "{0}" -VM -UseInstalled -LabRoot "{1}" -InputKind Proxy -AfterSubscriptionRun {2}' -f $runner,$LabRoot.TrimEnd('\'),$id
    $child = [Diagnostics.Process]::Start($info)
    try {
        # The child has its own cleanup. Never kill it while the VPN may be active.
        if ($child.WaitForExit(600000)) {
            Write-Host "Proxy exit code $($child.ExitCode). Subscription run $id remains failed."
        } else {
            Write-Host "Proxy run timed out. Check the guest and its cleanup before another run."
        }
    } finally { $child.Dispose() }
}
exit $report.exitCode
