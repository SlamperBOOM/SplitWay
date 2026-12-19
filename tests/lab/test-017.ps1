# Windows PowerShell 5.1. No installation, desktop, network or service access.
$ErrorActionPreference = 'Stop'
$file = [IO.Path]::Combine($PSScriptRoot,'run-017.ps1')
$tokens = $errors = $null
$ast = [Management.Automation.Language.Parser]::ParseFile($file,[ref]$tokens,[ref]$errors)
if ($errors.Count) { throw $errors[0] }
foreach ($name in 'Assert-InstallerPath','Assert-Installer','Get-Verdict','Wait-ClientService',
    'Assert-Shortcut','Assert-SetupExit','Get-DisplayScale','Assert-Launch','Remove-LocalStage','Get-WindowVerdict',
    'Assert-Registration','Assert-UpgradeInputs','Assert-Marker','Assert-Purged','Get-QuietVerdict','Get-QuietOptions','Assert-Removed','Get-PassiveVerdict','Invoke-Regression','Get-PageVerdict','Assert-CaptureMode',
    'Initialize-Observer','Invoke-VisualUpgrade','Test-SetupAssets') {
    $def = $ast.Find({
        param($node)
        $node -is [Management.Automation.Language.FunctionDefinitionAst] -and $node.Name -eq $name
    },$true)
    if (!$def) { throw "missing $name" }
    . ([scriptblock]::Create($def.Extent.Text))
}
function Expect-Rejection([scriptblock]$Action,[string]$Expected) {
    try { & $Action } catch {
        if ($_.Exception.Message -cne $Expected) { throw }
        return
    }
    throw "Expected $Expected"
}
$kit = @{version='1.2.17'; installerSha256=('a'*64)}
Assert-InstallerPath '\\tsclient\D\Lab\017\SplitwaySetup.exe'
foreach ($bad in '.\SplitwaySetup.exe','D:\Lab\SplitwaySetup.exe','\\tsclient\D\Lab\Splitway.msi',
    '\\tsclient\D\Lab\..\SplitwaySetup.exe','\\server\D\Lab\SplitwaySetup.exe') {
    Expect-Rejection { Assert-InstallerPath $bad } 'INSTALLER_PATH'
}
Assert-Installer '1.2.17' ('A'*64) $kit
Expect-Rejection { Assert-Installer '1.2.16' ('A'*64) $kit } 'INSTALLER_VERSION'
Expect-Rejection { Assert-Installer '1.2.17' ('B'*64) $kit } 'INSTALLER_HASH'
Expect-Rejection { Assert-Installer '1.2.17' '' @{} } 'INSTALLER_VERSION'
$previous = @{version='1.0.0';installerSha256=('b'*64)}
Assert-Installer '1.0.0.0' ('B'*64) $previous '1.0.0'
Expect-Rejection { Assert-Installer '1.2.17' ('A'*64) $kit '1.0.0' } 'INSTALLER_VERSION'
Expect-Rejection { Assert-Installer '1.0.0' ('A'*64) $previous '1.0.0' } 'INSTALLER_HASH'
Assert-UpgradeInputs $true $true $false $true
Expect-Rejection { Assert-UpgradeInputs $false $true $false $true } 'UPGRADE_MODE'
Expect-Rejection { Assert-UpgradeInputs $true $false $false $false } 'UPGRADE_MODE'
Expect-Rejection { Assert-UpgradeInputs $true $true $true $false } 'UPGRADE_MODE'
$visible = @{version='1.2.17.0';bundle=$true;hidden=$false}
$hidden = @{version='1.2.17';bundle=$false;hidden=$true}
Assert-Registration @($visible,$hidden) '1.2.17'
Expect-Rejection { Assert-Registration @($hidden) '1.2.17' } 'REGISTRATION'
Expect-Rejection { Assert-Registration @($visible,$visible) '1.2.17' } 'REGISTRATION'
Expect-Rejection { Assert-Registration @($visible) '1.0.0' } 'REGISTRATION'
Expect-Rejection { Assert-Registration @($visible,@{version='1.0.0';hidden=$true}) '1.2.17' } 'REGISTRATION'
Expect-Rejection { Assert-Registration @(@{version='1.2.17';hidden=$false;bundle=$false}) '1.2.17' } 'REGISTRATION'
if ((Get-QuietVerdict @{samples=0}) -ne 2 -or (Get-QuietVerdict @{samples=1;window=$false}) -ne 0 -or
    (Get-QuietVerdict @{samples=1;window=$true}) -ne 1) { throw 'Quiet verdict' }
Assert-UpgradeInputs $true $false $false $true $true
Expect-Rejection { Assert-UpgradeInputs $false $false $false $false $true } 'UPGRADE_MODE'
Expect-Rejection { Assert-UpgradeInputs $true $true $false $true $true } 'UPGRADE_MODE'
Expect-Rejection { Assert-UpgradeInputs $true $false $true $true $true } 'UPGRADE_MODE'
if ((Get-PassiveVerdict @{window=$true;progress=$true}) -ne 0 -or
    (Get-PassiveVerdict @{window=$true;progress=$false}) -ne 2 -or
    (Get-PassiveVerdict @{window=$true;progress=$true;options=$true}) -ne 1 -or
    (Get-PassiveVerdict @{window=$false;progress=$false}) -ne 2) { throw 'Passive verdict' }
& {
    $source = [IO.Path]::Combine($PSScriptRoot,'SetupWindow017.cs')
    $upgrade = $true
    $kit = @{observerSha256=('f'*64);themeSha256=('a'*64);previous=@{themeSha256=('b'*64)}}
    Expect-Rejection { Initialize-Observer $source } 'OBSERVER_HASH'
    $sha = [Security.Cryptography.SHA256]::Create()
    try { $kit.observerSha256 = [BitConverter]::ToString($sha.ComputeHash([IO.File]::ReadAllBytes($source))).Replace('-','') }
    finally { $sha.Dispose() }
    Initialize-Observer $source
    $repair = $true
    if ([SetupWindow017]::Capture([IntPtr]::Zero,0,$null,[ref]$repair) -or $repair) { throw 'Invalid window accepted' }
}
& {
    $Screenshots = $true
    $kit = @{baSha256='pinned';focusSha256='plugin';themeSha256='new';previous=@{themeSha256='old'}}
    $hashes = @{'thm.xml'='new';'wixstdba.exe'='pinned';'SplitwayFocus.dll'='plugin'}
    function Get-FileHash($LiteralPath,$Algorithm) { @{Hash=$hashes[[IO.Path]::GetFileName($LiteralPath)]} }
    $path = 'C:\fixture\wixstdba.exe'
    if (!(Test-SetupAssets $path $false) -or (Test-SetupAssets $path $true)) { throw 'New theme identity' }
    $hashes['SplitwayFocus.dll'] = 'mismatch'
    if (Test-SetupAssets $path $false) { throw 'Wrong plugin' }
    $hashes['thm.xml'] = 'old'
    if (!(Test-SetupAssets $path $true) -or (Test-SetupAssets $path $false)) { throw 'Older theme identity' }
    $hashes['wixstdba.exe'] = 'mismatch'
    if (Test-SetupAssets $path $true) { throw 'Wrong bootstrapper' }
}
Assert-CaptureMode $true $true $false $false
Assert-CaptureMode $true $true $true $true
Expect-Rejection { Assert-CaptureMode $true $false $false $false } 'CAPTURE_MODE'
Expect-Rejection { Assert-CaptureMode $true $true $true $false } 'CAPTURE_MODE'
$manage = @{manage=$true;'manage-warning'=$true}
$remove = @{remove=$false;'remove-warning'=$false}
if ((Get-PageVerdict 'upgrade' @('update','progress','updated')) -ne 0 -or
    (Get-PageVerdict 'upgrade' @('install','updated')) -ne 1 -or
    (Get-PageVerdict 'upgrade' @('update','progress')) -ne 2 -or
    (Get-PageVerdict 'maintenance-cancel' @('manage','manage-warning') $manage) -ne 0 -or
    (Get-PageVerdict 'maintenance-cancel' @('manage') @{manage=$false}) -ne 1 -or
    (Get-PageVerdict 'maintenance-cancel' @('manage') $manage) -ne 2 -or
    (Get-PageVerdict 'maintenance-cancel' @('manage-warning')) -ne 1 -or
    (Get-PageVerdict 'settings' @('remove','remove-warning','removed') $remove) -ne 0 -or
    (Get-PageVerdict 'settings' @('remove','remove-warning','removed')) -ne 2 -or
    (Get-PageVerdict 'settings' @('remove') @{remove=$true}) -ne 1 -or
    (Get-PageVerdict 'settings' @('remove','remove-warning') @{remove=$false;'remove-warning'=$true}) -ne 1 -or
    (Get-PageVerdict 'settings' @('remove','removed') $remove) -ne 2 -or
    (Get-PageVerdict 'settings' @('remove-warning','removed')) -ne 1 -or
    (Get-PageVerdict 'install' @('install','progress','installed')) -ne 0 -or
    (Get-PageVerdict 'cancel' @()) -ne 2) { throw 'Screenshots verdict' }
Assert-SetupExit 1638 $false $true
Expect-Rejection { Assert-SetupExit 0 $false $true } 'DOWNGRADE_RESULT'
Expect-Rejection { Assert-SetupExit 1603 $false $true } 'DOWNGRADE_RESULT'
Expect-Rejection { Assert-SetupExit 1638 $false } 'SETUP_FAILED'
Assert-SetupExit 0 $false
Assert-SetupExit 1602 $true
Assert-SetupExit -2147023294 $true
Expect-Rejection { Assert-SetupExit 0 $true } 'CANCEL_FAILED'
Expect-Rejection { Assert-SetupExit 1602 $false } 'SETUP_FAILED'
Expect-Rejection { Assert-SetupExit 3010 $false } 'RESTART_REQUIRED'
Assert-Shortcut $true $true 'app.exe' 'app.exe'
Assert-Shortcut $false $false '' 'app.exe'
Expect-Rejection { Assert-Shortcut $false $true 'app.exe' 'app.exe' } 'DESKTOP_SHORTCUT'
Expect-Rejection { Assert-Shortcut $true $false '' 'app.exe' } 'DESKTOP_SHORTCUT'
Expect-Rejection { Assert-Shortcut $true $true 'other.exe' 'app.exe' } 'SHORTCUT_TARGET'
Assert-Launch 'app.exe' 'app.exe' $false
Expect-Rejection { Assert-Launch 'app.exe' 'app.exe' $true } 'ELEVATED_UI'
Expect-Rejection { Assert-Launch 'other.exe' 'app.exe' $false } 'UI_PATH'
foreach ($dpi in 96,120,144,168,192) {
    if ((Get-DisplayScale $dpi) -ne ($dpi*100/96)) { throw 'DPI' }
}
if ((Get-DisplayScale 0) -or (Get-DisplayScale 120) -ne 125) { throw 'Unexpected scale' }
if ((Get-Verdict @()) -ne 2 -or (Get-Verdict @(0,0)) -ne 0 -or
    (Get-Verdict @(0,2)) -ne 2 -or (Get-Verdict @(2,1)) -ne 1) { throw 'Verdict' }
if ((Get-WindowVerdict @{scalePercent=100;icon=$true;focusAfterElevation=$true} $false) -ne 0 -or
    (Get-WindowVerdict @{scalePercent=100;icon=$true} $true) -ne 0 -or
    (Get-WindowVerdict @{scalePercent=125;icon=$true;focusAfterElevation=$true} $false) -ne 0 -or
    (Get-WindowVerdict @{scalePercent=0;icon=$true} $true) -ne 0 -or
    (Get-WindowVerdict @{icon=$true;focusAfterElevation=$true} $false) -ne 0 -or
    (Get-WindowVerdict @{icon=$null} $true) -ne 2 -or
    (Get-WindowVerdict @{scalePercent=150;icon=$true} $false) -ne 2 -or
    (Get-WindowVerdict @{scalePercent=200;icon=$false} $true) -ne 1 -or
    (Get-WindowVerdict @{scalePercent=200;icon=$true;focusAfterElevation=$false} $false) -ne 1) {
    throw 'Window verdict'
}
function Get-CimInstance { return @{State='Stopped';ProcessId=0} }
Expect-Rejection { Wait-ClientService 0 } 'SERVICE_TIMEOUT'
function Get-CimInstance { return @{State='Running';ProcessId=45} }
if ((Wait-ClientService 1).ProcessId -ne 45) { throw 'Service' }
# A running program or a scanner can hold either the EXE or a setup log.
# Keep the fixture private to this test. Never execute the stub.
$fixture = [IO.Path]::Combine([IO.Path]::GetTempPath(),'Splitway017-test-'+[guid]::NewGuid().ToString('N'))
if ([IO.Directory]::Exists($fixture)) { throw 'Fixture already exists' }
[void][IO.Directory]::CreateDirectory($fixture)
try {
    $marker = [IO.Path]::Combine($fixture,'marker.test')
    $id = 'synthetic-017'
    Expect-Rejection { Assert-Marker $marker $id } 'MARKER_MISSING'
    [IO.File]::WriteAllText($marker,$id)
    Assert-Marker $marker $id
    Expect-Rejection { Assert-Marker $marker 'different' } 'MARKER_CHANGED'
    Expect-Rejection { Assert-Purged $fixture } 'DATA_REMAINS'
    $upgrade = $markerCreated = $true
    $PurgeTestData = $false
    if ((Get-QuietOptions 'baseline') -ne ' DesktopShortcut=0') { throw 'A shortcut' }
    Expect-Rejection { Get-QuietOptions 'purge' } 'UPGRADE_MODE'
    $PurgeTestData = $true
    if ((Get-QuietOptions 'reinstall') -ne ' DesktopShortcut=0' -or
        (Get-QuietOptions 'purge') -ne ' /uninstall RemoveUserData=1') { throw 'Purge options' }
    if ((Get-QuietOptions 'shortcut-a') -ne ' DesktopShortcut=1' -or
        (Get-QuietOptions 'restore-a') -ne ' DesktopShortcut=1' -or
        (Get-QuietOptions 'quiet-upgrade') -ne ' DesktopShortcut=0' -or
        (Get-QuietOptions 'passive-upgrade') -ne '' -or (Get-QuietOptions 'downgrade') -ne '' -or
        (Get-QuietOptions 'repair') -ne ' /repair' -or
        (Get-QuietOptions 'keep') -ne ' /uninstall' -or
        (Get-QuietOptions 'remove') -ne ' /uninstall') { throw 'Unattended setup options' }
    function Get-CimInstance { }
    function Get-SplitwayRegistration { }
    function Record-Step($Name,$Code,$Evidence) {
        if ($Name -ne 'uninstall-state' -or $Code -or !$Evidence.markerRetained) { throw 'Uninstall evidence' }
    }
    $dataDir = $fixture
    $shortcut = $menu = [IO.Path]::Combine($fixture,'absent.lnk')
    $files = @{uiSha256=$shortcut}
    Assert-Removed $false
    Expect-Rejection { Assert-Removed $true } 'DATA_REMAINS'
    $files.uiSha256 = $marker
    Expect-Rejection { Assert-Removed $false } 'BINARY_REMAINS'
    [IO.File]::Delete($marker)
    Expect-Rejection { Get-QuietOptions 'purge' } 'MARKER_MISSING'
    $stub = [IO.Path]::Combine($fixture,'SplitwaySetup.exe')
    $log = [IO.Path]::Combine($fixture,'setup.log')
    [IO.File]::WriteAllText($stub,'fixture')
    [IO.File]::WriteAllText($log,'fixture')
    $held = [IO.File]::OpenRead($log)
    try {
        $blocked = Remove-LocalStage $fixture -TimeoutMs 0
        if ($blocked.stageRemoved -or $blocked.attempts -ne 1 -or $blocked.lastFailure.step -ne 'directory' -or
            $blocked.lastFailure.hresult -ne 0x80070020 -or [IO.File]::Exists($stub)) { throw 'Locked log cleanup' }
        if (($blocked | ConvertTo-Json -Depth 4).Contains([IO.Path]::GetFileName($fixture))) { throw 'Path in cleanup report' }
    } finally { $held.Dispose() }
    [IO.File]::WriteAllText($stub,'fixture')
    [IO.File]::SetAttributes($stub,[IO.FileAttributes]::ReadOnly)
    $held = [IO.File]::OpenRead($stub)
    try {
        $clean = & {
            function Start-Sleep { $held.Dispose() }
            Remove-LocalStage $fixture
        }
        if (!$clean.stageRemoved -or $clean.attempts -ne 2 -or $clean.firstFailure.step -ne 'installer' -or
            $clean.firstFailure.hresult -ne 0x80070020 -or [IO.Directory]::Exists($fixture)) { throw 'Cleanup retry' }
    } finally { $held.Dispose() }
} finally {
    if ([IO.File]::Exists($stub)) { [IO.File]::SetAttributes($stub,[IO.FileAttributes]::Normal) }
    if ([IO.Directory]::Exists($fixture)) { [IO.Directory]::Delete($fixture,$true) }
}
Assert-Purged $fixture
# Exercise the exact order and expected target states without launching a process.
function Invoke-Setup($Action) { "run-$Action" }
function Assert-UpgradeState($Name,$Expected,$Build,$Shortcut) {
    if ($Expected.version -ne $Build.version) { throw 'Unexpected target build' }
    "$Name-$($Expected.version)-$Shortcut"
}
function Assert-Removed($Purge,$Name) { "$Name-$Purge" }
$kit = $report = @{version='B';previous=@{version='A'};build=@{version='B'}}
foreach ($PurgeTestData in $true,$false) {
    $steps = @(Invoke-Regression)
    $last = if ($PurgeTestData) { 'purge' } else { 'remove' }
    $expected = @('run-quiet-upgrade','quiet-upgrade-B-False','run-keep','keep-False',
        'run-restore-a','restore-a-A-True','run-passive-upgrade','passive-upgrade-B-True',
        'run-repair','repair-B-True','run-downgrade','downgrade-B-True',"run-$last","$last-$PurgeTestData")
    if (($steps -join ',') -cne ($expected -join ',')) { throw "Regression flow: $steps" }
}
function Invoke-SettingsRemoval { 'open-settings' }
$steps = @(Invoke-VisualUpgrade)
$expected = @('run-upgrade','upgrade-B-','run-downgrade','downgrade-B-','run-maintenance-cancel',
    'maintenance-cancel-B-','open-settings','settings-True')
if (($steps -join ',') -cne ($expected -join ',')) { throw "Visual flow: $steps" }
Write-Host 'PASS 017 visual, unattended, passive, repair, downgrade, upgrade, retention, paths, identity, setup/cancel exit, shortcuts, launch, DPI, verdicts, service timeout and cleanup'
