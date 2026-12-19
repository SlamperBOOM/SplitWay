# Windows PowerShell 5.1. Run only in a disposable standalone Windows 11 Hyper-V guest.
[CmdletBinding(DefaultParameterSetName='Acceptance')]
param(
    [switch]$VM,
    [Parameter(Mandatory)][string]$LabRoot,
    [Parameter(Mandatory)][string]$InstallerPath,
    [Parameter(ParameterSetName='Acceptance')][switch]$Interactive,
    [Parameter(ParameterSetName='Demo',Mandatory)][switch]$Demo,
    [Parameter(ParameterSetName='Demo')][switch]$Repeat
)
$ErrorActionPreference = 'Stop'

function Get-Verdict016([int[]]$Codes) {
    if ($Codes -contains 1) { return 1 }
    if (!$Codes.Count -or $Codes -contains 2) { return 2 }
    return 0
}

function Start-Step016([string]$Name) {
    $script:stage = $Name
    [IO.File]::WriteAllText("$out\$Name.log",'started ' + [datetime]::UtcNow.ToString('o'))
    Write-Host "Checking $Name..."
}

function Record016([string]$Name,[int]$Code=0,$Evidence=@{}) {
    $row = [ordered]@{name=$Name;exitCode=$Code;utc=[datetime]::UtcNow.ToString('o');evidence=$Evidence}
    $report.checks += $row
    [IO.File]::WriteAllText("$out\$Name.log",($row | ConvertTo-Json -Depth 6))
    Write-Host "$Name $(@('pass','fail','incomplete')[$Code])"
}

function Assert-Paths016([string]$Root,[string]$Folder,[string]$Installer) {
    if ($Root -notmatch '^\\\\tsclient\\[A-Za-z]\\[^\\/:*?"<>|\r\n]+(?:\\[^\\/:*?"<>|\r\n]+)*$' -or
        [IO.Path]::GetFullPath($Root) -ne $Root -or $Folder -ne "$Root\run\016" -or
        $Installer -ne "$Folder\A\SplitwaySetup.exe") { throw 'INSTALLER_PATH' }
}

function Assert-Package016($Product,$Digest,$Build) {
    if ($Build.version -notin '1.3.160','1.3.161' -or $Product -notin $Build.version,"$($Build.version).0") {
        throw 'INSTALLER_VERSION'
    }
    if ($Build.installerSha256 -notmatch '^[a-f0-9]{64}$' -or $Digest -ne $Build.installerSha256) {
        throw 'INSTALLER_HASH'
    }
}

function Assert-Local016($Exe,$Build) {
    $version = [Diagnostics.FileVersionInfo]::GetVersionInfo($Exe).ProductVersion
    Assert-Package016 $version (Get-FileHash -LiteralPath $Exe -Algorithm SHA256).Hash $Build
}

function Read-Kit016 {
    $meta = [IO.File]::ReadAllText("$PSScriptRoot\kit.json") | ConvertFrom-Json
    $routes = [IO.File]::ReadAllText("$PSScriptRoot\build.json") | ConvertFrom-Json
    if ($meta.a.version -ne '1.3.160' -or $meta.b.version -ne '1.3.161' -or
        $routes.version -ne $meta.b.version -or $meta.driverSha256 -notmatch '^[a-f0-9]{64}$') { throw 'KIT_VERSION' }
    foreach ($key in 'installerSha256','serviceSha256','uiSha256','helperSha256','coreSha256') {
        if ($meta.a.$key -notmatch '^[a-f0-9]{64}$' -or $meta.b.$key -notmatch '^[a-f0-9]{64}$' -or
            $routes.$key -ne $meta.b.$key) { throw 'KIT_HASH' }
    }
    foreach ($scriptName in 'run-016.ps1','state-016.ps1','run-011-client.ps1','etl-015.ps1') {
        $hash = (Get-FileHash -LiteralPath "$PSScriptRoot\$scriptName" -Algorithm SHA256).Hash
        if (!$hash -or $hash -ne $meta.scripts.$scriptName) { throw 'SCRIPT_HASH_RERUN_PREPARE' }
    }
    return $meta
}

function Assert-Uninstalled016 {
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
    $program = "$env:ProgramFiles\Splitway"
    if (Test-Path -LiteralPath $program) {
        Assert-Plain016 $program
        if (!$Demo -or ![IO.Directory]::Exists($program) -or [IO.Directory]::GetFileSystemEntries($program).Length) {
            throw 'PROGRAM_FILES_REMAIN'
        }
    }
}

function Get-Leftovers016($Folders) {
    $found = [ordered]@{}
    foreach ($key in $Folders.Keys) {
        $path = $Folders[$key]
        $parent = [IO.Path]::GetDirectoryName($path)
        if ([IO.Directory]::Exists($parent)) { Assert-Plain016 $parent }
        try { $attr = [IO.File]::GetAttributes($path) }
        catch [IO.FileNotFoundException] { continue }
        catch [IO.DirectoryNotFoundException] { continue }
        if (!$Demo) { throw "CLEAN_GUEST_REQUIRED_$key" }
        if (!($attr -band [IO.FileAttributes]::Directory) -or ($attr -band [IO.FileAttributes]::ReparsePoint)) {
            throw "UNSAFE_DIRECTORY_$key"
        }
        $found[$key] = $path
    }
    return $found
}

function Save-DemoState016($Folders,$Suffix) {
    # Never descend into the old cache or follow the feed's installer link.
    # Rename each directory within its own parent, preserving contents and ACLs.
    $found = Get-Leftovers016 $Folders
    if (!$found.Count) { return }
    if (!$Repeat) {
        # Recognize the signed lab feed left by the original -Demo runner.
        # If it was removed separately, require explicit opt-in for remaining data.
        if (!$found.FEED) { throw 'DEMO_REMNANTS_USE_REPEAT' }
        foreach ($name in 'update.json','update.json.sig') {
            $file = "$($found.FEED)\$name"
            $expected = "$work\B\$name"
            if (![IO.File]::Exists($file)) { throw 'DEMO_REMNANTS_USE_REPEAT' }
            Assert-Plain016 $file
            if ([IO.FileInfo]::new($file).Length -ne [IO.FileInfo]::new($expected).Length -or
                (Get-FileHash -LiteralPath $file -Algorithm SHA256).Hash -ne (Get-FileHash -LiteralPath $expected -Algorithm SHA256).Hash) {
                throw 'DEMO_REMNANTS_USE_REPEAT'
            }
        }
    }
    foreach ($key in $found.Keys) {
        if (Test-Path -LiteralPath ($found[$key] + $Suffix)) { throw "ARCHIVE_EXISTS_$key" }
    }
    $report.saved = @()
    $report.archiveSuffix = $Suffix
    try {
        foreach ($key in $found.Keys) {
            $path = $found[$key]
            [IO.Directory]::Move($path, $path + $Suffix)
            $report.saved += $key
            Write-Host "Preserved $key with suffix $Suffix"
        }
    } catch {
        $failedKey = $key
        foreach ($key in @($report.saved)) {
            $path = $found[$key]
            try {
                [IO.Directory]::Move($path + $Suffix, $path)
                $report.saved = @($report.saved | Where-Object { $_ -ne $key })
            } catch { Write-Warning "Could not restore $key. Preserved with suffix $Suffix" }
        }
        throw "CANNOT_PRESERVE_$failedKey"
    }
}

function Assert-Guest016 {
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
    Assert-Uninstalled016
    if (Test-Path -LiteralPath $work) { throw 'STAGING_PATH_EXISTS' }
    $report.leftovers = @((Get-Leftovers016 $folders016).Keys)
    if ($Demo) { return }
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
    $subscription = [IO.File]::Exists("$LabRoot\subscription-url.txt")
    $file = if ($subscription) { "$LabRoot\subscription-url.txt" } else { "$LabRoot\proxy-links.txt" }
    $info = [IO.FileInfo]::new($file)
    if (!$info.Exists -or $info.Length -gt 1048576) { throw 'LAB_INPUT_REQUIRED' }
    $lines = @([IO.File]::ReadAllLines($file) | ForEach-Object { $_.Trim() } | Where-Object { $_ -and !$_.StartsWith('#') })
    if (!$lines.Count -or ($subscription -and ($lines.Count -ne 1 -or $lines[0] -notmatch '^https://'))) { throw 'LAB_INPUT_REQUIRED' }
}

function New-PrivateStage016([string]$Path) {
    if ([IO.Directory]::Exists($Path) -or $Path -notmatch '^[A-Za-z]:\\') { throw 'LOCAL_STAGE' }
    $acl = [Security.AccessControl.DirectorySecurity]::new()
    $acl.SetSecurityDescriptorSddlForm('D:P(A;OICI;FA;;;BA)(A;OICI;FA;;;SY)')
    [void][IO.Directory]::CreateDirectory($Path,$acl)
}

function Invoke-Process016($Name,$Exe,$Arguments,$Directory,$TimeoutMs) {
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

function Invoke-Probe016([string]$Name,[string]$Directory) {
    if ((Get-FileHash -LiteralPath "$work\driver.exe" -Algorithm SHA256).Hash -ne $kit.driverSha256) {
        throw 'PROBE_HASH'
    }
    $exitCode = Invoke-Process016 $Name "$work\driver.exe" '' $Directory 120000
    if ($exitCode -ne 0) { throw 'OFFLINE_VERIFICATION_FAILED' }
}

function Invoke-Setup016([string]$Name,[string]$Exe,$Build,[switch]$Downgrade) {
    $guard = [IO.File]::Open($Exe,'Open','Read','Read')
    try {
        Assert-Local016 $Exe $Build
        $options = '/quiet /norestart /log "' + $work + '\' + $Name + '.log"'
        $code = Invoke-Process016 $Name $Exe $options ([IO.Path]::GetDirectoryName($Exe)) 600000
        if ($Downgrade) {
            if ($code -notin 1638,-2147023258) { throw 'DOWNGRADE_EXPECTED_1638' }
        } elseif ($code -ne 0) {
            if ($code -in 3010,1641) { throw 'REBOOT_REQUIRED' }
            throw 'BURN_FAILED'
        }
    } finally { $guard.Dispose() }
}

function Get-Desktop016 {
    Add-Type -TypeDefinition @'
using System;
using System.Runtime.InteropServices;
public static class Splitway016Desktop {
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
    if (!$explorer -or ![Splitway016Desktop]::Limited($explorer.Handle)) { throw 'STANDARD_DESKTOP_REQUIRED' }
    $owner = Invoke-CimMethod -InputObject (Get-CimInstance Win32_Process -Filter "ProcessId=$($explorer.Id)" -OperationTimeoutSec 5) -MethodName GetOwnerSid -OperationTimeoutSec 5
    if ($owner.Sid -ne [Security.Principal.WindowsIdentity]::GetCurrent().User.Value) { throw 'USE_SAME_ACCOUNT' }
    return $app
}

function Start-Client016([string]$Path,[string]$Options='') {
    if ([Diagnostics.Process]::GetProcessesByName('splitway-ui').Count) { throw 'UNEXPECTED_GUI' }
    if ($desktop) {
        [void]$desktop.ShellExecute($Path,$Options,[IO.Path]::GetDirectoryName($Path),'open',1)
        return
    }
    # Some Explorer builds do not expose FindWindowSW to PowerShell. Launch a
    # local shortcut via the signed-in desktop and verify the resulting token.
    $linkPath = "$feed\start-$([guid]::NewGuid().ToString('N')).lnk"
    $link = (New-Object -ComObject WScript.Shell).CreateShortcut($linkPath)
    $link.TargetPath = $Path
    $link.Arguments = $Options
    $link.WorkingDirectory = [IO.Path]::GetDirectoryName($Path)
    $link.Save()
    Start-Process -FilePath "$env:SystemRoot\explorer.exe" -ArgumentList ('"{0}"' -f $linkPath)
}

function Wait-Client016($Path,[int]$TimeoutMs=45000) {
    $timer = [Diagnostics.Stopwatch]::StartNew()
    do {
        $items = [Diagnostics.Process]::GetProcessesByName('splitway-ui')
        if ($items.Count -gt 1) { throw 'MULTIPLE_GUI' }
        if ($items.Count -eq 1) {
            $ui = $items[0]
            if ($ui.Path -ne $Path -or $ui.SessionId -ne [Diagnostics.Process]::GetCurrentProcess().SessionId -or
                ![Splitway016Desktop]::Limited($ui.Handle)) { throw 'GUI_IDENTITY' }
            if (!$script:ownedGui.ContainsKey($ui.Id)) { $script:ownedGui[$ui.Id] = $ui }
            if ($ui.MainWindowHandle -ne [IntPtr]::Zero -and $ui.Responding) { return $ui }
        }
        Start-Sleep -Milliseconds 400
    } while ($timer.ElapsedMilliseconds -lt $TimeoutMs)
    throw 'GUI_TIMEOUT'
}

function Wait-Phase016($Process,$Build,$Phase,[int]$TimeoutMs=120000) {
    $prefix = "$cache\lab016-$($Process.Id)-$($Build.version)"
    $timer = [Diagnostics.Stopwatch]::StartNew()
    do {
        if ($Process.HasExited) { throw 'GUI_EXITED' }
        if ([IO.File]::Exists("$prefix-failed") -or [IO.File]::Exists("$prefix-installFailed")) { throw 'UPDATE_FAILED' }
        if ([IO.File]::Exists("$prefix-$Phase")) { return }
        Start-Sleep -Milliseconds 350
    } while ($timer.ElapsedMilliseconds -lt $TimeoutMs)
    throw 'PROGRESS_TIMEOUT'
}

function Stop-Client016($Process) {
    if (!$Process -or $Process.HasExited) { return }
    # The window's Close handler only hides the tray app. This process was
    # started in the clean desktop by this run, and the VPN is disconnected.
    if ($Process.Path -ne "$env:ProgramFiles\Splitway\splitway-ui.exe" -or
        $Process.SessionId -ne [Diagnostics.Process]::GetCurrentProcess().SessionId) { throw 'GUI_OWNERSHIP' }
    $Process.Kill()
    if (!$Process.WaitForExit(10000)) { throw 'GUI_STOP_TIMEOUT' }
}

function Assert-Plain016($Path) {
    if ([IO.File]::GetAttributes($Path) -band [IO.FileAttributes]::ReparsePoint) { throw 'CACHE_LINK' }
}

function Copy-Download016 {
    # Never run the writable user cache as admin. Restage it first, then
    # bind each of the three exact bytestrings to the checked input release.
    $source = "$cache\$($kit.b.version)"
    foreach ($path in ([IO.Path]::GetDirectoryName($cache)),$cache,$source) { Assert-Plain016 $path }
    $dest = "$work\download\B"
    [void][IO.Directory]::CreateDirectory($dest)
    foreach ($name in $assets) {
        Assert-Plain016 "$source\$name"
        if ([IO.FileInfo]::new("$source\$name").Length -ne [IO.FileInfo]::new("$work\B\$name").Length) { throw 'CACHE_LENGTH' }
        [IO.File]::Copy("$source\$name","$dest\$name",$false)
        $expected = (Get-FileHash -LiteralPath "$work\B\$name" -Algorithm SHA256).Hash
        if (!$expected -or (Get-FileHash -LiteralPath "$dest\$name" -Algorithm SHA256).Hash -ne $expected) { throw 'CACHE_HASH' }
    }
    if ([IO.File]::Exists("$source\SplitwaySetup.exe.part")) { throw 'CACHE_PARTIAL' }
    Assert-Local016 "$dest\SplitwaySetup.exe" $kit.b
}

function Clear-Cache016 {
    if (![IO.Directory]::Exists($cache)) { return }
    Assert-Plain016 ([IO.Path]::GetDirectoryName($cache))
    Assert-Plain016 $cache
    $sub = "$cache\$($kit.b.version)"
    if ([IO.Directory]::Exists($sub)) {
        Assert-Plain016 $sub
        foreach ($name in $assets + @('SplitwaySetup.exe.part','splitway-update.exe')) {
            if ([IO.File]::Exists("$sub\$name")) {
                Assert-Plain016 "$sub\$name"
                [IO.File]::Delete("$sub\$name")
            }
        }
        [IO.Directory]::Delete($sub,$false)
    }
    foreach ($marker in [IO.Directory]::GetFiles($cache,'lab016-*')) {
        Assert-Plain016 $marker
        [IO.File]::Delete($marker)
    }
    [IO.Directory]::Delete($cache,$false)
}

function Use-DemoSource016([string]$Source) {
    # Give the GUI an actual transfer over the redirected drive. This file is
    # only a response body. Setup A and the probe use the private local stage.
    # B is always verified and run by the client from its own local cache.
    $link = "$feed\SplitwaySetup.exe"
    try {
        $null = New-Item -ItemType SymbolicLink -Path $link -Target $Source -ErrorAction Stop
        $reader = [IO.File]::OpenRead($link)
        try {
            if ($reader.Length -ne [IO.FileInfo]::new("$work\B\SplitwaySetup.exe").Length -or
                $reader.ReadByte() -lt 0) { throw 'DEMO_SOURCE' }
        } finally { $reader.Dispose() }
        return $true
    } catch {
        # Do not change the guest's symlink policy. Delete the link itself
        # (if created) before copying, and never write through a link.
        [IO.File]::Delete($link)
        return $false
    }
}

function Set-LocalSource016 {
    [IO.File]::Delete("$feed\SplitwaySetup.exe")
    [IO.File]::Copy("$work\B\SplitwaySetup.exe","$feed\SplitwaySetup.exe",$false)
}

function Set-Demo016($Build) {
    $channel = Open-State016 $Build
    try {
        # The first scheduled check offers B. Only the person at the desktop
        # can turn on background downloads or request a manual download.
        $settings = @{
            language='ru'; updateCheck='on'; autoDownload=$false; presetUpdates=$false
            muteNotifications=$false; skippedVersion=''; lastUpdateCheck=''; lastUpdateSuccess=''
            updateFailureCount=0; updateRetryAfter=''
        }
        $null = Invoke-State016 $channel 'settings.set' $settings
        Assert-Settings016 (Invoke-State016 $channel 'settings.get') $settings
    } finally { $channel.pipe.Dispose() }
}

function Watch-Demo016($Process,$Path,[int]$TimeoutMs=1800000) {
    # Never open a second client or approve a prompt. Markers describe what
    # the client saw. Verify the replacement process and service separately.
    $prefix = "$cache\lab016-$($Process.Id)-$($kit.a.version)"
    $seen = [ordered]@{}
    $redirected = $report.downloadSource -eq 'tsclient'
    $timer = [Diagnostics.Stopwatch]::StartNew()
    do {
        $exited = $Process.HasExited
        foreach ($phase in 'downloading','ready','cancelled','failed','installing','installCancelled','installFailed','reboot') {
            if (!$seen.Contains($phase) -and [IO.File]::Exists("$prefix-$phase")) {
                $seen[$phase] = [datetime]::UtcNow.ToString('o')
                Write-Host "SplitWay $phase"
                if ($phase -eq 'installCancelled' -and !$Process.HasExited) {
                    $report.cancelledOnA = $true
                    Write-Host 'Installation cancelled. Retry in SplitWay and approve the next Windows prompt.'
                }
                if ($redirected -and $phase -in 'ready','failed') {
                    # The client has closed the response body. A retry after
                    # a share read error can now use the verified local copy.
                    Set-LocalSource016
                    $redirected = $false
                    if ($phase -eq 'failed') { Write-Host 'Local copy ready. Retry in SplitWay.' }
                }
            }
        }
        if ($exited -or $timer.ElapsedMilliseconds -ge $TimeoutMs) { break }
        Start-Sleep -Milliseconds 500
    } while ($true)
    if (!$exited -or !$seen.installing) {
        $reason = if ($exited) { 'CLOSED_BEFORE_INSTALL' } else { 'OBSERVATION_ENDED' }
        Record016 'demo-update' 2 @{reason=$reason;observed=$seen}
        return
    }

    $next = Wait-Client016 $Path 600000
    Wait-Phase016 $next $kit.b 'installed' 45000
    $target = Assert-Install016 $kit.b
    if ((Wait-Client016 $target.guiPath).Id -ne $next.Id -or $next.HasExited) { throw 'GUI_REPLACED' }
    Record016 'demo-update' 0 @{version=$kit.b.version;guiPid=$next.Id;servicePid=$target.servicePid
        limited=$true;phase='installed';singleGui=$true;observed=$seen}
}

function Get-Routes016($Child,$Build,[string]$Run,[int]$Code) {
    if ($Code -notin 0,2 -or $Child.manualCaptureCheck) { return 1 }
    if (!$Child) { return 2 }
    if ($Child.run -ne $Run -or $Child.suite -ne '016-routes' -or $Child.revision -ne 1 -or
        !$Child.traceTun -or $Child.exitCode -ne $Code -or $Child.result -ne @('pass','fail','incomplete')[$Code]) { return 1 }
    foreach ($key in 'version','serviceSha256','uiSha256','helperSha256','coreSha256') {
        if ($Child.build.$key -ne $Build.$key) { return 1 }
    }
    if (@($Child.checks | Where-Object exitCode -eq 1).Count) { return 1 }
    foreach ($required in 'service','baseline','input','policy','connect','closed-tcp','bypass','interfaces','capture-cleanup','cleanup') {
        $check = @($Child.checks | Where-Object name -eq $required)
        if ($check.Count -ne 1 -or $check[0].exitCode -ne 0) { return 2 }
    }
    return $Code
}

function Invoke-Routes016 {
    $args016 = '-NoProfile -NonInteractive -ExecutionPolicy Bypass -File "{0}\run-011-client.ps1" -VM -UseInstalled -RoutesOnly -TraceTun -Update016 -LabRoot "{1}" -Run016Id {2}' -f $PSScriptRoot,$LabRoot,$id
    $rc = Invoke-Process016 'routes' "$PSHOME\powershell.exe" $args016 $env:SystemRoot 600000
    $child = $null
    if ([IO.File]::Exists("$out\routes\report.json")) { $child = [IO.File]::ReadAllText("$out\routes\report.json") | ConvertFrom-Json }
    $code = Get-Routes016 $child $kit.b $id $rc
    if (!$child -or $child.manualCaptureCheck) {
        $report.manualCaptureCheck = $true
        Write-Warning 'Check pktmon status and VPN state in the guest before resetting.'
    }
    Record016 'routes' $code @{report='routes\report.json';nativeExit=$rc;ipv4=$true}
}

if (!$VM) { throw 'Use -VM only in a clean, disposable Hyper-V guest.' }
Assert-Paths016 $LabRoot $PSScriptRoot $InstallerPath
$id = [datetime]::UtcNow.ToString('yyyyMMddTHHmmssfffZ') + '-' + [guid]::NewGuid().ToString('N')
$out = "$PSScriptRoot\runs\$id"
[void][IO.Directory]::CreateDirectory($out)
$work = "$env:ProgramFiles\SplitwayStage-$id"
$feed = "$env:ProgramFiles\SplitwayLab016"
$cache = [IO.Path]::Combine([Environment]::GetFolderPath('LocalApplicationData'),'Splitway','updates')
$folders016 = [ordered]@{FEED=$feed;CACHE=$cache;DATA="$env:ProgramData\Splitway"}
$assets = @('SplitwaySetup.exe','update.json','update.json.sig')
$report = [ordered]@{
    run=$id;revision=1;mode='VM';suite='016-update';interactive=[bool]$Interactive
    result='incomplete';checks=@();nativeExitCodes=@{};build=@{}
    scope='Local release fixture, installed GUI background download, signed A to B upgrade, persistence and IPv4 HTTPS'
    excluded=@('GitHub network and production signing key','IPv6 and UDP','Visual appearance of system prompts')
    simulated=@('Offline callback codes 1223 and 1603')
}
if ($Demo) {
    $report.suite = '016-demo'
    $report.revision = 2
    $report.repeat = [bool]$Repeat
    $report.scope = 'Manual desktop update from 1.3.160 to 1.3.161 using a local signed release'
    $report.installMode = 'Operator controls download, confirmation and UAC. The client handles setup and relaunch.'
    $report.excluded += @('VPN, traffic capture, downgrade and profile persistence')
} elseif (!$Interactive) {
    $report.excluded += @('Clicks, UAC, actual helper process and automatic GUI relaunch')
    $report.installMode = 'Elevated lab runner starts the verified downloaded Burn package and restarts the standard GUI'
} else { $report.installMode = 'Operator cancels then approves installation in the standard desktop GUI' }
$stage = 'preflight'
$fixture = $oldGui = $newGui = $null
$ownedGui = @{}
$keepDemo = $ownWork = $ownFeed = $ownCache = $false
try {
    [IO.File]::WriteAllText("$out\start.log","016 $id")
    Write-Host "016 run $id"
    Start-Step016 'preflight'
    Assert-Guest016
    $kit = Read-Kit016
    $report.build = @{a=$kit.a;b=$kit.b;runnerSha256=$kit.scripts.'run-016.ps1';driverSha256=$kit.driverSha256}
    . "$PSScriptRoot\state-016.ps1"
    $desktop = Get-Desktop016
    Record016 $stage 0 @{clean=(!$report.leftovers.Count);standardDesktop=$true;leftovers=$report.leftovers}
    Start-Step016 'stage'
    New-PrivateStage016 $work
    $ownWork = $true
    foreach ($folder in 'A','B') { [void][IO.Directory]::CreateDirectory("$work\$folder") }
    $baseExe = "$work\A\SplitwaySetup.exe"
    [IO.File]::Copy($InstallerPath,$baseExe,$false)
    foreach ($name in $assets) { [IO.File]::Copy("$PSScriptRoot\B\$name","$work\B\$name",$false) }
    [IO.File]::Copy("$PSScriptRoot\driver.exe","$work\driver.exe",$false)
    Assert-Local016 $baseExe $kit.a
    Assert-Local016 "$work\B\SplitwaySetup.exe" $kit.b
    Invoke-Probe016 'source-check' $work
    if ($Demo) {
        # Verify the inputs before making any change to a previous demo.
        Assert-Uninstalled016
        Save-DemoState016 $folders016 ('.lab016-' + $id.Substring($id.Length - 12))
    }
    # The standard desktop can read the lab release here. Its source cannot
    # replace the admin-only EXE used by the lab runner.
    [void][IO.Directory]::CreateDirectory($feed)
    $ownFeed = $true
    foreach ($name in $assets) {
        if ($Demo -and $name -eq 'SplitwaySetup.exe') {
            if (Use-DemoSource016 "$PSScriptRoot\B\$name") {
                $report.downloadSource = 'tsclient'
                continue
            }
            $report.downloadSource = 'local'
            Write-Host 'Using the local release. The download may finish very quickly.'
        }
        [IO.File]::Copy("$work\B\$name","$feed\$name",$false)
    }
    Record016 $stage 0 @{bothHashesAndVersions=$true;signature=$true}
    Start-Step016 'install-a'
    Invoke-Setup016 $stage $baseExe $kit.a
    $base = Assert-Install016 $kit.a
    Record016 $stage 0 @{version=$kit.a.version;servicePid=$base.servicePid;shortcut=$true}
    if ($Demo) {
        Start-Step016 'demo-open'
        Set-Demo016 $kit.a
        $keepDemo = $true
        Start-Client016 $base.guiPath
        $oldGui = Wait-Client016 $base.guiPath
        Record016 $stage 0 @{guiPid=$oldGui.Id;limited=$true;updateCheck='on';autoDownload=$false}
        Start-Step016 'demo-update'
        Write-Host 'Wait for the 1.3.161 banner. Open Details > Download update for a manual download.'
        Write-Host 'For a background download, enable the switch in Settings > Updates instead.'
        Write-Host 'When ready, open Details, confirm installation and respond to Windows. You may cancel and retry.'
        Write-Host 'Watching for 30 minutes. The app will stay open. Restore the VM snapshot when finished.'
        Watch-Demo016 $oldGui $base.guiPath
    } else {
        Start-Step016 'seed'
        $fixture = New-Fixture016 $kit.a
        Record016 $stage 0 @{profile=$true;policy=$true;rule=$true;autoDownload=$true}
        Start-Step016 'background'
        $ownCache = $true
        Start-Client016 $base.guiPath
        $oldGui = Wait-Client016 $base.guiPath
        Wait-Phase016 $oldGui $kit.a 'ready'
        Wait-Phase016 $oldGui $kit.a 'downloading' 2000
        Assert-Fixture016 $kit.a $fixture -Downloaded
        Copy-Download016
        Record016 $stage 0 @{guiPid=$oldGui.Id;limited=$true;phase='ready';sha256=$kit.b.installerSha256}
        Start-Step016 'negative-tests'
        Invoke-Probe016 'download-check' "$work\download"
        if ($oldGui.HasExited -or (Get-Process splitway-update,SplitwaySetup -ErrorAction SilentlyContinue)) { throw 'EARLY_INSTALL' }
        Record016 $stage 0 @{tamperedSignatureRejected=$true;tamperedExeRejected=$true;locked=$true;simulatedCodes=@(1223,1603);noAutoInstall=$true}
        if ($Interactive) {
            Start-Step016 'cancel'
            Write-Host 'In SplitWay, confirm the update. Choose No at the Windows UAC prompt.'
            Wait-Phase016 $oldGui $kit.a 'installCancelled' 300000
            if ($oldGui.HasExited -or !$oldGui.Responding) { throw 'CANCEL_GUI' }
            $null = Assert-Install016 $kit.a
            Assert-Fixture016 $kit.a $fixture -Downloaded
            Record016 $stage 0 @{phase='installCancelled';oldClientRunning=$true}
            Start-Step016 'upgrade'
            Write-Host 'In SplitWay, choose Retry, confirm the restart and approve UAC.'
            if (!$oldGui.WaitForExit(360000)) { throw 'CONFIRMATION_TIMEOUT' }
            $newGui = Wait-Client016 $base.guiPath 600000
            $target = Assert-Install016 $kit.b
        } else {
            Start-Step016 'upgrade'
            Invoke-Setup016 $stage "$work\download\B\SplitwaySetup.exe" $kit.b
            if (!$oldGui.WaitForExit(15000)) { throw 'OLD_GUI_REMAINS' }
            $target = Assert-Install016 $kit.b
            Start-Client016 $target.guiPath '--update-result 1.3.161 0'
            $newGui = Wait-Client016 $target.guiPath
        }
        Wait-Phase016 $newGui $kit.b 'installed' 45000
        if ((Wait-Client016 $target.guiPath).Id -ne $newGui.Id -or $newGui.HasExited) { throw 'GUI_REPLACED' }
        Assert-Fixture016 $kit.b $fixture -Downloaded
        Record016 $stage 0 @{version=$kit.b.version;guiPid=$newGui.Id;servicePid=$target.servicePid;limited=$true
            phase='installed';singleGui=$true;shortcut=$true;settings=$true;schedule=$true;profile=$true;policy=$true;rule=$true}
        Start-Step016 'downgrade'
        Invoke-Setup016 $stage $baseExe $kit.a -Downgrade
        $null = Assert-Install016 $kit.b
        Assert-Fixture016 $kit.b $fixture -Downloaded
        if ($newGui.HasExited -or !$newGui.Responding) { throw 'GUI_LOST_AFTER_REJECTION' }
        Record016 $stage 0 @{rejected=$true;stillInstalled=$kit.b.version}
        Start-Step016 'restore'
        Stop-Client016 $newGui
        Remove-Fixture016 $kit.b $fixture
        $fixture = $null
        Record016 $stage 0 @{settingsRestored=$true;testDataRemoved=$true}
        Start-Step016 'routes'
        Invoke-Routes016
    }
} catch {
    $reason = $_.Exception.Message
    if ($reason -cnotmatch '^[A-Z][A-Z_0-9]{1,60}$') { $reason = $_.Exception.GetType().Name }
    if ($report.timeout -eq 'routes') { $report.manualCaptureCheck = $true }
    Record016 $stage 1 @{reason=$reason;line=$_.InvocationInfo.ScriptLineNumber}
    Write-Warning "$stage failed ($reason)."
    if ($reason -eq 'DEMO_REMNANTS_USE_REPEAT') {
        Write-Warning 'After uninstalling SplitWay, run with -Demo -Repeat to preserve the remaining folders under new names.'
    } elseif ($reason -in 'CLIENT_RUNNING','SERVICE_STILL_INSTALLED','PRODUCT_STILL_INSTALLED','PROGRAM_FILES_REMAIN') {
        Write-Warning 'Finish closing and uninstalling SplitWay in the guest before repeating the demo.'
    } else { Write-Warning 'Check the guest or restore the clean snapshot before another run.' }
} finally {
    $errors016 = @()
    # A timed-out process may still own the local stage. Do not remove its
    # input, interrupt an MSI transaction, or modify settings under the helper.
    $busy016 = ($report.timeout -and $report.timeout -ne 'routes') -or
        (!$keepDemo -and $ownWork -and (Get-Process splitway-update,SplitwaySetup -ErrorAction SilentlyContinue))
    if ($busy016) {
        $errors016 += 'cleanup-deferred-reset-guest'
        Write-Warning 'An installer, helper or probe may still be active. Wait for it to exit and restore the snapshot.'
    } else {
        if ($keepDemo) {
            # The operator owns the running app and its local release until
            # snapshot restore. The private setup stage is no longer needed.
            $report.retained = @('desktop client and settings','local release','user update cache')
            $ownedGui.Clear()
            $ownFeed = $false
        }
        foreach ($ui016 in $ownedGui.Values) {
            try { Stop-Client016 $ui016 } catch { $errors016 += 'gui' }
        }
        if ($fixture) {
            try { Remove-Fixture016 @($kit.a,$kit.b) $fixture } catch { $errors016 += 'fixture' }
        }
        if ($ownCache) {
            try { Clear-Cache016 } catch { $errors016 += 'cache' }
        }
        if ($ownFeed) {
            try { [IO.Directory]::Delete($feed,$true) } catch { $errors016 += 'feed' }
        }
        if ($ownWork) {
            try { [IO.Directory]::Delete($work,$true) } catch { $errors016 += 'local-stage' }
        }
    }
    Record016 'cleanup' ([int]($errors016.Count -gt 0)) @{errors=$errors016}
    $report.exitCode = Get-Verdict016 @($report.checks | ForEach-Object { $_.exitCode })
    $report.result = @('pass','fail','incomplete')[$report.exitCode]
    $report.finishedUtc = [datetime]::UtcNow.ToString('o')
    [IO.File]::WriteAllText("$out\report.json",($report | ConvertTo-Json -Depth 7))
    Write-Host "$($report.result) $out\report.json"
    if ($report.manualCaptureCheck) { Write-Warning 'Check pktmon status and VPN state in the guest.' }
}
exit $report.exitCode
