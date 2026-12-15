# Host-only. No application, accounts, registry, installer or guest network.
$ErrorActionPreference = 'Stop'
foreach ($name in 'run-008.ps1','run-backup.ps1','start-008-clean.ps1','clean-008.ps1') {
    $source = [IO.Path]::Combine($PSScriptRoot, $name)
    $tokens = $errors = $null
    $ast = [Management.Automation.Language.Parser]::ParseFile($source,[ref]$tokens,[ref]$errors)
    if ($errors.Count) { throw "$name parse failed" }
    if ($name -eq 'run-008.ps1') {
        foreach ($fn in 'Get-Verdict','Add-Result') {
            $def = $ast.Find({
                param($n)
                $n -is [Management.Automation.Language.FunctionDefinitionAst] -and $n.Name -eq $fn
            }, $true)
            . ([scriptblock]::Create($def.Extent.Text))
        }
    }
}
. ([scriptblock]::Create([IO.File]::ReadAllText($source)))
function Expect([string]$Case, $Want, $Got) {
    if ($null -eq $Got -or $Got -ne $Want) { throw "Failed $Case expected $Want got $Got" }
}
function Expect-Rejection([string]$Reason, [scriptblock]$Action) {
    try { & $Action } catch {
        if ($_.Exception.Message -eq $Reason) { return }
        throw
    }
    throw "Expected $Reason"
}
$empty = @{profiles=0; policies=0; subs=0; update='off'}
Assert-PurgeAllowed $true $empty 'known' 'known'
Expect-Rejection UNOWNED_DATA { Assert-PurgeAllowed $false $empty 'known' 'known' }
Expect-Rejection UNOWNED_DATA { Assert-PurgeAllowed $true $empty 'unknown' 'known' }
foreach ($key in 'profiles','policies','subs') {
    $used = $empty.Clone()
    $used[$key] = 1
    Expect-Rejection STORE_NOT_EMPTY { Assert-PurgeAllowed $true $used 'known' 'known' }
}
$empty.update = 'unset'
Expect-Rejection TEST_PREFERENCE_MISSING { Assert-PurgeAllowed $true $empty 'known' 'known' }
$view = @{profiles=2; policies=0; subs=0; saved=@('fake1','fake2')}
$prior = @{run='20261215T010203456Z-abcd1234'; suite='Clean'; build=@{serviceSha256=$serviceHash}}
Expect 'no previous pair' $false (Test-KnownPair $view $prior)
$prior.pairProof = Get-PairProof $view $prior.run
Expect 'previous pair' $true (Test-KnownPair $view $prior)
$view.saved[1] = 'foreign'
Expect 'no unrelated pair' $false (Test-KnownPair $view $prior)
& {
    $setup='fixture'
    function Get-Sha256 { return $fakeHash }
    function Invoke-CandidateProcess($Name,$File,$Dir,$Options,$Timeout) {
        if ($File -ne 'fixture' -or ($Options -join ',') -ne '/quiet,/norestart,/log,\setup.log' -or $Timeout -ne 600) {
            throw 'unexpected setup options'
        }
        $test.ran = $true
    }
    $test = @{ran=$false}
    $fakeHash='other'
    Expect-Rejection INSTALLER_HASH { Invoke-VerifiedSetup }
    Expect 'wrong setup not run' $false $test.ran
    $fakeHash=$setupHash
    Invoke-VerifiedSetup
    Expect 'setup options' $true $test.ran
}

$examples = @{
    Prepare=@('amneziawg IPv4 egress differs from direct','openvpn IPv4 egress differs from direct','openvpn direct egress restored')
    Policies=@('blacklist still connected to test profile','whitelist still connected to test profile')
    Proxy=@('proxy imported','blacklisted egress','proxy reconnect ms=2000')
    Subscription=@('subscription URL private','refresh preserves IDs','live refresh stable')
    Failover=@('single primary to backup event','three primary attempts count=3 stopped=3','backup connected ms=400')
}
foreach ($key in $examples.Keys) {
    $labels = $examples[$key]
    if ($key -in 'Prepare','Policies') { $labels += 'VPN off, both profiles retained' }
    else { $labels += 'original profiles policies subscriptions and disconnected state restored'; $labels += 'direct egress restored' }
    $summary = "008 $key PASS=$($labels.Count) FAIL=0 INCOMPLETE=False"
    $body = @($labels | ForEach-Object { "PASS $_" }) + $summary
    $log = $body -join [Environment]::NewLine
    Expect "pass $key" 0 (Test-CleanEvidence $key 0 $log)
    Expect "exit $key" 1 (Test-CleanEvidence $key 1 $log)
    Expect "failure $key" 1 (Test-CleanEvidence $key 2 ("FAIL cleanup " + $log))
    Expect "incomplete $key" 2 (Test-CleanEvidence $key 2 $log)
    Expect "short $key" 2 (Test-CleanEvidence $key 0 $summary)
    Expect "missing $key" 2 (Test-CleanEvidence $key 0 $log.Replace($labels[0],'other'))
    Expect "counts $key" 2 (Test-CleanEvidence $key 0 $log.Replace('PASS=','PASS=1'))
}
$archive = @(
    'standard account 1 denied export with no archive','standard account 2 denied export with no archive',
    'administrator exported an encrypted archive','encrypted v2 envelope','merge rejects bad password','replace rejects bad password',
    'merge failure preserved data','replace failure preserved data','merge retained old and added all restored profiles',
    'merge retained readable keys','replace published original snapshot','replace preserved local update preference',
    'replace retained readable keys','restored local preference'
) | ForEach-Object { "[00:00:00] PASS $_" }
$log = ($archive + 'Backup done: 0 failure(s)') -join [Environment]::NewLine
Expect 'backup' 0 (Test-CleanEvidence Backup 0 $log)
Expect 'missing denial' 2 (Test-CleanEvidence Backup 0 $log.Replace('account 2','account 1'))
Expect 'backup failed' 1 (Test-CleanEvidence Backup 0 $log.Replace('0 failure','1 failure'))
Expect 'standalone summary' 2 (Test-CleanEvidence Backup 0 'Backup done: 0 failure(s)')

# Exercise the exact orchestration and termination logic with synthetic stages.
$owned = $true
$id = $prior.run
$data = 'fixture'
function Save-Report {}
function Get-CleanView { return $view }
function Get-State { return @{id='fixture'} }
function Assert-CleanImage {}
function Confirm-Restored {}
function Confirm-LabStore { if ($testCase -eq 'cleanup' -and $stage -eq '004') { throw 'RESTORE' } }
function Test-ServiceRestart { Add-Result 'service restart' 0 'SIMULATED' }
function Invoke-Stage($Stage,$Dual) {
    if ($Dual) { throw 'Unexpected IPv6' }
    Add-Result $Stage 0 'SIMULATED'
}
function Invoke-CleanChild($Stage) {
    if ($testCase -eq 'stop' -and $Stage -eq 'Policies') { Add-Result $Stage 1 'SIMULATED' }
    elseif ($testCase -eq 'missing' -and $Stage -eq 'Proxy') { Add-Result $Stage 2 'SIMULATED' }
    else { Add-Result $Stage 0 'SIMULATED' }
}
foreach ($testCase in 'full','missing','stop','cleanup') {
    $report = [ordered]@{ checks=@() }
    foreach ($stage in 'install','repeat setup','keep data','no desktop shortcut','policy migration','purge test data','final install','autostart setting') {
        Add-Result $stage 0 'SIMULATED' 6>$null
    }
    Invoke-CleanStages 6>$null
    if ($testCase -eq 'full') { Expect 'no cleanup evidence' 2 (Get-CleanVerdict $report.checks) }
    Add-Result 'candidate files' 0 'SIMULATED' 6>$null
    $expected = switch ($testCase) { full { 0 } missing { 2 } default { 1 } }
    Expect $testCase $expected (Get-CleanVerdict $report.checks)
    Expect "stop rule $testCase" ($expected -ne 1) ($report.checks.name -contains 'Failover')
}
Write-Host 'PASS 008 clean fixtures, including installer guards, 6 log types and 4 suite outcomes'

foreach ($name in 'diagnostic-008.ps1','resume-008.ps1') {
    . ([scriptblock]::Create([IO.File]::ReadAllText([IO.Path]::Combine($PSScriptRoot,$name))))
}
$prior.feature = '008'
$prior.mode = 'VM'
$prior.phase = 'Candidate'
$prior.networkScope = 'IPv4'
$prior.build.uiSha256 = $uiHash
$prior.build.version = '1.0.1'
$prior.installer = @{sha256=$setupHash}
$report = [ordered]@{ checks=@() }
foreach ($name in 'Prepare','Backup','Backup service state','service restart','service restart service state',
    'Policies','Policies service state','candidate files','004 service state','dns service state') {
    Add-Result $name 0 'SIMULATED' 6>$null
}
Add-Result 'dns' 2 'SIMULATED' 6>$null
Add-Result '004' 2 'SIMULATED' 6>$null
Add-Result 'Proxy' 1 'SIMULATED' 6>$null
$prior.checks = $report.checks
Expect-Rejection PRIOR_CLEANUP_UNVERIFIED { Get-RemainingStages $prior $id 'dns' }
Add-Result 'Proxy service state' 0 'SIMULATED' 6>$null
$prior.checks = $report.checks
Expect-Rejection UNEXPECTED_PRIOR_RUN { Get-RemainingStages $prior 'wrong' '' }
$prior.installer.sha256 = 'wrong'
Expect-Rejection UNEXPECTED_PRIOR_RUN { Get-RemainingStages $prior $id '' }
$prior.installer.sha256 = $setupHash
$prior.checks[-4].result = 'fail'
Expect-Rejection RESTORE_CLEAN_SNAPSHOT { Get-RemainingStages $prior $id '' }
$prior.checks[-4].result = 'pass'
Expect-Rejection NO_REMAINING_STAGES { Get-RemainingStages $prior $id 'dns' }
$prior.checks[-4].result = 'incomplete'
$remaining = @(Get-RemainingStages $prior $id '')
Expect 'remaining' 'dns,004,Failover,Subscription,Proxy' ($remaining -join ',')
Expect 'one' 'Proxy' (Get-RemainingStages $prior $id 'Proxy')
& {
    $second = '20261215T010303456Z-abcd1234'
    $third = '20261215T010403456Z-abcd1234'
    $history = @{}
    $history[$id] = $prior
    function Read-ResumeReport([string]$Runs, [string]$Run) {
        if ($Runs -ne 'mock' -or !$history.ContainsKey($Run)) { throw 'UNEXPECTED_READ' }
        return $history[$Run]
    }
    $report = [ordered]@{ checks=@() }
    foreach ($name in 'resume preflight','dns','dns service state','004','004 service state','Failover',
        'Failover service state','Subscription service state','candidate files') {
        Add-Result $name 0 'SIMULATED' 6>$null
    }
    Add-Result 'Subscription' 1 'SIMULATED' 6>$null
    $retry = @{feature='008';mode='VM';phase='Candidate';networkScope='IPv4';suite='Remaining';
        sourceRun=$id;run=$second;build=$prior.build.Clone();checks=$report.checks;selected=$remaining}
    $history[$second] = $retry
    $plan = Get-ResumePlan 'mock' $second ''
    Expect 'two remaining' 'Subscription,Proxy' ($plan.selected -join ',')
    Expect 'pair source' $id $plan.clean.run
    Expect 'proxy log source' $id $plan.proxyRun
    Expect 'focus on proxy' 'Proxy' ((Get-ResumePlan 'mock' $second 'Proxy').selected -join ',')
    Expect-Rejection NO_REMAINING_STAGES { Get-ResumePlan 'mock' $second 'dns' }
    $report = [ordered]@{ checks=@() }
    foreach ($name in 'resume preflight','Subscription','Subscription service state','final service state','candidate files') {
        Add-Result $name 0 'SIMULATED' 6>$null
    }
    $history[$third] = $retry.Clone()
    $history[$third].run = $third
    $history[$third].sourceRun = $second
    $history[$third].selected = @('Subscription')
    $history[$third].checks = $report.checks
    Expect 'one after three runs' 'Proxy' ((Get-ResumePlan 'mock' $third '').selected -join ',')
    $retry.sourceRun = $second
    Expect-Rejection INVALID_RUN_CHAIN { Get-ResumePlan 'mock' $third '' }
    $retry.sourceRun = '..\outside'
    Expect-Rejection INVALID_RUN_CHAIN { Get-ResumePlan 'mock' $second '' }
    $retry.sourceRun = $id
    $retry.checks[7].result = 'incomplete'
    Expect-Rejection PRIOR_CLEANUP_UNVERIFIED { Get-ResumePlan 'mock' $third '' }
    $retry.checks[7].result = 'pass'
    $retry.build.uiSha256 = 'wrong'
    Expect-Rejection UNEXPECTED_PRIOR_RUN { Get-ResumePlan 'mock' $third '' }
    Write-Host 'PASS 008 linked run selection, identity, cleanup and path guards'
}
$testCase = 'full'
$report = [ordered]@{ checks=@() }
Add-Result 'resume preflight' 0 'SIMULATED' 6>$null
Invoke-VerifiedStages $remaining $view 6>$null
Expect 'no cleanup' 2 (Get-ResumeVerdict $report.checks $remaining)
Add-Result 'candidate files' 0 'SIMULATED' 6>$null
Expect 'resume complete' 0 (Get-ResumeVerdict $report.checks $remaining)
Expect 'no setup or replacement' 13 $report.checks.Count
Expect 'missing stage' 2 (Get-ResumeVerdict $report.checks ($remaining + 'Backup'))
$end = [datetimeoffset]::Parse('2026-12-14T22:17:39Z').UtcDateTime
$entry = '{"time":"2026-12-14T22:17:38.000000100Z","msg":"session","state":"Failed","code":"VERIFY_FAILED","message":"dial tcp fixture-secret: i/o timeout"}'
$found = Get-PreviousFailure @('malformed Failed',$entry) $end
Expect 'sanitized reason' 'VERIFY_FAILED TCP_TIMEOUT' $found.reason
Expect 'no sensitive strings' $false (($found | ConvertTo-Json) -match 'fixture-secret')
Expect 'stale failure' 'NO_UNIQUE_MATCH' (Get-PreviousFailure @($entry) ($end.AddSeconds(30))).reason
Expect 'ambiguous failure' 'NO_UNIQUE_MATCH' (Get-PreviousFailure @($entry,$entry) $end).reason
Write-Host 'PASS 008 resume selection, cleanup guards and sanitized previous context'

. ([scriptblock]::Create([IO.File]::ReadAllText([IO.Path]::Combine($PSScriptRoot,'migration-008.ps1'))))
. ([scriptblock]::Create([IO.File]::ReadAllText([IO.Path]::Combine($PSScriptRoot,'candidate-008.ps1'))))
$fixtures = [IO.Path]::GetFullPath([IO.Path]::Combine($PSScriptRoot,'..\..\internal\policy\testdata'))
foreach ($name in $fixtureHashes.Keys) {
    $from = [IO.Path]::Combine($fixtures,'v1',$name)
    Expect 'v1 fixture integrity' $fixtureHashes[$name] (Get-Sha256 $from)
}
$copy = '01234567-89ab-4cde-8567-890123456789'
$profiles = ([IO.File]::ReadAllText([IO.Path]::Combine($fixtures,'v1','profiles.json')) | ConvertFrom-Json).data
$policies = ([IO.File]::ReadAllText([IO.Path]::Combine($fixtures,'expected-v2','policies.json')).Replace('COPY',$copy) | ConvertFrom-Json).data
$converted = ([IO.File]::ReadAllText([IO.Path]::Combine($fixtures,'expected-v2','rulelists.json')).Replace('COPY',$copy) | ConvertFrom-Json).data
$lists = @{}
foreach ($entry in $converted) { $lists[$entry.id] = $entry }
Expect-Rejection MIGRATION_ASSIGNMENTS { Assert-MigratedState $profiles $policies $lists }
$profiles[2].policyId = $profiles[3].policyId = ''
Expect 'v2 fixture migration' $copy (Assert-MigratedState $profiles $policies $lists)
$lists['b1'].rules[0].value = 'other.example'
Expect-Rejection MIGRATION_ACTIVE_RULES { Assert-MigratedState $profiles $policies $lists }
Write-Host 'PASS 008 v1 input hashes, migrated assignments and active rules'
