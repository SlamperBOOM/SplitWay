# Windows PowerShell 5.1. No service, desktop, clipboard, real inputs or VM required.
$ErrorActionPreference = 'Stop'
if ($PSVersionTable.PSVersion.ToString() -notlike '5.1.*') { throw 'Windows PowerShell 5.1 required' }
$path = "$PSScriptRoot\run-015-desktop.ps1"
$raw = [IO.File]::ReadAllBytes($path)
if ($raw.Length -lt 3 -or $raw[0] -ne 239 -or $raw[1] -ne 187 -or $raw[2] -ne 191) { throw 'Missing UTF-8 BOM' }
foreach ($scriptFile in $PSCommandPath,$path) {
    $tokens = $errors = $null
    $ast = [Management.Automation.Language.Parser]::ParseFile($scriptFile,[ref]$tokens,[ref]$errors)
    if (!$ast -or $errors.Count) { throw "Parse failed at $($errors[0].Extent.StartLineNumber) $($errors[0].Message)" }
}
. "$PSScriptRoot\checks-015.ps1"
foreach ($name in 'Get-ReviewMode','Assert-ReviewCleanGuest','Assert-ReviewSource','Assert-ReviewSetup','Assert-ReviewFiles',
    'Assert-ReviewService','Import-ReviewSubscription','Get-SubscriptionAddCode','Get-DesktopVerdict','Get-ObservationCode','Test-DesktopCopy',
    'Measure-ClipboardItem','Invoke-DesktopStep','Invoke-BusyStep') {
    $def = $ast.Find({
        param($node)
        $node -is [Management.Automation.Language.FunctionDefinitionAst] -and $node.Name -eq $name
    },$true)
    if (!$def) { throw "Missing $name" }
    . ([scriptblock]::Create($def.Extent.Text))
}

# Compile the native declarations without calling them. Then run the actual critical
# section against fake user32 functions, including failures during cleanup.
$src = [IO.File]::ReadAllText($path)
$start = $src.IndexOf("using System;")
$end = $src.IndexOf("'@", $start)
$native = $src.Substring($start,$end-$start)
Add-Type -TypeDefinition $native.Replace('class Desk015','class NativeApi015')
$body = $native.Substring($native.IndexOf('public static void ObserveBusy('))
if ($body -match 'DllImport') { throw 'Unexpected P/Invoke in fixture' }
$api = @'
using System;
public static class Desk015 {
    public static uint seq = 15;
    public static bool locked, lost, closed, destroyed;
    public static string fault;
    public static bool marker = true, readLocked;
    public static string kind;
    public static uint GetClipboardSequenceNumber() { return seq; }
    public static uint RegisterClipboardFormat(string name) { return name == "SplitWay.SharedURI" ? 50000u : 0u; }
    public static bool IsClipboardFormatAvailable(uint format) {
        if (locked) readLocked = true;
        return format == 13 ? kind == "text" : format == 50000 && marker;
    }
    public static int CountClipboardFormats() { return kind == "empty" ? 0 : 1; }
    static IntPtr GetModuleHandle(string name) { return (IntPtr)1; }
    static IntPtr CreateWindowEx(params object[] args) { return fault == "window" ? IntPtr.Zero : (IntPtr)2; }
    static bool OpenClipboard(IntPtr owner) { return locked = owner == (IntPtr)2 && fault != "open"; }
    static IntPtr GetOpenClipboardWindow() { return lost || !locked ? IntPtr.Zero : (IntPtr)2; }
    static bool CloseClipboard() { closed=true; locked=false; return fault != "close"; }
    static bool DestroyWindow(IntPtr window) { destroyed=true; return fault != "destroy"; }
'@
Add-Type -TypeDefinition ($api + $body.Replace('Marshal.GetLastWin32Error()', '1418'))
function Get-QRWindow { return [IntPtr]::Zero }
function Get-Clipboard {
    param([string]$Format,[switch]$Raw)
    if ([Desk015]::locked) { [Desk015]::readLocked = $true }
    if ($case.unreadable -or ($case.afterError -and $script:observed)) { throw 'synthetic-secret' }
    if ($case.race -and $script:observed) { [Desk015]::seq++ }
    return $script:currentText
}
function Read-Observation([string]$Prompt,$Trace,[int]$Seconds=180) {
    if ($case.name -eq 'busy' -and !$script:armed) {
        if ([Desk015]::locked) { throw 'locked before review' }
        $script:armed = $true
        return [int]$case.ready
    }
    if ($case.fault -eq 'lost') { [Desk015]::lost=$true; [Desk015]::locked=$false }
    if (!$case.fault -and [Desk015]::locked -ne ($case.name -eq 'busy')) { throw 'lock state' }
    if ($case.interrupt) { throw 'fixture-interrupt' }
    $script:observed = $true
    if ($case.change) {
        [Desk015]::seq++
        $script:currentText = 'synthetic-secret-new'
    }
    if ($case.ContainsKey('text')) { $script:currentText = $case.text }
    if ($case.afterKind) { [Desk015]::kind = $case.afterKind }
    if ($case.time) { $Trace.shown=$true; $Trace.closed=$true; $Trace.visibleMs=$case.time }
    return $case.answer
}
function Add-Observation([string]$Name,[int]$Code,[hashtable]$Evidence) {
    if ($Code -ne $case.want) { throw "Case $index ($Name) returned $Code, expected $($case.want)" }
    if ($case.reason -ne $Evidence.reason) { throw "Case $index wrong reason $($Evidence.reason)" }
    if ($case.fault -eq 'close' -and ($Evidence.manualCode -ne 0 -or $Evidence.closeError -ne 1418 -or
        $Evidence.released -or $report.clipboardReleased -or $Evidence.measured)) { throw 'lost unlock evidence' }
    if ($case.compare -and $Evidence.clipboard -cne $case.compare) { throw "Case $index comparison" }
    $script:count++
    $row = $Evidence | ConvertTo-Json -Compress -Depth 4
    if ($row -match '://|synthetic-secret|fixture-link|digest|[a-zA-Z0-9+/]{43}=') { throw 'sensitive evidence' }
}

$report = @{}
$url = 'https://test.invalid/api?k=synthetic-secret&x=2'
$member = 'vless://fixture-link'
$initial = "synthetic-secret`r`n "
$count = 0
$index = 0
foreach ($case in @(
    @{name='review-cancel';answer=0;change=$true;text=$initial;compare='same';want=0},
    @{name='uac-cancel';answer=0;change=$true;text=$initial.ToUpperInvariant();compare='changed';want=1},
    @{name='qr-close';answer=0;time=1234;change=$true;text=$initial.TrimEnd();compare='changed';want=1},
    @{name='qr-cancel';answer=0;kind='empty';afterKind='empty';change=$true;compare='same';want=0},
    @{name='qr-cancel';answer=0;kind='empty';afterKind='text';change=$true;compare='changed';want=1},
    @{name='qr-cancel';answer=0;afterKind='empty';change=$true;compare='changed';want=1},
    @{name='qr-focus';answer=0;time=1234;change=$true;text=$initial;compare='same';want=0},
    @{name='qr-focus';answer=0;time=1234;kind='other';compare='same';want=0},
    @{name='qr-focus';answer=0;time=1234;kind='other';change=$true;compare='unknown';want=2},
    @{name='qr-focus';answer=0;time=1234;kind='other';afterKind='text';change=$true;compare='changed';want=1},
    @{name='qr-timer';answer=0;time=60000;afterError=$true;compare='unknown';want=2},
    @{name='qr-timer';answer=0;time=60000;race=$true;compare='unknown';want=2},
    @{name='busy';answer=0;change=$true;text=$initial;compare='same';want=0},
    @{name='busy';answer=0;unreadable=$true;compare='unknown';want=2},
    @{name='subscription';answer=0;initialText=$url;text=$url;want=1},
    @{name='subscription';answer=0;initialText=$url;change=$true;text=$url;want=0},
    @{name='review-cancel';answer=0;want=0},
    @{name='review-cancel';answer=0;change=$true;want=1},
    @{name='review-cancel';answer=0;time=300;want=1},
    @{name='uac-cancel';answer=0;want=0},
    @{name='uac-cancel';answer=0;change=$true;want=1},
    @{name='busy';answer=0;want=0},
    @{name='busy';answer=0;change=$true;want=1},
    @{name='busy';answer=2;want=2},
    @{name='busy';ready=2;want=2},
    @{name='busy';ready=1;want=1},
    @{name='busy';answer=1;want=1},
    @{name='busy';fault='window';reason='WINDOW_FAILED';want=1},
    @{name='busy';fault='open';reason='OPEN_FAILED';want=1},
    @{name='busy';answer=0;fault='lost';reason='LOCK_LOST';want=1},
    @{name='busy';answer=0;fault='close';change=$true;reason='UNLOCK_FAILED';want=1},
    @{name='busy';answer=0;fault='destroy';reason='WINDOW_CLEANUP';want=1},
    @{name='busy';interrupt=$true;reason='OBSERVATION_FAILED';want=1},
    @{name='subscription';answer=0;change=$true;text=$url;want=0},
    @{name='subscription';answer=0;change=$true;text=$url.ToUpperInvariant();want=1},
    @{name='member';answer=0;change=$true;text=$member;want=0},
    @{name='member';answer=0;change=$true;text="$member $member";want=1},
    @{name='member';answer=0;change=$true;text="$member#$url";want=1},
    @{name='member';answer=0;change=$true;noMarker=$true;text=$member;want=1},
    @{name='member';answer=0;change=$true;race=$true;text=$member;want=2},
    @{name='member';answer=0;want=1},
    @{name='qr-cancel';answer=0;time=567;want=1},
    @{name='qr-cancel';answer=0;want=0},
    @{name='qr-close';answer=0;time=1000;want=0},
    @{name='qr-focus';answer=0;want=2},
    @{name='qr-focus';answer=0;time=2500;want=0},
    @{name='qr-timer';answer=0;want=2},
    @{name='qr-focus';answer=0;time=2000;change=$true;want=1},
    @{name='qr-timer';answer=0;time=60030;want=0},
    @{name='qr-timer';answer=0;time=3000;want=1},
    @{name='qr-timer';answer=0;time=68000;want=1},
    @{name='qr-close';answer=1;time=1500;want=1},
    @{name='qr-focus';answer=2;want=2}
)) {
    $index++
    $script:observed = $false
    $script:currentText = if ($case.initialText) { $case.initialText } else { $initial }
    [Desk015]::kind = if ($case.kind) { $case.kind } else { 'text' }
    [Desk015]::marker = !$case.noMarker
    if ($case.name -eq 'busy') {
        $script:armed = $false
        [Desk015]::fault = $case.fault
        [Desk015]::closed = [Desk015]::lost = [Desk015]::destroyed = $false
        $report = @{}
        Invoke-BusyStep
        if ([Desk015]::closed -ne (!$case.ready -and $case.fault -notin 'window','open','lost')) { throw "bad close $index" }
        if ([Desk015]::destroyed -ne (!$case.ready -and $case.fault -ne 'window')) { throw "bad destroy $index" }
        if ($case.interrupt -and !$report.clipboardReleased) { throw 'cleanup' }
    } else { Invoke-DesktopStep $case.name 'test' }
    if ([Desk015]::locked -or [Desk015]::readLocked -or $index -ne $count) { throw 'lock or result missing' }
}
$pass = @{exitCode=0}; $fail = @{exitCode=1}; $missing = @{exitCode=2}
if ((Get-DesktopVerdict @()) -ne 2 -or (Get-DesktopVerdict @($pass)) -ne 0 -or
    (Get-DesktopVerdict @($pass,$missing)) -ne 2 -or
    (Get-DesktopVerdict @($missing,$fail,$pass)) -ne 1) { throw 'verdict' }
function Expect-ReviewFailure([string]$Reason,[scriptblock]$Test) {
    try { & $Test } catch {
        if ($_.Exception.Message -cne $Reason) { throw "Unexpected result for $Reason" }
        return
    }
    throw "Accepted unsafe case $Reason"
}
$hash = 'a' * 64
$meta = @{version='1.2.16';installerSha256=$hash;uiSha256=$hash;serviceSha256=$hash;coreSha256=$hash}
Assert-ReviewSetup $meta '1.2.16.0' $hash
Expect-ReviewFailure 'INSTALLER_VERSION' { Assert-ReviewSetup $meta '1.2.15' $hash }
Expect-ReviewFailure 'INSTALLER_HASH' { Assert-ReviewSetup $meta '1.2.16' ('b' * 64) }
$kit = '\\tsclient\D\Lab\run\015-r4'
$Section = 'Review'
$FreshInstall = $ImportTestSubscription = $false
$InstallerPath = $null
if ((Get-ReviewMode $kit) -ne 'installed') { throw 'retest mode' }
$FreshInstall = $true
foreach ($badPath in '',"$kit\wrong.exe",'.\SplitwaySetup.exe',"$kit\SplitwaySetup.msi","$kit\..\015-r4\SplitwaySetup.exe") {
    $InstallerPath = $badPath
    Expect-ReviewFailure 'INSTALLER_PATH' { Get-ReviewMode $kit }
}
$InstallerPath = "$kit\SplitwaySetup.exe"
$ImportTestSubscription = $true
if ((Get-ReviewMode $kit) -ne 'install') { throw 'clean install mode' }
$FreshInstall = $false
Expect-ReviewFailure 'IMPORT_MODE' { Get-ReviewMode $kit }
$ImportTestSubscription = $false
if ((Get-ReviewMode $kit) -ne 'upgrade') { throw 'upgrade mode' }
$Section = 'All'
Expect-ReviewFailure 'INSTALLER_PATH' { Get-ReviewMode $kit }

# The clean path must work without the previous kit, files or service.
function Test-Path([string]$LiteralPath,[string]$PathType) {
    if ($LiteralPath -like '*015-r2*') { throw 'unexpected previous kit lookup' }
    if ($LiteralPath -like 'HKLM:*') { return $registered }
    if ($PathType -eq 'Leaf') { return $hasClient }
    return $hasFolder
}
function Get-ChildItem {
    [pscustomobject]@{} | Add-Member -MemberType ScriptMethod -Name GetValue -Value { 'Splitway 1.2.15' } -PassThru
}
function Get-Process { $mockProcess }
function Get-CimInstance { $mockService }
$registered = $hasFolder = $hasClient = $false
$mockProcess = $mockService = $null
Assert-ReviewSource 'install'
$mockProcess = @{Id=1}
Expect-ReviewFailure 'CLOSE_CLIENT' { Assert-ReviewSource 'install' }
$mockProcess = $null
$mockService = @{State='Stopped'}
Expect-ReviewFailure 'CLEAN_GUEST_REQUIRED' { Assert-ReviewSource 'install' }
$mockService = $null
$hasFolder = $true
Expect-ReviewFailure 'CLEAN_GUEST_REQUIRED' { Assert-ReviewSource 'install' }
$hasFolder = $false
$registered = $true
Expect-ReviewFailure 'CLEAN_GUEST_REQUIRED' { Assert-ReviewSource 'install' }
$registered = $false
$files = @{uiSha256='ui';serviceSha256='svc';coreSha256='core'}
function Get-FileHash { @{Hash=$hash} }
Expect-ReviewFailure 'CLIENT_MISSING' { Assert-ReviewFiles $meta }
$hasClient = $true
$mockService = @{State='Stopped';ProcessId=0;PathName='"svc" run'}
Assert-ReviewService $meta -BeforeUpgrade
$mockService.PathName = '"other" run'
Expect-ReviewFailure 'SERVICE_PATH' { Assert-ReviewService $meta -BeforeUpgrade }
$meta.coreSha256 = 'b' * 64
Expect-ReviewFailure 'BUILD_HASH' { Assert-ReviewService $meta -BeforeUpgrade }

# Only the explicitly requested test subscription may be added, exactly once.
foreach ($known in 'SUBSCRIPTION_ACCESS','SUBSCRIPTION_NETWORK','SUBSCRIPTION_EXPIRED','BAD_REQUEST') {
    if ((Get-SubscriptionAddCode $known) -cne $known) { throw 'lost subscription error code' }
}
foreach ($untrusted in $null,$url,'SECRET','SUBSCRIPTION_NETWORK synthetic-secret') {
    if ((Get-SubscriptionAddCode $untrusted) -cne 'UNKNOWN') { throw 'unsafe subscription error code' }
}
function Read-ReviewReply([string]$Method,$Data) {
    switch ($Method) {
        'subscription.list' {
            if ($script:added -or $exists) {
                if ($mismatch) { return @{id='wrong'} }
                return @{id='test';profileIds=@('node')}
            }
        }
        'subscription.add' {
            if ($Data.url -cne $url -or $script:added) { throw 'invalid add' }
            $script:added = $true
            return @{subscription=@{id='test';profileIds=@('node')}}
        }
        'profile.list' {
            if (!$missing) { return @{id='node';subscriptionId='test';protocol='vless'} }
            return @{id='unrelated';subscriptionId='test';protocol='vless'}
        }
        default { throw 'unexpected RPC' }
    }
}
$script:added = $missing = $mismatch = $false
$exists = $true
Expect-ReviewFailure 'SUBSCRIPTION_EXISTS' { Import-ReviewSubscription $url }
if ($script:added) { throw 'existing subscription modified' }
$exists = $false
if ((Import-ReviewSubscription $url) -ne 1 -or !$script:added) { throw 'test subscription' }
$script:added = $false
$missing = $true
Expect-ReviewFailure 'SUBSCRIPTION_EMPTY' { Import-ReviewSubscription $url }
$script:added = $false
$mismatch = $true
Expect-ReviewFailure 'SUBSCRIPTION_VERIFY' { Import-ReviewSubscription $url }
Write-Host "PASS $count desktop cases, clean install, upgrade, retest, subscription, lock cleanup, verdicts and parser"
