# Windows PowerShell 5.1. Use only in a disposable, standalone Hyper-V guest.
# The offline kit upgrades a baseline. -InstallerPath uses a clean guest.
# Keep the host VPN off and do not run any other pktmon session or filters.
[CmdletBinding()]
param(
    [switch]$VM,
    [string]$LabRoot,
    [ValidateSet('Baseline','Candidate')][string]$Phase,
    [ValidateSet('All','DNS','Routes')][string]$Suite = 'All',
    [string]$ExpectedVersion,
    [string]$CandidateKitPath,
    [string]$InstallerPath,
    [ValidatePattern('^\d{8}T\d{9}Z-[0-9a-f]{8}$')][string]$ResumeRun,
    [ValidateSet('dns','004','Failover','Subscription','Proxy')][string]$Only,
    [string]$KitSha256,
    [switch]$RequireDualStack
)
$ErrorActionPreference = 'Stop'
$id = [datetime]::UtcNow.ToString('yyyyMMddTHHmmssfffZ') + '-' + [guid]::NewGuid().ToString('N').Substring(0,8)
$out = [IO.Path]::Combine($PSScriptRoot, 'runs', $id)
[void][IO.Directory]::CreateDirectory($out)
$file = [IO.Path]::Combine($out, 'report.json')
$report = [ordered]@{
    feature = '008'
    run = $id
    mode = 'VM'
    phase = $Phase
    suite = $Suite
    build = $null
    networkScope = 'unknown'
    exclusions = @('installer and upgrade', 'GUI', 'backup', 'other protocols', 'mobile builds')
    checks = @()
    result = 'incomplete'
    exitCode = 2
}

function Save-Report {
    [IO.File]::WriteAllText($file, ($report | ConvertTo-Json -Depth 6))
}

function Add-Result([string]$Name, [int]$Code, [string]$Reason, $NativeCode = $null) {
    $result = switch ($Code) { 0 { 'pass' } 2 { 'incomplete' } default { 'fail' } }
    $report.checks += [ordered]@{
        name = $Name
        result = $result
        exitCode = $Code
        reason = $Reason
        processExitCode = $NativeCode
    }
    Write-Host "$Name $result $Reason"
}

function Get-Verdict($Checks) {
    if ($Checks.result -contains 'fail') { return 1 }
    if (!$Checks.Count -or $Checks.result -contains 'incomplete') { return 2 }
    return 0
}

# Check the actual per-run observations, even when the child exited zero.
function Test-Evidence([string]$Stage, [int]$Code, [string]$Log, [bool]$Dual) {
    if ($Code -notin 0,2 -or $Log -match '\b(FAIL |ABORTED|FAIL=[1-9])') { return 1 }
    # The all-interface diagnostic includes tunnel traffic. Only the physical
    # counters are leak observations. Detect one even if a control is missing.
    if ($Log -match '\b(whitelist|blacklist) physical IPv[46] [^\r\n]*\bprotected=[1-9]' -or
        $Log -match '009 (added|engine-loss) physical IPv4 [^\r\n]*\bprivate=[1-9]') { return 1 }
    if ($Code -eq 2 -or $Log -match '\bINCOMPLETE( |=True)') { return 2 }
    $families = @('IPv4')
    if ($Dual) { $families += 'IPv6' }
    if ($Stage -eq 'dns') {
        if ($Log -notmatch 'DNS done: PASS=[1-9]\d* FAIL=0 INCOMPLETE=False') { return 2 }
        foreach ($mode in 'whitelist','blacklist') {
            if ($Log -notmatch "PASS $mode protected lookup answered:") { return 2 }
            $bypass = 0
            foreach ($family in $families) {
                if ($Log -notmatch "$mode physical $family ifIndex=[1-9]\d* sent=[1-9]\d* control=[1-9]\d* systemBefore=\d+ bypass=(\d+) public=\d+ protected=0\b") { return 2 }
                $bypass += [int]$Matches[1]
                if ($Log -notmatch "PASS $mode $family no protected DNS from cold start:") { return 2 }
            }
            if (!$bypass) { return 2 }
        }
    } elseif ($Stage -eq '004') {
        if ($Log -notmatch '004 done: INCOMPLETE=False PASS=[1-9]\d* FAIL=0 SKIP=\d+') { return 2 }
        foreach ($step in 'before','added','removed','engine-loss') {
            if ($Log -notmatch "009 $step physical IPv4 ifIndex=[1-9]\d* private=(\d+) LAN=([0-9]+)") { return 2 }
            $direct = $step -in 'before','removed'
            if (!$direct -and [int]$Matches[1] -gt 0) { return 1 }
            if ([int]$Matches[2] -eq 0 -or ($direct -and [int]$Matches[1] -eq 0)) { return 2 }
        }
        foreach ($test in 'added protected overlap','engine-loss protected overlap','session recovered after engine exit',
                          'live edit applied protected=True','live edit applied protected=False') {
            if ($Log -notmatch "PASS 009 $test") { return 2 }
        }
        foreach ($family in $families) {
            if ($Log -notmatch "Q3 $family physical baseline answering probes=([2-9]|[1-9]\d+)\b") { return 2 }
            foreach ($mode in 'no policy','blacklist','whitelist') {
                if ($Log -notmatch "PASS Q3 $mode capture saw VPN endpoint traffic:" -or
                    $Log -notmatch "PASS Q3 $mode $family tunnel egress:" -or
                    $Log -notmatch "PASS Q3 $mode $family probe routing: listed direct=(True|False), unlisted direct=(True|False)") { return 2 }
                if (($Matches[1] -eq 'True') -ne ($mode -eq 'blacklist') -or
                    ($Matches[2] -eq 'True') -ne ($mode -eq 'whitelist')) { return 1 }
            }
        }
    } else { return 1 }
    return 0
}

# Use one deadline for each request, including unsolicited events. The profile
# IDs and settings below live in this process only, never in the report.
function Invoke-Service([string]$Method, $Params) {
    $request = @{ v=1; id=[guid]::NewGuid().ToString('N'); method=$Method }
    if ($null -ne $Params) { $request.params = $Params }
    $clock = [Diagnostics.Stopwatch]::StartNew()
    $write = $writer.WriteLineAsync(($request | ConvertTo-Json -Compress))
    if (!$write.Wait(10000)) { throw 'IPC_WRITE' }
    while ($clock.ElapsedMilliseconds -lt 15000) {
        $line = $reader.ReadLineAsync()
        if (!$line.Wait([int][Math]::Max(1L, 15000L - $clock.ElapsedMilliseconds)) -or !$line.Result) { throw 'IPC_READ' }
        $reply = $line.Result | ConvertFrom-Json
        if ($reply.id -ne $request.id) { continue }
        if ($reply.error) { throw 'IPC_ERROR' }
        return $reply.result
    }
    throw 'IPC_TIMEOUT'
}

function Get-State($Restore, [int]$ConnectMs = 10000, [string]$PrepareVersion) {
    $pipe = [IO.Pipes.NamedPipeClientStream]::new('.', 'Splitway', [IO.Pipes.PipeDirection]::InOut, [IO.Pipes.PipeOptions]::Asynchronous)
    try {
        # The SCM reports Running before recovery and IPC initialization finish.
        try { $pipe.Connect($ConnectMs) } catch [TimeoutException] { throw 'IPC_CONNECT_TIMEOUT' }
        $reader = [IO.StreamReader]::new($pipe)
        $writer = [IO.StreamWriter]::new($pipe)
        $writer.AutoFlush = $true
        $version = (Invoke-Service 'hello' @{clientVersion='lab-008'}).serviceVersion
        if ($version -notmatch '^[0-9A-Za-z._+-]{1,80}$') { throw 'SERVICE_VERSION' }
        if ($PrepareVersion -and $version -ne $PrepareVersion) { throw 'WRONG_VERSION' }
        if (!$PrepareVersion) {
            $status = Invoke-Service 'session.status'
            if ($Restore -and $status.state -ne 'Disconnected') {
                if ($status.profileId -and $status.profileId -ne $Restore.id) { throw 'OTHER_SESSION' }
                $null = Invoke-Service 'session.disconnect'
                $status = Invoke-Service 'session.status'
            }
            if ($status.state -ne 'Disconnected') { throw 'VPN_ACTIVE' }
        }
        $profiles = @(Invoke-Service 'profile.list' | Where-Object { $_.protocol -eq 'amneziawg' })
        if ($profiles.Count -ne 1 -or !$profiles[0].id) { throw 'ONE_AWG_REQUIRED' }
        $p = $profiles[0]
        $policies = @(Invoke-Service 'policy.list' | Where-Object { $_.id })
        $temporary = @($policies | Where-Object { $_.name -in '009 DNS whitelist','009 DNS blacklist','004 lab whitelist','004 lab blacklist' })
        if ($Restore) {
            if ($Restore.id -ne $p.id) { throw 'PROFILE_CHANGED' }
            if ($Restore.policyId -ne [string]$p.policyId -or $Restore.killSwitch -ne [bool]$p.killSwitch) {
                $null = Invoke-Service 'profile.update' @{ id=$p.id; policyId=$Restore.policyId; killSwitch=$Restore.killSwitch }
            }
            foreach ($item in $temporary) {
                if ($item.id -notin $Restore.policies) { $null = Invoke-Service 'policy.delete' @{id=$item.id} }
            }
        } elseif ($temporary.Count) { throw 'EXISTING_LAB_POLICY' }
        if ($PrepareVersion) { Disconnect-KitProfile $p.id }
        return @{
            version=$version; id=$p.id; policyId=[string]$p.policyId; killSwitch=[bool]$p.killSwitch
            policies=@($policies | ForEach-Object { $_.id } | Sort-Object)
        }
    } finally { $pipe.Dispose() }
}

function Invoke-LabChild([string]$Stage, [string]$Source, [string]$Options) {
    $start = [Diagnostics.ProcessStartInfo]::new()
    $start.FileName = [IO.Path]::Combine($PSHOME, 'powershell.exe')
    $start.UseShellExecute = $false
    $start.WorkingDirectory = $temp
    $start.EnvironmentVariables['TEMP'] = $temp
    $start.EnvironmentVariables['TMP'] = $temp
    $start.Arguments = '-NoProfile -NonInteractive -ExecutionPolicy Bypass -File "{0}" -LabRoot "{1}" -ResultsDirectory "{2}"' -f $source, $LabRoot, $out
    $start.Arguments += $Options
    Write-Host "Running $Stage"
    $child = [Diagnostics.Process]::Start($start)
    try {
        if (!$child.WaitForExit(1200000)) {
            Add-Result "$Stage cleanup" 1 'TIMEOUT_RESTORE_VM_SNAPSHOT'
            $child.Kill()
            if (!$child.WaitForExit(10000)) { throw 'CHILD_STILL_RUNNING' }
            throw 'STAGE_TIMEOUT'
        }
        $code = $child.ExitCode
    } finally { $child.Dispose() }

    return $code
}

function Invoke-Stage([string]$Stage, [bool]$Dual) {
    $source = [IO.Path]::Combine($PSScriptRoot, "run-$Stage.ps1")
    $options = ''
    if ($Stage -eq '004') { $options += ' -SkipInstall -Audit' }
    if (!$Dual) { $options += ' -IPv4Only' }
    $code = Invoke-LabChild $Stage $source $options
    $logs = [IO.Directory]::GetFiles($out, "$Stage-*.txt")
    $log = if ($logs.Length -eq 1) { [IO.File]::ReadAllText($logs[0]) } else { '' }
    $result = Test-Evidence $Stage $code $log $Dual
    $reason = switch ($result) { 0 { 'OBSERVED' } 1 { 'STAGE_FAILED' } 2 { 'MISSING_EVIDENCE' } }
    Add-Result $Stage $result $reason $code
    if ($logs.Length -eq 1) {
        $report.checks[-1].log = [IO.Path]::GetFileName($logs[0])
        $report.checks[-1].skips = @($log -split '\r?\n' | Where-Object { $_ -match '\] SKIP ' })
    }
}

function Assert-SavedState($Original, $Current) {
    if ($current.id -ne $Original.id -or
        $current.policyId -ne $Original.policyId -or $current.killSwitch -ne $Original.killSwitch -or
        ($current.policies -join ',') -ne ($Original.policies -join ',')) { throw 'STATE_MISMATCH' }
}

function Confirm-Restored($Original) {
    $null = Get-State $Original
    $current = Get-State
    if ($current.version -ne $Original.version) { throw 'VERSION_CHANGED' }
    Assert-SavedState $Original $current
}

function Get-ServiceBuild {
    $svc = Get-CimInstance Win32_Service -Filter "Name='splitway-svc'" -OperationTimeoutSec 15
    if ($svc.State -ne 'Running' -or !$svc.ProcessId) { throw 'SERVICE_NOT_RUNNING' }
    $exe = (Get-CimInstance Win32_Process -Filter "ProcessId=$($svc.ProcessId)" -OperationTimeoutSec 15).ExecutablePath
    if (!$exe -or [IO.Path]::GetFileName($exe) -ne 'splitway-svc.exe') { throw 'SERVICE_IMAGE' }
    $hash = (Get-FileHash -LiteralPath $exe -Algorithm SHA256).Hash
    if ($hash -notmatch '^[A-F0-9]{64}$') { throw 'SERVICE_HASH' }
    return @{ path=$exe; hash=$hash }
}

$temp = $null
$kitDir = $null
$step = 'setup'
try {
    Save-Report
    if (!$VM -or !$Phase -or !$LabRoot) { throw 'REQUIRE_VM_PHASE_LABROOT' }
    if ($PSVersionTable.PSVersion.Major -ne 5 -or $PSVersionTable.PSVersion.Minor -ne 1) { throw 'POWERSHELL_51_REQUIRED' }
    $principal = [Security.Principal.WindowsPrincipal]::new([Security.Principal.WindowsIdentity]::GetCurrent())
    if (!$principal.IsInRole([Security.Principal.WindowsBuiltInRole]::Administrator)) { throw 'ADMIN_REQUIRED' }
    $machine = Get-CimInstance Win32_ComputerSystem -OperationTimeoutSec 15
    $os = Get-CimInstance Win32_OperatingSystem -OperationTimeoutSec 15
    if ($machine.Model -ne 'Virtual Machine' -or $machine.Manufacturer -ne 'Microsoft Corporation' -or
        $machine.PartOfDomain -or $os.ProductType -ne 1 -or [int]$os.BuildNumber -lt 22000 -or
        $env:PROCESSOR_ARCHITECTURE -ne 'AMD64') { throw 'STANDALONE_WIN11_HYPERV_REQUIRED' }
    if ($LabRoot -notmatch '^(\\\\|[A-Za-z]:\\)' -or ![IO.Directory]::Exists($LabRoot)) { throw 'LAB_ROOT' }
    $LabRoot = [IO.Path]::GetFullPath($LabRoot).TrimEnd('\')
    foreach ($tool in 'pktmon.exe','curl.exe','Get-NetRoute','Get-NetIPAddress','Resolve-DnsName','Find-NetRoute','Get-NetAdapter','Clear-DnsClientCache') {
        if (!(Get-Command $tool -ErrorAction SilentlyContinue)) { throw 'MISSING_TOOL' }
    }
    $stages = switch ($Suite) { 'DNS' { 'dns' } 'Routes' { '004' } 'All' { 'dns'; '004' } }
    foreach ($stage in $stages) {
        $path = [IO.Path]::Combine($PSScriptRoot, "run-$stage.ps1")
        if (![IO.File]::Exists($path)) { throw 'MISSING_HELPER' }
        $tokens = $errors = $null
        [void][Management.Automation.Language.Parser]::ParseFile($path, [ref]$tokens, [ref]$errors)
        if ($errors.Count) { throw 'INVALID_HELPER' }
    }
    if ($Only -and !$ResumeRun) { throw 'RESUME_RUN_REQUIRED' }
    if ($PSBoundParameters.ContainsKey('InstallerPath') -or $ResumeRun) {
        if ([bool]$InstallerPath -eq [bool]$ResumeRun -or $Phase -ne 'Candidate' -or $ExpectedVersion -ne '1.0.1' -or
            $CandidateKitPath -or $KitSha256 -or $RequireDualStack -or $Suite -ne 'All') { throw 'CLEAN_ARGUMENTS' }
        $report.suite = if ($ResumeRun) { 'Remaining' } else { 'Clean' }
        $step = 'clean preflight'
        . ([IO.Path]::Combine($PSScriptRoot, 'candidate-008.ps1'))
        . ([IO.Path]::Combine($PSScriptRoot, 'migration-008.ps1'))
        . ([IO.Path]::Combine($PSScriptRoot, 'clean-008.ps1'))
        if ($ResumeRun) {
            . ([IO.Path]::Combine($PSScriptRoot, 'diagnostic-008.ps1'))
            . ([IO.Path]::Combine($PSScriptRoot, 'resume-008.ps1'))
        }
        Invoke-CleanSuite
    } else {
        if ($CandidateKitPath -or $KitSha256) {
            if ($Phase -ne 'Candidate' -or !$CandidateKitPath -or $KitSha256 -notmatch '^[0-9a-f]{64}$') { throw 'CANDIDATE_KIT_ARGUMENTS' }
            . ([IO.Path]::Combine($PSScriptRoot, 'candidate-008.ps1'))
        }
        $prepareVersion = $null
        if ($CandidateKitPath) {
            $step = 'candidate preflight'
            Save-Report
            $root = [Environment]::GetFolderPath('ProgramFiles')
            $svcPath = [IO.Path]::Combine($root, 'Splitway', 'splitway-svc.exe')
            $ui = [IO.Path]::Combine($root, 'Splitway', 'splitway-ui.exe')
            $path = [IO.Path]::Combine($root, "SplitwayLab-$id")
            if ([IO.Directory]::Exists($path)) { throw 'KIT_COLLISION' }
            $kitDir = [IO.Directory]::CreateDirectory($path).FullName
            $kit = Expand-CandidateKit $CandidateKitPath $KitSha256 $kitDir
            $installedHash = Get-Sha256 $svcPath
            $report.kitMode = Get-KitMode $kit $ExpectedVersion $installedHash (Get-Sha256 $ui)
            $report.kitSha256 = $KitSha256
            $prepareVersion = if ($report.kitMode -eq 'upgrade') { $kit.baseVersion } else { $kit.version }
            $null = Get-KitGui $ui
            $image = Wait-KitService $svcPath $installedHash
        } else {
            $step = 'build'
            $image = Get-ServiceBuild
        }
        $step = 'initial state'
        $original = Get-State -ConnectMs 30000 -PrepareVersion $prepareVersion
        $report.build = @{ version=$original.version; serviceSha256=$image.hash }
        if (!$CandidateKitPath -and $ExpectedVersion -and $original.version -ne $ExpectedVersion) { throw 'WRONG_VERSION' }

        $step = 'network'
        $ours = @('Splitway-Rules','Splitway-AmneziaWG','Splitway-OpenVPN')
        $routes = @(Get-NetRoute -ErrorAction Stop | Where-Object { $_.InterfaceAlias -notin $ours })
        if ($routes.DestinationPrefix -notcontains '0.0.0.0/0') { throw 'NO_IPV4_DEFAULT' }
        $dual = $routes.DestinationPrefix -contains '::/0'
        $report.networkScope = if ($dual) { 'IPv4+IPv6' } else { 'IPv4' }
        if (!$dual) {
            $report.exclusions += 'IPv6 (no physical default route)'
            if ($RequireDualStack) { Add-Result 'IPv6' 2 'NO_IPV6_DEFAULT' }
        }
        $path = [IO.Path]::Combine([IO.Path]::GetTempPath(), "splitway-008-$id")
        if ([IO.Directory]::Exists($path)) { throw 'TEMP_COLLISION' }
        $temp = [IO.Directory]::CreateDirectory($path).FullName
        if ($report.kitMode -eq 'upgrade') {
            $step = 'candidate preflight'
            $report.baseline = $report.build
            $report.build = $null
            Assert-CandidateBase $kit $report.baseline $ExpectedVersion
            Save-Report
            $step = 'package'
            $setup = New-CandidateInstaller $kitDir $kit
            $report.installer = @{ kitSha256=$KitSha256; version=$kit.version; sha256=(Get-Sha256 $setup) }
            $copy = [IO.Path]::Combine($out, 'SplitwaySetup.exe')
            [IO.File]::Copy($setup, $copy)
            if ((Get-Sha256 $copy) -ne $report.installer.sha256) { throw 'INSTALLER_COPY_HASH' }
            Add-Result $step 0 'KIT_AND_INSTALLER_VERIFIED'
            Save-Report
            $step = 'upgrade'
            $null = Wait-KitService $svcPath $kit.baseSha256
            $before = Get-State -ConnectMs 30000
            Assert-SavedState $original $before
            if ($before.version -ne $kit.baseVersion) { throw 'BASELINE_CHANGED' }
            $report.guiOpenBeforeSetup = @(Get-KitGui $ui).Count -gt 0
            Install-Candidate -InstallerPath $setup -InstallerHash $report.installer.sha256
            if (@(Get-KitGui $ui).Count) { Close-KitGui $ui }
            elseif ($report.guiOpenBeforeSetup) { Add-Result 'client' 0 'GUI_CLOSED_BY_SETUP' }
        } elseif ($report.kitMode -eq 'retest') {
            if ($original.version -ne $kit.version) { throw 'WRONG_CANDIDATE' }
            Close-KitGui $ui
        }
        if ($CandidateKitPath) {
            $step = 'candidate verification'
            $after = Wait-KitService $svcPath $kit.serviceSha256
            $state = Get-State -ConnectMs 30000
            $report.build = @{ version=$state.version; serviceSha256=$after.hash; uiSha256=(Get-Sha256 $ui) }
            if ($state.version -ne $kit.version) { throw 'WRONG_CANDIDATE' }
            if ($report.build.uiSha256 -ne $kit.uiSha256) { throw 'WRONG_UI' }
            Assert-SavedState $original $state
            $original = $state
            if ($report.kitMode -eq 'upgrade') {
                $report.exclusions = @($report.exclusions | Where-Object { $_ -ne 'installer and upgrade' }) + @('uninstall and repair')
                Add-Result 'upgrade' 0 'CANDIDATE_RUNNING_PROFILE_PRESERVED' 0
            } else {
                Add-Result 'retest' 0 'CANDIDATE_ALREADY_INSTALLED'
            }
        }
        foreach ($stage in $stages) {
            $step = $stage
            Save-Report
            try {
                Invoke-Stage $stage $dual
            } finally {
                try {
                    Confirm-Restored $original
                    Add-Result "$stage service state" 0 'DISCONNECTED_AND_RESTORED'
                } catch { Add-Result "$stage cleanup" 1 'RESTORE_FAILED' }
            }
            if ((Get-Verdict $report.checks) -eq 1) { break }
        }
        if ($kitDir -and (Get-Verdict $report.checks) -ne 1) {
            try {
                if ($Suite -eq 'All') {
                    foreach ($group in 'contract','integration') {
                        $step = $group
                        Save-Report
                        Invoke-GuestTests $kitDir $group $kit.tests.$group
                    }
                }
            } finally {
                try {
                    $last = Get-State
                    if ($last.version -ne $kit.version -or (Get-ServiceBuild).hash -ne $kit.serviceSha256) { throw 'CANDIDATE_CHANGED' }
                    Assert-SavedState $original $last
                    Add-Result 'final service state' 0 'CANDIDATE_DISCONNECTED_AND_RESTORED'
                } catch { Add-Result 'final service state' 1 'CANDIDATE_OR_STATE_CHANGED' }
            }
        }
    }
} catch {
    $reason = $_.Exception.Message
    if ($reason -cnotmatch '^[A-Z][A-Z0-9_]{1,60}$') { $reason = $_.Exception.GetType().Name }
    Add-Result $step 1 $reason
} finally {
    if ($kitDir -and [IO.Directory]::Exists($kitDir)) {
        try {
            [IO.Directory]::Delete($kitDir, $true)
            Add-Result 'candidate files' 0 'REMOVED'
        } catch { Add-Result 'candidate files' 1 'KIT_CLEANUP_FAILED' }
    }
    if ($temp -and [IO.Directory]::Exists($temp)) {
        try {
            [IO.Directory]::Delete($temp, $true)
        } catch { Add-Result 'guest files' 1 'TEMP_CLEANUP_FAILED' }
    }
    $code = Get-Verdict $report.checks
    if ($report.suite -eq 'Remaining') {
        if ($code -eq 0) { $code = Get-ResumeVerdict $report.checks $report.selected }
    } elseif ($code -eq 0 -and @($report.checks | Where-Object { $_.name -in 'dns','004' }).Count -ne @($stages).Count) { $code = 2 }
    if ($report.suite -eq 'Clean' -and $code -eq 0) { $code = Get-CleanVerdict $report.checks }
    if ($report.suite -in 'Clean','Remaining') { $report.active = $null }
    $report.exitCode = $code
    $report.result = @('pass','fail','incomplete')[$code]
    Save-Report
    Write-Host "$($report.phase) $($report.suite) $($report.result) $file"
}
exit $code
