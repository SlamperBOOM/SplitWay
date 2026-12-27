# Windows PowerShell 5.1. Called by the combined runner in a disposable Hyper-V guest.
[CmdletBinding()]
param([switch]$VM, [string]$LabRoot, [string]$ResultsDirectory, [string]$BuildPath)

# Select individual tests with synthetic sources. Never run the whole test binary.
$tests028 = [ordered]@{
    'notifications' = @('TestReleaseNotificationActivation','TestReleaseNotificationFilter',
        'TestNotificationCenterReleaseRetry','TestNotificationCenterLatestOffer')
    'reminders' = @('TestReleaseReminders')
    'skip-restart' = @('TestReleaseSkipAcrossRestart')
    'tray-actions' = @('TestTrayReleaseActions')
    'download' = @('TestRejectBadUpdate','TestDownloadAndRecheckCache','TestCancelDownload',
        'TestAutomaticDownloadConsent','TestAutomaticDownloadOnceAndRestart')
    'window-activation' = @('TestLab028Assets')
    'tray-confirmation' = @('TestLab028Desktop')
    'standard-user' = @()
}
$steps028 = [ordered]@{
    'standard-user' = @('standard-user')
    'window-activation' = @('banner','visible','visible-closed','minimised','minimised-closed','hidden','hidden-closed','later')
    'tray-confirmation' = @('downloading','cancel','cancelled','ready','review','confirmation','signed-fixture')
}

function Get-Options028 {
    $names = foreach ($group in $tests028.Values) { $group }
    return '-lab028 -test.v -test.timeout=120s -test.run=^(' + ($names -join '|') + ')$'
}

# Export allowlisted evidence only. A binary reporting PASS with zero selected
# tests, skipped tests, or an unfinished WebView sequence is never sufficient.
function Get-Report028([string]$Run, [string]$Log, $NativeExit, [bool]$Cleanup) {
    $observed = @()
    $passed = @()
    $failed = @()
    $complete = $false
    foreach ($line in ($Log -split '\r?\n')) {
        if ($line -cmatch '^LAB028 ([a-z0-9-]+)$') { $observed += $Matches[1] }
        if ($line -cmatch '^--- PASS: (Test\w+) \(') { $passed += $Matches[1] }
        if ($line -cmatch '^--- FAIL: (Test\w+) \(') { $failed += $Matches[1] }
        if ($line -ceq 'PASS') { $complete = $true }
    }
    $checks = foreach ($key in $tests028.Keys) {
        $code = 0
        $markers = @()
        foreach ($test in $tests028[$key]) {
            if (@($passed -ceq $test).Count -ne 1) { $code = 2 }
        }
        foreach ($mark in $steps028[$key]) {
            if (@($observed -ceq $mark).Count -eq 1) { $markers += $mark }
            else { $code = 2 }
        }
        foreach ($test in $tests028[$key]) {
            if ($test -cin $failed) { $code = 1 }
        }
        [pscustomobject]@{name=$key;exitCode=$code;markers=$markers}
    }
    $code = 0
    if (!$complete -or 2 -in $checks.exitCode) { $code = 2 }
    if ($null -eq $NativeExit -or $NativeExit -ne 0 -or !$Cleanup -or $failed.Count -gt 0) { $code = 1 }
    [pscustomobject]@{
        suite='028';run=$Run;checks=@($checks);cleanup=$Cleanup
        result=@('pass','fail','incomplete')[$code];exitCode=$code
        source='signed-fixture';input='simulated-toast-and-tray';ui='Wails-WebView2'
        probeExit=$NativeExit
    }
}

function Get-Desktop028 {
    Add-Type -TypeDefinition @'
using System;
using System.Runtime.InteropServices;
public static class Splitway028Desktop {
    [DllImport("advapi32.dll")] static extern bool OpenProcessToken(IntPtr process, uint access, out IntPtr token);
    [DllImport("advapi32.dll")] static extern bool GetTokenInformation(IntPtr token, int type, out int value, int size, out int length);
    [DllImport("kernel32.dll")] static extern bool CloseHandle(IntPtr handle);
    public static bool Limited(IntPtr process) {
        IntPtr token;
        if (!OpenProcessToken(process, 8, out token)) return false;
        try {
            int elevated, size;
            return GetTokenInformation(token, 20, out elevated, 4, out size) && elevated == 0;
        } finally { CloseHandle(token); }
    }
}
'@
    $shell = New-Object -ComObject Shell.Application
    $hwnd = $loc = $locRoot = 0
    $windows = $shell.Windows()
    try { $app = $windows.FindWindowSW([ref]$loc,[ref]$locRoot,8,[ref]$hwnd,1).Document.Application }
    catch { $app = $null }
    $sessionId = [Diagnostics.Process]::GetCurrentProcess().SessionId
    $explorer = @(Get-Process explorer | Where-Object SessionId -eq $sessionId)[0]
    if (!$explorer -or ![Splitway028Desktop]::Limited($explorer.Handle)) { throw 'STANDARD_DESKTOP_REQUIRED' }
    $owner = Invoke-CimMethod -InputObject (Get-CimInstance Win32_Process -Filter "ProcessId=$($explorer.Id)" -OperationTimeoutSec 5) -MethodName GetOwnerSid -OperationTimeoutSec 5
    if ($owner.Sid -ne [Security.Principal.WindowsIdentity]::GetCurrent().User.Value) { throw 'USE_SAME_ACCOUNT' }
    return $app
}

function Start-Probe028([string]$Path,[string]$Options='') {
    if ([Diagnostics.Process]::GetProcessesByName('splitway-ui').Count) { throw 'UNEXPECTED_GUI' }
    if ($desktop) {
        [void]$desktop.ShellExecute($Path,$Options,[IO.Path]::GetDirectoryName($Path),'open',1)
        return
    }
    # Some Explorer builds do not expose FindWindowSW to PowerShell. Launch a
    # local shortcut via the signed-in desktop and verify the resulting token.
    $linkPath = "$work\start-$([guid]::NewGuid().ToString('N')).lnk"
    $link = (New-Object -ComObject WScript.Shell).CreateShortcut($linkPath)
    $link.TargetPath = $Path
    $link.Arguments = $Options
    $link.WorkingDirectory = [IO.Path]::GetDirectoryName($Path)
    $link.Save()
    Start-Process -FilePath "$env:SystemRoot\explorer.exe" -ArgumentList ('"{0}"' -f $linkPath)
}

function Wait-Probe028([string]$Path) {
    $timer = [Diagnostics.Stopwatch]::StartNew()
    do {
        foreach ($candidate in [Diagnostics.Process]::GetProcessesByName('probe-028')) {
            if ($candidate.SessionId -ne [Diagnostics.Process]::GetCurrentProcess().SessionId -or $candidate.Path -ne $Path) { continue }
            # Retain this exact handle through exit. Never kill by image name or PID.
            $handle = $candidate.Handle
            $script:owned028 = $candidate
            if (![Splitway028Desktop]::Limited($handle)) { throw 'ELEVATED_PROBE' }
            if (!$candidate.WaitForExit(130000)) { throw 'PROBE_TIMEOUT' }
            return $candidate.ExitCode
        }
        Start-Sleep -Milliseconds 100
    } while ($timer.ElapsedMilliseconds -lt 20000)
    throw 'PROBE_NOT_FOUND'
}

if ($MyInvocation.InvocationName -eq '.') { return }
$ErrorActionPreference = 'Stop'
if (!$VM -or $LabRoot -notmatch '^\\\\tsclient\\[A-Za-z]\\[^\\/:*?"<>|\r\n]+(?:\\[^\\/:*?"<>|\r\n]+)*$' -or
    [IO.Path]::GetFullPath($LabRoot) -ne $LabRoot -or !$PSScriptRoot.StartsWith("$LabRoot\run\",[StringComparison]::OrdinalIgnoreCase) -or
    $BuildPath -ne "$PSScriptRoot\build.json" -or [IO.Path]::GetDirectoryName($ResultsDirectory) -ne "$PSScriptRoot\runs" -or
    [IO.Path]::GetFullPath($ResultsDirectory) -ne $ResultsDirectory -or ![IO.Directory]::Exists($ResultsDirectory) -or
    [IO.File]::Exists("$ResultsDirectory\028.json")) {
    throw 'FRESH_GUEST_RUN_REQUIRED'
}

$run = [IO.Path]::GetFileName($ResultsDirectory)
$work = $null
$owned028 = $null
$native = $null
$log = ''
$cleanup = $true
$stage = 'guest'
try {
    $machine = Get-CimInstance Win32_ComputerSystem -OperationTimeoutSec 10
    $principal = [Security.Principal.WindowsPrincipal]::new([Security.Principal.WindowsIdentity]::GetCurrent())
    if ($machine.Model -ne 'Virtual Machine' -or $machine.Manufacturer -ne 'Microsoft Corporation' -or
        $machine.PartOfDomain -or $env:PROCESSOR_ARCHITECTURE -ne 'AMD64' -or
        $PSVersionTable.PSVersion.Major -ne 5 -or $PSVersionTable.PSVersion.Minor -ne 1 -or
        !$principal.IsInRole([Security.Principal.WindowsBuiltInRole]::Administrator)) { throw 'GUEST_REQUIRED' }
    $stage = 'desktop'
    $desktop = Get-Desktop028
    $stage = 'stage-probe'
    $base = [IO.Path]::GetTempPath()
    if ($base -notmatch '^[A-Za-z]:\\') { throw 'LOCAL_TEMP_REQUIRED' }
    $folder = [IO.Path]::Combine($base, 'Splitway028-' + [guid]::NewGuid().ToString('N'))
    if ([IO.Directory]::Exists($folder)) { throw 'EXISTING_FOLDER' }
    $work = [IO.Directory]::CreateDirectory($folder).FullName
    $probe = "$work\probe-028.exe"
    [IO.File]::Copy("$PSScriptRoot\probe-028.exe", $probe, $false)
    $stage = 'hash'
    $build = [IO.File]::ReadAllText($BuildPath) | ConvertFrom-Json
    if ($build.probeSha256 -notmatch '^[0-9a-f]{64}$' -or
        (Get-FileHash -LiteralPath $probe -Algorithm SHA256).Hash -ne $build.probeSha256) { throw 'PROBE_HASH' }
    $stage = 'launch'
    Start-Probe028 $probe (Get-Options028)
    $stage = 'probe'
    $native = Wait-Probe028 $probe
    $stage = 'evidence'
} catch {
    # Never export exception text, process details or local paths to the share.
    Write-Host "028 stopped at $stage"
} finally {
    if ($owned028) {
        try {
            if (!$owned028.HasExited) { $owned028.Kill(); [void]$owned028.WaitForExit(3000) }
            $owned028.Dispose()
        } catch { $cleanup = $false }
    }
    if ($work) {
        try {
            if ([IO.File]::Exists("$work\probe.log")) { $log = [IO.File]::ReadAllText("$work\probe.log") }
        } catch { $log = '' }
        # The WebView process tree may hold its isolated profile briefly after Quit.
        for ($i=0; $i -lt 30 -and [IO.Directory]::Exists($work); $i++) {
            try { [IO.Directory]::Delete($work,$true) }
            catch { Start-Sleep -Milliseconds 250 }
        }
        if ([IO.Directory]::Exists($work)) { $cleanup = $false }
    }
}
$report = Get-Report028 $run $log $native $cleanup
$report | Add-Member -NotePropertyName stage -NotePropertyValue $stage
[IO.File]::WriteAllText("$ResultsDirectory\028.json",($report | ConvertTo-Json -Depth 6),[Text.UTF8Encoding]::new($false))
Write-Host "028 $($report.result)"
exit $report.exitCode
