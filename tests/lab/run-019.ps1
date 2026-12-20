# Windows PowerShell 5.1, disposable Hyper-V guest, signed-in desktop account.
# The probe runs real SplitWay notification code with synthetic session events.
[CmdletBinding()]
param([switch]$VM, [string]$LabRoot, [string]$ProbePath)

function Test-ProbePath([string]$Path) {
    return ($Path -match '^\\\\tsclient\\[A-Za-z]\\(?:[^\\/:*?"<>|]+\\)*splitway-notify-019\.exe$' -and
        $Path -notmatch '\\\.\.?\\' -and [IO.Path]::GetFullPath($Path) -eq $Path)
}

function Get-Sha256([string]$Path) {
    $stream = [IO.File]::OpenRead($Path)
    try {
        $hash = [Security.Cryptography.SHA256]::Create()
        try { [BitConverter]::ToString($hash.ComputeHash($stream)).Replace('-', '') }
        finally { $hash.Dispose() }
    } finally { $stream.Dispose() }
}

function Get-EvidenceCode($Evidence, $Mode, $AppId, $NativeExit) {
    if ($null -ne $NativeExit -and $NativeExit -ne 0) { return 1 }
    if ($null -eq $Evidence) { return 2 }
    $expected = 'legacy control baseline persist filtered failure reset focus background all-filtered master blocked manual failover available ready'.Split(' ')
    if ($Mode -ceq '-desktop') { $expected = @('startup') + $expected + @('shutdown') }
    $expected = @('com') + $expected
    if ($Evidence.nativeStage -or $Evidence.nativeCode) { return 1 }
    if ($Evidence.mode -cne $Mode -or $Evidence.id -cne $AppId -or $Evidence.version -cne '1.3.0-lab.019') { return 1 }
    $seen = @()
    foreach ($item in $Evidence.checks) {
        if ($item.name -cnotin $expected -or $item.name -cin $seen -or
            $item.passed -isnot [bool] -or !$item.passed) { return 1 }
        $seen += $item.name
    }
    foreach ($count in @($Evidence.attempts, $Evidence.submitted)) {
        if ($null -ne $count -and (($count -isnot [int] -and $count -isnot [long]) -or $count -ne 8)) { return 1 }
    }
    if ($null -eq $NativeExit -or $null -eq $Evidence.attempts -or $null -eq $Evidence.submitted -or
        $seen.Count -ne $expected.Count) { return 2 }
    return 0
}

function Get-ExpectedToasts {
    [pscustomobject]@{title='Notification check'; id='splitway-sample'}
    [pscustomobject]@{title='Connection failed'; id='cvpn-state'}
    [pscustomobject]@{title='VPN connected'; id='cvpn-state'}
    [pscustomobject]@{title='VPN disconnected'; id='cvpn-state'}
    [pscustomobject]@{title='Проверка уведомлений'; id='splitway-sample'}
    [pscustomobject]@{title='Switched to the backup profile'; id='cvpn-state'}
    [pscustomobject]@{title='SplitWay 1.1.0 is available'; id='cvpn-update'}
    [pscustomobject]@{title='SplitWay 1.1.0 is ready to install'; id='cvpn-update'}
}

function Get-HistoryCode([string[]]$XmlStrings) {
    $expected = @(Get-ExpectedToasts)
    $seen = @()
    foreach ($raw in $XmlStrings) {
        try {
            $doc = [Xml.XmlDocument]::new()
            $doc.XmlResolver = $null
            $doc.LoadXml($raw)
            $texts = $doc.SelectNodes('/toast/visual/binding/text')
            if ($texts.Count -lt 1 -or $texts.Count -gt 2) { return 1 }
            $title = $texts[0].InnerText
            $body = if ($texts.Count -eq 2) { $texts[1].InnerText } else { '' }
            $entry = $expected | Where-Object { $_.title -ceq $title }
            if (!$entry -or $title -cin $seen) { return 1 }
            $bytes = [Convert]::FromBase64String($doc.DocumentElement.GetAttribute('launch'))
            $payload = ([Text.Encoding]::UTF8.GetString($bytes) | ConvertFrom-Json -ErrorAction Stop).payload
            if ($payload.id -cne $entry.id -or $payload.title -cne $title -or [string]$payload.body -cne $body) { return 1 }
            if ($entry.id -eq 'cvpn-update') {
                if ($payload.data.version -cne '1.1.0') { return 1 }
            } elseif (!$body -or $null -ne $payload.data) { return 1 }
            $seen += $title
        } catch { return 1 }
    }
    if ($seen.Count -ne $expected.Count) { return 2 }
    return 0
}

function Get-ResultCode($Code, $CleanupOK) {
    if (!$CleanupOK -or $Code -notin 0,1,2) { return 1 }
    return $Code
}

function Invoke-NotificationProbe($Exe, $Directory, $Mode, $AppId, $Guid) {
    $start = [Diagnostics.ProcessStartInfo]::new()
    $start.FileName = $Exe
    $start.WorkingDirectory = $Directory
    $start.UseShellExecute = $false
    $start.Arguments = $Mode
    $start.EnvironmentVariables['TEMP'] = $Directory
    $start.EnvironmentVariables['TMP'] = $Directory
    if ($Mode -eq '-desktop') {
        $start.EnvironmentVariables['SPLITWAY_LAB019_ID'] = $AppId
        $start.EnvironmentVariables['SPLITWAY_LAB019_GUID'] = $Guid
    }
    $child = [Diagnostics.Process]::Start($start)
    try {
        if (!$child.WaitForExit(60000)) {
            $child.Kill()
            if (!$child.WaitForExit(5000)) { throw 'PROBE_STILL_RUNNING' }
            throw 'PROBE_TIMEOUT'
        }
        return $child.ExitCode
    } finally { $child.Dispose() }
}

function Assert-Guest {
    if ($PSVersionTable.PSVersion.Major -ne 5 -or $PSVersionTable.PSVersion.Minor -ne 1 -or
        ![Environment]::Is64BitProcess -or $env:PROCESSOR_ARCHITECTURE -ne 'AMD64') { throw 'POWERSHELL_51_X64_REQUIRED' }
    $machine = Get-CimInstance Win32_ComputerSystem -OperationTimeoutSec 10
    $os = Get-CimInstance Win32_OperatingSystem -OperationTimeoutSec 10
    if ($machine.Manufacturer -ne 'Microsoft Corporation' -or $machine.Model -ne 'Virtual Machine' -or
        $machine.PartOfDomain -or [int]$os.BuildNumber -lt 22000 -or $os.ProductType -ne 1) { throw 'HYPERV_WIN11_REQUIRED' }
    $session = [Diagnostics.Process]::GetCurrentProcess().SessionId
    $user = [Security.Principal.WindowsPrincipal]::new([Security.Principal.WindowsIdentity]::GetCurrent())
    if ($user.IsInRole([Security.Principal.WindowsBuiltInRole]::Administrator)) { throw 'USE_NORMAL_DESKTOP_SHELL' }
    $shells = Get-CimInstance Win32_Process -Filter "Name='explorer.exe' AND SessionId=$session" -OperationTimeoutSec 10
    $sameUser = $false
    foreach ($shell in $shells) {
        $owner = Invoke-CimMethod -InputObject $shell -MethodName GetOwnerSid -OperationTimeoutSec 10
        if ($owner.ReturnValue -eq 0 -and $owner.Sid -eq $user.Identity.User.Value) { $sameUser = $true; break }
    }
    if (!$sameUser) { throw 'USE_EXPLORER_ACCOUNT' }
    if ((Get-Process splitway-ui,splitway-notify-019 -ErrorAction SilentlyContinue) -or
        (Get-Service splitway-svc -ErrorAction SilentlyContinue)) { throw 'USE_CLEAN_SNAPSHOT' }
    $base = 'HKEY_CURRENT_USER\Software\Microsoft\Windows\CurrentVersion'
    if ([Microsoft.Win32.Registry]::GetValue("$base\PushNotifications", 'ToastEnabled', 1) -eq 0 -or
        [Microsoft.Win32.Registry]::GetValue("$base\Notifications\Settings\Splitway", 'Enabled', 1) -eq 0) {
        throw 'NOTIFICATIONS_DISABLED'
    }
}

# Wails registers our random CLSID. go-toast also looks at its shared default
# CLSID, but skips the write when LocalServer32 has a nonempty string value.
# Keep the raw value in memory only. Never log or invoke another app's command.
function Get-ActivationState($HKCU, $Path) {
    $state = @{ parent=$false; server=$false; value=$null; kind=$null }
    $parent = $HKCU.OpenSubKey($Path)
    if (!$parent) { return $state }
    $parent.Dispose()
    $state.parent = $true
    $server = $HKCU.OpenSubKey("$Path\LocalServer32")
    if (!$server) { return $state }
    try {
        $state.server = $true
        if ('' -in $server.GetValueNames()) {
            $state.kind = [string]$server.GetValueKind('')
            $state.value = $server.GetValue('', $null, [Microsoft.Win32.RegistryValueOptions]::DoNotExpandEnvironmentNames)
            if ($state.kind -notin 'String','ExpandString' -or $state.value -isnot [string] -or !$state.value) {
                throw 'UNSAFE_DEFAULT_ACTIVATOR'
            }
        }
        return $state
    } finally { $server.Dispose() }
}

function Remove-DefaultActivation($HKCU, $Path, $Exe, $Before) {
    $after = Get-ActivationState $HKCU $Path
    if ($Before.value) {
        if ($after.value -cne $Before.value -or $after.kind -ne $Before.kind) { throw 'ACTIVATOR_CHANGED' }
        return
    }
    if ($after.value) {
        if ($after.kind -ne 'String' -or $after.value -cne $Exe) { throw 'UNEXPECTED_ACTIVATOR' }
        $server = $HKCU.OpenSubKey("$Path\LocalServer32", $true)
        try {
            if ($server.GetValue('') -cne $Exe) { throw 'ACTIVATOR_CHANGED' }
            $server.DeleteValue('')
        } finally { $server.Dispose() }
    }
    # Keep pre-existing containers even when they were empty.
    if (!$Before.server) { Remove-EmptyKey $HKCU "$Path\LocalServer32" }
    if (!$Before.parent) { Remove-EmptyKey $HKCU $Path }
}

function Remove-EmptyKey($HKCU, $Path) {
    $key = $HKCU.OpenSubKey($Path)
    if (!$key) { return }
    try {
        if ($key.ValueCount -or $key.SubKeyCount) { throw 'UNEXPECTED_ACTIVATOR' }
    } finally { $key.Dispose() }
    $HKCU.DeleteSubKey($Path, $false)
}

function Write-Stage($Stage, $Message) {
    [IO.File]::AppendAllText("$out\$Stage.log", [datetime]::UtcNow.ToString('o') + " $Message" + [Environment]::NewLine)
}

if ($MyInvocation.InvocationName -eq '.') { return }
$ErrorActionPreference = 'Stop'
if (!$VM -or $LabRoot -notmatch '^\\\\tsclient\\[A-Za-z]\\' -or
    [IO.Path]::GetFullPath("$LabRoot\run\019") -ne $PSScriptRoot) {
    Write-Host 'Use -VM from the staged lab on the redirected host drive.'
    exit 1
}
$token = [guid]::NewGuid().ToString('N')
$run = [datetime]::UtcNow.ToString('yyyyMMddTHHmmssfffZ') + '-' + $token.Substring(0,8)
$out = "$PSScriptRoot\runs\$run"
[void][IO.Directory]::CreateDirectory($out)
$report = [ordered]@{
    run=$run; suite='019'; mode='desktop'; result='incomplete'; exitCode=2
    scope='Synthetic events, local settings, UI callbacks, native Windows submission and per-app history'
    excluded=@('VPN and service', 'Installed UI', 'Visible banners, sounds and clicks', 'Real OS preference changes')
    checks=@(); errors=@(); cleanupErrors=@(); nativeExit=$null; historyCount=$null
}
$stage = 'preflight'
$code = 2
$owned = $false
$started = $false
$local = $null
try {
    Write-Stage $stage 'Checking guest, account and probe'
    Assert-Guest
    if (!(Test-ProbePath $ProbePath)) { throw 'INVALID_PROBE_PATH' }
    $build = [IO.File]::ReadAllText("$PSScriptRoot\build.json") | ConvertFrom-Json
    if ($build.feature -cne '019' -or $build.version -cne '1.3.0-lab.019' -or
        $build.probeSha256 -notmatch '^[0-9A-Fa-f]{64}$' -or $build.driverSha256 -notmatch '^[0-9A-Fa-f]{64}$') {
        throw 'INVALID_BUILD'
    }
    $report.version = $build.version
    $report.runnerSha256 = Get-Sha256 $PSCommandPath
    if ($report.runnerSha256 -ne $build.runnerSha256) { throw 'RUNNER_HASH_MISMATCH' }
    $report.driverSha256 = $build.driverSha256
    $path = [IO.Path]::Combine([IO.Path]::GetTempPath(), "SplitWay-019-$token")
    if ($path -notmatch '^[A-Za-z]:\\' -or [IO.Directory]::Exists($path)) { throw 'LOCAL_TEMP_REQUIRED' }
    [void][IO.Directory]::CreateDirectory($path)
    $local = $path
    $exe = "$local\splitway-notify-019.exe"
    [IO.File]::Copy($ProbePath, $exe)
    $report.probeSha256 = Get-Sha256 $exe
    if ($report.probeSha256 -ne $build.probeSha256) { throw 'PROBE_HASH_MISMATCH' }

    $appId = "Splitway.Lab019.$token"
    $guid = [guid]::NewGuid().ToString('B')
    $hkcu = [Microsoft.Win32.Registry]::CurrentUser
    $keys = @("Software\Classes\AppUserModelId\$appId", "Software\Classes\CLSID\$guid",
        "Software\$appId", "Software\Microsoft\Windows\CurrentVersion\Notifications\Settings\$appId")
    $defaultKey = 'Software\Classes\CLSID\{0F82E845-CB89-4039-BDBF-67CA33254C76}'
    foreach ($key in $keys) {
        $current = $hkcu.OpenSubKey($key)
        if ($current) { $current.Dispose(); throw 'PRIVATE_TEST_KEY_EXISTS' }
    }
    $beforeActivation = Get-ActivationState $hkcu $defaultKey
    $report.existingActivator = [bool]$beforeActivation.value
    Write-Stage $stage "Existing default activator=$($report.existingActivator)"
    $manager = [Windows.UI.Notifications.ToastNotificationManager, Windows.UI.Notifications, ContentType=WindowsRuntime]
    $historyApi = $manager::History
    if ($null -eq $historyApi) { throw 'HISTORY_API_UNAVAILABLE' }
    Write-Stage $stage "Verified $($report.version) SHA256=$($report.probeSha256)"

    $stage = 'probe'
    $key = $hkcu.CreateSubKey($keys[0])
    $owned = $true
    try { $key.SetValue('CustomActivator', $guid, [Microsoft.Win32.RegistryValueKind]::String) }
    finally { $key.Dispose() }
    Write-Stage $stage 'Starting isolated probe'
    $started = $true
    $report.nativeExit = Invoke-NotificationProbe $exe $local '-desktop' $appId $guid
    $evidence = $null
    if ([IO.File]::Exists("$local\evidence.json")) {
        $evidence = [IO.File]::ReadAllText("$local\evidence.json") | ConvertFrom-Json
        if ($evidence.nativeStage -cin 'com','startup','submit','shutdown') {
            $report.nativeStage = $evidence.nativeStage
            if ($evidence.nativeCode -cmatch '^0x[0-9A-F]{8}$') { $report.nativeCode = $evidence.nativeCode }
            Write-Stage $stage "failure=$($report.nativeStage) code=$($report.nativeCode)"
        }
        $report.submitted = $evidence.submitted
        $report.attempts = $evidence.attempts
        foreach ($item in $evidence.checks) {
            if ($item.name -cmatch '^[a-z-]{1,24}$' -and $item.passed -is [bool]) {
                $report.checks += [ordered]@{name=$item.name; passed=$item.passed}
                Write-Stage $stage "$($item.name)=$($item.passed)"
            }
        }
    }
    $code = Get-EvidenceCode $evidence '-desktop' $appId $report.nativeExit
    Write-Stage $stage "exit=$($report.nativeExit) attempts=$($report.attempts) submitted=$($report.submitted) code=$code"
    if ($code -eq 1) { throw 'PROBE_FAILED' }
    if ($code -eq 2) { $report.errors += 'PROBE_EVIDENCE_INCOMPLETE' }
    if ($code -eq 0) {
        $stage = 'history'
        $notifier = $manager::CreateToastNotifier($appId)
        $report.notificationSetting = [string]$notifier.Setting
        Write-Stage $stage "test app permission=$($report.notificationSetting)"
        if ([int]$notifier.Setting -ne 0) { throw 'TEST_APP_NOTIFICATIONS_DISABLED' }
        # Windows can queue the eight banners and publish their history asynchronously.
        $clock = [Diagnostics.Stopwatch]::StartNew()
        $code = 2
        do {
            $xml = @(foreach ($toast in $historyApi.GetHistory($appId)) { $toast.Content.GetXml() })
            $report.historyCount = $xml.Count
            $code = Get-HistoryCode $xml
            Write-Stage $stage "count=$($xml.Count) expected=8 code=$code"
            if ($code -ne 2) { break }
            Start-Sleep -Milliseconds 500
        } while ($clock.Elapsed.TotalSeconds -lt 60)
        if ($code -eq 1) { throw 'UNEXPECTED_HISTORY' }
        if ($code -eq 2) { $report.errors += 'HISTORY_INCOMPLETE' }
    }
} catch {
    $reason = $_.Exception.Message
    if ($reason -cnotmatch '^[A-Z_0-9]+$') { $reason = $_.Exception.GetType().Name }
    $report.errors += "$stage/$reason"
    $report.errorLine = $_.InvocationInfo.ScriptLineNumber
    $code = 1
} finally {
    if ($started) {
        try {
            $historyApi.Clear($appId)
            for ($i=0; $i -lt 10 -and $historyApi.GetHistory($appId).Count -gt 0; $i++) {
                Start-Sleep -Milliseconds 250
            }
            if ($historyApi.GetHistory($appId).Count -gt 0) { throw 'HISTORY_NOT_EMPTY' }
        } catch { $report.cleanupErrors += 'history' }
        try { Remove-DefaultActivation $hkcu $defaultKey $exe $beforeActivation }
        catch { $report.cleanupErrors += 'default-activation' }
    }
    if ($owned) {
        foreach ($key in $keys) {
            try { $hkcu.DeleteSubKeyTree($key, $false) }
            catch { $report.cleanupErrors += 'test-registration' }
        }
    }
    if ($local) {
        try { [IO.Directory]::Delete($local, $true) }
        catch { $report.cleanupErrors += 'local-files' }
    }
    $report.cleanupOK = !$report.cleanupErrors.Count
    $report.exitCode = Get-ResultCode $code $report.cleanupOK
    $report.result = @('pass','fail','incomplete')[$report.exitCode]
    $report.lastStage = $stage
    [IO.File]::WriteAllText("$out\report.json", ($report | ConvertTo-Json -Depth 5))
    Write-Stage cleanup "ok=$($report.cleanupOK) errors=$($report.cleanupErrors -join ',')"
    Write-Host "019 $($report.result) stage=$stage history=$($report.historyCount)/8 errors=$($report.errors -join ',') cleanup=$($report.cleanupOK)"
    Write-Host "$out\report.json"
}
exit $report.exitCode
