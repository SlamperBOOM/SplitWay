# Host-safe, synthetic IPC and probe fixtures. No guest entry point, processes,
# network calls, real links or service operations are loaded.
$ErrorActionPreference = 'Stop'
. ([scriptblock]::Create([IO.File]::ReadAllText([IO.Path]::Combine($PSScriptRoot,'diagnostic-008.ps1'))))
$source = [IO.Path]::Combine($PSScriptRoot,'connections-008.ps1')
$tokens = $errors = $null
$ast = [Management.Automation.Language.Parser]::ParseFile($source,[ref]$tokens,[ref]$errors)
if ($errors.Count) { throw 'connections-008.ps1 did not parse' }
foreach ($name in 'Assert-Check','Missing','Record-Failure','Get-Session','Connect-Test','Disconnect-Test',
    'Confirm-Tunnel','Confirm-Blocked','New-TestPolicy','Test-Budget','Write-ProxyControl','Test-Proxies','Get-SubscriptionProfiles',
    'Test-Subscription','Measure-Latency','Test-Failover','Invoke-Cleanup','Restore-Stage','Get-Verdict') {
    $def = $ast.Find({
        param($node)
        $node -is [Management.Automation.Language.FunctionDefinitionAst] -and $node.Name -eq $name
    },$true)
    if (!$def) { throw "Missing $name" }
    . ([scriptblock]::Create($def.Extent.Text))
}
function Write-Check([string]$Line) { $script:linesSeen += $Line }
function Start-Sleep { param([int]$Seconds,[int]$Milliseconds) }
function Read-Fixture([string]$Name) {
    if ($Name -eq 'subscription-url.txt') { return 'https://example.invalid/fixture-secret' }
    return 'fixture-secret'
}
function Get-ExitIP([string]$Mode) {
    if ($Mode -eq 'Bypass' -or $mock.session.state -eq 'Disconnected') { return $baseline }
    return 'other'
}
function Start-Probe([string]$Mode) { $script:probe = @{Mode=$Mode; HasExited=$true} }
function Complete-Probe {
    $ping = $probe.Mode -eq 'Ping'
    $https = $probe.Mode -eq 'Direct204'
    $script:probe = $null
    if ($https) {
        if ($mock.session.state -ne 'Disconnected') { throw 'probe outside idle state' }
        return @{http204=($case -ne 'direct-unavailable')}
    }
    if ($ping) {
        if ($mock.session.state -eq 'Disconnected' -and $case -ne 'no-control') { return @{code=0; reply=$true} }
        return @{code=1; reply=$false}
    }
    if ($case -eq 'leak') { return @{code=0; ip='direct'} }
    if ($case -eq 'invalid-bind') { return @{code=45} }
    return @{code=7}
}
function Stop-TestEngine([string]$Engine) {
    if ($Engine -eq 'sing-box') {
        [void]$events.Add(@{kind='session.state'; data=@{profileId='proxy'; state='Reconnecting'}})
        return $true
    }
    $mock.pending++
    if ($mock.pending -le 3) {
        $mock.session.state = 'Reconnecting'
        [void]$events.Add(@{kind='session.state'; ms=0; data=@{profileId='primary'; state='Reconnecting'; attempt=$mock.pending}})
    } else {
        $mock.session.profileId = 'backup'
        $to = if ($case -eq 'wrong-event') { 'invalid' } else { 'backup' }
        [void]$events.Add(@{kind='session.failover'; ms=0; data=@{from='primary'; to=$to}})
    }
    return $true
}
function Invoke-Service([string]$Method, $Params, [switch]$ExpectRejection) {
    switch ($Method) {
        'profile.list' { return $mock.profiles.Values }
        'session.connect' {
            if ($case -in 'connect-diagnostic','foreign-error','proxy-eof') {
                $id = if ($case -eq 'foreign-error') { 'unrelated' } else { $Params.profileId }
                $err = @{code='VERIFY_FAILED'; message='read tcp example.invalid/fixture-secret: i/o timeout'}
                if ($case -eq 'proxy-eof') { $err.message = 'EOF' }
                $other = @{code='AUTH_FAILED'; message='fixture-secret'}
                $mock.session = @{state='Disconnected'; profileId=$id; lastError=$err}
                [void]$events.Add(@{kind='session.state'; data=@{profileId=$Params.profileId; state='Connecting'}})
                [void]$events.Add(@{kind='session.state'; data=@{profileId=$id; state='Failed'; error=$err}})
                [void]$events.Add(@{kind='session.state'; data=@{profileId='unrelated'; state='Failed'; error=$other}})
                return
            }
            $mock.session = @{state='Connected'; profileId=$Params.profileId; startedAt='initial'}
        }
        'session.status' {
            if ($mock.session.profileId -eq 'backup') {
                $mock.polls++
                if ($mock.polls -gt 1) { $mock.session.state = 'Connected' }
            }
            return $mock.session.Clone()
        }
        'session.disconnect' { $mock.session = @{state='Disconnected'} }
        'policy.list' { return $mock.policies.Values }
        'policy.save' {
            if ($Params.id -or $Params.mode -ne 'blacklist') { throw 'policy overwrite' }
            $mock.policies.temp = @{id='temp'; name=$Params.name; listId='list'}
            return $mock.policies.temp
        }
        'rules.list.get' {
            if ($Params.id -ne 'list') { throw 'wrong list' }
            return @{id='list'; version='v'; rules=$mock.rules}
        }
        'rules.list.save' {
            if ($Params.id -ne 'list' -or $Params.version -ne 'v') { throw 'stale edit' }
            $mock.rules = $Params.rules
        }
        'policy.delete' {
            if ($Params.id -ne 'temp' -or $case -eq 'cleanup-error') { throw 'fixture-secret' }
            $mock.policies.Remove('temp')
        }
        'profile.import' {
            $mock.profiles.proxy = @{id='proxy'; protocol='vless'}
            return @{profile=$mock.profiles.proxy}
        }
        'profile.update' {
            $entry = $mock.profiles[$Params.id]
            foreach ($key in $Params.Keys) { $entry[$key] = $Params[$key] }
            return @{profile=$entry}
        }
        'profile.delete' {
            if ($Params.id -ne 'proxy') { throw 'foreign profile' }
            $mock.profiles.Remove('proxy')
        }
        'profile.latency' {
            if ($mock.profiles.proxy) {
                if ($mock.session.state -ne 'Disconnected' -or $mock.latencyCalls) { throw 'unexpected proxy control' }
                $mock.latencyCalls = 1
                $values = '{"primary":{"via":"icmp","rttMs":2},"proxy":{"via":"proxy","rttMs":72}}' | ConvertFrom-Json
                switch ($case) {
                    'no-answer' { $values.proxy = @{via='proxy'; noAnswer=$true; rttMs=0} }
                    'not-proxy' { $values.proxy.via = 'icmp' }
                    'no-entry'  { $values.proxy = $null }
                    'bad-delay' { $values.proxy.rttMs = 'fixture-secret' }
                }
                return @{results=$values}
            }
            return @{results=@{primary=@{via='tunnel'}; backup=@{via='icmp'}}}
        }
        'subscription.list' {
            if ($mock.sub) {
                if ($case -eq 'url-exposure') { return @{id='sub'; urlRef='fixture-secret'} }
                return $mock.sub
            }
        }
        'subscription.add' {
            if ($ExpectRejection) { return @{error=@{code='BAD_REQUEST'}} }
            $mock.sub = @{id='sub'; profileIds=@('entry')}
            $mock.profiles.entry = @{id='entry'; subscriptionId='sub'; killSwitch=$true; protocol='vless'}
            return @{subscription=$mock.sub}
        }
        'subscription.refresh' {
            if ($case -eq 'lost-setting') { $mock.profiles.entry.killSwitch = $true }
            if ($case -eq 'restarted') { $mock.session.startedAt = 'restart' }
            return @{subscription=$mock.sub}
        }
        'subscription.delete' {
            if ($Params.id -ne 'sub' -or !$Params.deleteProfiles) { throw 'bad delete' }
            $mock.sub = $null
            $mock.profiles.Remove('entry')
        }
        default { throw 'unexpected method' }
    }
}

$baseline = 'direct'
$proxyTypes = @('vless')
$policyName = 'fixture'
$pipe = $true
$original = @(
    @{id='primary'; killSwitch=$false; failoverProfileId=''}
    @{id='backup'; killSwitch=$false; failoverProfileId=''}
)
$primary = $original[0]
$backup = $original[1]
$originalIds = @('primary','backup')
$originalSubs = @()
$originalPolicies = @('keep')
. ([scriptblock]::Create([IO.File]::ReadAllText([IO.Path]::Combine($PSScriptRoot,'clean-008.ps1'))))
function Test-Case([string]$Scenario, [string]$Case, [int]$Expected) {
    $script:linesSeen = $script:owned = $script:restore = $script:imported = @()
    $script:passed = $script:failed = $script:item = 0
    $script:subId = $script:policyId = $script:step = ''
    $script:incomplete = $false
    $script:probe = $null
    $events = [Collections.ArrayList]::new()
    $clock = [Diagnostics.Stopwatch]::StartNew()
    $mock = @{
        session=@{state='Disconnected'}; pending=0; polls=0
        profiles=@{primary=$primary.Clone(); backup=$backup.Clone()}
        policies=@{keep=@{id='keep'}}
    }
    try {
        switch ($Scenario) {
            Proxy        { Test-Proxies }
            Subscription { Test-Subscription }
            Failover     { Test-Failover }
        }
    } catch { Record-Failure $step }
    finally { Restore-Stage }
    $summary = "008 $Scenario PASS=$passed FAIL=$failed INCOMPLETE=$incomplete"
    $verdict = Test-CleanEvidence $Scenario (Get-Verdict) (($linesSeen + $summary) -join [Environment]::NewLine)
    if ($verdict -ne $Expected) { throw "Coordinator rejected $Scenario $Case ($verdict)" }
    if ((Get-Verdict) -ne $Expected) { throw "$Scenario $Case unexpected outcome $($linesSeen -join ' | ')" }
    if ($mock.session.state -ne 'Disconnected' -or $mock.profiles.Count -ne 2 -or $mock.sub -or
        !$mock.policies.keep -or ($case -ne 'cleanup-error' -and $mock.policies.temp) -or
        $mock.profiles.primary.killSwitch -or $mock.profiles.backup.killSwitch -or $mock.profiles.primary.failoverProfileId) {
        throw "$Scenario $Case cleanup"
    }
    if (($linesSeen -join ' ') -match 'fixture-secret|example\.invalid') { throw "$Scenario $Case unsafe log" }
    if ($Scenario -eq 'Proxy') {
        $direct = $case -ne 'direct-unavailable'
        $outcome = switch ($case) {
            'no-answer' { 'NO_ANSWER' }
            { $_ -in 'not-proxy','no-entry','bad-delay' } { 'UNAVAILABLE' }
            default { 'ANSWER rttMs=72' }
        }
        $expectedInfo = "INFO proxy HTTPS direct204=$direct viaProxy=$outcome item=1"
        $info = @($linesSeen | Where-Object { $_ -like 'INFO proxy HTTPS *' })
        if ($info.Count -ne 1 -or $info[0] -cne $expectedInfo -or $mock.latencyCalls -ne 1) { throw "$Case proxy control" }
        if ($case -eq 'proxy-eof' -and ($linesSeen -join ' ') -notmatch 'statusError=VERIFY_FAILED EOF eventError=VERIFY_FAILED EOF') {
            throw 'Positive HTTPS control hid the DNS failure'
        }
    }
    if ($case -eq 'connect-diagnostic' -and ($linesSeen -join ' ') -notmatch 'statusError=VERIFY_FAILED TCP_TIMEOUT eventError=VERIFY_FAILED TCP_TIMEOUT') {
        throw 'Missing safe connection diagnostic'
    }
    if ($case -eq 'foreign-error' -and ($linesSeen -join ' ') -notmatch 'statusError=NONE eventError=NONE') {
        throw 'Unrelated profile error in log'
    }
}
foreach ($sample in @(
    @{input=$null; want='NONE'}
    @{input=@{code='VERIFY_FAILED fixture-secret'; message='example.invalid'}; want='UNKNOWN'}
    @{input=@{code='ENGINE_START_FAILED'; message='singbox: exited during start: fixture-secret'}; want='ENGINE_START_FAILED EARLY_EXIT'}
    @{input=@{code='SERVER_UNREACHABLE'; message='cannot resolve the proxy server example.invalid'}; want='SERVER_UNREACHABLE PROXY_RESOLUTION'}
    @{input=@{code='VERIFY_FAILED'; message='probe: route to the VPN server example.invalid goes through the TUN (loop)'}; want='VERIFY_FAILED SERVER_ROUTE'}
    @{input=@{code='VERIFY_FAILED'; message='read tcp fixture-secret: use of closed network connection'}; want='VERIFY_FAILED TCP_CLOSED'}
    @{input=@{code='VERIFY_FAILED'; message='fixture-secret'}; want='VERIFY_FAILED OTHER'}
    @{input=@{code='VERIFY_FAILED'; message='EOF'}; want='VERIFY_FAILED EOF'}
    @{input=@{code='VERIFY_FAILED'; message='unexpected EOF'}; want='VERIFY_FAILED UNEXPECTED_EOF'}
    @{input=@{code='VERIFY_FAILED'; message='context deadline exceeded'}; want='VERIFY_FAILED DEADLINE'}
    @{input=@{code='VERIFY_FAILED'; message='context canceled'}; want='VERIFY_FAILED CANCELED'}
    @{input=@{code='VERIFY_FAILED'; message='connection ended during verification'}; want='VERIFY_FAILED CONNECTION_ENDED'}
    @{input=@{code='VERIFY_FAILED'; message='missing proxy DNS'}; want='VERIFY_FAILED MISSING_DNS'}
    @{input=@{code='VERIFY_FAILED'; message='route ip+net: fixture-secret'}; want='VERIFY_FAILED INTERFACE_LOOKUP'}
    @{input=@{code='VERIFY_FAILED'}; want='VERIFY_FAILED NO_DETAIL'}
)) {
    $diagnostic = @(Get-ConnectDiagnostic $sample.input)
    if ($diagnostic.Count -ne 1 -or $diagnostic[0] -cne $sample.want) { throw 'Unexpected diagnostic or unsafe output' }
}
Test-Case Proxy ok 0
Test-Case Proxy proxy-eof 1
Test-Case Proxy direct-unavailable 0
Test-Case Proxy no-answer 0
Test-Case Proxy not-proxy 0
Test-Case Proxy no-entry 0
Test-Case Proxy bad-delay 0
Test-Case Proxy connect-diagnostic 1
Test-Case Proxy foreign-error 1
Test-Case Proxy leak 1
Test-Case Proxy invalid-bind 1
Test-Case Proxy cleanup-error 1
Test-Case Subscription ok 0
Test-Case Subscription lost-setting 1
Test-Case Subscription url-exposure 1
Test-Case Subscription restarted 1
Test-Case Failover ok 0
Test-Case Failover no-control 2
Test-Case Failover wrong-event 1
Test-Case Failover leak 1
Write-Host 'PASS 008 connections fixtures (20 cases and 15 diagnostic checks)'
