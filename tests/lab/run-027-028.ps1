# Windows PowerShell 5.1. Use only in a disposable Hyper-V guest.
[CmdletBinding(DefaultParameterSetName='Install')]
param(
    [switch]$VM,
    [string]$LabRoot,
    [Parameter(ParameterSetName='Install')][string]$InstallerPath,
    [Parameter(ParameterSetName='Retest')][switch]$UseInstalled,
    [ValidateSet('All','027','028')][string]$Suite='All'
)
$ErrorActionPreference = 'Stop'

function Assert-Paths($Root,$Folder,$Setup,[bool]$Retest) {
    if ($Root -notmatch '^\\\\tsclient\\[A-Za-z]\\[^":\r\n]+$' -or
        $Root -ne [IO.Path]::GetFullPath($Root) -or $Folder -ne "$Root\run\027-028" -or
        (!$Retest -and $Setup -ne "$Folder\SplitwaySetup.exe") -or ($Retest -and $Setup)) {
        throw 'STAGED_UNC_PATHS_REQUIRED'
    }
}

function Assert-Build($Build) {
    if ($Build.version -cne '1.4.270') { throw 'WRONG_VERSION' }
    foreach ($key in 'installerSha256','serviceSha256','uiSha256','helperSha256','coreSha256','probeSha256') {
        if ($Build.$key -notmatch '^[A-Fa-f0-9]{64}$') { throw 'MISSING_BUILD_HASH' }
    }
}

function Assert-FileHash($Path,$Expected) {
    if ($Expected -notmatch '^[A-Fa-f0-9]{64}$' -or
        (Get-FileHash -LiteralPath $Path -Algorithm SHA256).Hash -ne $Expected) { throw 'FILE_HASH' }
}

function Assert-Bundle($Product,$Hash,$Build) {
    if ($Product -cne $Build.version) { throw 'BUNDLE_VERSION' }
    if ($Hash -notmatch '^[0-9a-f]{64}$' -or $Hash -ne $Build.installerSha256) { throw 'BUNDLE_HASH' }
}

function Assert-Uninstalled {
    if (Get-Process -Name splitway-ui,splitway-svc,splitway-update,splitway-core,SplitwaySetup,wixstdba -ErrorAction SilentlyContinue) {
        throw 'CLIENT_RUNNING'
    }
    if (Get-CimInstance Win32_Service -Filter "Name='splitway-svc' OR Name='Splitway'" -OperationTimeoutSec 5) {
        throw 'SERVICE_STILL_INSTALLED'
    }
    foreach ($branch in 'SOFTWARE','SOFTWARE\WOW6432Node') {
        $apps = Get-ItemProperty "HKLM:\$branch\Microsoft\Windows\CurrentVersion\Uninstall\*"
        if ($apps.DisplayName -match '^(Splitway|CustomVPNClient)(\s|$)') { throw 'PRODUCT_STILL_INSTALLED' }
    }
    if (Test-Path -LiteralPath "$([Environment]::GetFolderPath('CommonPrograms'))\Splitway.lnk") { throw 'START_MENU_SHORTCUT_REMAINS' }
    if (Test-Path -LiteralPath "$([Environment]::GetFolderPath('CommonDesktopDirectory'))\Splitway.lnk") { throw 'DESKTOP_SHORTCUT_REMAINS' }
    if ((Test-Path -LiteralPath "$env:ProgramFiles\Splitway") -or (Test-Path -LiteralPath "$env:ProgramData\Splitway")) {
        throw 'CLEAN_SNAPSHOT_REQUIRED'
    }
}

function Assert-Guest {
    $machine = Get-CimInstance Win32_ComputerSystem -OperationTimeoutSec 10
    $os = Get-CimInstance Win32_OperatingSystem -OperationTimeoutSec 10
    $identity = [Security.Principal.WindowsIdentity]::GetCurrent()
    $principal = [Security.Principal.WindowsPrincipal]::new($identity)
    if ($machine.Model -ne 'Virtual Machine' -or $machine.Manufacturer -ne 'Microsoft Corporation' -or
        $machine.PartOfDomain -or $os.ProductType -ne 1 -or [int]$os.BuildNumber -lt 22000 -or
        $env:PROCESSOR_ARCHITECTURE -ne 'AMD64' -or $PSVersionTable.PSVersion.Major -ne 5 -or
        $PSVersionTable.PSVersion.Minor -ne 1 -or !$principal.IsInRole([Security.Principal.WindowsBuiltInRole]::Administrator)) {
        throw 'ELEVATED_PS51_STANDALONE_HYPERV_WIN11_REQUIRED'
    }
    $report.osBuild = $os.BuildNumber
    if (!$UseInstalled) { Assert-Uninstalled }
    if (Get-Process splitway-ui,probe-028 -ErrorAction SilentlyContinue) { throw 'CLOSE_UI' }
    if ($Suite -ne '027') {
        $sid = [Diagnostics.Process]::GetCurrentProcess().SessionId
        $shell = @(Get-Process explorer | Where-Object SessionId -eq $sid)[0]
        if (!$shell) { throw 'STANDARD_DESKTOP_REQUIRED' }
        $explorer = Get-CimInstance Win32_Process -Filter "ProcessId=$($shell.Id)" -OperationTimeoutSec 5
        $owner = Invoke-CimMethod -InputObject $explorer -MethodName GetOwnerSid -OperationTimeoutSec 5
        if ($owner.Sid -ne $identity.User.Value) { throw 'USE_SAME_ACCOUNT' }
    }
    if ($Suite -eq '028') { return }
    if (!(Get-NetRoute -DestinationPrefix '0.0.0.0/0' | Where-Object InterfaceAlias -NotLike 'Splitway*')) { throw 'NO_IPV4_ROUTE' }
    $p = [Diagnostics.ProcessStartInfo]::new("$env:SystemRoot\System32\logman.exe",'query -ets')
    $p.UseShellExecute = $false
    $p.RedirectStandardOutput = $true
    $proc = [Diagnostics.Process]::Start($p)
    try {
        $sessions = $proc.StandardOutput.ReadToEndAsync()
        if (!$proc.WaitForExit(15000) -or $proc.ExitCode -ne 0 -or !$sessions.Wait(2000) -or
            !$sessions.Result.Trim() -or $sessions.Result -match '(?im)^[ \t]*PktMon(?:[ \t]|\r?$)') { throw 'PKTMON_BUSY_OR_UNKNOWN' }
    } finally { $proc.Dispose() }
    $ovpn = @([IO.Directory]::GetFiles($LabRoot,'*.ovpn'))
    $links = [IO.FileInfo]::new("$LabRoot\proxy-links.txt")
    if ($ovpn.Count -ne 1 -or !([IO.FileInfo]::new($ovpn[0]).Length) -or
        !$links.Exists -or !$links.Length -or $links.Length -gt 1048576) { throw 'OVPN_AND_PROXY_INPUT_REQUIRED' }
    $lines = @([IO.File]::ReadAllLines($links.FullName) | ForEach-Object { $_.Trim() } | Where-Object { $_ -and !$_.StartsWith('#') })
    if (!$lines.Count -or $lines[0] -notmatch '^(vless|vmess|trojan|ss|hysteria2|hy2)://') { throw 'PROXY_INPUT' }
    if (Get-Process openvpn -ErrorAction SilentlyContinue) { throw 'OPENVPN_BUSY' }
    if ((Get-Service MpsSvc).Status -ne 'Running' -or
        !(Get-NetFirewallProfile -PolicyStore ActiveStore | Where-Object Enabled -eq 'True')) { throw 'FIREWALL_REQUIRED' }
}

function New-PrivateStage([string]$Path) {
    if ([IO.Directory]::Exists($Path) -or $Path -notmatch '^[A-Za-z]:\\') { throw 'LOCAL_STAGE' }
    $acl = [Security.AccessControl.DirectorySecurity]::new()
    $acl.SetSecurityDescriptorSddlForm('D:P(A;OICI;FA;;;BA)(A;OICI;FA;;;SY)')
    [void][IO.Directory]::CreateDirectory($Path,$acl)
}

function Invoke-LabProcess($Name,$Exe,$Arguments,$Directory,$TimeoutMs) {
    $info = [Diagnostics.ProcessStartInfo]::new($Exe,$Arguments)
    $info.WorkingDirectory = $Directory
    $info.UseShellExecute = $false
    $proc = [Diagnostics.Process]::Start($info)
    try {
        # Never kill an installer in a transaction or a child holding a capture.
        if (!$proc.WaitForExit($TimeoutMs)) {
            $report.timeout = $Name
            throw 'TIMEOUT_CHECK_GUEST_BEFORE_RESET'
        }
        $report.nativeExitCodes[$Name] = $proc.ExitCode
        return $proc.ExitCode
    } finally { $proc.Dispose() }
}

function Install-Candidate {
    New-PrivateStage $work
    $script:created = $true
    $local = "$work\SplitwaySetup.exe"
    [IO.File]::Copy($InstallerPath,$local)
    $lock = [IO.File]::Open($local,'Open','Read','Read')
    try {
        $product = [Diagnostics.FileVersionInfo]::GetVersionInfo($local).ProductVersion
        $digest = (Get-FileHash -LiteralPath $local -Algorithm SHA256).Hash
        Assert-Bundle $product $digest $build
        $options = '/quiet /norestart /log "' + $work + '\setup.log"'
        $code = Invoke-LabProcess 'install' $local $options $work 600000
        if ($code -in 3010,1641) { throw 'REBOOT_REQUIRED' }
        if ($code -ne 0) { throw 'BURN_FAILED' }
    } finally { $lock.Dispose() }
}

function Get-ChildVerdict($Child,[string]$Name,[string]$Run,[int]$Code) {
    if (!$Child -or $Code -notin 0,2 -or $Child.run -cne $Run -or $Child.suite -cne $Name -or
        $null -eq $Child.exitCode -or $Child.exitCode -ne $Code -or $Child.result -cne @('pass','fail','incomplete')[$Code] -or
        $Child.cleanup -isnot [bool] -or !$Child.cleanup) { return 1 }
    if (!$Child.checks) { return 2 }
    foreach ($check in $Child.checks) {
        if (!$check.name -or $null -eq $check.exitCode -or $check.exitCode -notin 0,2) { return 1 }
    }
    $expected = if ($Name -eq '027') {
        'preflight,endpoints,initial,drop,restored'
    } else {
        'notifications,reminders,skip-restart,tray-actions,download,window-activation,tray-confirmation,standard-user'
    }
    if ($Child.checks.exitCode -contains 2 -or ($Child.checks.name -join ',') -cne $expected) { return 2 }
    return $Code
}

function Get-Routes($Child,$Build,[string]$Run,[int]$Code) {
    if ($Code -notin 0,2 -or $Child.manualCaptureCheck) { return 1 }
    if (!$Child) { return 1 }
    if ($Child.run -ne $Run -or $Child.suite -ne '027-routes' -or $Child.revision -ne 1 -or
        $null -eq $Child.exitCode -or !$Child.traceTun -or $Child.exitCode -ne $Code -or $Child.result -ne @('pass','fail','incomplete')[$Code]) { return 1 }
    foreach ($key in 'version','serviceSha256','uiSha256','helperSha256','coreSha256') {
        if ($Child.build.$key -ne $Build.$key) { return 1 }
    }
    foreach ($check in $Child.checks) {
        if ($check.exitCode -notin 0,2 -or !$check.name) { return 1 }
        if ($check.name -eq 'capture-cleanup' -and $check.evidence.stopUnconfirmed) { return 1 }
    }
    if ($Child.checks.exitCode -contains 2) { return 2 }
    foreach ($required in 'service','baseline','input','policy','connect','closed-tcp','bypass','interfaces','capture-cleanup','cleanup') {
        $check = @($Child.checks | Where-Object name -eq $required)
        if ($check.Count -ne 1 -or $null -eq $check[0].exitCode -or $check[0].exitCode -ne 0) { return 2 }
    }
    return $Code
}

function Get-Overall($Codes) {
    if ($Codes -contains 1) { return 1 }
    if (!$Codes.Count -or $Codes -contains 2) { return 2 }
    return 0
}

function Save-Step($Name,[int]$Code,$Evidence) {
    $record = [ordered]@{name=$Name;exitCode=$Code;utc=[datetime]::UtcNow.ToString('o');evidence=$Evidence}
    $report.checks += $record
    $report.exitCode = Get-Overall @($report.checks.exitCode)
    $report.result = @('pass','fail','incomplete')[$report.exitCode]
    [IO.File]::WriteAllText("$out\stage-$Name.log",($record | ConvertTo-Json -Depth 4))
    Write-Host "[$Name] $(@('pass','fail','incomplete')[$Code])"
}

function Invoke-Check([string]$Name) {
    $prefix = '-NoProfile -NonInteractive -ExecutionPolicy Bypass -File '
    if ($Name -eq 'routes') {
        $arguments = '"{0}\run-011-client.ps1" -VM -UseInstalled -RoutesOnly -TraceTun -Failover027 -InputKind Proxy -LabRoot "{1}" -ParentRunId {2}' -f $PSScriptRoot,$LabRoot,$id
        $relative = 'routes\report.json'
        $timeout = 600000
    } else {
        $arguments = '"{0}\check-{1}.ps1" -VM -LabRoot "{2}" -ResultsDirectory "{3}" -BuildPath "{0}\build.json"' -f $PSScriptRoot,$Name,$LabRoot,$out
        $relative = "$Name.json"
        $timeout = if ($Name -eq '028') { 300000 } else { 1200000 }
    }
    $rc = Invoke-LabProcess $Name "$PSHOME\powershell.exe" ($prefix+$arguments) $env:SystemRoot $timeout
    $child = $null
    if ([IO.File]::Exists("$out\$relative")) { $child = [IO.File]::ReadAllText("$out\$relative") | ConvertFrom-Json }
    if ($Name -eq 'routes') {
        $code = Get-Routes $child $build $id $rc
        if (!$child -or $child.manualCaptureCheck -or
            ($child.checks | Where-Object { $_.name -eq 'capture-cleanup' -and $_.evidence.stopUnconfirmed })) {
            $report.manualCaptureCheck = $true
        }
    } else {
        $code = Get-ChildVerdict $child $Name $id $rc
    }
    if ($code -ne 1) {
        $verified = Assert-Install016 $build
        if ($verified.servicePid -ne $report.servicePid) { throw 'SERVICE_CHANGED' }
    }
    $details = @{report=$relative;nativeExit=$rc;observations=@($child.checks).Count}
    if ($Name -ne 'routes') { $details.cleanup = $child.cleanup -is [bool] -and $child.cleanup }
    Save-Step $Name $code $details
}

if (!$VM) { throw 'Use -VM only in a disposable guest.' }
Assert-Paths $LabRoot $PSScriptRoot $InstallerPath $UseInstalled.IsPresent
$id = [datetime]::UtcNow.ToString('yyyyMMddTHHmmssfffZ') + '-' + [guid]::NewGuid().ToString('N')
$out = "$PSScriptRoot\runs\$id"
$work = "$env:ProgramFiles\SplitwayStage-$id"
$created = $false
[void][IO.Directory]::CreateDirectory($out)
$stages = @()
if ($Suite -ne '027') { $stages += '028' }
if ($Suite -ne '028') { $stages += '027','routes' }
$report = [ordered]@{
    run=$id; mode='VM'; suite='027-028'; selected=$Suite; revision=1; installRequested=!$UseInstalled
    planned=$stages; checks=@(); result='incomplete'; exitCode=2; nativeExitCodes=@{}
    scope=$stages
    excluded=@('IPv6','UDP','Packet continuity during handoff','Manual tray observations','Real update installation')
}
$stage = 'preflight'
try {
    [IO.File]::WriteAllText("$out\start.log",$id)
    Assert-Guest
    $build = [IO.File]::ReadAllText("$PSScriptRoot\build.json") | ConvertFrom-Json
    Assert-Build $build
    foreach ($file in 'run-027-028.ps1','check-027.ps1','check-028.ps1','state-016.ps1','run-011-client.ps1','etl-015.ps1') {
        Assert-FileHash "$PSScriptRoot\$file" $build.scripts.$file
    }
    if ($Suite -ne '027') { Assert-FileHash "$PSScriptRoot\probe-028.exe" $build.probeSha256 }
    $report.build = $build | Select-Object version,installerSha256,serviceSha256,uiSha256,coreSha256,helperSha256,probeSha256,scripts
    . "$PSScriptRoot\state-016.ps1"
    Save-Step $stage 0 @{version=$build.version}
    if (!$UseInstalled) {
        $stage = 'install'
        Install-Candidate
        Save-Step $stage 0 @{verifiedLocalCopy=$true}
    }
    $stage = 'service'
    $verified = Assert-Install016 $build
    $report.servicePid = $verified.servicePid
    Save-Step $stage 0 @{pid=$verified.servicePid;disconnected=$true}
    foreach ($stage in $stages) {
        Write-Host "[$stage] running"
        Invoke-Check $stage
        if ($report.exitCode -eq 1) { break }
    }
} catch {
    $reason = $_.Exception.Message
    if ($reason -cnotmatch '^[A-Z_0-9]{2,64}$') { $reason = 'EXECUTION_ERROR' }
    if ($stage -eq 'routes') { $report.manualCaptureCheck = $true }
    Save-Step $stage 1 @{category=$reason;line=$_.InvocationInfo.ScriptLineNumber}
    Write-Warning "$stage $reason"
} finally {
    $cleanup = 0
    if ($created) {
        try {
            if ($report.timeout -eq 'install') { throw 'SETUP_STILL_ACTIVE' }
            [IO.Directory]::Delete($work,$true)
        } catch { $cleanup = 1 }
    }
    Save-Step 'stage-cleanup' $cleanup @{created=$created;installerRemoved=($created -and !$cleanup)}
    $report.notRun = @($stages | Where-Object { $_ -notin $report.checks.name })
    $report.finishedUtc = [datetime]::UtcNow.ToString('o')
    [IO.File]::WriteAllText("$out\report.json",($report | ConvertTo-Json -Depth 7))
    if ($report.manualCaptureCheck) { Write-Warning 'Check pktmon status and VPN state in this guest.' }
    if ($report.timeout) { Write-Warning 'Child timed out. Inspect the guest before resetting.' }
    Write-Host "$($report.result) $out\report.json"
}
exit $report.exitCode
