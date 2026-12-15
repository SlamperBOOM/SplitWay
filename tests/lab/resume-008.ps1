# A focused retry never calls setup, imports the lab pair, changes the logon
# setting, replaces the store or treats a previous pass as current evidence.
function Get-RemainingStages($Prior, [string]$Run, [string]$Focus) {
    if ($Prior.run -cne $Run -or $Prior.feature -ne '008' -or $Prior.mode -ne 'VM' -or
        $Prior.phase -ne 'Candidate' -or $Prior.suite -notin 'Clean','Remaining' -or $Prior.networkScope -ne 'IPv4' -or
        $Prior.build.version -ne '1.0.1' -or $Prior.build.serviceSha256 -ne $serviceHash -or
        $Prior.build.uiSha256 -ne $uiHash -or $Prior.active) {
        throw 'UNEXPECTED_PRIOR_RUN'
    }
    if ($Prior.suite -eq 'Clean') {
        if ($Prior.installer.sha256 -ne $setupHash) { throw 'UNEXPECTED_PRIOR_RUN' }
        $required = @('Prepare','Backup','Backup service state','service restart','service restart service state',
            'Policies','Policies service state','candidate files')
    } else {
        if (!$Prior.selected -or !$Prior.sourceRun) { throw 'UNEXPECTED_PRIOR_RUN' }
        $required = @('resume preflight','candidate files')
    }
    foreach ($name in $required) {
        $items = @($Prior.checks | Where-Object { $_.name -eq $name })
        if ($items.Count -ne 1 -or $items[0].result -ne 'pass') { throw 'PRIOR_RUN_NOT_READY' }
    }
    if (@($Prior.checks | Where-Object { $_.result -eq 'fail' -and $_.name -notin 'Proxy','Failover','Subscription' }).Count) {
        throw 'RESTORE_CLEAN_SNAPSHOT'
    }
    # Keep the failed external proxy last so it cannot hide the independent checks.
    $todo = @()
    foreach ($name in 'dns','004','Failover','Subscription','Proxy') {
        $items = @($Prior.checks | Where-Object { $_.name -eq $name })
        if ($items.Count -gt 1) { throw 'DUPLICATE_PRIOR_STAGE' }
        if ($items.Count) {
            if ($Prior.suite -eq 'Remaining' -and $name -notin $Prior.selected) { throw 'UNEXPECTED_PRIOR_STAGE' }
            $restored = @($Prior.checks | Where-Object { $_.name -eq "$name service state" })
            if ($restored.Count -ne 1 -or $restored[0].result -ne 'pass') { throw 'PRIOR_CLEANUP_UNVERIFIED' }
            if ($items[0].result -eq 'pass') { continue }
        }
        if (!$Focus -or $Focus -eq $name) { $todo += $name }
    }
    if (!$todo.Count) { throw 'NO_REMAINING_STAGES' }
    return $todo
}

function Read-ResumeReport([string]$Runs, [string]$Run) {
    return [IO.File]::ReadAllText([IO.Path]::Combine($Runs,$Run,'report.json')) | ConvertFrom-Json
}

# Verify each report back to Clean. Only completed checks with verified cleanup
# can remove a stage. The original installation and pair proof remain mandatory.
function Get-ResumePlan([string]$Runs, [string]$Run, [string]$Focus) {
    $visited = @{}
    $proxyRun = $null
    do {
        if ($Run -cnotmatch '^[0-9]{8}T[0-9]{9}Z-[0-9a-f]{8}\z' -or $visited.ContainsKey($Run)) {
            throw 'INVALID_RUN_CHAIN'
        }
        $visited[$Run] = $true
        $prior = Read-ResumeReport $Runs $Run
        $missing = @(Get-RemainingStages $prior $Run $Focus)
        if ($visited.Count -eq 1) { $selected = $missing }
        else { $selected = @($selected | Where-Object { $_ -in $missing }) }
        if (!$selected.Count) { throw 'NO_REMAINING_STAGES' }
        if (!$proxyRun -and @($prior.checks | Where-Object { $_.name -eq 'Proxy' -and $_.result -eq 'fail' }).Count) {
            $proxyRun = $Run
        }
        if ($prior.suite -eq 'Clean') { break }
        $Run = $prior.sourceRun
    } while ($true)
    return @{clean=$prior; selected=$selected; proxyRun=$proxyRun}
}

function Get-ResumeVerdict($Checks, [string[]]$Selected) {
    $verdict = Get-Verdict $Checks
    if ($verdict) { return $verdict }
    if (!$Selected.Count) { return 2 }
    $required = @('resume preflight','final service state','candidate files')
    foreach ($name in $Selected) { $required += @($name,"$name service state") }
    foreach ($name in $required) {
        if (@($Checks | Where-Object { $_.name -eq $name -and $_.result -eq 'pass' }).Count -ne 1) { return 2 }
    }
    return 0
}

# These entries are context only. Match a single failure near the previous
# stage's completion. Never forward a raw message or a profile identifier.
function Get-PreviousFailure([string[]]$Lines, [datetime]$EndUtc) {
    $errors = @()
    foreach ($line in $Lines) {
        if ($line -notlike '*Failed*') { continue }
        try {
            $row = $line | ConvertFrom-Json -ErrorAction Stop
            if ($row.msg -cne 'session' -or $row.state -cne 'Failed' -or !$row.time) { continue }
            $at = ([datetimeoffset]$row.time).UtcDateTime
            if ($at -lt $EndUtc.AddSeconds(-15) -or $at -gt $EndUtc.AddSeconds(1)) { continue }
            $errors += @{ utc=$at.ToString('o'); reason=(Get-ConnectDiagnostic $row) }
        } catch { continue }
    }
    if ($errors.Count -eq 1) { return $errors[0] }
    return @{ reason='NO_UNIQUE_MATCH' }
}

function Read-PreviousProxyFailure([string]$Directory) {
    $log = [IO.Path]::Combine($Directory,'connections-Proxy.txt')
    if (![IO.File]::Exists($log)) { return @{reason='NO_PROXY_STAGE_LOG'} }
    $end = [IO.File]::GetLastWriteTimeUtc($log)
    $lines = @()
    foreach ($fileName in 'vpnsvc.log','vpnsvc.log.1') {
        $source = [IO.Path]::Combine($data,'logs',$fileName)
        if (![IO.File]::Exists($source)) { continue }
        try { $lines += @(Get-Content -LiteralPath $source -Encoding UTF8 -Tail 1500 -ErrorAction Stop) }
        catch { continue }
    }
    return Get-PreviousFailure $lines $end
}

function Invoke-RemainingSuite {
    $report.sourceRun = $ResumeRun
    $report.exclusions += 'Previously tested installation, migration, import, backup, service restart and policy sharing'
    Start-CleanStep 'resume preflight'
    $runs = [IO.Path]::GetDirectoryName($out)
    $plan = Get-ResumePlan $runs $ResumeRun $Only
    $report.selected = $plan.selected
    $report.cleanRun = $plan.clean.run
    $null = Wait-KitService $svcPath $serviceHash
    Assert-CleanImage
    $savedStore = Get-CleanView
    if (!(Test-KnownPair $savedStore $plan.clean)) { throw 'UNRECOGNIZED_PROFILE_PAIR' }
    $report.build = @{ version=$savedStore.version; serviceSha256=$serviceHash; uiSha256=$uiHash }
    if ($plan.proxyRun) {
        $report.previousProxyContext = Read-PreviousProxyFailure ([IO.Path]::Combine($runs,$plan.proxyRun))
        $report.previousProxyContext.run = $plan.proxyRun
    }
    Initialize-LabDirectory @('connections-008.ps1','diagnostic-008.ps1')
    Add-Result 'resume preflight' 0 'SAME_CANDIDATE_AND_LAB_PAIR'
    Invoke-VerifiedStages $report.selected $savedStore
}
