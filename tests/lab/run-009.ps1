# Windows PowerShell 5.1+ or pwsh. No interactive checks or elevation prompts.
# In a checkout the default runs development checks. In a staged lab bundle
# it runs only on a disposable Hyper-V guest with an installed test service.
[CmdletBinding(DefaultParameterSetName='Development')]
param(
    [Parameter(ParameterSetName='Development')][switch]$Development,
    [Parameter(ParameterSetName='CI')][switch]$CI,
    [Parameter(ParameterSetName='Restricted')][switch]$Sandbox,
    [Parameter(ParameterSetName='Lab')][switch]$VM,
    [Parameter(ParameterSetName='Lab')][switch]$DnsOnly,
    [Parameter(ParameterSetName='Lab')][switch]$RequireDualStack,
    [Parameter(ParameterSetName='Lab')][string]$LabRoot,
    [string]$ResultsDirectory
)
$ErrorActionPreference = 'Stop'
$root = [IO.Path]::GetFullPath([IO.Path]::Combine($PSScriptRoot, '..', '..'))
$checkout = [IO.File]::Exists([IO.Path]::Combine($root, 'go.mod'))
$guest = $VM -or $DnsOnly -or $RequireDualStack -or ($LabRoot -and -not $checkout) -or (-not $checkout -and -not $CI -and -not $Sandbox -and -not $Development -and [IO.Path]::GetFileName($PSScriptRoot) -eq '009')
if (-not $ResultsDirectory) {
    $ResultsDirectory = [IO.Path]::Combine($PSScriptRoot, 'runs')
}
$id = [datetime]::UtcNow.ToString('yyyyMMddTHHmmssfffZ') + '-' + [guid]::NewGuid().ToString('N').Substring(0,8)
$out = [IO.Path]::Combine($ResultsDirectory, $id)
[void][IO.Directory]::CreateDirectory($out)
$report = [ordered]@{
    run = $id
    mode = $(if ($guest) {'VM'} elseif ($Sandbox) {'sandbox'} elseif ($CI) {'CI'} else {'development'})
    result = 'incomplete'
    checks = @()
}
$script:code = 0

function Record([string]$Name, [int]$ExitCode) {
    $status = if ($ExitCode -eq 0) { 'pass' } elseif ($guest -and $ExitCode -eq 2) { 'incomplete' } else { 'fail' }
    if ($status -eq 'fail') { $script:code = 1 }
    if ($status -eq 'incomplete' -and !$script:code) { $script:code = 2 }
    $report.checks += [ordered]@{ name=$Name; result=$status; exitCode=$ExitCode }
    Write-Host "$Name $status"
}

function Get-VerificationReason([string]$message) {
    # Never export free-form service messages, which can include addresses.
    switch -Wildcard ($message) {
        'probe: no answer from the VPN resolver *' { return 'DNS_NO_ANSWER' }
        'probe: exit has no DNS server' { return 'DNS_MISSING' }
        'probe: route to the VPN resolver does not go through the TUN*' { return 'DNS_ROUTE_OUTSIDE_TUN' }
        'probe: route to the VPN server * goes through the TUN (loop)' { return 'SERVER_ROUTE_LOOP' }
        'probe: protected destination outside the TUN' { return 'PROTECTED_ROUTE_OUTSIDE_TUN' }
        'probe: dial *' { return 'DNS_DIAL' }
        'probe: write *' { return 'DNS_WRITE' }
        'data plane exited during verification' { return 'DATA_PLANE_EXIT' }
        'connection ended during verification' { return 'VERIFY_ENDED' }
        'context deadline exceeded' { return 'VERIFY_TIMEOUT' }
        default { return 'UNKNOWN' }
    }
}

function Get-LastVerification([datetime]$since) {
    # Keep only a timestamp and an allowlisted reason. A previous run's failure
    # is diagnostic context and never changes the verdict of the current run.
    foreach ($name in 'vpnsvc.log','vpnsvc.log.1') {
        $path = [IO.Path]::Combine($env:ProgramData, 'Splitway', 'logs', $name)
        if (-not [IO.File]::Exists($path)) { continue }
        try {
            $lines = @(Get-Content -LiteralPath $path -Encoding UTF8 -Tail 1000 -ErrorAction Stop | Where-Object { $_ -like '*VERIFY_FAILED*' })
        } catch { continue }
        for ($j = $lines.Count - 1; $j -ge 0; $j--) {
            try {
                $row = $lines[$j] | ConvertFrom-Json -ErrorAction Stop
                if ($row.msg -ne 'session' -or $row.code -ne 'VERIFY_FAILED') { continue }
                $when = ([datetimeoffset]$row.time).UtcDateTime
                if ($when -lt $since -or $when -gt [datetime]::UtcNow) { continue }
                return [ordered]@{ utc = $when.ToString('o'); reason = Get-VerificationReason $row.message }
            } catch { continue }
        }
    }
}

function Set-NetworkScope {
    # Query the whole table so an absent default route is distinct from a CIM error.
    $adapters = @('Splitway-Rules','Splitway-AmneziaWG','Splitway-OpenVPN')
    $routes = @(Get-NetRoute -ErrorAction Stop | Where-Object { $_.InterfaceAlias -notin $adapters })
    if (-not ($routes | Where-Object { $_.DestinationPrefix -eq '0.0.0.0/0' })) { throw 'No physical IPv4 route' }
    $hasIPv6 = [bool]($routes | Where-Object { $_.DestinationPrefix -eq '::/0' })
    if ($RequireDualStack -or $hasIPv6) {
        $report.networkScope = 'IPv4+IPv6'
    } else {
        $report.networkScope = 'IPv4'
        $report.omitted = 'IPv6 skipped: no physical IPv6 default route. This run cannot certify dual-stack support.'
        Write-Host $report.omitted
    }
    Write-Host "Testing $($report.networkScope)"
}

function Invoke-Go([string]$Name, [string]$Arguments) {
    # Use an explicit directory even in AppContainer, where PowerShell cannot
    # enumerate the parent drive. Do not retain console output with profile data.
    $start = New-Object Diagnostics.ProcessStartInfo
    $start.FileName = 'go.exe'
    $start.Arguments = $Arguments
    $start.UseShellExecute = $false
    $start.WorkingDirectory = $root
    $start.RedirectStandardInput = $true
    $proc = [Diagnostics.Process]::Start($start)
    try {
        $proc.StandardInput.Close()
        if (-not $proc.WaitForExit(600000)) {
            $proc.Kill()
            throw "Timeout in $Name"
        }
        Record $Name $proc.ExitCode
    } finally { $proc.Dispose() }
}

# Exercise only the file launcher, without the guest setup or an account change.
# The null SID cannot be a Windows logon identity. The child must exit before IPC.
function Test-ExportProbeLaunch {
    $source = [IO.Path]::Combine($PSScriptRoot, 'run-backup.ps1')
    $tokens = $null
    $errors = $null
    $ast = [System.Management.Automation.Language.Parser]::ParseFile($source, [ref]$tokens, [ref]$errors)
    $builder = $ast.Find({
        param($node)
        $node -is [System.Management.Automation.Language.FunctionDefinitionAst] -and $node.Name -eq 'New-ExportProbe'
    }, $true)
    if (-not $builder) { throw 'Missing probe launcher' }
    . ([scriptblock]::Create($builder.Extent.Text))
    $temp = [IO.Path]::Combine($out, 'probe test.ps1')
    $info = New-ExportProbe $temp 'S-1-0-0'
    $process = $null
    try {
        # Reserve enough room for a full local account SID on a different VM.
        if ($info.FileName.Length + $info.Arguments.Length + 64 -gt 1024 -or $info.Arguments -notmatch ' -File "') {
            throw 'Invalid credentialed PowerShell command line'
        }
        $info.WorkingDirectory = $root
        $process = [Diagnostics.Process]::Start($info)
        if (-not $process.WaitForExit(30000)) {
            $process.Kill()
            throw 'Probe launcher timed out'
        }
        if ($process.ExitCode -ne 6) { throw 'Expected identity mismatch before IPC' }
    } finally {
        if ($process) { $process.Dispose() }
        [IO.File]::Delete($temp)
    }
}

function Test-EngineFiles {
    $lock = [IO.File]::ReadAllText([IO.Path]::Combine($root,'engines','engines.lock')) | ConvertFrom-Json
    $sha = [Security.Cryptography.SHA256]::Create()
    try {
        $count = 0
        foreach ($engine in $lock.engines) {
            $dir = [IO.Path]::Combine($root,'engines','bin',$engine.name)
            foreach ($binary in $engine.binaries.PSObject.Properties) {
                $file = [IO.Path]::Combine($dir,[IO.Path]::GetFileName($binary.Name))
                $data = [IO.File]::OpenRead($file)
                try { $actual = [BitConverter]::ToString($sha.ComputeHash($data)).Replace('-','') }
                finally { $data.Dispose() }
                if ($actual -ne $binary.Value) { throw "Engine hash mismatch for $($binary.Name)" }
                $count++
            }
        }
        if ($count -eq 0) { throw 'Empty engine manifest' }
        Record "Engine SHA-256 ($count files)" 0
    } finally { $sha.Dispose() }
}

try {
    foreach ($case in @('009','backup','dns','004')) {
        $path = [IO.Path]::Combine($PSScriptRoot, "run-$case.ps1")
        $tokens = $null
        $errors = $null
        [void][System.Management.Automation.Language.Parser]::ParseFile($path, [ref]$tokens, [ref]$errors)
        if ($errors.Count -gt 0) {
            Record "Syntax: run-$case.ps1 at line $($errors[0].Extent.StartLineNumber)" 1
            throw 'PowerShell syntax check failed'
        }
    }
    Record 'PowerShell syntax (4 scripts)' 0
    if (-not $guest -and $checkout) {
        try {
            Test-ExportProbeLaunch
            Record 'Backup probe launch and identity guard' 0
        } catch {
            Record 'Backup probe launch and identity guard' 1
            throw
        }
    }
    if ($guest) {
        if (-not $LabRoot) { $LabRoot = $root }
        $principal = New-Object Security.Principal.WindowsPrincipal([Security.Principal.WindowsIdentity]::GetCurrent())
        $machine = Get-CimInstance Win32_ComputerSystem
        if ($machine.Model -ne 'Virtual Machine' -or $machine.Manufacturer -ne 'Microsoft Corporation' -or
            $machine.PartOfDomain -or -not $principal.IsInRole([Security.Principal.WindowsBuiltInRole]::Administrator)) {
            throw 'Requires an elevated process in a disposable standalone Hyper-V guest'
        }
        if ((Get-Service splitway-svc).Status -ne 'Running') { throw 'Lab service is not running' }
        Set-NetworkScope
        $prior = Get-LastVerification ([datetime]::UtcNow.AddDays(-1))
        if ($prior) { $report.previousVerificationFailure = $prior }
        $report.suite = if ($DnsOnly) { 'dns' } else { 'all' }
        $cases = if ($DnsOnly) { 'dns' } else { 'backup','dns','004' }
        foreach ($case in $cases) {
            $path = [IO.Path]::Combine($PSScriptRoot,"run-$case.ps1")
            $flags = @()
            if ($case -eq 'backup') { $flags = @('-AuditOnly') }
            if ($case -eq '004') { $flags = @('-SkipInstall','-Audit') }
            if ($case -ne 'backup' -and $report.networkScope -eq 'IPv4') { $flags += '-IPv4Only' }
            $stageStart = [datetime]::UtcNow
            & powershell.exe -NoProfile -NonInteractive -ExecutionPolicy Bypass -File $path -LabRoot $LabRoot -ResultsDirectory $out @flags
            $stageCode = $LASTEXITCODE
            Record $case $stageCode
            if ($case -ne 'backup') {
                $failed = Get-LastVerification $stageStart
                if ($failed) {
                    $report.checks[-1].verificationFailure = $failed
                    Write-Host "$case VERIFY_FAILED $($failed.reason)"
                }
            }
            # Missing network controls do not invalidate independent route tests.
            # DNS cleanup errors return 1, so only a clean incomplete run continues.
            if (-not $DnsOnly -and $case -eq 'dns' -and $stageCode -eq 2) {
                Write-Host 'DNS evidence is incomplete. Continuing route checks.'
                continue
            }
            if ($stageCode -ne 0) { break }
        }
    } elseif ($Sandbox) {
        if (-not $checkout) { throw 'Sandbox mode requires a checkout' }
        $report.omitted = 'OS pipe, TCP owner, live network, ACL, startup, GUI build, installer and VM checks require other environments.'
        Test-EngineFiles
        Invoke-Go 'Go vet' 'vet ./internal/... ./cmd/... ./tests/contract/... ./tests/integration/...'
        Invoke-Go 'Session, data, policy, WFP and service' 'test -timeout=120s -count=1 ./internal/session ./internal/backup ./internal/store ./internal/subscription ./internal/profile ./internal/rules ./internal/policy ./internal/platform/windows/wfp ./cmd/vpnsvc'
        Invoke-Go 'Engine adapters' 'test -timeout=120s -count=1 -skip=TestManagementOwnerUsesServerEndOfConnection|TestTesterDelays ./internal/engine/openvpn ./internal/engine/singbox'
        Invoke-Go 'In-memory IPC' 'test -timeout=120s -count=1 -skip=TestPipe ./internal/ipc'
        Invoke-Go 'Route rollback' 'test -count=1 -run=TestExitRoute ./internal/platform/windows'
        Invoke-Go 'Editor conflicts' 'test -count=5 -run=TestIPCRulesConcurrentSnapshots ./tests/contract'
    } else {
        if (-not $checkout) { throw 'Development and CI checks require the source checkout' }
        Push-Location -LiteralPath $root
        try {
            if ($CI) {
                . ./installer/toolchain.ps1
                Assert-ReleaseGo
            } else {
                if (-not (Test-Path frontend/node_modules/typescript)) {
                    & npm.cmd --prefix frontend ci --no-audit --no-fund
                    if ($LASTEXITCODE) { throw 'npm ci failed' }
                }
                & go.exe run ./tools/fetchengines
                if ($LASTEXITCODE) { throw 'Could not prepare verified engines' }
            }
            Test-EngineFiles
            & npm.cmd --prefix frontend run test:rules
            Record 'Rule editor' $LASTEXITCODE
            & npm.cmd --prefix frontend run build
            Record 'Frontend build' $LASTEXITCODE
            if ($script:code) { throw 'Frontend checks failed' }
            & ./tools/check.ps1
            Record 'Go tests, vet, lint, typecheck and notices' $LASTEXITCODE
        } finally { Pop-Location }
    }
} catch {
    Write-Host ('Stopped at script line ' + $_.InvocationInfo.ScriptLineNumber + ' (' + $_.Exception.GetType().Name + ')')
    if (-not $script:code) { Record 'Prerequisites or command execution' 1 }
} finally {
    if ($report.checks.Count -eq 0) { $script:code = 2 }
    $report.result = if ($script:code -eq 1) { 'fail' } elseif ($script:code) { 'incomplete' } else { 'pass' }
    $file = [IO.Path]::Combine($out,'report.json')
    [IO.File]::WriteAllText($file, ($report | ConvertTo-Json -Depth 6))
    Write-Host "$($report.mode) $($report.result) $file"
}
exit $script:code
