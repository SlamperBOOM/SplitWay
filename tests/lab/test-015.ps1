# Windows PowerShell 5.1. Parse the actual kit and exercise only synthetic evidence.
$ErrorActionPreference = 'Stop'
if ($PSVersionTable.PSVersion.Major -ne 5 -or $PSVersionTable.PSVersion.Minor -ne 1) { throw 'Use Windows PowerShell 5.1' }
$functions = @{
    'run-015.ps1' = @()
    'etl-015.ps1' = @()
    'test-etl-015.ps1' = @()
    'run-011-client.ps1' = @('Assert-InstallerPath','Assert-Installer','Wait-ClientService','Get-Verdict','Get-RouteVerdict')
    'test-011-client.ps1' = @()
    'access-015.ps1' = @('Check-Denial')
    'checks-015.ps1' = @('Assert-LabUrl','Test-SecretText','Read-LogEvidence','Assert-SharingKit','Invoke-StandardProbe','Initialize-RetestService','Restore-RetestService')
    'prepare-015.ps1' = @('Get-ReleaseHash','Assert-ShareTestEvidence')
    'manual-015.ps1' = @('Assert-CopiedText')
    'test-015.ps1' = @()
}
foreach ($file in $functions.Keys) {
    $tokens = $errors = $null
    $ast = [Management.Automation.Language.Parser]::ParseFile("$PSScriptRoot\$file",[ref]$tokens,[ref]$errors)
    if (!$ast -or $errors.Count) { throw "Syntax error in $file at $($errors[0].Extent.StartLineNumber) $($errors[0].Message)" }
    foreach ($name in $functions[$file]) {
        $definition = $ast.Find({
            param($node)
            $node -is [Management.Automation.Language.FunctionDefinitionAst] -and $node.Name -eq $name
        },$true)
        if (!$definition) { throw "Missing $name" }
        . ([scriptblock]::Create($definition.Extent.Text))
    }
}
function Expect-Failure([string]$Expected,[scriptblock]$Action) {
    try { & $Action } catch {
        if ($_.Exception.Message -cne $Expected) { throw "Unexpected error in $Expected" }
        return
    }
    throw "Accepted unsafe case $Expected"
}

$Sharing015 = $true
$hash = 'b' * 64
$kit = @{version='1.2.16';installerSha256=$hash;serviceSha256=$hash;uiSha256=$hash;coreSha256=$hash
    automatedTests='pass';revision=3;scripts=@{}}
foreach ($file in $functions.Keys) { $kit.scripts[$file] = $hash }
function Get-FileHash { @{Hash=$hash} }
Assert-SharingKit $kit
$kit.revision = 2
Expect-Failure 'WRONG_KIT' { Assert-SharingKit $kit }
$kit.revision = 3
$kit.scripts.'access-015.ps1' = 'c' * 64
Expect-Failure 'SCRIPT_HASH' { Assert-SharingKit $kit }
Assert-InstallerPath '\\tsclient\D\Lab\run\015-r3\SplitwaySetup.exe'
Assert-Installer '1.2.16.0' $hash $kit
Expect-Failure 'INSTALLER_PATH' { Assert-InstallerPath '.\SplitwaySetup.exe' }
Expect-Failure 'INSTALLER_PATH' { Assert-InstallerPath '\\tsclient\D\Lab\run\015\Splitway.msi' }
Expect-Failure 'INSTALLER_HASH' { Assert-Installer '1.2.16' ('c'*64) $kit }
Expect-Failure 'INSTALLER_VERSION' { Assert-Installer '1.2.15' $hash $kit }
Expect-Failure 'INSTALLER_VERSION' { Assert-Installer '1.0.12' $hash $kit }
$metadata = "D:\bin\splitway-svc.exe: go1.27.1 SHA256=$hash"
if ((Get-ReleaseHash $metadata 'splitway-svc.exe' 'go1.27.1') -ne $hash) { throw 'metadata' }
Expect-Failure 'Expected one Assert-ReleaseBinary hash for splitway-ui.exe (go1.27.1)' {
    Get-ReleaseHash $metadata 'splitway-ui.exe' 'go1.27.1'
}
$cases = 'TestExportShareRoundTrip','TestShareSubscription','TestShareMember','TestShareAuthorization',
    'TestQRExactURI','TestQRMemberRoundTrip','TestQRDenied','TestQRSize','TestClipboardOrigin','TestShareConsent',
    'TestShareHandoff','TestShareScope','TestShareDescription','TestShareApprovedExport','TestQRLayout','TestQRSeconds'
$log = @('[setup] Installing frontend packages...')
$log += $cases | ForEach-Object { "--- PASS: $_ (0.01s)" }
$log += @('[build] Building installer...',$metadata)
$log = $log -join "`r`n"
Assert-ShareTestEvidence $log
Expect-Failure 'Missing Go test evidence for TestQRDenied' {
    Assert-ShareTestEvidence $log.Replace('PASS: TestQRDenied ', 'SKIP: TestQRDenied ')
}
if ((Get-ReleaseHash $log 'splitway-svc.exe' 'go1.27.1') -ne $hash) { throw 'bootstrap metadata' }
function Get-CimInstance { @{State='Start Pending';ProcessId=0} }
function Start-Sleep {}
Expect-Failure 'SERVICE_TIMEOUT' { Wait-ClientService -TimeoutMs 0 }

# Mocks only. No service is contacted, even for the positive case.
function Get-CimInstance { $mockService }
function Get-Process { $mockUI }
function Invoke-Monitor($Tool,$Options) {
    if ($Tool -ne 'sc.exe') { throw 'Unexpected tool' }
    $script:serviceActions += $Options
    if ($Options -eq 'stop splitway-svc') { $mockService.State='Stopped' }
    return @{code=0}
}
$report = @{}
$serviceActions = @()
$mockService = $null
Expect-Failure 'SERVICE_MISSING' { Initialize-RetestService $kit }
$mockService = @{State='Stopped';PathName=('"{0}\Splitway\splitway-svc.exe" run' -f $env:ProgramFiles)}
Expect-Failure 'SERVICE_STOPPED' { Initialize-RetestService $kit }
$StartIfStopped = $true
$kit.coreSha256 = 'f'*64
Expect-Failure 'BUILD' { Initialize-RetestService $kit }
$kit.coreSha256 = $hash
$mockService.State='Running'
Initialize-RetestService $kit
if ($serviceActions.Count -or $startedForTest) { throw 'Unexpected service change' }
$mockService.State='Stopped'
Initialize-RetestService $kit
$mockService.State='Running'
$mockService.ProcessId=123
$servicePid=456
$state='Disconnected'
Expect-Failure 'SERVICE_RESTORE_UNSAFE' { Restore-RetestService }
$servicePid=123
$mockUI=$true
Expect-Failure 'SERVICE_RESTORE_UNSAFE' { Restore-RetestService }
$mockUI=$false
Restore-RetestService
if (!$startedForTest -or ($serviceActions -join ',') -ne 'start splitway-svc,stop splitway-svc') {
    throw 'Failed to restore the initial service state'
}

Check-Denial @{v=1;error=@{code='INSUFFICIENT_RIGHTS'}}
Expect-Failure 'UNEXPECTED_REPLY' { Check-Denial @{v=1;error=@{code='NOT_FOUND'}} }
Expect-Failure 'UNEXPECTED_DATA' { Check-Denial @{v=1;result=@{uri='synthetic'}} }
Expect-Failure 'UNEXPECTED_REPLY' { Check-Denial @{v=1} }
Expect-Failure 'UNEXPECTED_DATA' {
    Check-Denial @{v=1;error=@{code='INSUFFICIENT_RIGHTS';message='error vless://test.invalid'}}
}
Expect-Failure 'UNEXPECTED_DATA' {
    Check-Denial @{v=1;error=@{code='INSUFFICIENT_RIGHTS';data=@{token='fixture'}}}
}
$url = 'https://test.invalid/api?k=synthetic-secret&x=2'
Assert-CopiedText Subscription $url $url
Assert-CopiedText Member 'ss://fixture' $url
Expect-Failure 'URL_MISMATCH' { Assert-CopiedText Subscription $url.ToUpperInvariant() $url }
Expect-Failure 'URL_MISMATCH' { Assert-CopiedText Subscription 'https://test.invalid/api' $url }
Expect-Failure 'UNEXPECTED_MEMBER_TEXT' { Assert-CopiedText Member "ss://a`nvless://b" $url }
Expect-Failure 'UNEXPECTED_MEMBER_TEXT' { Assert-CopiedText Member "ss://a#$url" $url }
Assert-LabUrl $url
Expect-Failure 'SUBSCRIPTION_INPUT' { Assert-LabUrl 'http://test.invalid' }
Test-SecretText 'trojan://[REDACTED]' $url
Expect-Failure 'SECRET_IN_OUTPUT' { Test-SecretText "fixture $url" $url }
Expect-Failure 'SECRET_IN_OUTPUT' { Test-SecretText 'token=synthetic-secret' $url }
Expect-Failure 'SECRET_IN_OUTPUT' { Test-SecretText 'vless://fixture' $url }
function Get-ServiceLogMark { @{created=12;length=10} }
if ((Read-LogEvidence $null $url).code -ne 2 -or
    (Read-LogEvidence @{created=12;length=10} $url).code -ne 2 -or
    (Read-LogEvidence @{created=11;length=9} $url).code -ne 2) { throw 'missing evidence' }
if ((Get-Verdict @()) -ne 2 -or (Get-Verdict @(0,0)) -ne 0 -or
    (Get-Verdict @(0,2)) -ne 2 -or (Get-Verdict @(2,1)) -ne 1) { throw 'verdict precedence' }
$before = @{physicalTunnel=2;physicalBypass=2}
$active = @{physicalTunnel=0;physicalBypass=3;tunTunnel=1;tunBypass=2}
if ((Get-RouteVerdict $before $active) -ne 0) { throw 'route pass' }
$before.physicalTunnel=0
if ((Get-RouteVerdict $before $active) -ne 2) { throw 'missing positive control' }
$active.physicalTunnel=1
if ((Get-RouteVerdict $before $active) -ne 1) { throw 'leak must win' }
Write-Host "PASS 015 synthetic checks on Windows PowerShell $($PSVersionTable.PSVersion)"
