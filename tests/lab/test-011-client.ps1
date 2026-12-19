# Windows PowerShell 5.1. Synthetic evidence only, no service or network calls.
$ErrorActionPreference = 'Stop'
$file = [IO.Path]::Combine($PSScriptRoot,'run-011-client.ps1')
$tokens = $errors = $null
$ast = [Management.Automation.Language.Parser]::ParseFile($file,[ref]$tokens,[ref]$errors)
if ($errors.Count) { throw $errors[0] }
foreach ($name in 'Get-FetchDiagnostic','Get-VerifyDiagnostic','Select-TestProfile','Connect-Test','Test-ProxyFollowUp','Assert-InstallerPath','Assert-Installer','Get-Verdict','Test-Sample','Compare-Samples','Test-Transfer','Assert-Owned','Read-Event','Test-FreshEvent','Measure-Routes','Get-ObservationStatus','Test-MissingControl','Set-RouteControl','Get-RouteVerdict','Get-TunComponentMatch','Get-TunSocketEvidence','Read-TraceSocket','Get-DirectControls','Start-Observation','Assert-CaptureOwner','Start-CheckedObservation','Stop-Observation') {
    $def = $ast.Find({
        param($node)
        $node -is [Management.Automation.Language.FunctionDefinitionAst] -and $node.Name -eq $name
    },$true)
    if (!$def) { throw "missing $name" }
    . ([scriptblock]::Create($def.Extent.Text))
}
function Expect-Rejection([scriptblock]$Action) {
    try { & $Action } catch { return }
    throw "Accepted unsafe operation $Action"
}
if ((Get-Verdict @()) -ne 2 -or (Get-Verdict @(0,0)) -ne 0 -or (Get-Verdict @(0,2)) -ne 2 -or
    (Get-Verdict @(2,1)) -ne 1) { throw 'verdict precedence' }
# Run only parameter binding and kit selection. No paths or guest operations.
$cut = $ast.Extent.Text.IndexOf('if (!$VM -or $LabRoot -match')
if ($cut -le 0) { throw 'kit selection missing' }
$selectKit = [scriptblock]::Create($ast.Extent.Text.Substring(0,$cut) + 'return "$kitFolder/$kitVersion"')
$ret = @{VM=$true;LabRoot='fixture';UseInstalled=$true}
$parentId = '20261219T010203456Z-01234567'
$update = @{Update016=$true;RoutesOnly=$true;TraceTun=$true}
if ((& $selectKit @ret @update -Run016Id $parentId) -ne '016/1.3.161' -or
    (& $selectKit @ret -Sharing015 -InputKind Subscription) -ne '015-r3/1.2.16' -or
    (& $selectKit @ret) -ne '011-client-1.0.12/1.0.12') { throw 'wrong kit selected' }
Expect-Rejection { & $selectKit @ret @update }
Expect-Rejection { & $selectKit @ret @update -Run016Id '..\fixture' }
Expect-Rejection { & $selectKit @ret @update -Run016Id $parentId -Sharing015 -InputKind Subscription }
Expect-Rejection { & $selectKit @ret -Run016Id $parentId }
Expect-Rejection { & $selectKit @ret -Update016 -Run016Id $parentId -RoutesOnly }
Expect-Rejection { & $selectKit @update -Run016Id $parentId -LabRoot fixture -InstallerPath fixture }

$samples = [ordered]@{
    HTTP_401='the server answered HTTP 401'
    HTTP_403='the server answered HTTP 403'
    HTTP_404='the server answered HTTP 404'
    HTTP_429='the server answered HTTP 429'
    HTTP_5XX='the server answered HTTP 503'
    HTTP_OTHER='the server answered HTTP 400'
    TIMEOUT='no answer within 15s'
    INVALID_URL='the subscription URL is invalid'
    HTTPS_REDIRECT='the subscription cannot be fetched: only https:// subscription URLs are supported'
    DNS='the subscription cannot be fetched: dial tcp: lookup example.invalid: no such host'
    TLS='the subscription cannot be fetched: tls: fixture-secret'
    NETWORK='the subscription cannot be fetched: https://example.invalid/fixture-secret'
    READ='the subscription cannot be read'
    TOO_LARGE='the subscription exceeds 1 MiB'
    NON_TEXT='the subscription is not text'
    NO_SHARE_LINKS='the subscription holds no share links (Clash and sing-box formats are not supported)'
    NO_USABLE_PROFILES='the subscription contains no usable profiles (2 rejected)'
    TLS_REVIEW_REQUIRED='the provider requested weaker TLS verification; review this change before updating'
    UNKNOWN='the server answered HTTP 403 fixture-secret'
}
foreach ($key in $samples.Keys) {
    $label = Get-FetchDiagnostic $samples[$key]
    if ($label -cne $key) { throw "subscription diagnostic $key" }
}
$verifications = @{
    DNS_ROUTE='probe: route to the VPN resolver does not go through the TUN (source fixture-secret, error)'
    SERVER_LOOP='probe: route to the VPN server fixture-secret goes through the TUN (loop)'
    PROTECTED_ROUTE='probe: protected destination outside the TUN'
    DNS_MISSING='missing proxy DNS'
    DNS_RESPONSE='invalid proxy DNS response'
    ENGINE_EXIT='data plane exited during verification'
    VERIFY_ENDED='connection ended during verification'
    TIMEOUT='read tcp fixture-secret: i/o timeout'
    TCP_DIAL='dial tcp4 fixture-secret: connection refused'
    TCP_WRITE='write tcp fixture-secret: connection closed'
    TCP_READ='read tcp fixture-secret: connection reset'
    UNKNOWN='fixture-secret'
}
foreach ($key in $verifications.Keys) {
    if ((Get-VerifyDiagnostic $verifications[$key]) -cne $key) { throw "verification diagnostic $key" }
}
# Protocol selection must be independent of subscription order, without fallback.
$choices = @(@{protocol='hysteria2';id='first'},@{protocol='vless';id='second'})
if ((Select-TestProfile $choices '').id -ne 'first' -or
    (Select-TestProfile $choices 'VLESS').id -ne 'second' -or
    (Select-TestProfile @($choices[1],$choices[0]) 'vless').id -ne 'second') { throw 'protocol selection' }
Expect-Rejection { Select-TestProfile $choices 'trojan' }
Expect-Rejection { Select-TestProfile @() '' }
# Exercise the real connect failure path with synthetic IPC only.
$protocols = @('hysteria2')
$report = @{}
$state = 'Disconnected'
function Get-Session { return @{state=$state;lastError=@{code='VERIFY_FAILED';message=$verifications.TIMEOUT}} }
function Invoke-Rpc { return @{} }
Expect-Rejection { Connect-Test @{id='fixture-secret';protocol='hysteria2'} }
if ($report.connectCode -cne 'VERIFY_FAILED' -or $report.verifyDiagnostic -cne 'TIMEOUT' -or
    $report.connectProtocol -cne 'hysteria2' -or ($report | ConvertTo-Json) -match 'fixture-secret') { throw 'connect evidence' }
$failure = @{name='input';exitCode=1;evidence=@{operation='subscription.add'}}
$restored = @{name='cleanup';exitCode=0}
$run = @{installRequested=$false;inputKind='Subscription';exitCode=1;rpcCode='SUBSCRIPTION_FETCH_FAILED';checks=@($failure,$restored)}
if (!(Test-ProxyFollowUp $run)) { throw 'expected independent proxy run' }
foreach ($key in 'installRequested','inputKind','exitCode','rpcCode','checks') {
    $other = $run.Clone()
    $other[$key] = @{installRequested=$true;inputKind='Proxy';exitCode=0;rpcCode='INTERNAL';checks=@($failure)}[$key]
    if (Test-ProxyFollowUp $other) { throw "unsafe proxy follow-up: $key" }
}
$run.checks += @{name='capture-cleanup';exitCode=1}
if (Test-ProxyFollowUp $run) { throw 'capture cleanup failure ignored' }
$run.checks = @($failure,@{name='cleanup';exitCode=1})
if (Test-ProxyFollowUp $run) { throw 'data cleanup failure ignored' }
$pin = @{version='1.0.12';installerSha256=('a'*64)}
Assert-InstallerPath '\\tsclient\D\Lab\run\011-client\SplitwaySetup.exe'
Assert-Installer '1.0.12' ('a'*64) $pin
Assert-Installer '1.0.12.0' ('A'*64) $pin
Expect-Rejection { Assert-InstallerPath 'SplitwaySetup.exe' }
Expect-Rejection { Assert-InstallerPath '\\tsclient\D\Lab\Splitway.msi' }
Expect-Rejection { Assert-InstallerPath '\\tsclient\D\Lab\..\SplitwaySetup.exe' }
Expect-Rejection { Assert-Installer '1.0.0' ('a'*64) $pin }
Expect-Rejection { Assert-Installer '1.0.12' ('b'*64) $pin }
Expect-Rejection { Assert-Installer '1.0.12' '' @{} }
Assert-Owned 'new' @('old')
Expect-Rejection { Assert-Owned 'old' @('old') }
Expect-Rejection { Assert-Owned '' @() }
$base = @{trafficState='available';trafficEpoch='a';sampledAt='2026-12-01T10:20:30.123456789Z';bytesUp=0;bytesDown=0}
$next = $base.Clone()
$next.sampledAt = '2026-12-01T10:20:31.123456789Z'
if (!(Test-Sample $base) -or !(Compare-Samples $base $next) -or (Compare-Samples $base $base)) { throw 'valid zero/time' }
foreach ($key in 'bytesUp','bytesDown','trafficEpoch','sampledAt','trafficState') {
    $bad = $base.Clone()
    $bad.Remove($key)
    if (Test-Sample $bad) { throw "missing $key" }
}
$bad = $base.Clone()
$bad.trafficState = 'unavailable'
if (Test-Sample $bad) { throw 'unavailable zero' }
$bad = $next.Clone()
$bad.trafficEpoch = 'A'
Expect-Rejection { Compare-Samples $base $bad }
Expect-Rejection { Compare-Samples $next $base }
$next.bytesUp = 100
$next.bytesDown = 200
$bad = $next.Clone()
$bad.bytesDown = 199
Expect-Rejection { Compare-Samples $next $bad }
if ((Test-Transfer $base $next 200) -ne 0 -or (Test-Transfer $base $next 201) -ne 1 -or
    (Test-Transfer $base $next 0) -ne 2) { throw 'transfer evidence' }
$owned = 'new'
$traffic = $applied = $null
Read-Event @{event='policy.applied';data=@{profileId='other';ruleCount=1}}
if ($applied) { throw 'unrelated policy' }
Read-Event @{event='session.traffic';data=$bad}
if (Test-FreshEvent $base $next) { throw 'mismatched event counters' }
Read-Event @{event='session.traffic';data=$next}
if (!(Test-FreshEvent $base $next)) { throw 'matching event' }
Read-Event @{event='policy.applied';data=@{profileId='new';ruleCount=1}}
if (!$applied) { throw 'missing applied' }

# Synthetic pktmon pcapng: Ethernet, raw IPv4, a wrong port, and a response.
function Add-Frame([IO.BinaryWriter]$Writer,[int]$Link,[int]$Source,[int]$Dest,[int]$Port=443,[int]$Flags=2,
                   [int]$Data=0,[int]$LocalPort=50001) {
    $Writer.Write([int]1); $Writer.Write([int]20); $Writer.Write([int]$Link)
    $Writer.Write([int]128); $Writer.Write([int]20)
    $payload = [byte[]]::new(56)
    $p = if ($Link -eq 1) { $payload[12]=8; 14 } else { 0 }
    $payload[$p]=0x45; $payload[$p+3]=40+$Data; $payload[$p+9]=6
    $payload[$p+20]=$LocalPort -shr 8; $payload[$p+21]=$LocalPort -band 255
    $payload[$p+32]=0x50
    $payload[$p+12]=10; $payload[$p+15]=$Source
    $payload[$p+16]=1; $payload[$p+19]=$Dest
    $payload[$p+22]=$Port -shr 8; $payload[$p+23]=$Port -band 255
    $payload[$p+33]=$Flags
    foreach ($v in 6,88,$script:ifIndex,0,0,56,56) { $Writer.Write([int]$v) }
    $Writer.Write($payload); $Writer.Write([int]88)
    $script:ifIndex++
}
$stream = [IO.MemoryStream]::new()
$writer = [IO.BinaryWriter]::new($stream)
$script:ifIndex=0
Add-Frame $writer 1 1 2
Add-Frame $writer 101 2 1
Add-Frame $writer 228 2 2
Add-Frame $writer 1 1 1 53
Add-Frame $writer 1 1 1 443 18
$bytes = $stream.ToArray()
$writer.Dispose()
$probePorts=@{'1.0.0.1'=@(50000,50001);'1.0.0.2'=@(50001,50002)}
$c = Measure-Routes $bytes @('10.0.0.1') @('10.0.0.2') '1.0.0.1' '1.0.0.2' $probePorts -Connected
if ($c.physicalTunnel -ne 0 -or $c.physicalBypass -ne 1 -or $c.tunTunnel -ne 1 -or $c.tunBypass -ne 1) { throw 'route parser' }
if ($c.frames -ne 5 -or $c.ipv4 -ne 5 -or $c.syn443 -ne 3 -or $c.targetSyn -ne 3 -or
    (Get-ObservationStatus $c) -ne 'measured') { throw 'route diagnostics' }
$empty = Measure-Routes ([byte[]]@()) @() @() '1.0.0.1' '1.0.0.2'
if ((Get-ObservationStatus $empty) -ne 'empty' -or !(Test-MissingControl @{counts=$empty}) -or
    !(Test-MissingControl @{counts=$c}) -or (Test-MissingControl @{status='busy'})) { throw 'baseline retry' }
# Regression: only 1.1.1.1 appeared in the first baseline of revision 5.
$partial = @{physicalTunnel=1;physicalBypass=0}
if (!(Test-MissingControl @{counts=$partial}) -or
    (Test-MissingControl @{counts=@{physicalTunnel=1;physicalBypass=1}}) -or
    (Get-RouteVerdict $partial $c) -ne 2) { throw 'partial baseline' }
$reversePartial = @{physicalTunnel=0;physicalBypass=1}
if (!(Test-MissingControl @{counts=$reversePartial}) -or
    (Get-RouteVerdict $reversePartial $c) -ne 2) { throw 'missing tunnel control' }
$unsupported = $bytes[0..107]
$unsupported[8] = 99
if ((Get-ObservationStatus (Measure-Routes $unsupported @() @() '1.0.0.1' '1.0.0.2')) -ne 'unsupported-link') { throw 'link type' }
if ((Get-ObservationStatus (Measure-Routes $bytes @() @() '1.0.0.1' '1.0.0.2' $probePorts)) -ne 'no-source-match') { throw 'source match' }
if ((Get-ObservationStatus (Measure-Routes $bytes @() @() '1.0.0.3' '1.0.0.4')) -ne 'no-target') { throw 'target match' }
$baseline = @{physicalTunnel=1;physicalBypass=1}
if ((Get-RouteVerdict $baseline $c) -ne 0 -or (Get-RouteVerdict $null $c) -ne 2 -or
    (Get-RouteVerdict $baseline $null) -ne 2) { throw 'route controls' }
$c.tunTunnel=0
if ((Get-RouteVerdict $baseline $c) -ne 2) { throw 'missing TUN packets' }
$c.physicalTunnel=1
if ((Get-RouteVerdict $null $c) -ne 1) { throw 'leak takes priority' }
$bytes[4]=0
Expect-Rejection { Measure-Routes $bytes @() @() '1.0.0.1' '1.0.0.2' }

# Confirm both destinations without relying on a captured SYN. Count only
# actual request data from known curl sockets on the direct and TUN paths.
$stream = [IO.MemoryStream]::new()
$writer = [IO.BinaryWriter]::new($stream)
$script:ifIndex=0
Add-Frame $writer 1 1 1 443 24 2 50000
Add-Frame $writer 101 1 2 443 16 1 50002
Add-Frame $writer 1 1 1 443 16 0 50001 # bare ACK with Ethernet padding
Add-Frame $writer 1 1 2 443 20 1 50001 # reset
Add-Frame $writer 1 1 1 443 24 1 51111 # unrelated socket
$directData = Measure-Routes ($stream.ToArray()) @('10.0.0.1') @() '1.0.0.1' '1.0.0.2' $probePorts
$writer.Dispose()
if ($directData.physicalTunnel -ne 1 -or $directData.physicalBypass -ne 1 -or $directData.data443 -ne 3 -or
    $directData.otherSocket -ne 1 -or $directData.syn443 -ne 0 -or (Test-MissingControl @{counts=$directData})) {
    throw 'direct TCP data'
}
$stream = [IO.MemoryStream]::new()
$writer = [IO.BinaryWriter]::new($stream)
$script:ifIndex=0
Add-Frame $writer 101 2 1 443 24 1 51111
Add-Frame $writer 101 2 2 443 24 1 50002
Add-Frame $writer 1 1 2 443 24 1 52222 # new socket opened by the core
Add-Frame $writer 1 1 1 443 16 0 52223
function Read-ActiveFixture {
    Measure-Routes ($stream.ToArray()) @('10.0.0.1') @('10.0.0.2') '1.0.0.1' '1.0.0.2' $probePorts -Connected
}
$missing = Read-ActiveFixture
if ($missing.tunTunnel -or (Get-RouteVerdict $directData $missing) -ne 2) { throw 'unrelated TUN traffic' }
Add-Frame $writer 228 2 1 443 24 1 50001
$activeData = Read-ActiveFixture
if ($activeData.targetSyn -ne 0 -or $activeData.targetData -ne 4 -or (Get-ObservationStatus $activeData) -ne 'measured' -or
    (Get-RouteVerdict $directData $activeData) -ne 0) { throw 'TCP data without SYN' }
Add-Frame $writer 1 1 1 443 24 1 52223
if ((Get-RouteVerdict $null (Read-ActiveFixture)) -ne 1) { throw 'physical data to protected IP' }
$writer.Dispose()
# The extra evidence supplements the capture. It cannot turn a missing packet into a pass.
if ($activeData.tunSourceIPv4 -ne 3) { throw 'TUN source count' }
$socket = Read-TraceSocket '192.0.2.1:50001:10.0.0.2' '192.0.2.1'
if ($socket.source -ne '10.0.0.2') { throw 'local source' }
$match = Get-TunSocketEvidence @('10.0.0.2') $socket.source '10.0.0.2'
$mismatch = Get-TunSocketEvidence @('10.0.0.2') $socket.source '10.0.0.1'
if (!$match.tunnelOnTun -or !$match.bypassOnTun -or $mismatch.bypassOnTun -or
    ($match | ConvertTo-Json) -match '10\.0\.' -or (Get-RouteVerdict $directData $activeData $match) -ne 0 -or
    (Get-RouteVerdict $directData $missing $match) -ne 2 -or (Get-RouteVerdict $directData $activeData $mismatch) -ne 2 -or
    (Get-RouteVerdict $null @{physicalTunnel=1} $mismatch) -ne 1) { throw 'TUN socket evidence' }
$adapter = @{InterfaceGuid='{12345678-1000-1100-1000-123456789012}'}
if ((Get-TunComponentMatch @{code=0;output='{"id":"12345678-1000-1100-1000-123456789012"}'} $adapter) -ne 'guid' -or
    (Get-TunComponentMatch @{code=0;output='{"alias":"Splitway-Rules"}'} $adapter) -ne 'name' -or
    (Get-TunComponentMatch @{code=0;output='{"alias":"Splitway-Rules2"}'} $adapter) -ne 'unmatched' -or
    (Get-TunComponentMatch @{code=1;output='fixture-secret'} $adapter) -ne 'unavailable') { throw 'component identification' }
$socket = Read-TraceSocket '192.0.2.1:50001' '192.0.2.1'
if ($socket.port -ne 50001 -or $socket.destination -ne '192.0.2.1') { throw 'curl socket' }
Expect-Rejection { Read-TraceSocket '192.0.2.1:50001' '192.0.2.2' }
Expect-Rejection { Read-TraceSocket '192.0.2.1:65536' '' }
Expect-Rejection { Read-TraceSocket '192.0.2.1:0' '' }
Expect-Rejection { Read-TraceSocket '192.0.2.1' '' }

# In the focused control, the only listed address must be the tunnel target.
function Invoke-Rpc($Method,$Params) {
    if ($Params.id -ne 'fixture') { throw 'unexpected list' }
    if ($Method -eq 'rules.list.save') {
        if ($Params.version -ne '2' -or $Params.rules.Count -ne 1 -or $Params.rules[0].kind -ne 'ip' -or
            $Params.rules[0].value -ne '1.1.1.1') { throw 'unexpected control rule' }
        $script:saved = $Params.rules
    } elseif ($Method -eq 'rules.list.get') {
        if ($badReadback) { return @{rules=@()} }
        return @{rules=$saved}
    } else { throw 'unexpected control RPC' }
}
$badReadback=$false
Set-RouteControl @{id='fixture';version='2'}
$badReadback=$true
Expect-Rejection { Set-RouteControl @{id='fixture';version='2'} }

# No real requests. Each of the four controls is independently checked.
function Get-Trace([switch]$Bypass,[string]$Pin) {
    $script:traceCalls++
    if ([bool]$Bypass -ne ($traceCalls -in 2,3)) { throw 'order' }
    if ($traceCalls -eq 3 -and $Pin -ne '192.0.2.1') { throw 'missing pin' }
    $dest = if ($Bypass) { '192.0.2.1' } else { '1.1.1.1' }
    if ($traceCalls -eq $badDestination) { $dest='192.0.2.2' }
    $address = if ($traceCalls -eq $badAddress) { '192.0.2.3' } else { '192.0.2.4' }
    return @{destination=$dest;address=$address;bytes=100;port=(50000+$traceCalls)}
}
$traceCalls=$badDestination=$badAddress=0
$pair = Get-DirectControls
if (($pair.ports['1.1.1.1'] -join ',') -ne '50001,50004' -or
    ($pair.ports['192.0.2.1'] -join ',') -ne '50002,50003') { throw 'baseline socket pairs' }
if ($traceCalls -ne 4 -or $pair.direct.bytes -ne 100 -or $pair.control.destination -ne '192.0.2.1') { throw 'paired control' }
$traceCalls=0
$badDestination=3
Expect-Rejection { Get-DirectControls }
$traceCalls=$badDestination=0
$badAddress=4
Expect-Rejection { Get-DirectControls }

# Only the wrapper functions were loaded. No executable can be called here.
function Start-Sleep { param([int]$Milliseconds) }
$work='C:\synthetic'
$id='fixture'
$activeEtl=''
$stops=$starts=0
function Invoke-Monitor([string]$Tool,[string]$Options) {
    if ($Options -eq 'query -ets') {
        $script:queries++
        if ($queryError) { return @{code=5;output='fixture-secret'} }
        if ($busy -or ($stale -and $queries -eq 1)) { return @{code=0;output="Other session`r`n  PktMon   Trace"} }
        return @{code=0;output='Other session'}
    }
    if ($Options -like 'start *') { $script:monitorOptions=$Options; $script:starts++; return @{code=0;output=''} }
    if ($Options -eq 'status' -or $Options -eq 'query PktMon -ets') {
        $script:ownerChecks++
        if ($Options -eq 'status' -and $statusFailed) { return @{code=1;output=''} }
        if ($ownerFailed) { return @{code=2;output=$activeEtl} }
        if ($foreign) { return @{code=0;output=$foreign} }
        return @{code=0;output=('File: "' + $activeEtl + '"')}
    }
    if ($Options -eq 'stop') { $script:stops++; return @{code=0;output=''} }
    throw 'unexpected monitor command'
}
$queries=$ownerChecks=0
$busy=$true
Expect-Rejection { Start-CheckedObservation 'before-1' }
if ($queries -ne 3 -or $starts -or $activeEtl -or $report.captureUnavailable.status -ne 'busy') { throw 'busy capture touched' }
$busy=$false
$queryError=$true
Expect-Rejection { Start-CheckedObservation 'before-1' }
if ($starts -or $activeEtl -or $observation.status -ne 'query-failed' -or $observation.queryExit -ne 5 -or
    ($observation | ConvertTo-Json) -match 'fixture-secret') { throw 'unknown capture touched' }
$queryError=$false
$queries=0
$stale=$true
Start-CheckedObservation 'before-1'
if ($queries -ne 2 -or $observation.firstStatus -ne 'busy' -or $observation.status -ne 'recording') { throw 'stale session' }
$stale=$false
if ($ownerChecks -ne 1 -or $starts -ne 1 -or !$activeEtl -or $monitorOptions -notlike '*--log-mode circular *') { throw 'mock start' }
$firstEtl=$activeEtl
$foreign=$activeEtl+'.other'
Expect-Rejection { Stop-Observation }
if ($stops -or !$activeEtl) { throw 'foreign capture stopped' }
$foreign=''
$statusFailed=$true
$ownerFailed=$true
Expect-Rejection { Stop-Observation }
if ($stops -or !$activeEtl) { throw 'failed ownership check ignored' }
$ownerFailed=$false
Stop-Observation
Stop-Observation
if ($stops -ne 1 -or $activeEtl) { throw 'owned capture not stopped exactly once' }
$statusFailed=$false
$TraceTun=$true
Start-CheckedObservation 'before-2'
if ($monitorOptions -notlike '*--comp nics *') { throw 'direct capture mode' }
if ($starts -ne 2 -or $monitorOptions -notlike '*--log-mode circular *' -or $activeEtl -eq $firstEtl) { throw 'second file-backed control' }
Stop-Observation
if ($stops -ne 2 -or $activeEtl) { throw 'second capture stop' }
Start-CheckedObservation 'active'
if ($monitorOptions -notlike '*--comp all *' -or $observation.components -ne 'all') { throw 'diagnostic capture mode' }
Stop-Observation
$TraceTun=$false
Start-CheckedObservation 'active'
if ($monitorOptions -notlike '*--comp nics *' -or $observation.components -ne 'nics') { throw 'default capture mode' }
Stop-Observation
# No traffic can be sent after an unverified start. A second start is blocked.
$foreign='unrelated.etl'
Expect-Rejection { Start-CheckedObservation 'active' }
Expect-Rejection { Start-CheckedObservation 'another' }
Expect-Rejection { Stop-Observation }
if (!$activeEtl -or $starts -ne 5 -or $stops -ne 4) { throw 'unowned capture state' }
Write-Host 'PASS 011-client synthetic evidence and ownership guards'
