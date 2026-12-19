# Windows PowerShell 5.1. No guest entry point, network, setup or live service.
$ErrorActionPreference = 'Stop'
foreach ($file in 'prepare-016.ps1','run-011-client.ps1','etl-015.ps1','state-016.ps1','run-016.ps1') {
    $source = [IO.File]::ReadAllText("$PSScriptRoot\$file")
    $errors = $tokens = $null
    $ast = [Management.Automation.Language.Parser]::ParseInput($source,[ref]$tokens,[ref]$errors)
    if ($errors.Count) { throw $errors[0] }
}
foreach ($name in 'Get-Verdict016','Assert-Paths016','Assert-Package016','Get-Routes016',
    'Get-Leftovers016','Save-DemoState016','Assert-Uninstalled016',
    'Use-DemoSource016','Set-LocalSource016','Set-Demo016','Watch-Demo016','Wait-Phase016','Invoke-Setup016','Clear-Cache016','Assert-Plain016','Record016') {
    $def = $ast.Find({
        param($node)
        $node -is [Management.Automation.Language.FunctionDefinitionAst] -and $node.Name -eq $name
    },$true)
    if (!$def) { throw "missing $name" }
    . ([scriptblock]::Create($def.Extent.Text))
}

function Reject016($Failure,[scriptblock]$Action) {
    try { & $Action } catch {
        if ($_.Exception.Message -eq $Failure) { return }
        throw
    }
    throw "Expected $Failure"
}

$root016 = '\\tsclient\D\Lab'
$folder016 = "$root016\run\016"
Assert-Paths016 $root016 $folder016 "$folder016\A\SplitwaySetup.exe"
foreach ($path in '.\SplitwaySetup.exe',"$folder016\A\Splitway.msi","$folder016\B\SplitwaySetup.exe",'C:\SplitwaySetup.exe') {
    Reject016 'INSTALLER_PATH' { Assert-Paths016 $root016 $folder016 $path }
}
$hash = 'b' * 64
$build = @{version='1.3.161';installerSha256=$hash;serviceSha256=$hash;uiSha256=$hash;helperSha256=$hash;coreSha256=$hash}
$kit = @{b=$build}
Assert-Package016 '1.3.161.0' $hash $build
Reject016 'INSTALLER_VERSION' { Assert-Package016 '1.3.160' $hash $build }
Reject016 'INSTALLER_HASH' { Assert-Package016 '1.3.161' ('c' * 64) $build }
if ((Get-Verdict016 @()) -ne 2 -or (Get-Verdict016 @(0,0)) -ne 0 -or
    (Get-Verdict016 @(0,2)) -ne 2 -or (Get-Verdict016 @(2,1,0)) -ne 1) { throw 'verdict' }

$child = @{run='fixture';suite='016-routes';revision=1;traceTun=$true;build=$build;exitCode=0;result='pass';checks=@()}
foreach ($name in 'service','baseline','input','policy','connect','closed-tcp','bypass','interfaces','capture-cleanup','cleanup') {
    $child.checks += @{name=$name;exitCode=0}
}
if ((Get-Routes016 $child $build 'fixture' 0) -ne 0) { throw 'route pass' }
if ((Get-Routes016 $null $build 'fixture' 0) -ne 2) { throw 'no report' }
if ((Get-Routes016 $child $build 'other' 0) -ne 1) { throw 'stale report' }
$child.checks[-1].exitCode=1
if ((Get-Routes016 $child $build 'fixture' 0) -ne 1) { throw 'cleanup failure' }
$child.checks[-1].exitCode=0
$child.checks = @($child.checks | Where-Object name -ne 'interfaces')
if ((Get-Routes016 $child $build 'fixture' 0) -ne 2) { throw 'no interface evidence' }
$child.manualCaptureCheck=$true
if ((Get-Routes016 $child $build 'fixture' 2) -ne 1) { throw 'capture stop' }

# Exercise the real validation branches with a harmless empty file and
# a stub process. Never execute the input, even when its exit code is zero.
function Assert-Local016($Exe,$Build) { Assert-Package016 $Build.version $hash $Build }
function Invoke-Process016($Name,$Exe,$Arguments,$Directory,$TimeoutMs) {
    if ($Exe -ne $dummy -or $Arguments -notmatch '^/quiet /norestart /log ' -or $TimeoutMs -ne 600000) {
        throw 'setup arguments'
    }
    return $mockExit
}
$work = [IO.Path]::Combine([IO.Path]::GetTempPath(),('test016-' + [guid]::NewGuid().ToString('N')))
[void][IO.Directory]::CreateDirectory($work)
try {
    $out = $work
    $report = @{checks=@()}
    Record016 'mock' 0 @{evidence=$true}
    if (([IO.File]::ReadAllText("$work\mock.log") | ConvertFrom-Json).exitCode -ne 0) { throw 'report' }
    # Recreate an uninstalled demo, including a cached package and retained data.
    & {
        $folders = [ordered]@{FEED="$work\old-feed"; CACHE="$work\old-cache"; DATA="$work\old-data"}
        $report = @{}
        $Demo = $false
        $Repeat = $false
        if ((Get-Leftovers016 $folders).Count) { throw 'clean guest' }
        foreach ($path in $folders.Values) { [void][IO.Directory]::CreateDirectory($path) }
        [void][IO.Directory]::CreateDirectory("$work\B")
        [IO.File]::WriteAllText("$work\old-cache\cached.exe",'cached')
        [IO.File]::WriteAllText("$work\old-data\settings",'keep')
        Reject016 'CLEAN_GUEST_REQUIRED_FEED' { Get-Leftovers016 $folders }
        $Demo = $true
        Reject016 'DEMO_REMNANTS_USE_REPEAT' { Save-DemoState016 $folders '.prior' }
        foreach ($file in 'update.json','update.json.sig') {
            [IO.File]::WriteAllText("$work\B\$file",'match')
            [IO.File]::WriteAllText("$work\old-feed\$file",'match')
        }
        [IO.File]::WriteAllText("$work\old-feed\update.json.sig",'other')
        Reject016 'DEMO_REMNANTS_USE_REPEAT' { Save-DemoState016 $folders '.prior' }
        [IO.File]::WriteAllText("$work\old-feed\update.json.sig",'match')
        [IO.File]::WriteAllText("$work\old-data.taken",'occupied')
        Reject016 'ARCHIVE_EXISTS_DATA' { Save-DemoState016 $folders '.taken' }
        # Simulate another writer creating the final destination between
        # validation and Move. The first two directories must be put back.
        & {
            function Test-Path { return $false }
            Reject016 'CANNOT_PRESERVE_DATA' { Save-DemoState016 $folders '.taken' }
        }
        if ((Get-Leftovers016 $folders).Count -ne 3 -or $report.saved.Count -or
            [IO.File]::ReadAllText("$work\old-data.taken") -ne 'occupied') { throw 'partial rename' }
        Save-DemoState016 $folders '.prior'
        if ((Get-Leftovers016 $folders).Count -or $report.saved.Count -ne 3 -or
            [IO.File]::ReadAllText("$work\old-cache.prior\cached.exe") -ne 'cached' -or
            [IO.File]::ReadAllText("$work\old-data.prior\settings") -ne 'keep') { throw 'demo data lost' }

        # The operator may have removed the feed or cache by hand.
        [void][IO.Directory]::CreateDirectory($folders.DATA)
        Reject016 'DEMO_REMNANTS_USE_REPEAT' { Save-DemoState016 $folders '.again' }
        $Repeat = $true
        Save-DemoState016 $folders '.again'
        if ($report.saved.Count -ne 1 -or $report.saved[0] -ne 'DATA') { throw 'partial leftovers' }
        [IO.File]::WriteAllText($folders.CACHE,'not a folder')
        Reject016 'UNSAFE_DIRECTORY_CACHE' { Save-DemoState016 $folders '.again' }

        # Installed products, services and processes still block repeats.
        function Get-Process { if ($block -eq 'CLIENT_RUNNING') { return $true } }
        function Get-CimInstance { if ($block -eq 'SERVICE_STILL_INSTALLED') { return $true } }
        function Get-ItemProperty { if ($block -eq 'PRODUCT_STILL_INSTALLED') { return @{DisplayName='Splitway'} } }
        function Test-Path($LiteralPath) { return ($block -eq 'START_MENU_SHORTCUT_REMAINS') }
        foreach ($block in 'CLIENT_RUNNING','SERVICE_STILL_INSTALLED','PRODUCT_STILL_INSTALLED','START_MENU_SHORTCUT_REMAINS') {
            Reject016 $block { Assert-Uninstalled016 }
        }
        $block='none'
        Assert-Uninstalled016
    }
    Write-Host 'PASS 016 repeat after uninstall, archive, overwrite protection and installed-client guards'
    $dummy = "$work\empty.dat"
    [IO.File]::WriteAllText($dummy,'')
    $mockExit=0
    Invoke-Setup016 'normal' $dummy $build
    Reject016 'DOWNGRADE_EXPECTED_1638' { Invoke-Setup016 'downgrade' $dummy $build -Downgrade }
    $mockExit=1638
    Invoke-Setup016 'downgrade' $dummy $build -Downgrade
    $mockExit=1603
    Reject016 'BURN_FAILED' { Invoke-Setup016 'normal' $dummy $build }
    $mockExit=3010
    Reject016 'REBOOT_REQUIRED' { Invoke-Setup016 'normal' $dummy $build }
    $cache = "$work\updates"
    $assets = @('SplitwaySetup.exe','update.json','update.json.sig')
    [void][IO.Directory]::CreateDirectory("$cache\1.3.161")
    $ui = @{Id=70;HasExited=$false}
    [IO.File]::WriteAllText("$cache\lab016-70-1.3.161-installed",'')
    Wait-Phase016 $ui $build 'installed' 10
    [IO.File]::WriteAllText("$cache\lab016-70-1.3.161-installFailed",'')
    Reject016 'UPDATE_FAILED' { Wait-Phase016 $ui $build 'installed' 10 }
    $ui.Id=71
    Reject016 'PROGRESS_TIMEOUT' { Wait-Phase016 $ui $build 'installed' 10 }
    [IO.File]::WriteAllText("$cache\1.3.161\SplitwaySetup.exe.part",'')
    # A demo configures only the client preferences. No VPN fixtures.
    . "$PSScriptRoot\state-016.ps1"
    function Open-State016 { return @{pipe=[IO.MemoryStream]::new()} }
    $mockDemo = @{}
    function Invoke-State016($Channel,$Method,$Data) {
        if ($Method -eq 'settings.set') { $mockDemo.settings = $Data.Clone(); return }
        if ($Method -eq 'settings.get') { return $mockDemo.settings }
        throw 'Unexpected IPC method in demo'
    }
    $kit.a = @{version='1.3.160'}
    Set-Demo016 $kit.a
    $s = $mockDemo.settings
    if ($s.language -ne 'ru' -or $s.updateCheck -ne 'on' -or $s.autoDownload -ne $false -or
        $s.presetUpdates -ne $false -or $s.lastUpdateCheck -or $s.skippedVersion) { throw 'demo preferences' }

    function Wait-Client016 { return @{Id=72;HasExited=$false} }
    function Assert-Install016($Build) {
        if ($Build.version -ne '1.3.161') { throw 'wrong demo target' }
        return @{guiPath='test';servicePid=73}
    }
    # Stub link creation with plain disposable files. Never create a link
    # or open a network path in a host fixture.
    $feed = "$work\feed"
    [void][IO.Directory]::CreateDirectory($feed)
    [void][IO.Directory]::CreateDirectory("$work\B")
    [IO.File]::WriteAllText("$work\B\SplitwaySetup.exe",'local')
    function New-Item($ItemType,$Path,$Target) {
        if ($ItemType -ne 'SymbolicLink' -or $Target -eq 'blocked') { throw 'blocked' }
        [IO.File]::WriteAllText($Path,$Target)
    }
    if ((Use-DemoSource016 'blocked') -or (Use-DemoSource016 'wrong-size') -or
        [IO.File]::Exists("$feed\SplitwaySetup.exe")) { throw 'unusable demo source' }
    if (!(Use-DemoSource016 'other')) { throw 'redirected source' }
    $report.downloadSource = 'tsclient'
    [IO.File]::WriteAllText("$cache\lab016-71-1.3.160-failed",'')
    Watch-Demo016 $ui 'test' 0
    if ([IO.File]::ReadAllText("$feed\SplitwaySetup.exe") -ne 'local') { throw 'local fallback' }
    [IO.File]::Delete("$cache\lab016-71-1.3.160-failed")
    $report.downloadSource = 'local'
    Watch-Demo016 $ui 'test' 0
    if ($report.checks[-1].exitCode -ne 2) { throw 'idle demo should be incomplete' }
    $ui.HasExited=$true
    Watch-Demo016 $ui 'test' 0
    if ($report.checks[-1].exitCode -ne 2) { throw 'closed demo should be incomplete' }
    foreach ($phase in 'downloading','ready','installing') {
        [IO.File]::WriteAllText("$cache\lab016-71-1.3.160-$phase",'')
    }
    [IO.File]::WriteAllText("$cache\lab016-72-1.3.161-installed",'')
    Watch-Demo016 $ui 'test' 0
    if ($report.checks[-1].exitCode -ne 0 -or $report.checks[-1].evidence.observed.installCancelled) {
        throw 'direct upgrade should pass'
    }
    [IO.File]::WriteAllText("$cache\lab016-71-1.3.160-installCancelled",'')
    $ui.HasExited=$false
    Watch-Demo016 $ui 'test' 0
    if (!$report.cancelledOnA -or $report.checks[-1].exitCode -ne 2) { throw 'cancel leaves A running' }
    $ui.HasExited=$true
    Watch-Demo016 $ui 'test' 0
    if ($report.checks[-1].exitCode -ne 0 -or !$report.checks[-1].evidence.observed.installCancelled) {
        throw 'retry should pass'
    }
    [IO.File]::WriteAllText("$cache\lab016-72-1.3.161-installFailed",'')
    Reject016 'UPDATE_FAILED' { Watch-Demo016 $ui 'test' 0 }
    Clear-Cache016
    if ([IO.Directory]::Exists($cache)) { throw 'cache not removed' }
} finally { [IO.Directory]::Delete($work,$true) }
& "$PSScriptRoot\test-state-016.ps1"
Write-Host 'PASS 016 guest fixtures (no installation or network)'
