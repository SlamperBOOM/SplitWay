# Windows PowerShell 5.1. Disposable Windows 11 guest, already elevated.
[CmdletBinding()]
param(
    [switch]$VM,
    [string]$LabRoot,
    [switch]$UseInstalled,
    [ValidateSet('All','Clipboard','IPv6')][string]$Suite='Clipboard'
)
$ErrorActionPreference = 'Stop'
$ProgressPreference = 'SilentlyContinue'

function Get-Scripts026([string]$Selection) {
    # IPv6 is a separate task. Even the legacy All switch selects only 026 checks.
    if ($Selection -eq 'IPv6') {
        return 'run-026.ps1','state-016.ps1','packets-026.ps1','network-026.ps1'
    }
    return 'run-026.ps1','clipboard-026.ps1'
}

function Assert-Paths026([string]$Root, [string]$Folder) {
    if ($Root -notmatch '^\\\\tsclient\\[A-Za-z]\\[^":\r\n]+\z' -or
        $Root -ne [IO.Path]::GetFullPath($Root) -or $Folder -ne "$Root\run\026") {
        throw 'LAB_UNC_REQUIRED'
    }
}

function Assert-File026([string]$Path, [string]$Hash) {
    if ($Hash -notmatch '^[a-f0-9]{64}\z' -or ![IO.File]::Exists($Path) -or
        ([IO.File]::GetAttributes($Path) -band [IO.FileAttributes]::ReparsePoint) -or
        (Get-FileHash -LiteralPath $Path -Algorithm SHA256).Hash -ne $Hash) { throw 'FILE_HASH' }
}

function Assert-Build026($Build) {
    if ($Build.version -cnotmatch '^\d+\.\d+\.\d+\z' -or $Build.suite -cne '026') { throw 'BUILD_ID' }
    foreach ($key in 'serviceSha256','uiSha256','coreSha256','helperSha256','openvpnSha256','probeSha256','clipboardSourceSha256') {
        if ($Build.$key -notmatch '^[a-f0-9]{64}\z') { throw 'MISSING_HASH' }
    }
}

function Invoke-Process026($Info, [int]$Timeout) {
    $Info.UseShellExecute = $false
    $Info.CreateNoWindow = $true
    $Info.RedirectStandardOutput = $Info.RedirectStandardError = $true
    $p = [Diagnostics.Process]::Start($Info)
    try {
        $stdout = $p.StandardOutput.ReadToEndAsync()
        $stderr = $p.StandardError.ReadToEndAsync()
        if (!$p.WaitForExit($Timeout)) {
            $p.Kill()
            if (!$p.WaitForExit(3000)) { throw 'PROCESS_STILL_RUNNING' }
            throw 'PROCESS_TIMEOUT'
        }
        $code = $p.ExitCode
        if (!$stdout.Wait(3000) -or !$stderr.Wait(3000)) { throw 'PROCESS_IO' }
        return @{exit=$code;text=$stdout.Result}
    } finally { $p.Dispose() }
}

function Assert-Guest026 {
    $machine = Get-CimInstance Win32_ComputerSystem -OperationTimeoutSec 10
    $os = Get-CimInstance Win32_OperatingSystem -OperationTimeoutSec 10
    $user = [Security.Principal.WindowsIdentity]::GetCurrent()
    $admin = [Security.Principal.WindowsPrincipal]::new($user)
    if (!$VM -or $machine.Model -ne 'Virtual Machine' -or $machine.Manufacturer -ne 'Microsoft Corporation' -or
        $machine.PartOfDomain -or $os.ProductType -ne 1 -or [int]$os.BuildNumber -lt 22000 -or
        $env:PROCESSOR_ARCHITECTURE -ne 'AMD64' -or !$admin.IsInRole([Security.Principal.WindowsBuiltInRole]::Administrator) -or
        $PSVersionTable.PSVersion.Major -ne 5 -or $PSVersionTable.PSVersion.Minor -ne 1) { throw 'ELEVATED_PS51_HYPERV_WIN11' }
    $report.osBuild = $os.BuildNumber
    if (Get-Process splitway-ui,probe-026 -ErrorAction SilentlyContinue) { throw 'CLIENT_BUSY' }
    if ($Suite -eq 'IPv6' -and (Get-Process openvpn,splitway-core -ErrorAction SilentlyContinue)) { throw 'CLIENT_BUSY' }
    if ($Suite -ne 'IPv6') {
        $sid = [Diagnostics.Process]::GetCurrentProcess().SessionId
        $desktop = @(Get-Process explorer | Where-Object SessionId -EQ $sid)[0]
        if (!$desktop) { throw 'EXPLORER_REQUIRED' }
        $shell = Get-CimInstance Win32_Process -Filter "ProcessId=$($desktop.Id)" -OperationTimeoutSec 5
        $owner = Invoke-CimMethod -InputObject $shell -MethodName GetOwnerSid -OperationTimeoutSec 5
        if ($owner.Sid -ne $user.User.Value) { throw 'USE_DESKTOP_ACCOUNT' }
    }
}

function Open-Network026($State, $Build) {
    $files = @([IO.Directory]::GetFiles($LabRoot,'*.ovpn'))
    if ($files.Count -ne 1 -or
        ([IO.FileInfo]::new($files[0]).Length -lt 1 -or [IO.FileInfo]::new($files[0]).Length -gt 1MB)) {
        throw 'ONE_TEST_OVPN_REQUIRED'
    }
    $State.profileFile = $files[0]
    if ((Get-Service MpsSvc).Status -ne 'Running' -or
        (Get-NetFirewallProfile -PolicyStore ActiveStore | Where-Object Enabled -NE 'True')) { throw 'FIREWALL_REQUIRED' }
    foreach ($tool in 'pktmon.exe','curl.exe','logman.exe') {
        if (![IO.File]::Exists([IO.Path]::Combine([Environment]::SystemDirectory,$tool))) { throw 'MISSING_TOOLS' }
    }
    Assert-Idle026
    $State.channel = Open-State016 $Build
    $folder = $State.channel.folder
    foreach ($sub in 'engines','engines\openvpn','engines\sing-box') {
        if ([IO.File]::GetAttributes("$folder\$sub") -band [IO.FileAttributes]::ReparsePoint) { throw 'ENGINE_LINK' }
    }
    $State.exe = "$folder\engines\openvpn\openvpn.exe"
    Assert-File026 $State.exe $Build.openvpnSha256
    Assert-File026 "$folder\engines\sing-box\splitway-core.exe" $Build.coreSha256
    Assert-File026 "$folder\splitway-ui.exe" $Build.uiSha256
    Assert-File026 "$folder\splitway-update.exe" $Build.helperSha256
    $report.servicePid = $State.channel.servicePid
}

function Get-Result026($Codes) {
    if ($Codes -contains 1) { return 1 }
    if (!$Codes.Count -or $Codes -contains 2) { return 2 }
    return 0
}

function Save-Stage026([string]$Name,[int]$Code,$Evidence) {
    $row = [ordered]@{name=$Name;exitCode=$Code;utc=[datetime]::UtcNow.ToString('o');evidence=$Evidence}
    $report.checks += $row
    [IO.File]::WriteAllText("$out\$Name.log",($row | ConvertTo-Json -Depth 7))
    Write-Host "[026] $Name $(@('pass','fail','incomplete')[$Code])"
}

if (!$VM -or !$UseInstalled) { throw 'Use -VM -UseInstalled only on the prepared guest.' }
Assert-Paths026 $LabRoot $PSScriptRoot
if ($Suite -eq 'All') { $Suite = 'Clipboard' }
$token = [guid]::NewGuid().ToString('N')
$id = [datetime]::UtcNow.ToString('yyyyMMddTHHmmssfffZ') + '-' + $token
$out = "$PSScriptRoot\runs\$id"
[void][IO.Directory]::CreateDirectory($out)
$report = [ordered]@{
    run=$id; suite='026'; selected=$Suite; mode='installed'; checks=@()
    excluded=@('Installation','Physical UAC and QR window')
    cleanup=$true; result='incomplete'; exitCode=2
}
$state = @{facts=@{cleanup=$true;ipv6=$false};channel=$null}
$clipFacts = @{cleanup=$true;simulatedApproval=$true}
$work = $null
$stage = 'preflight'
try {
    [IO.File]::WriteAllText("$out\start.log","026 $id $Suite")
    Assert-Guest026
    $build = [IO.File]::ReadAllText("$PSScriptRoot\build.json") | ConvertFrom-Json
    Assert-Build026 $build
    $scripts = @(Get-Scripts026 $Suite)
    foreach ($name in $scripts) {
        Assert-File026 "$PSScriptRoot\$name" $build.scripts.$name
    }
    $report.build = @{version=$build.version;serviceSha256=$build.serviceSha256;uiSha256=$build.uiSha256
        coreSha256=$build.coreSha256;openvpnSha256=$build.openvpnSha256;helperSha256=$build.helperSha256
        clipboardSourceSha256=$build.clipboardSourceSha256;probeSha256=$build.probeSha256
        runnerSha256=$build.scripts.'run-026.ps1'}
    if ($Suite -eq 'IPv6') {
        . "$PSScriptRoot\state-016.ps1"
        . "$PSScriptRoot\packets-026.ps1"
        . "$PSScriptRoot\network-026.ps1"
        Open-Network026 $state $build
    } else {
        . "$PSScriptRoot\clipboard-026.ps1"
        $report.excluded += 'Installed service and IPv6 reconnect (separate task)'
        $report.excluded += 'Cross-device clipboard sync (outside 026 acceptance)'
    }
    $temporary = [IO.Path]::Combine([Environment]::SystemDirectory,'..\Temp',"SW026-$token")
    $temporary = [IO.Path]::GetFullPath($temporary)
    if ([IO.Directory]::Exists($temporary)) { throw 'LOCAL_STAGE' }
    $acl = [Security.AccessControl.DirectorySecurity]::new()
    $acl.SetSecurityDescriptorSddlForm('D:P(A;OICI;FA;;;BA)(A;OICI;FA;;;SY)')
    $work = [IO.Directory]::CreateDirectory($temporary,$acl).FullName
    if ($Suite -ne 'IPv6') {
        $probe = "$work\probe-026.exe"
        [IO.File]::Copy("$PSScriptRoot\probe-026.exe",$probe)
        Assert-File026 $probe $build.probeSha256
    } else { $report.excluded += 'Clipboard' }
    Save-Stage026 $stage 0 @{serviceVerified=[bool]$state.channel;verifiedScripts=$scripts.Count}

    if ($Suite -ne 'IPv6') {
        $stage = 'clipboard'
        Invoke-Clipboard026 $clipFacts $probe $token
        $code = Get-ClipboardCode026 $clipFacts
        Save-Stage026 $stage $code $clipFacts
    } else {
        $stage = 'ipv6'
        $netCode = Invoke-Network026 $state $work $token
        Save-Stage026 $stage $netCode $state.facts
    }
} catch {
    $reason = $_.Exception.Message
    if ($reason -cnotmatch '^[A-Z0-9_]{2,64}\z') { $reason='EXECUTION' }
    $data = @{reason=$reason;line=$_.InvocationInfo.ScriptLineNumber}
    if ($stage -eq 'ipv6') { $data.details=$state.facts }
    if ($stage -eq 'clipboard') { $data.details=$clipFacts }
    Save-Stage026 $stage 1 $data
    Write-Host "[026] $reason"
} finally {
    if ($state.channel) {
        try { Restore-Network026 $state } catch { $state.facts.cleanup=$false }
        try { $state.channel.pipe.Dispose() } catch { $state.facts.cleanup=$false }
    }
    $filesClean = $true
    if ($work) {
        try { [IO.Directory]::Delete($work,$true); $filesClean = ![IO.Directory]::Exists($work) }
        catch { $filesClean=$false }
    }
    $report.cleanup = $clipFacts.cleanup -and $state.facts.cleanup -and $filesClean
    $cleanup = @{files=$filesClean}
    if ($Suite -eq 'IPv6') {
        $cleanup.network = $state.facts.cleanup
        $cleanup.stopUnconfirmed = [bool]$state.facts.stopUnconfirmed
        $cleanup.ruleCleanupFailed = [bool]$state.facts.ruleCleanupFailed
    } else { $cleanup.clipboard = $clipFacts.cleanup }
    Save-Stage026 'cleanup' ([int](!$report.cleanup)) $cleanup
    if ($cleanup.stopUnconfirmed) { Write-Host 'Check pktmon status in the guest. Capture stop was not confirmed.' }
    $report.exitCode = Get-Result026 @($report.checks.exitCode)
    $report.result = @('pass','fail','incomplete')[$report.exitCode]
    $report.finishedUtc = [datetime]::UtcNow.ToString('o')
    [IO.File]::WriteAllText("$out\report.json",($report | ConvertTo-Json -Depth 9))
    Write-Host "[026] $($report.result) $out\report.json"
}
exit $report.exitCode
