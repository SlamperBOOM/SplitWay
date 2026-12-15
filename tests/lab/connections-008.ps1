# Windows PowerShell 5.1. Dedicated, clean Hyper-V guest only.
# Child of the 008 coordinator. All application data stays in memory.
[CmdletBinding()]
param(
    [switch]$VM,
    [string]$LabRoot,
    [string]$ResultsDirectory,
    [ValidateSet('Proxy','Subscription','Failover')][string]$Stage
)
$ErrorActionPreference = 'Stop'
$WarningPreference = 'SilentlyContinue'
$ProgressPreference = 'SilentlyContinue'
. ([IO.Path]::Combine($PSScriptRoot,'diagnostic-008.ps1'))
$passed = $failed = 0
$incomplete = $false
$step = 'prepare'
$state = 'unknown'
$item = 0
$script:owned = @()
$script:imported = @()
$script:restore = @()
$script:subId = $script:policyId = ''
$script:pipe = $script:probe = $null
$events = [Collections.ArrayList]::new()
$clock = [Diagnostics.Stopwatch]::StartNew()
$canClean = $false
$proxyTypes = @('vless','vmess','trojan','shadowsocks','hysteria2')
$policyName = '008 lab ' + [guid]::NewGuid().ToString('N')

# Only fixed labels, counters, timings and allowlisted states reach the log.
function Write-Check([string]$Line) {
    [IO.File]::AppendAllText($log, $Line + [Environment]::NewLine, [Text.Encoding]::ASCII)
}
function Assert-Check([string]$Label, [bool]$Ok) {
    $script:step = $Label
    if (!$Ok) { throw 'CHECK' }
    $script:passed++
    Write-Check "PASS $Label item=$item"
}
function Missing([string]$Label) {
    $script:incomplete = $true
    Write-Check "INCOMPLETE $Label item=$item"
}
function Record-Failure([string]$Label) {
    $script:failed++
    try { Write-Check "FAIL $Label item=$item lastState=$state" } catch {}
}

function Close-Channel {
    if ($script:pipe) {
        $script:pipe.Dispose()
        $script:pipe = $null
    }
}
function Open-Channel {
    $script:pipe = [IO.Pipes.NamedPipeClientStream]::new('.', 'Splitway', [IO.Pipes.PipeDirection]::InOut, [IO.Pipes.PipeOptions]::Asynchronous)
    try {
        $script:pipe.Connect(10000)
        $script:writer = [IO.StreamWriter]::new($script:pipe)
        $script:writer.AutoFlush = $true
        $script:reader = [IO.StreamReader]::new($script:pipe)
        if ((Invoke-Service 'hello' @{clientVersion='lab-008'}).serviceVersion -ne '1.0.1') { throw 'BUILD' }
    } catch { Close-Channel; throw 'CHANNEL' }
}
# Do not log IPC text. Even a transport error can include the subscription host.
function Get-RpcDiagnostic($ErrorInfo) {
    if ($ErrorInfo.code -isnot [string]) { return 'UNKNOWN' }
    switch -CaseSensitive ($ErrorInfo.code) {
        'BAD_REQUEST' { return 'BAD_REQUEST' }
        'INTERNAL' { return 'INTERNAL' }
        'NOT_FOUND' { return 'NOT_FOUND' }
        'SUBSCRIPTION_FETCH_FAILED' {
            $detail = 'UNKNOWN'
            if ($ErrorInfo.message -is [string]) { $detail = Get-FetchDiagnostic $ErrorInfo.message }
            return "SUBSCRIPTION_FETCH_FAILED $detail"
        }
        default { return 'UNKNOWN' }
    }
}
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
function Invoke-Service([string]$Method, $Params, [switch]$ExpectRejection) {
    $req = @{v=1; id=[guid]::NewGuid().ToString('N'); method=$Method}
    if ($null -ne $Params) { $req.params = $Params }
    $ms = if ($Method -in 'subscription.add','subscription.refresh','session.disconnect') { 30000 } else { 12000 }
    $rpcStart = $clock.ElapsedMilliseconds
    $until = $rpcStart + $ms
    $failure = 'WRITE'
    try {
        $sent = $writer.WriteLineAsync(($req | ConvertTo-Json -Compress -Depth 8))
        if (!$sent.Wait(5000)) { $failure = 'WRITE_TIMEOUT'; throw 'WRITE' }
        while ($true) {
            $failure = 'READ'
            $left = [int]($until - $clock.ElapsedMilliseconds)
            if ($left -le 0) { $failure = 'READ_TIMEOUT'; throw 'TIMEOUT' }
            $line = $reader.ReadLineAsync()
            if (!$line.Wait($left)) { $failure = 'READ_TIMEOUT'; throw 'READ' }
            if (!$line.Result) { $failure = 'PIPE_CLOSED'; throw 'READ' }
            $failure = 'DECODE'
            $msg = $line.Result | ConvertFrom-Json
            if ($msg.event -in 'session.state','session.failover') {
                if ($events.Count -ge 512) { $failure = 'EVENT_LIMIT'; throw 'EVENT_LIMIT' }
                [void]$events.Add(@{kind=$msg.event; data=$msg.data; ms=$clock.ElapsedMilliseconds})
            }
            if ($msg.id -eq $req.id) { break }
        }
        if ($ExpectRejection) { return $msg }
        if ($msg.error) {
            $failure = 'RPC UNKNOWN'
            $failure = 'RPC ' + (Get-RpcDiagnostic $msg.error)
            throw 'RPC'
        }
        return $msg.result
    } catch {
        Close-Channel
        $script:step += " rpc=$Method category=$failure ms=$($clock.ElapsedMilliseconds - $rpcStart)"
        throw 'SERVICE'
    }
}
function Get-Session {
    $s = Invoke-Service 'session.status'
    if ($s.state -notin 'Disconnected','Connecting','Connected','Reconnecting','Failed') { throw 'STATE' }
    $script:state = $s.state
    return $s
}
function Connect-Test([string]$ProfileId, [int]$Limit = 45000, [string]$BackupId) {
    $script:step = 'connect'
    if ($script:owned.Count -or (Get-Session).state -ne 'Disconnected') { throw 'BUSY' }
    $script:owned = @($ProfileId)
    if ($BackupId) { $script:owned += $BackupId }
    $events.Clear()
    $start = $clock.ElapsedMilliseconds
    $null = Invoke-Service 'session.connect' @{profileId=$ProfileId}
    do {
        $s = Get-Session
        if ($s.state -in 'Connected','Failed','Disconnected') { break }
        Start-Sleep -Milliseconds 150
    } while ($clock.ElapsedMilliseconds - $start -lt $Limit)
    $elapsed = $clock.ElapsedMilliseconds - $start
    $connected = $s.state -eq 'Connected' -and $s.profileId -eq $ProfileId -and $elapsed -le $Limit
    $label = "connect ms=$elapsed"
    if (!$connected) {
        # A failed attempt can become Disconnected before the next status poll.
        # The manager preserves lastError and emits a separate Failed event.
        $statusError = $eventError = 'NONE'
        if ($s.profileId -eq $ProfileId) { $statusError = Get-ConnectDiagnostic $s.lastError }
        foreach ($ev in $events) {
            if ($ev.kind -ne 'session.state' -or $ev.data.profileId -ne $ProfileId) { continue }
            if ($ev.data.state -eq 'Connecting') { $eventError = 'NONE' }
            if ($ev.data.state -eq 'Failed') { $eventError = Get-ConnectDiagnostic $ev.data.error }
        }
        $label += " statusError=$statusError eventError=$eventError"
    }
    Assert-Check $label $connected
    return $s
}
function Disconnect-Test {
    if (!$script:owned.Count) { return }
    $script:step = 'disconnect'
    $s = Get-Session
    if ($s.state -ne 'Disconnected') {
        if (!$s.profileId -or $s.profileId -notin $script:owned) { throw 'FOREIGN_SESSION' }
        $null = Invoke-Service 'session.disconnect'
    }
    Assert-Check 'disconnected' ((Get-Session).state -eq 'Disconnected')
    $script:owned = @()
}

# Launch bounded probes without a shell or any service-provided arguments.
# The same IPv4 source must work before treating a failed bound request as evidence.
function Start-Probe([string]$Mode) {
    if ($script:probe) { throw 'PROBE_BUSY' }
    $psi = [Diagnostics.ProcessStartInfo]::new()
    $psi.UseShellExecute = $false
    $psi.CreateNoWindow = $true
    $psi.RedirectStandardOutput = $psi.RedirectStandardError = $true
    if ($Mode -eq 'Ping') {
        $psi.FileName = [IO.Path]::Combine([Environment]::SystemDirectory,'ping.exe')
        $psi.Arguments = "-4 -n 2 -w 1000 -S $source 9.9.9.9"
    } elseif ($Mode -eq 'Direct204') {
        # Same public URL as singbox.TestURL. Discard the body and never follow redirects.
        $psi.FileName = [IO.Path]::Combine([Environment]::SystemDirectory,'curl.exe')
        $psi.Arguments = '-q -4 -s --noproxy * --max-time 5 -o NUL -w "%{http_code}" https://www.gstatic.com/generate_204'
    } else {
        $psi.FileName = [IO.Path]::Combine([Environment]::SystemDirectory,'curl.exe')
        $target = if ($Mode -eq 'Bypass') { 'www.cloudflare.com' } else { '1.1.1.1' }
        $argsText = if ($Mode -eq 'Bound') { "--interface $source --max-time 2" } else { '--max-time 8' }
        $psi.Arguments = "-q -4 -s --noproxy * --fail $argsText https://$target/cdn-cgi/trace"
    }
    $script:probe = [Diagnostics.Process]::Start($psi)
    $script:stdout = $probe.StandardOutput.ReadToEndAsync()
    $script:stderr = $probe.StandardError.ReadToEndAsync()
}
function Stop-Probe {
    if ($script:probe) {
        try {
            if (!$probe.HasExited) {
                $probe.Kill()
                if (!$probe.WaitForExit(3000)) { throw 'PROBE_STOP' }
            }
        } finally { $probe.Dispose(); $script:probe = $null }
    }
}
function Complete-Probe {
    try {
        if (!$probe.WaitForExit(11000)) { throw 'PROBE_TIMEOUT' }
        $code = $probe.ExitCode
        if (!$stdout.Wait(1000) -or !$stderr.Wait(1000)) { throw 'PROBE_IO' }
        $ip = ''
        if ($stdout.Result -match '(?m)^ip=((?:\d{1,3}\.){3}\d{1,3})\s*$') { $ip = [ipaddress]::Parse($Matches[1]).ToString() }
        return @{code=$code; ip=$ip; reply=($stdout.Result -match '\bTTL=\d+'); http204=($code -eq 0 -and $stdout.Result -ceq '204')}
    } finally { Stop-Probe }
}
function Get-ExitIP([string]$Mode = 'Tunnel') {
    Start-Probe $Mode
    $r = Complete-Probe
    if ($r.code -ne 0 -or !$r.ip) { $script:step += " curl=$($r.code)"; throw 'TRACE' }
    return $r.ip
}
function Confirm-Tunnel([string]$Label, [string]$ExpectedProfile = $script:owned[0]) {
    $script:step = $Label
    $ip = Get-ExitIP
    $current = Get-Session
    Assert-Check $Label ($ip -ne $baseline -and $current.state -eq 'Connected' -and $current.profileId -eq $ExpectedProfile)
}
function Confirm-Blocked([string]$Label) {
    $r = Complete-Probe
    # Invalid binding, unsupported option, TLS error etc. are not a blocked connection.
    Assert-Check "$Label curl=$($r.code)" ($r.code -in 7,28 -and !$r.ip)
}
function Read-Fixture([string]$Name) {
    $file = [IO.FileInfo]::new([IO.Path]::Combine($LabRoot,$Name))
    if (!$file.Exists -or $file.Length -gt 1048576) { throw 'FIXTURE' }
    [IO.File]::ReadAllLines($file.FullName) | ForEach-Object { $_.Trim() } | Where-Object { $_ -and !$_.StartsWith('#') }
}
function New-TestPolicy {
    $script:step = 'create temporary blacklist'
    $pol = Invoke-Service 'policy.save' @{name=$policyName; mode='blacklist'}
    if (!$pol.id -or $pol.id -in $originalPolicies -or $pol.name -ne $policyName) { throw 'POLICY' }
    $script:policyId = $pol.id
    return $pol
}

# Only a unique engine started by this instance of the installed service for
# this test session is eligible. No system firewall edits or image-wide kills.
function Stop-TestEngine([string]$Engine) {
    $image = [IO.Path]::Combine($install,'engines',$Engine,"$Engine.exe")
    $core = [IO.Path]::Combine($install,'engines','sing-box','splitway-core.exe')
    if ($Engine -eq 'sing-box' -and [IO.File]::Exists($core)) { $image = $core }
    $filter = "Name='$([IO.Path]::GetFileName($image))' AND ParentProcessId=$servicePid"
    $children = @(Get-CimInstance Win32_Process -Filter $filter -OperationTimeoutSec 5 | Where-Object {
        $_.ExecutablePath -eq $image -and ($Engine -ne 'openvpn' -or $_.CommandLine -match '--management-hold')
    })
    if (!$children.Count) { return $false }
    if ($children.Count -ne 1 -or $children[0].CreationDate -lt $started) { throw 'ENGINE' }
    $p = [Diagnostics.Process]::GetProcessById($children[0].ProcessId)
    try {
        $null = $p.Handle
        if ($p.Path -ne $image -or [Math]::Abs(($p.StartTime - $children[0].CreationDate).TotalMilliseconds) -gt 10) { throw 'OWNER' }
        $p.Kill()
        if (!$p.WaitForExit(2500)) { throw 'EXIT' }
    } finally { $p.Dispose() }
    return $true
}

function Test-Budget([int]$Remaining) {
    if ($clock.Elapsed.TotalSeconds -lt 900) { return $true }
    Missing "stage time budget untested=$Remaining"
    return $false
}

# A separate sing-box instance measures HTTPS through the imported outbound
# before session.connect. No latency outcome can replace the actual tunnel test.
function Write-ProxyControl([string]$ProfileId) {
    $script:step = 'proxy HTTPS control'
    if ((Get-Session).state -ne 'Disconnected') { throw 'BUSY' }
    Start-Probe 'Direct204'
    $direct = Complete-Probe
    $values = (Invoke-Service 'profile.latency').results
    $entry = $values.$ProfileId
    $result = 'UNAVAILABLE'
    if ($entry.via -ceq 'proxy') {
        if ($entry.noAnswer -eq $true) { $result = 'NO_ANSWER' }
        elseif (($entry.rttMs -is [int] -or $entry.rttMs -is [long]) -and $entry.rttMs -gt 0) {
            $result = "ANSWER rttMs=$($entry.rttMs)"
        }
    }
    Write-Check "INFO proxy HTTPS direct204=$($direct.http204) viaProxy=$result item=$item"
}

function Test-Proxies {
    $script:step = 'read proxy links'
    $links = @(Read-Fixture 'proxy-links.txt')
    Assert-Check "proxy inputs count=$($links.Count)" ($links.Count -gt 0)
    $policy = New-TestPolicy
    $script:step = 'configure bypass'
    $snapshot = Invoke-Service 'rules.list.get' @{id=$policy.listId}
    $rule = @{kind='domain'; value='www.cloudflare.com'; comment='008 temporary'}
    $null = Invoke-Service 'rules.list.save' @{id=$snapshot.id; version=[string]$snapshot.version; rules=@($rule)}
    $readback = Invoke-Service 'rules.list.get' @{id=$policy.listId}
    Assert-Check 'blacklist saved' ($readback.rules.Count -eq 1 -and $readback.rules[0].value -eq $rule.value)
    foreach ($link in $links) {
        if (!(Test-Budget ($links.Count - $item))) { return }
        $script:item++
        $script:step = 'import proxy'
        $p = (Invoke-Service 'profile.import' @{content=$link; sourceName="proxy-link-$item.txt"}).profile
        if (!$p.id -or $p.id -in $originalIds -or $p.id -in $script:imported) { throw 'IMPORT' }
        $script:imported += $p.id
        Assert-Check 'proxy imported' ($p.protocol -in $proxyTypes)
        $edit = (Invoke-Service 'profile.update' @{id=$p.id; killSwitch=$true; policyId=$policy.id}).profile
        Assert-Check 'kill switch and blacklist' ($edit.killSwitch -and $edit.policyId -eq $policy.id)
        Write-ProxyControl $p.id
        $null = Connect-Test $p.id 10000
        Confirm-Tunnel 'proxy egress'
        $script:step = 'blacklisted egress'
        Assert-Check $step ((Get-ExitIP 'Bypass') -eq $baseline)
        $script:step = 'proxy physical source blocked'
        Start-Probe 'Bound'
        Confirm-Blocked $step

        $script:step = 'proxy engine recovery'
        $events.Clear()
        $t = $clock.ElapsedMilliseconds
        if (!(Stop-TestEngine 'sing-box')) { throw 'NO_ENGINE' }
        do {
            $s = Get-Session
            $drop = @($events | Where-Object { $_.data.state -eq 'Reconnecting' -and $_.data.profileId -eq $p.id })
            if ($drop.Count -and $s.state -eq 'Connected') { break }
            if ($s.state -in 'Failed','Disconnected') { break }
            Start-Sleep -Milliseconds 150
        } while ($clock.ElapsedMilliseconds - $t -lt 30000)
        $ms = $clock.ElapsedMilliseconds - $t
        Assert-Check "proxy reconnect ms=$ms" ($drop.Count -gt 0 -and $s.profileId -eq $p.id -and $s.state -eq 'Connected' -and $ms -le 30000)
        Confirm-Tunnel 'recovered proxy egress'
        Disconnect-Test
        $null = Invoke-Service 'profile.delete' @{id=$p.id}
        $script:imported = @()
    }
}

function Get-SubscriptionProfiles {
    Invoke-Service 'profile.list' | Where-Object { $_.subscriptionId -eq $script:subId }
}
function Test-Subscription {
    $script:step = 'read subscription'
    $lines = @(Read-Fixture 'subscription-url.txt')
    if ($lines.Count -ne 1 -or $lines[0] -notmatch '^https://') { throw 'INPUT' }
    $url = $lines[0]
    $script:step = 'plain HTTP refused'
    $bad = Invoke-Service 'subscription.add' @{url='http://invalid.example.invalid/sub'} -ExpectRejection
    if ($bad.result.subscription.id -and $bad.result.subscription.id -notin $originalSubs) { $script:subId = $bad.result.subscription.id }
    Assert-Check $step ($bad.error.code -eq 'BAD_REQUEST' -and !$script:subId)
    $script:step = 'add subscription'
    $sub = (Invoke-Service 'subscription.add' @{url=$url}).subscription
    if (!$sub.id -or $sub.id -in $originalSubs) { throw 'SUB' }
    $script:subId = $sub.id
    $listed = @(Invoke-Service 'subscription.list' | Where-Object { $_.id -eq $sub.id })
    $serialized = ConvertTo-Json -InputObject $listed -Compress -Depth 8
    Assert-Check 'subscription URL private' ($listed.Count -eq 1 -and !$serialized.Contains($url) -and $serialized -notmatch '"url(Ref)?"\s*:')
    $profiles = @(Get-SubscriptionProfiles)
    $ids = @($profiles | ForEach-Object { $_.id } | Sort-Object)
    $rejects = @($sub.rejected | Where-Object { $_ }).Count
    Assert-Check "subscription profiles=$($ids.Count) rejected=$rejects" ($ids.Count -gt 0 -and
        ($ids -join ',') -eq (($sub.profileIds | Sort-Object) -join ',') -and !@($ids | Where-Object { $_ -in $originalIds }).Count)
    foreach ($p in $profiles) {
        if (!(Test-Budget ($profiles.Count - $item))) { Missing 'subscription refresh not tested'; return }
        $script:item++
        Assert-Check 'linked proxy with kill switch' ($p.protocol -in $proxyTypes -and $p.killSwitch)
        $null = Connect-Test $p.id
        Confirm-Tunnel 'subscription egress'
        Disconnect-Test
    }
    $first = $profiles[0]
    $policy = New-TestPolicy
    $script:step = 'refresh settings'
    $null = Invoke-Service 'profile.update' @{id=$first.id; policyId=$policy.id; killSwitch=$false}
    $fresh = (Invoke-Service 'subscription.refresh' @{id=$sub.id}).subscription
    $after = @(Get-SubscriptionProfiles)
    $updated = @($after | Where-Object { $_.id -eq $first.id })
    Assert-Check 'refresh preserves IDs' ($fresh.id -eq $sub.id -and !$fresh.tlsChange -and
        (($after | ForEach-Object { $_.id } | Sort-Object) -join ',') -eq ($ids -join ','))
    Assert-Check 'refresh preserves settings' ($updated.Count -eq 1 -and $updated[0].policyId -eq $policy.id -and $updated[0].killSwitch -eq $false)
    # Restore protection before reconnecting.
    $null = Invoke-Service 'profile.update' @{id=$first.id; killSwitch=$true}
    $session = Connect-Test $first.id
    $script:step = 'live refresh'
    $events.Clear()
    $fresh = (Invoke-Service 'subscription.refresh' @{id=$sub.id}).subscription
    Start-Sleep -Seconds 3
    $now = Get-Session
    $interruptions = @($events | Where-Object { $_.kind -eq 'session.state' -and $_.data.state -ne 'Connected' })
    Assert-Check 'live refresh stable' ($fresh.id -eq $sub.id -and !$fresh.tlsChange -and $now.state -eq 'Connected' -and
        $now.profileId -eq $first.id -and $session.startedAt -and $now.startedAt -eq $session.startedAt -and !$interruptions.Count)
    Confirm-Tunnel 'live refresh egress'
    Disconnect-Test
    $script:step = 'delete subscription'
    $null = Invoke-Service 'subscription.delete' @{id=$sub.id; deleteProfiles=$true}
    $script:subId = ''
    $remaining = @(Invoke-Service 'subscription.list' | Where-Object { $_.id -eq $sub.id })
    $orphans = @(Invoke-Service 'profile.list' | Where-Object { $_.subscriptionId -eq $sub.id -or $_.id -in $ids })
    Assert-Check 'subscription and linked profiles deleted' (!$remaining.Count -and !$orphans.Count)
}

function Measure-Latency([string]$Phase) {
    $script:step = "latency $Phase"
    $start = $clock.ElapsedMilliseconds
    $values = (Invoke-Service 'profile.latency').results
    $elapsed = $clock.ElapsedMilliseconds - $start
    $missingIds = @($originalIds | Where-Object { !$values.$_ })
    Assert-Check "$Phase latency ms=$elapsed" (!$missingIds.Count -and $elapsed -le 6000)
    return $values
}
function Test-Failover {
    $script:step = 'physical ICMP control'
    Start-Probe 'Ping'
    $direct = Complete-Probe
    if ($direct.code -ne 0 -or !$direct.reply) { Missing "physical ICMP control exit=$($direct.code)" }
    $script:step = 'configure failover'
    $script:restore = @($primary,$backup)
    $b = (Invoke-Service 'profile.update' @{id=$backup.id; killSwitch=$true; failoverProfileId=''}).profile
    $a = (Invoke-Service 'profile.update' @{id=$primary.id; killSwitch=$true; failoverProfileId=$backup.id}).profile
    Assert-Check 'protected backup configured' ($a.killSwitch -and $b.killSwitch -and $a.failoverProfileId -eq $backup.id -and !$b.failoverProfileId)
    $before = Measure-Latency 'disconnected'
    $null = Connect-Test $primary.id 45000 $backup.id
    Confirm-Tunnel 'primary egress'
    $after = Measure-Latency 'connected'
    $lost = @($originalIds | Where-Object { !$before.$_.noAnswer -and $after.$_.noAnswer })
    $path = $after.($primary.id)
    Assert-Check 'latency responses preserved via tunnel' (!$lost.Count -and !$path.noAnswer -and $path.via -eq 'tunnel' -and (Get-Session).state -eq 'Connected')
    $script:step = 'physical ICMP blocked'
    Start-Probe 'Ping'
    $blocked = Complete-Probe
    if ($blocked.reply -or ($direct.reply -and $direct.code -eq 0)) {
        Assert-Check "physical ICMP blocked exit=$($blocked.code)" (!$blocked.reply -and $blocked.code -eq 1)
    }

    $script:step = 'primary engine outage'
    $events.Clear()
    if (!(Stop-TestEngine 'openvpn')) { throw 'PRIMARY' }
    $until = $clock.ElapsedMilliseconds + 150000
    $stops = 0
    $primaryProbe = $backupProbe = $false
    $switchTime = $null
    do {
        $s = Get-Session
        if ($s.state -in 'Failed','Disconnected') { break }
        if ($s.profileId -eq $primary.id) {
            if ($s.state -eq 'Reconnecting') {
                if (!$primaryProbe) {
                    Start-Probe 'Bound'
                    $primaryProbe = $true
                }
                # Hold the primary down only until failover. Each retry starts
                # a new service-owned process, never stop an unrelated client.
                if ($stops -lt 3 -and (Stop-TestEngine 'openvpn')) { $stops++ }
            }
        } elseif ($s.profileId -eq $backup.id) {
            if ($null -eq $switchTime) {
                $switchTime = $clock.ElapsedMilliseconds
                if ($probe) {
                    Confirm-Blocked 'reconnecting physical source blocked'
                    # The backup may have finished connecting while we waited.
                    $s = Get-Session
                }
                if ($s.state -eq 'Reconnecting' -and $s.profileId -eq $backup.id) {
                    Start-Probe 'Bound'
                    $backupProbe = $true
                }
            }
            if ($s.state -eq 'Connected') { break }
        } else { throw 'OTHER' }
        if ($probe -and $probe.HasExited -and !$backupProbe) { Confirm-Blocked 'reconnecting physical source blocked' }
        if ($null -ne $switchTime -and $clock.ElapsedMilliseconds - $switchTime -gt 15000) { break }
        Start-Sleep -Milliseconds 100
    } while ($clock.ElapsedMilliseconds -lt $until)
    $observed = $clock.ElapsedMilliseconds
    if ($probe) {
        if ($backupProbe) { Confirm-Blocked 'switch physical source blocked' }
        else { Confirm-Blocked 'reconnecting physical source blocked' }
    }
    if (!$primaryProbe) { Missing 'no primary outage probe window' }
    if (!$backupProbe) { Missing 'no backup transition probe window' }
    $failovers = @($events | Where-Object { $_.kind -eq 'session.failover' })
    Assert-Check 'single primary to backup event' ($failovers.Count -eq 1 -and $failovers[0].data.from -eq $primary.id -and $failovers[0].data.to -eq $backup.id)
    $attempts = @($events | Where-Object {
        $_.data.state -eq 'Reconnecting' -and $_.data.profileId -eq $primary.id -and $_.ms -le $failovers[0].ms
    } | ForEach-Object { $_.data.attempt })
    Assert-Check "three primary attempts count=$($attempts.Count) stopped=$stops" (($attempts -join ',') -eq '1,2,3')
    # Events and status replies share the pipe but have separate send queues.
    # Start the clock at the earliest observable indication of the switch.
    $ms = $observed - [Math]::Min([long]$switchTime, [long]$failovers[0].ms)
    Assert-Check "backup connected ms=$ms" ($s.state -eq 'Connected' -and $s.profileId -eq $backup.id -and $ms -le 15000)
    Confirm-Tunnel 'backup egress' $backup.id
    Disconnect-Test
}

function Invoke-Cleanup([string]$Label, [scriptblock]$Action) {
    try {
        if (!$script:pipe) { Open-Channel }
        & $Action
    } catch { Record-Failure "cleanup $Label" }
}
function Restore-Stage {
    Invoke-Cleanup 'disconnect' { Disconnect-Test }
    foreach ($old in $script:restore) {
        Invoke-Cleanup 'profile settings' {
            $null = Invoke-Service 'profile.update' @{id=$old.id; killSwitch=[bool]$old.killSwitch; failoverProfileId=[string]$old.failoverProfileId}
        }
    }
    if ($script:subId) {
        Invoke-Cleanup 'subscription' {
            $null = Invoke-Service 'subscription.delete' @{id=$script:subId; deleteProfiles=$true}
        }
    }
    foreach ($createdId in $script:imported) {
        Invoke-Cleanup 'imported profile' { $null = Invoke-Service 'profile.delete' @{id=$createdId} }
    }
    if ($script:policyId) {
        Invoke-Cleanup 'policy and list' { $null = Invoke-Service 'policy.delete' @{id=$script:policyId} }
    }
    Invoke-Cleanup 'verify state' {
        $current = @(Invoke-Service 'profile.list')
        $policies = @(Invoke-Service 'policy.list' | ForEach-Object { $_.id } | Sort-Object)
        $subs = @(Invoke-Service 'subscription.list' | ForEach-Object { $_.id } | Sort-Object)
        $same = $current.Count -eq $original.Count -and ($policies -join ',') -eq ($originalPolicies -join ',') -and
            ($subs -join ',') -eq ($originalSubs -join ',') -and (Get-Session).state -eq 'Disconnected'
        foreach ($old in $original) {
            $now = @($current | Where-Object { $_.id -eq $old.id })
            if ($now.Count -ne 1 -or $now[0].policyId -ne $old.policyId -or $now[0].killSwitch -ne $old.killSwitch -or
                [string]$now[0].failoverProfileId -ne [string]$old.failoverProfileId) { $same = $false }
        }
        Assert-Check 'original profiles policies subscriptions and disconnected state restored' $same
    }
    try { Assert-Check 'direct egress restored' ((Get-ExitIP) -eq $baseline) } catch { Record-Failure 'cleanup direct egress' }
}
function Get-Verdict {
    if ($failed) { return 1 }
    if ($incomplete -or !$passed) { return 2 }
    return 0
}

# Entry point. Never run guest operations when loaded by the fixture tests.
try {
    if (!$VM -or !$Stage -or !$LabRoot -or !$ResultsDirectory -or ![IO.Directory]::Exists($ResultsDirectory)) { throw 'ARGS' }
    $log = [IO.Path]::Combine($ResultsDirectory,"connections-$Stage.txt")
    $out = [IO.File]::Open($log,[IO.FileMode]::CreateNew,[IO.FileAccess]::Write,[IO.FileShare]::Read)
    $out.Dispose()
} catch { Write-Host '008 connections invalid arguments or output'; exit 1 }
try {
    Write-Check "008 $Stage Candidate 1.0.1 IPv4 only"
    $step = 'Windows PowerShell 5.1 elevated standalone Win11 Hyper-V guest required'
    $principal = [Security.Principal.WindowsPrincipal]::new([Security.Principal.WindowsIdentity]::GetCurrent())
    if (!$principal.IsInRole([Security.Principal.WindowsBuiltInRole]::Administrator) -or
        $PSVersionTable.PSVersion.Major -ne 5 -or $PSVersionTable.PSVersion.Minor -ne 1 -or
        $env:PROCESSOR_ARCHITECTURE -ne 'AMD64') { throw 'HOST' }
    $machine = Get-CimInstance Win32_ComputerSystem -OperationTimeoutSec 15
    $os = Get-CimInstance Win32_OperatingSystem -OperationTimeoutSec 15
    if ($machine.Model -ne 'Virtual Machine' -or $machine.Manufacturer -ne 'Microsoft Corporation' -or
        $machine.PartOfDomain -or $os.ProductType -ne 1 -or [int]$os.BuildNumber -lt 22000) { throw 'VM' }
    $step = 'lab root and tools'
    if ($LabRoot -notmatch '^(\\\\|[A-Za-z]:\\)' -or ![IO.Directory]::Exists($LabRoot)) { throw 'LAB' }
    foreach ($tool in 'curl.exe','ping.exe') {
        if (![IO.File]::Exists([IO.Path]::Combine([Environment]::SystemDirectory,$tool))) { throw 'TOOL' }
    }
    $step = 'installed service'
    $install = [IO.Path]::Combine([Environment]::GetFolderPath('ProgramFiles'),'Splitway')
    $svc = Get-CimInstance Win32_Service -Filter "Name='splitway-svc'" -OperationTimeoutSec 15
    $servicePid = [int]$svc.ProcessId
    if ($svc.State -ne 'Running' -or $servicePid -le 0 -or
        (Get-Process -Id $servicePid).Path -ne [IO.Path]::Combine($install,'splitway-svc.exe')) { throw 'SERVICE' }
    Open-Channel
    Assert-Check 'service version and idle session' ((Get-Session).state -eq 'Disconnected')
    $step = 'test profiles'
    $original = @(Invoke-Service 'profile.list')
    $originalIds = @($original | ForEach-Object { $_.id })
    $originalPolicies = @(Invoke-Service 'policy.list' | ForEach-Object { $_.id } | Sort-Object)
    $originalSubs = @(Invoke-Service 'subscription.list' | ForEach-Object { $_.id } | Sort-Object)
    $primary = $original | Where-Object { $_.protocol -eq 'openvpn' }
    $backup = $original | Where-Object { $_.protocol -eq 'amneziawg' }
    Assert-Check 'two dedicated test profiles' ($original.Count -eq 2 -and $primary.id -and $backup.id -and !$originalSubs.Count)
    $step = 'physical IPv4 baseline'
    $baseline = Get-ExitIP
    if ($Stage -ne 'Subscription') {
        $route = Get-NetRoute -DestinationPrefix '0.0.0.0/0' | Where-Object {
            $_.InterfaceAlias -notin 'Splitway-Rules','Splitway-OpenVPN','Splitway-AmneziaWG'
        } | Sort-Object { $_.RouteMetric + $_.InterfaceMetric } | Select-Object -First 1
        $source = (Get-NetIPAddress -InterfaceIndex $route.InterfaceIndex -AddressFamily IPv4 -AddressState Preferred |
            Where-Object { !$_.SkipAsSource } | Select-Object -First 1).IPAddress
        if ($source -notmatch '^(?:\d{1,3}\.){3}\d{1,3}$') { throw 'SOURCE' }
        Start-Probe 'Bound'
        $control = Complete-Probe
        if ($control.code -or $control.ip -ne $baseline) { Missing "physical source control curl=$($control.code)" }
        else { Assert-Check 'physical source control' $true }
    }
    if (!$incomplete) {
        $started = Get-Date
        $canClean = $true
        switch ($Stage) {
            Proxy        { Test-Proxies }
            Subscription { Test-Subscription }
            Failover     { Test-Failover }
        }
    }
} catch { Record-Failure $step }
finally {
    try { Stop-Probe } catch { Record-Failure 'cleanup probe' }
    if ($canClean) {
        try { Restore-Stage } catch { Record-Failure 'cleanup state' }
    }
    try { Close-Channel } catch { Record-Failure 'cleanup IPC' }
}
if (!$passed -and !$failed) { $incomplete = $true }
$summary = "008 $Stage PASS=$passed FAIL=$failed INCOMPLETE=$incomplete"
try { Write-Check $summary } catch { Write-Host '008 connections result unavailable'; exit 1 }
Write-Host $summary
exit (Get-Verdict)
