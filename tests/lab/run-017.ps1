# Windows PowerShell 5.1, already elevated, in a clean Windows 11 Hyper-V guest.
# The default smoke test is silent. -Interactive observes a keyboard walkthrough.
# -PreviousInstallerPath selects the clean A -> B upgrade/uninstall scenario.
# -Regression tests quiet and passive setup on an elevated desktop, with no clicks.
# -Screenshots captures only recognized installer pages in the interactive lab.
[CmdletBinding()]
param(
    [switch]$VM,
    [Parameter(Mandatory)][string]$LabRoot,
    [Parameter(Mandatory)][string]$InstallerPath,
    [switch]$Interactive,
    [switch]$NoShortcut,
    [string]$PreviousInstallerPath,
    [switch]$PurgeTestData,
    [switch]$Regression,
    [switch]$Screenshots
)
$ErrorActionPreference = 'Stop'

function Assert-InstallerPath([string]$Path) {
    if ($Path -notmatch '^\\\\tsclient\\[A-Za-z]\\(?:[^\\/:*?"<>|\r\n]+\\)+SplitwaySetup\.exe$' -or
        [IO.Path]::GetFullPath($Path) -ne $Path) { throw 'INSTALLER_PATH' }
}

function Assert-Installer([string]$Product,[string]$Hash,$Kit,[string]$ExpectedVersion='1.2.17') {
    if ($Kit.version -cne $ExpectedVersion -or $Product -notin $ExpectedVersion,"$ExpectedVersion.0") { throw 'INSTALLER_VERSION' }
    if ($Hash -notmatch '^[a-f0-9]{64}$' -or $Hash -ne $Kit.installerSha256) { throw 'INSTALLER_HASH' }
}

function Assert-SetupExit([int]$Code,[bool]$Cancel,[bool]$Downgrade=$false) {
    if ($Downgrade) {
        # WixStdBA converts ERROR_PRODUCT_VERSION to its Win32 exit code.
        if ($Code -ne 1638) { throw 'DOWNGRADE_RESULT' }
    } elseif ($Cancel) {
        if ($Code -notin 1602,-2147023294) { throw 'CANCEL_FAILED' }
    } elseif ($Code -eq 3010) { throw 'RESTART_REQUIRED' }
    elseif ($Code -ne 0) { throw 'SETUP_FAILED' }
}

function Assert-Shortcut([bool]$Expected,[bool]$Exists,[string]$Target,[string]$UI) {
    if ($Exists -ne $Expected) { throw 'DESKTOP_SHORTCUT' }
    if ($Exists -and $Target -ne $UI) { throw 'SHORTCUT_TARGET' }
}

function Assert-Launch([string]$Path,[string]$UI,[bool]$Elevated) {
    if ($Path -ne $UI) { throw 'UI_PATH' }
    if ($Elevated) { throw 'ELEVATED_UI' }
}

function Get-DisplayScale([int]$Dpi) {
    # Report the current Windows scale for context only. Zero means unknown.
    if ($Dpi -gt 0) { return [int]($Dpi*100/96) }
    return 0
}

function Get-Verdict([int[]]$Codes) {
    if (1 -in $Codes) { return 1 }
    if (!$Codes.Count -or 2 -in $Codes) { return 2 }
    return 0
}

function Record-Step([string]$Name,[int]$Code,$Evidence) {
    $row = [ordered]@{name=$Name;exitCode=$Code;evidence=$Evidence}
    $report.checks += $row
    [IO.File]::WriteAllText("$out\$Name.log",($row | ConvertTo-Json -Compress -Depth 4))
    Write-Host "$Name $(('PASS','FAIL','INCOMPLETE')[$Code])"
}

function Assert-Guest {
    $machine = Get-CimInstance Win32_ComputerSystem -OperationTimeoutSec 10
    $os = Get-CimInstance Win32_OperatingSystem -OperationTimeoutSec 10
    $principal = [Security.Principal.WindowsPrincipal]::new([Security.Principal.WindowsIdentity]::GetCurrent())
    if ($machine.Model -ne 'Virtual Machine' -or $machine.Manufacturer -ne 'Microsoft Corporation' -or
        $machine.PartOfDomain -or $os.ProductType -ne 1 -or [int]$os.BuildNumber -lt 22000 -or
        $env:PROCESSOR_ARCHITECTURE -ne 'AMD64' -or $PSVersionTable.PSVersion.Major -ne 5 -or
        $PSVersionTable.PSVersion.Minor -ne 1 -or !$principal.IsInRole([Security.Principal.WindowsBuiltInRole]::Administrator)) {
        throw 'GUEST'
    }
    $report.osBuild = $os.BuildNumber
}

function Assert-CleanGuest {
    if ([IO.File]::Exists($shortcut) -or [IO.Directory]::Exists("$env:ProgramData\Splitway") -or
        (Get-Process -Name SplitwaySetup,wixstdba,splitway-core -ErrorAction SilentlyContinue)) { throw 'CLEAN_GUEST_REQUIRED' }
    # Never run the MSI's upgrade or taskkill actions on an existing client.
    if ([Diagnostics.Process]::GetProcessesByName('splitway-ui').Count -or
        [Diagnostics.Process]::GetProcessesByName('splitway-svc').Count) { throw 'CLIENT_RUNNING' }
    if ([IO.Directory]::Exists("$env:ProgramFiles\Splitway") -or
        (Get-CimInstance Win32_Service -Filter "Name='splitway-svc' OR Name='Splitway'" -OperationTimeoutSec 5)) {
        throw 'CLEAN_GUEST_REQUIRED'
    }
    if (Get-SplitwayRegistration) { throw 'CLEAN_GUEST_REQUIRED' }
}

function Get-SplitwayRegistration {
    foreach ($subkey in 'SOFTWARE\Microsoft\Windows\CurrentVersion\Uninstall',
        'SOFTWARE\WOW6432Node\Microsoft\Windows\CurrentVersion\Uninstall') {
        $base = [Microsoft.Win32.Registry]::LocalMachine.OpenSubKey($subkey)
        if (!$base) { continue }
        try {
            foreach ($name in $base.GetSubKeyNames()) {
                $entry = $base.OpenSubKey($name)
                if (!$entry) { continue }
                try {
                    if ($entry.GetValue('DisplayName') -match '^(Splitway|CustomVPNClient)(\s|$)') {
                        @{version=$entry.GetValue('DisplayVersion');bundle=[bool]$entry.GetValue('BundleCachePath')
                            hidden=($entry.GetValue('SystemComponent') -eq 1)}
                    }
                } finally { $entry.Dispose() }
            }
        } finally { $base.Dispose() }
    }
}

function Assert-Registration($Entries,[string]$Version) {
    $visible = @($Entries | Where-Object { !$_.hidden })
    if ($visible.Count -ne 1 -or !$visible[0].bundle) { throw 'REGISTRATION' }
    foreach ($entry in $Entries) {
        if ($entry.version -notin $Version,"$Version.0") { throw 'REGISTRATION' }
    }
}

function Assert-UpgradeInputs([bool]$Upgrade,[bool]$Desktop,[bool]$NoLink,[bool]$Purge,[bool]$Regression=$false) {
    if ($Upgrade) {
        if ($NoLink -or $Desktop -eq $Regression) { throw 'UPGRADE_MODE' }
    } elseif ($Purge -or $Regression) { throw 'UPGRADE_MODE' }
}

function Assert-Marker([string]$Path,[string]$Expected) {
    if (![IO.File]::Exists($Path)) { throw 'MARKER_MISSING' }
    $item = [IO.FileInfo]::new($Path)
    if (($item.Attributes -band [IO.FileAttributes]::ReparsePoint) -or
        ($item.Directory.Attributes -band [IO.FileAttributes]::ReparsePoint) -or
        $item.Length -ne $Expected.Length -or [IO.File]::ReadAllText($Path) -cne $Expected) {
        throw 'MARKER_CHANGED'
    }
}

function Assert-Purged([string]$Path) {
    # PurgeData ignores the service command's exit code. Check independently.
    try { [void][IO.File]::GetAttributes($Path) }
    catch {
        $errorCode = $_.Exception.GetBaseException().HResult
        if ($errorCode -in 0x80070002,0x80070003) { return }
        throw
    }
    throw 'DATA_REMAINS'
}

function Get-QuietVerdict($Observation) {
    if ($Observation.window) { return 1 }
    if (!$Observation.samples) { return 2 }
    return 0
}

function Get-PassiveVerdict($Observation) {
    if ($Observation.options) { return 1 }
    if (!$Observation.window -or !$Observation.progress) { return 2 }
    return 0
}

function Wait-ClientService([int]$TimeoutMs=60000) {
    $timer = [Diagnostics.Stopwatch]::StartNew()
    do {
        $svc = Get-CimInstance Win32_Service -Filter "Name='splitway-svc'" -OperationTimeoutSec 5
        if ($svc.State -eq 'Running' -and $svc.ProcessId) { return $svc }
        Start-Sleep -Milliseconds 500
    } while ($timer.ElapsedMilliseconds -lt $TimeoutMs)
    throw 'SERVICE_TIMEOUT'
}

function Initialize-Checks {
    Add-Type -TypeDefinition @'
using System;
using System.Runtime.InteropServices;
using Microsoft.Win32.SafeHandles;
public static class Installer017 {
    [DllImport("kernel32.dll", SetLastError=true)]
    public static extern bool GetNamedPipeServerProcessId(SafePipeHandle pipe, out int pid);
    [DllImport("user32.dll")]
    public static extern uint GetDpiForWindow(IntPtr window);
    [DllImport("user32.dll")]
    public static extern IntPtr GetForegroundWindow();
    [DllImport("user32.dll", CharSet=CharSet.Unicode)]
    static extern IntPtr FindWindowEx(IntPtr parent, IntPtr after, string cls, string text);
    [DllImport("user32.dll")]
    static extern bool IsWindowVisible(IntPtr hwnd);
    [DllImport("user32.dll", ExactSpelling=true)]
    static extern int GetWindowLongW(IntPtr hwnd, int index);
    public static bool ProgressVisible(IntPtr window) {
        return IsWindowVisible(FindWindowEx(window, IntPtr.Zero, "msctls_progress32", null));
    }
    public static bool CheckboxVisible(IntPtr window) {
        IntPtr button = IntPtr.Zero;
        while ((button = FindWindowEx(window, button, "Button", null)) != IntPtr.Zero) {
            int type = GetWindowLongW(button, -16) & 15; // GWL_STYLE, BS_TYPEMASK
            if ((type == 2 || type == 3 || type == 5 || type == 6) && IsWindowVisible(button)) return true;
        }
        return false;
    }
    [DllImport("user32.dll", ExactSpelling=true)]
    public static extern IntPtr GetClassLongPtrW(IntPtr window, int index);
    [DllImport("advapi32.dll", SetLastError=true)]
    static extern bool OpenProcessToken(IntPtr process, uint access, out IntPtr token);
    [DllImport("advapi32.dll", SetLastError=true)]
    static extern bool GetTokenInformation(IntPtr token, int type, out int value, int size, out int length);
    [DllImport("kernel32.dll")]
    static extern bool CloseHandle(IntPtr handle);
    public static bool IsElevated(IntPtr process) {
        IntPtr token;
        if (!OpenProcessToken(process, 8, out token)) throw new InvalidOperationException("TOKEN_READ");
        try {
            int elevated, size;
            if (!GetTokenInformation(token, 20, out elevated, 4, out size)) throw new InvalidOperationException("TOKEN_READ");
            return elevated != 0;
        } finally { CloseHandle(token); }
    }
}
'@
}

function Read-ServiceReply([string]$Method,$Data) {
    $request = @{v=1;id=[guid]::NewGuid().ToString('N');method=$Method;params=$Data}
    $timer = [Diagnostics.Stopwatch]::StartNew()
    $send = $writer.WriteLineAsync(($request | ConvertTo-Json -Compress))
    if (!$send.Wait(3000)) { throw 'SERVICE_TIMEOUT' }
    $limit = 6000
    do {
        $remaining = $limit - [int]$timer.ElapsedMilliseconds
        if ($remaining -le 0) { throw 'SERVICE_TIMEOUT' }
        $read = $reader.ReadLineAsync()
        if (!$read.Wait($remaining) -or !$read.Result) { throw 'SERVICE_TIMEOUT' }
        $reply = $read.Result | ConvertFrom-Json
    } until ($reply.id -ceq $request.id)
    if ($reply.error -or $reply.v -ne 1 -or $null -eq $reply.result) { throw 'SERVICE_REPLY' }
    return $reply.result
}

function Assert-Installed($Expected,$Build) {
    $svc = Wait-ClientService
    $svcPath = (Get-CimInstance Win32_Process -Filter "ProcessId=$($svc.ProcessId)" -OperationTimeoutSec 5).ExecutablePath
    if ($svcPath -ne $files.serviceSha256 -or $svc.PathName -ne ('"{0}" run' -f $svcPath)) { throw 'SERVICE_PATH' }
    foreach ($key in $files.Keys) {
        $digest = (Get-FileHash -LiteralPath $files[$key] -Algorithm SHA256).Hash
        if (!$digest -or $digest -ne $Expected.$key) { throw 'BUILD_HASH' }
        $Build[$key] = $digest
    }
    $pipe = [IO.Pipes.NamedPipeClientStream]::new('.', 'Splitway',[IO.Pipes.PipeDirection]::InOut,
        [IO.Pipes.PipeOptions]::Asynchronous,[Security.Principal.TokenImpersonationLevel]::Identification)
    try {
        $pipe.Connect(10000)
        $server = 0
        if (![Installer017]::GetNamedPipeServerProcessId($pipe.SafePipeHandle,[ref]$server) -or
            $server -ne $svc.ProcessId) { throw 'PIPE_OWNER' }
        $utf8 = [Text.UTF8Encoding]::new($false)
        $writer = [IO.StreamWriter]::new($pipe,$utf8,1024,$true)
        $writer.AutoFlush = $true
        $reader = [IO.StreamReader]::new($pipe,$utf8,$false,1024,$true)
        $hello = Read-ServiceReply 'hello' @{clientVersion='1.2.17-lab.017'}
        if ($hello.serviceVersion -cne $Expected.version -or $hello.protocol -ne 1) { throw 'SERVICE_VERSION' }
        if ((Read-ServiceReply 'session.status' @{}).state -cne 'Disconnected') { throw 'VPN_BUSY' }
    } finally { $pipe.Dispose() }
    Record-Step $stage 0 @{version=$hello.serviceVersion;pipeOwnerVerified=$true;disconnected=$true}
}

function Assert-UI {
    $timer = [Diagnostics.Stopwatch]::StartNew()
    do {
        $ui = @(Get-Process -Name splitway-ui -ErrorAction SilentlyContinue |
            Where-Object { $_.SessionId -eq $sessionId })
        if ($ui.Count -eq 1 -and $ui[0].MainWindowHandle -ne [IntPtr]::Zero) {
            $elevated = [Installer017]::IsElevated($ui[0].Handle)
            Assert-Launch $ui[0].Path $files.uiSha256 $elevated
            Record-Step 'launch' 0 @{elevated=$elevated;window=$true}
            return
        }
        Start-Sleep -Milliseconds 500
    } while ($timer.ElapsedMilliseconds -lt 30000)
    throw 'UI_MISSING'
}

# Let the signed-in desktop open the verified copy. Starting it directly from
# the admin console would invalidate the test of Launch with a standard token.
function Start-DesktopSetup([string]$Path) {
    $desktop = $null
    try {
        $shell = New-Object -ComObject Shell.Application
        $hwnd = $loc = $locRoot = 0
        $windows = $shell.Windows()
        $desktop = $windows.FindWindowSW([ref]$loc,[ref]$locRoot,8,[ref]$hwnd,1).Document.Application
    } catch { $desktop = $null }
    if ($desktop) {
        # The GUI launched by setup may keep the inherited working directory open.
        [void]$desktop.ShellExecute($Path,'/norestart',$env:SystemRoot,'open',1)
        $limit = 30000
    } else {
        # Only before any launch attempt. Never retry a launch of unknown outcome.
        Write-Host 'No desktop automation. Within two minutes press Win+R in the VM and open:'
        Write-Host "$Path /norestart"
        $limit = 120000
    }
    $timer = [Diagnostics.Stopwatch]::StartNew()
    do {
        $started = Get-Process -Name SplitwaySetup -ErrorAction SilentlyContinue |
            Where-Object { $_.Path -eq $Path -and $_.SessionId -eq $sessionId } | Select-Object -First 1
        if ($started) {
            if ([Installer017]::IsElevated($started.Handle)) { throw 'ELEVATED_SETUP' }
            return $started
        }
        Start-Sleep -Milliseconds 200
    } while ($timer.ElapsedMilliseconds -lt $limit)
    throw 'DESKTOP'
}

function Get-WindowVerdict($Observation,[bool]$Cancel) {
    if ($false -eq $Observation.icon -or (!$Cancel -and $false -eq $Observation.focusAfterElevation)) { return 1 }
    if ($null -eq $Observation.icon -or (!$Cancel -and $null -eq $Observation.focusAfterElevation)) { return 2 }
    return 0
}

function Assert-CaptureMode([bool]$Enabled,[bool]$Desktop,[bool]$Upgrade,[bool]$Purge) {
    if ($Enabled -and (!$Desktop -or ($Upgrade -and !$Purge))) { throw 'CAPTURE_MODE' }
}

function Initialize-Observer([string]$Source) {
    $bytes = [IO.File]::ReadAllBytes($source)
    $sha = [Security.Cryptography.SHA256]::Create()
    try { $hash = [BitConverter]::ToString($sha.ComputeHash($bytes)).Replace('-','') }
    finally { $sha.Dispose() }
    if ($hash -ne $kit.observerSha256 -or $kit.themeSha256 -notmatch '^[a-f0-9]{64}$' -or
        ($upgrade -and $kit.previous.themeSha256 -notmatch '^[a-f0-9]{64}$')) { throw 'OBSERVER_HASH' }
    Add-Type -TypeDefinition ([Text.Encoding]::UTF8.GetString($bytes)) -ReferencedAssemblies System.Drawing.dll,System.dll,System.Core.dll
}

function Get-PageVerdict([string]$Action,[string[]]$Pages,[hashtable]$RepairVisible=@{}) {
    # A missing frame is inconclusive. An incorrect page or default is a failure.
    if (!$Pages.Count) { return 2 }
    if ($Pages[0] -like '*-warning' -or ($Action -eq 'upgrade' -and 'install' -in $Pages)) { return 1 }
    foreach ($page in $Pages) {
        if ($page -notin 'manage','manage-warning','remove','remove-warning') { continue }
        if (!$RepairVisible.ContainsKey($page)) { return 2 }
        if ($RepairVisible[$page] -ne ($page -like 'manage*')) { return 1 }
    }
    $required = switch ($Action) {
        'cancel' { 'install' }
        'install' { 'install','progress','installed' }
        'upgrade' { 'update','progress','updated' }
        'maintenance-cancel' { 'manage','manage-warning' }
        'settings' { 'remove','remove-warning','removed' }
        default { throw 'CAPTURE_ACTION' }
    }
    foreach ($page in $required) { if ($page -notin $Pages) { return 2 } }
    return 0
}

function Test-SetupAssets([string]$Path,[bool]$Older) {
    $assets = [IO.Path]::GetDirectoryName($Path)
    # A and B use the same pinned WixStdBA binary, but different themes.
    if ((Get-FileHash -LiteralPath $Path -Algorithm SHA256).Hash -ne $kit.baSha256) { return $false }
    if ($Screenshots) {
        $theme = if ($Older) { $kit.previous.themeSha256 } else { $kit.themeSha256 }
        if ((Get-FileHash -LiteralPath "$assets\thm.xml" -Algorithm SHA256).Hash -ne $theme) { return $false }
    }
    return $Older -or (Get-FileHash -LiteralPath "$assets\SplitwayFocus.dll" -Algorithm SHA256).Hash -eq $kit.focusSha256
}

function Get-SetupProcess([bool]$Older=$false) {
    foreach ($candidate in Get-Process -Name wixstdba -ErrorAction SilentlyContinue) {
        try {
            if ($candidate.SessionId -eq $sessionId -and $candidate.MainWindowHandle -ne [IntPtr]::Zero -and
                (Test-SetupAssets $candidate.Path $Older)) { return $candidate }
        } catch { # An unrelated or closing window is not a match.
        }
        $candidate.Dispose()
    }
}

function Read-SetupWindow($Process,[bool]$SkipFocus,[string]$Action) {
    $observed = @{scalePercent=0;icon=$null;focusAfterElevation=$null}
    $older = $Action -eq 'downgrade'
    if ($Screenshots) {
        if ($older) { $observed = @{failureLink=$false} }
        else { $observed.pages = @(); $observed.repairVisible = @{} }
    }
    $timer = [Diagnostics.Stopwatch]::StartNew()
    do {
        $ba = Get-SetupProcess $older
        if ($ba) {
            $window = $ba.MainWindowHandle
            try {
                $ownerId = $ba.Id
                if ($Action -eq 'settings' -and $Process.Id -ne $ownerId) { return $observed }
                if ($Screenshots) {
                    if ($older) {
                        # No capture of the error page. Only test visibility of the log link.
                        do {
                            if ([SetupWindow017]::FailureLink($window)) { $observed.failureLink = $true; break }
                        } while (!$Process.WaitForExit(200) -and $timer.ElapsedMilliseconds -lt 120000)
                        return $observed
                    }
                    $frames = [IO.Directory]::CreateDirectory("$out\$Action").FullName
                }
                $observed.scalePercent = Get-DisplayScale ([Installer017]::GetDpiForWindow($window))
                # GCLP_HICON is the class icon loaded by thmutil from Window/@IconFile.
                $observed.icon = [Installer017]::GetClassLongPtrW($window,-14) -ne [IntPtr]::Zero
            } catch { return $observed }
            finally { $ba.Dispose() }
            break
        }
    } while (!$Process.WaitForExit(200) -and $timer.ElapsedMilliseconds -lt 30000)
    if ($null -eq $observed.icon -or ($SkipFocus -and !$Screenshots)) { return $observed }
    $focusDone = $SkipFocus

    # Burn starts a second copy of the engine with runas. Observe only, without
    # activating any window or collecting the identity of other applications.
    while (!$Process.WaitForExit(200) -and $timer.ElapsedMilliseconds -lt 120000) {
        if ($Screenshots -and !$observed.captureError) {
            try {
                $repair = $false
                $page = [SetupWindow017]::Capture($window,$ownerId,$frames,[ref]$repair)
                if ($page) {
                    $observed.pages += $page
                    if ($page -in 'manage','manage-warning','remove','remove-warning') {
                        $observed.repairVisible[$page] = $repair
                    }
                }
            } catch { $observed.captureError = $true }
        }
        if ($focusDone) { continue }
        $elevated = $false
        foreach ($engine in [Diagnostics.Process]::GetProcessesByName('SplitwaySetup')) {
            try {
                if ($engine.SessionId -eq $sessionId -and [Installer017]::IsElevated($engine.Handle)) {
                    $elevated = $true
                }
            } catch { # A transient engine may have exited.
            } finally { $engine.Dispose() }
        }
        if ($elevated) {
            # Give the secure desktop time to close. Missing samples are inconclusive.
            foreach ($delay in 700,400,400) {
                if ($Process.WaitForExit($delay)) { break }
                $active = [Installer017]::GetForegroundWindow()
                if ($active -ne [IntPtr]::Zero) {
                    $observed.focusAfterElevation = $active -eq $window
                    if ($observed.focusAfterElevation) { break }
                }
            }
            if (!$Screenshots) { break }
            $focusDone = $true
        }
    }
    return $observed
}

function Assert-StagedBundle([string]$Path,$Expected,$Build,[string]$Version) {
    $product = [Diagnostics.FileVersionInfo]::GetVersionInfo($Path).ProductVersion
    $hash = (Get-FileHash -LiteralPath $Path -Algorithm SHA256).Hash
    Assert-Installer $product $hash $Expected $Version
    $Build.installerSha256 = $hash
    $Build.version = $product
}

function Get-QuietOptions([string]$Action) {
    if ($Action -eq 'purge') {
        if (!$upgrade -or !$PurgeTestData -or !$markerCreated) { throw 'UPGRADE_MODE' }
        Assert-Marker $marker $id
        return ' /uninstall RemoveUserData=1'
    }
    switch ($Action) {
        { $_ -in 'shortcut-a','restore-a' } { return ' DesktopShortcut=1' }
        { $_ -in 'baseline','quiet-upgrade','reinstall' } { return ' DesktopShortcut=0' }
        { $_ -in 'keep','remove' } { return ' /uninstall' }
        'repair' { return ' /repair' }
        'install' { if ($NoShortcut) { return ' DesktopShortcut=0' } }
    }
    # For passive-upgrade, omit the property to observe the previous MSI selection.
    return ''
}

function Invoke-Setup([ValidateSet('install','cancel','baseline','upgrade-cancel','upgrade','uninstall','reinstall','purge',
    'shortcut-a','quiet-upgrade','keep','restore-a','passive-upgrade','repair','downgrade','remove','maintenance-cancel')][string]$Action) {
    $script:stage = $Action
    $cancel = $Action -in 'cancel','upgrade-cancel','maintenance-cancel'
    $show = $Interactive -and $Action -notin 'baseline','reinstall','purge'
    $passive = $Action -eq 'passive-upgrade'
    if ($Action -in 'baseline','shortcut-a','restore-a','downgrade') {
        $path = $previousExe
        Assert-StagedBundle $path $kit.previous $report.previous '1.0.0'
    } else {
        $path = $exe
        Assert-StagedBundle $path $kit $report.build '1.2.17'
    }
    if ($show) {
        switch ($Action) {
            'cancel' {
                Write-Host '1. Check the title bar and taskbar icons, version and focus. Press Tab from Install to Cancel, Enter and confirm cancellation.'
            }
            'install' {
                if ($NoShortcut) { Write-Host '2. Shift+Tab to the checked shortcut box, Space to clear it, Tab to Install.' }
                else { Write-Host '2. Shift+Tab to the shortcut box. Leave it checked. Tab to Install.' }
                Write-Host 'Press Enter and approve UAC. Avoid switching windows for 2 seconds. Check focus, then select Launch. Leave the app open.'
            }
            'upgrade-cancel' { Write-Host '1. Check Update, icons and keyboard focus. Choose Cancel and confirm cancellation.' }
            'maintenance-cancel' { Write-Host 'Check Repair and Uninstall. Wait, check data removal, wait for the warning and choose Cancel. Confirm cancellation.' }
            'downgrade' { Write-Host 'Opening 1.0.0. Choose Install if needed. Check the version error and log link. Wait two seconds and choose Close.' }
            'upgrade' { Write-Host 'Choose Update. Approve UAC, avoid switching windows for 2 seconds. Check focus and choose Close.' }
            'uninstall' { Write-Host '3. Leave data removal unchecked. Choose Uninstall. Approve UAC, wait 2 seconds, check focus and choose Close.' }
        }
        $proc = Start-DesktopSetup $path
    } else {
        $start = [Diagnostics.ProcessStartInfo]::new()
        $start.FileName = $path
        $start.WorkingDirectory = $env:SystemRoot
        $start.UseShellExecute = $false
        $display = if ($passive) { '/passive' } else { '/quiet' }
        $start.Arguments = $display + ' /norestart /log "' + $dir + '\' + $Action + '.log"'
        $start.Arguments += Get-QuietOptions $Action
        $proc = [Diagnostics.Process]::Start($start)
    }
    try {
        $evidence = @{}
        if ($show) { $evidence = Read-SetupWindow $proc $cancel $Action }
        $timer = [Diagnostics.Stopwatch]::StartNew()
        if (!$show -and $upgrade) {
            $evidence = @{samples=0;window=$false}
            if ($passive) {
                $evidence.progress = $false
                $evidence.options = $false
            }
            while (!$proc.WaitForExit(200) -and $timer.ElapsedMilliseconds -lt 600000) {
                $evidence.samples++
                foreach ($ba in [Diagnostics.Process]::GetProcessesByName('wixstdba')) {
                    try {
                        $window = $ba.MainWindowHandle
                        if ($window -eq [IntPtr]::Zero -or $ba.SessionId -ne $sessionId) { continue }
                        $evidence.window = $true
                        if ($passive) {
                            if ([Installer017]::CheckboxVisible($window)) { $evidence.options = $true }
                            if ([Installer017]::ProgressVisible($window)) {
                                $evidence.progress = $true
                                $evidence.scalePercent = Get-DisplayScale ([Installer017]::GetDpiForWindow($window))
                            }
                        }
                    } catch [InvalidOperationException] { # The window closed between samples.
                    } finally { $ba.Dispose() }
                }
            }
        }
        if (!$proc.WaitForExit([Math]::Max(0,600000 - [int]$timer.ElapsedMilliseconds))) {
            # Never kill a separate MSI service or a process we did not start.
            if (!$proc.HasExited) { $proc.Kill(); [void]$proc.WaitForExit(10000) }
            throw 'SETUP_TIMEOUT_RESET_GUEST'
        }
        $code = $proc.ExitCode
        if ($null -eq $code) { throw 'SETUP_EXIT_MISSING' }
        $report.nativeExitCodes[$stage] = $code
        Assert-SetupExit $code $cancel ($Action -eq 'downgrade')
        if ($Action -eq 'cancel') { Assert-CleanGuest }
        $evidence.exitCode = $code
        $status = if ($show -and $Action -eq 'downgrade') {
                if ($evidence.failureLink) { 0 } else { 2 }
            } elseif ($show) { Get-WindowVerdict $evidence $cancel }
            elseif ($passive) { Get-PassiveVerdict $evidence }
            elseif ($upgrade) { Get-QuietVerdict $evidence }
            else { 0 }
        if ($show -and $Screenshots -and $Action -ne 'downgrade') {
            $status = Get-Verdict @($status,(Get-PageVerdict $Action $evidence.pages $evidence.repairVisible))
        }
        Record-Step $stage $status $evidence
        if ($upgrade -and $status -eq 1) { $script:stage = 'window'; throw 'WINDOW_CHECK' }
    } finally { $proc.Dispose() }
}

function Assert-UpgradeState([string]$Name,$Expected,$Build,[bool]$ExpectLink=$false) {
    $script:stage = "$Name-service"
    Assert-Installed $Expected $Build
    $script:stage = "$Name-state"
    Assert-Registration @(Get-SplitwayRegistration) $Expected.version
    $exists = [IO.File]::Exists($shortcut)
    $target = if ($exists) { (New-Object -ComObject WScript.Shell).CreateShortcut($shortcut).TargetPath }
    Assert-Shortcut $ExpectLink $exists $target $files.uiSha256
    if (![IO.File]::Exists($menu)) { throw 'MENU_SHORTCUT' }
    if (Get-Process -Name splitway-ui,splitway-core -ErrorAction SilentlyContinue) { throw 'CLIENT_RUNNING' }
    if ($markerCreated) { Assert-Marker $marker $id }
    Record-Step $stage 0 @{visibleBundles=1;onPublicDesktop=$exists;inStartMenu=$true;markerVerified=$markerCreated}
}

function Assert-Removed([bool]$Purge,[string]$Name='') {
    if (!$Name) { $Name = if ($Purge) { 'purge' } else { 'uninstall' } }
    $script:stage = "$Name-state"
    if ((Get-SplitwayRegistration) -or [IO.File]::Exists($shortcut) -or [IO.File]::Exists($menu) -or
        (Get-CimInstance Win32_Service -Filter "Name='splitway-svc' OR Name='Splitway'" -OperationTimeoutSec 5)) {
        throw 'UNINSTALL_INCOMPLETE'
    }
    foreach ($path in $files.Values) {
        if ([IO.File]::Exists($path)) { throw 'BINARY_REMAINS' }
    }
    if ($Purge) { Assert-Purged $dataDir } else { Assert-Marker $marker $id }
    Record-Step $stage 0 @{registrations=0;serviceRemoved=$true;shortcutsRemoved=$true;markerRetained=(!$Purge);purged=$Purge}
}

function Invoke-SettingsRemoval {
    $script:stage = 'settings'
    if (!$Screenshots -or !$PurgeTestData -or !$markerCreated) { throw 'CAPTURE_MODE' }
    Assert-Marker $marker $id
    Write-Host 'In Windows Settings > Apps > Installed apps, uninstall Splitway. Check that Repair is absent. Pause before and after checking data removal. Check the warning, choose Uninstall, approve UAC, then Close.'
    try {
        $shell = New-Object -ComObject Shell.Application
        [void]$shell.ShellExecute('ms-settings:appsfeatures','','','open',1)
    } catch { Write-Host 'Open Installed apps in Windows Settings manually.' }
    # Windows owns this process. Do not start a second uninstaller or stop it on timeout.
    $timer = [Diagnostics.Stopwatch]::StartNew()
    do {
        $uninstaller = Get-SetupProcess
        if ($uninstaller) { break }
        Start-Sleep -Milliseconds 200
    } while ($timer.ElapsedMilliseconds -lt 180000)
    if (!$uninstaller) { throw 'SETTINGS_TIMEOUT' }
    try {
        $evidence = Read-SetupWindow $uninstaller $true 'settings'
        if (!$uninstaller.WaitForExit(600000)) { throw 'SETTINGS_TIMEOUT' }
    } finally { $uninstaller.Dispose() }
    # Settings may have elevated the engine before the first page appeared.
    $status = Get-Verdict @((Get-WindowVerdict $evidence $true),(Get-PageVerdict 'settings' $evidence.pages $evidence.repairVisible))
    Record-Step 'settings' $status $evidence

    # Burn may still be unregistering the bundle after WixStdBA exits.
    $timer.Restart()
    while ($timer.ElapsedMilliseconds -lt 15000) {
        if (!(Get-SplitwayRegistration) -and
            !(Get-CimInstance Win32_Service -Filter "Name='splitway-svc' OR Name='Splitway'" -OperationTimeoutSec 5)) { break }
        Start-Sleep -Milliseconds 300
    }
}

function Invoke-VisualUpgrade {
    foreach ($action in 'upgrade','downgrade','maintenance-cancel') {
        Invoke-Setup $action
        Assert-UpgradeState $action $kit $report.build
    }
    Invoke-SettingsRemoval
    Assert-Removed $true 'settings'
}

function Invoke-Regression {
    # A has a real public shortcut. The explicit quiet override should remove it.
    Invoke-Setup 'quiet-upgrade'
    Assert-UpgradeState 'quiet-upgrade' $kit $report.build $false
    Invoke-Setup 'keep'
    Assert-Removed $false 'keep'

    # Keep the original marker through a second A -> B cycle without an override.
    Invoke-Setup 'restore-a'
    Assert-UpgradeState 'restore-a' $kit.previous $report.previous $true
    foreach ($action in 'passive-upgrade','repair','downgrade') {
        Invoke-Setup $action
        Assert-UpgradeState $action $kit $report.build $true
    }
    $last = if ($PurgeTestData) { 'purge' } else { 'remove' }
    Invoke-Setup $last
    Assert-Removed ([bool]$PurgeTestData) $last
}

function Remove-LocalStage([string]$Path,[int]$TimeoutMs=10000) {
    $timer = [Diagnostics.Stopwatch]::StartNew()
    $result = @{stageRemoved=$false;attempts=0}
    $installer = [IO.Path]::Combine($Path,'SplitwaySetup.exe')
    $step = 'installer'
    do {
        $result.attempts++
        try {
            # Remove our staged copy even if a setup log or the directory is locked.
            if ($step -eq 'installer') {
                if ([IO.File]::Exists($installer)) {
                    $attributes = [IO.File]::GetAttributes($installer)
                    if ($attributes -band [IO.FileAttributes]::ReadOnly) {
                        [IO.File]::SetAttributes($installer,($attributes -band (-bnot [IO.FileAttributes]::ReadOnly)))
                    }
                    [IO.File]::Delete($installer)
                }
                $step = 'directory'
            }
            [IO.Directory]::Delete($Path,$true)
            $result.stageRemoved = $true
            return $result
        } catch {
            # PowerShell can wrap IO errors. Never export exception text or paths.
            $hr = $_.Exception.GetBaseException().HResult
            $failure = @{step=$step;hresult=$hr}
            if ($result.attempts -eq 1) { $result.firstFailure = $failure }
            # Access denied, sharing violation, lock violation, directory not empty.
            if ($hr -notin 0x80070005,0x80070020,0x80070021,0x80070091 -or $timer.ElapsedMilliseconds -ge $TimeoutMs) {
                $result.lastFailure = $failure
                return $result
            }
            Start-Sleep -Milliseconds 500
        }
    } while ($true)
}

$upgrade = $PSBoundParameters.ContainsKey('PreviousInstallerPath')
Assert-UpgradeInputs $upgrade $Interactive $NoShortcut $PurgeTestData $Regression
Assert-CaptureMode $Screenshots $Interactive $upgrade $PurgeTestData
$kitFolder = if ($Screenshots) { '017-1.2.17-visual-r2' } elseif ($Regression) { '017-1.2.17-regression' } elseif ($upgrade) { '017-1.2.17-us2' } else { '017-1.2.17-r2' }
if (!$VM -or $LabRoot -notmatch '^\\\\tsclient\\[A-Za-z]\\' -or
    [IO.Path]::GetFullPath("$LabRoot\run\$kitFolder") -ne $PSScriptRoot) {
    throw 'Use -VM from the staged lab folder in the guest.'
}
$id = [datetime]::UtcNow.ToString('yyyyMMddTHHmmssfffZ') + '-' + [guid]::NewGuid().ToString('N').Substring(0,8)
$out = [IO.Path]::Combine($PSScriptRoot,'runs',$id)
[void][IO.Directory]::CreateDirectory($out)
$report = [ordered]@{
    run=$id; suite='017'; mode='quiet'; shortcutRequested=(!$NoShortcut); build=@{}; checks=@()
    nativeExitCodes=@{}; finished=$false; result='incomplete'; excluded=@('Upgrade','Uninstall')
}
if ($upgrade) {
    $report.suite = '017-us2'
    $report.previous = @{}
    $report.shortcutRequested = $false
    $report.purgeRequested = [bool]$PurgeTestData
    $report.excluded = @('Launch')
    if (!$PurgeTestData) { $report.excluded += 'Opt-in purge' }
}
if ($Regression) {
    $report.suite = '017-regression'
    $report.mode = 'quiet-passive'
    $report.shortcutRequested = $true
    $report.excluded += 'Interactive pages and manual review'
} elseif ($Interactive) {
    $report.mode='interactive'
    if ($Screenshots) {
        $report.suite = '017-visual'
        $report.excluded += 'Screenshots of errors, desktop, prompts and client'
    }
    $report.excluded += 'Manual review of focus, keyboard use and clipping'
} else { $report.excluded += 'All visible pages and Launch' }
$folder = "$env:ProgramFiles\Splitway"
$files = @{serviceSha256="$folder\splitway-svc.exe";uiSha256="$folder\splitway-ui.exe";
    coreSha256="$folder\engines\sing-box\splitway-core.exe"}
$shortcut = [IO.Path]::Combine([Environment]::GetFolderPath('CommonDesktopDirectory'),'Splitway.lnk')
$stage = 'preflight'
$created = $false
$markerCreated = $false
try {
    Assert-Guest
    Assert-InstallerPath $InstallerPath
    Assert-CleanGuest
    $kit = [IO.File]::ReadAllText("$PSScriptRoot\build.json") | ConvertFrom-Json
    $report.build.runnerSha256 = (Get-FileHash -LiteralPath $PSCommandPath -Algorithm SHA256).Hash
    if ($report.build.runnerSha256 -ne $kit.runnerSha256) { throw 'RUNNER_HASH' }
    foreach ($key in 'installerSha256','baSha256','focusSha256','serviceSha256','uiSha256','coreSha256') {
        if ($kit.$key -notmatch '^[a-f0-9]{64}$') { throw 'BUILD_METADATA' }
    }
    if ($upgrade) {
        Assert-InstallerPath $PreviousInstallerPath
        if ($PreviousInstallerPath -eq $InstallerPath) { throw 'INSTALLER_PATH' }
        foreach ($key in 'installerSha256','serviceSha256','uiSha256','coreSha256') {
            if ($kit.previous.$key -notmatch '^[a-f0-9]{64}$') { throw 'BUILD_METADATA' }
        }
        $menu = [IO.Path]::Combine([Environment]::GetFolderPath('CommonPrograms'),'Splitway.lnk')
        $dataDir = [IO.Path]::Combine([Environment]::GetFolderPath('CommonApplicationData'),'Splitway')
        if ([IO.File]::Exists($menu) -or $dataDir -ne "$env:ProgramData\Splitway" -or $dataDir -notmatch '^[A-Za-z]:\\') {
            throw 'CLEAN_GUEST_REQUIRED'
        }
        # A missing directory must be proven, including in the opt-in purge case.
        Assert-Purged $dataDir
        $marker = [IO.Path]::Combine($dataDir,"lab-017-$id.test")
    }
    if ($Screenshots) {
        Initialize-Observer ([IO.Path]::Combine($PSScriptRoot,'SetupWindow017.cs'))
        $report.build.observerSha256 = $kit.observerSha256
        $report.build.themeSha256 = $kit.themeSha256
        Write-Host 'Capturing setup pages only. Pause two seconds on each page before continuing.'
    }
    Initialize-Checks
    $sessionId = [Diagnostics.Process]::GetCurrentProcess().SessionId
    if (($Interactive -or $Regression) -and (!$sessionId -or ![Environment]::UserInteractive)) { throw 'DESKTOP' }
    Record-Step $stage 0 @{osBuild=$report.osBuild;clean=$true}
    $stage = 'stage'
    $dir = [IO.Path]::Combine($env:SystemRoot,'Temp',"Splitway017-$id")
    if ([IO.Directory]::Exists($dir) -or $dir -notmatch '^[A-Za-z]:\\') { throw 'LOCAL_STAGE' }
    $acl = [Security.AccessControl.DirectorySecurity]::new()
    $sddl = 'D:P(A;OICI;FA;;;BA)(A;OICI;FA;;;SY)'
    if ($Interactive) {
        # The same local administrator needs read/execute with the desktop's
        # filtered token. No write permission and no other user is added.
        $sid = [Security.Principal.WindowsIdentity]::GetCurrent().User.Value
        $sddl += "(A;OICI;GRGX;;;$sid)"
    }
    $acl.SetSecurityDescriptorSddlForm($sddl)
    [void][IO.Directory]::CreateDirectory($dir,$acl)
    $created = $true
    $exe = [IO.Path]::Combine($dir,'SplitwaySetup.exe')
    [IO.File]::Copy($InstallerPath,$exe,$false)
    if ($upgrade) {
        # Check both copies before installing A. Each launch checks its own copy again.
        Assert-StagedBundle $exe $kit $report.build '1.2.17'
        $previousDir = [IO.Directory]::CreateDirectory("$dir\previous")
        $previousExe = [IO.Path]::Combine($previousDir.FullName,'SplitwaySetup.exe')
        [IO.File]::Copy($PreviousInstallerPath,$previousExe,$false)
        [IO.File]::SetAttributes($previousExe,[IO.FileAttributes]::Normal)
        $first = if ($Regression) { 'shortcut-a' } else { 'baseline' }
        Invoke-Setup $first
        Assert-UpgradeState $first $kit.previous $report.previous ([bool]$Regression)

        # Create exactly one synthetic file, never open any client profiles or logs.
        $stage = 'marker'
        if (([IO.File]::GetAttributes($dataDir) -band [IO.FileAttributes]::ReparsePoint)) { throw 'DATA_PATH' }
        $stream = [IO.File]::Open($marker,[IO.FileMode]::CreateNew,[IO.FileAccess]::Write,[IO.FileShare]::None)
        try {
            $markerCreated = $true
            $bytes = [Text.Encoding]::ASCII.GetBytes($id)
            $stream.Write($bytes,0,$bytes.Length)
        } finally { $stream.Dispose() }
        Assert-Marker $marker $id
        Record-Step $stage 0 @{created=$true}

        if ($Regression) {
            Invoke-Regression
            if ($PurgeTestData) { $markerCreated = $false }
        } elseif ($Screenshots) {
            Invoke-VisualUpgrade
            $markerCreated = $false
        } else {
            Invoke-Setup 'upgrade-cancel'
            Assert-UpgradeState 'upgrade-cancel' $kit.previous $report.previous
            Invoke-Setup 'upgrade'
            Assert-UpgradeState 'upgrade' $kit $report.build
            Invoke-Setup 'uninstall'
            Assert-Removed $false
            if ($PurgeTestData) {
                Invoke-Setup 'reinstall'
                Assert-UpgradeState 'reinstall' $kit $report.build
                Invoke-Setup 'purge'
                Assert-Removed $true
                $markerCreated = $false
            }
        }
    } else {
        if ($Interactive) { Invoke-Setup 'cancel' }
        Invoke-Setup 'install'
        $stage = 'service'
        Assert-Installed $kit $report.build
        $stage = 'shortcut'
        $exists = [IO.File]::Exists($shortcut)
        $target = if ($exists) { (New-Object -ComObject WScript.Shell).CreateShortcut($shortcut).TargetPath }
        Assert-Shortcut (!$NoShortcut) $exists $target $files.uiSha256
        Record-Step $stage 0 @{onPublicDesktop=$exists}
        if ($Interactive) {
            $stage = 'launch'
            Assert-UI
        }
    }
    $report.finished = $true
} catch {
    $reason = $_.Exception.Message
    if ($reason -cnotmatch '^[A-Z_]{3,48}$') { $reason = 'CHECK_ERROR' }
    Record-Step $stage 1 @{reason=$reason;line=$_.InvocationInfo.ScriptLineNumber;hresult=$_.Exception.GetBaseException().HResult}
    Write-Host "$stage $reason"
} finally {
    if ($markerCreated) {
        $removed = $false
        try {
            Assert-Marker $marker $id
            [IO.File]::Delete($marker)
            Assert-Purged $marker
            $removed = $true
        } catch { }
        Record-Step 'marker-cleanup' ([int](!$removed)) @{markerRemoved=$removed}
    }
    if ($created) {
        $cleanup = Remove-LocalStage $dir
        Record-Step 'cleanup' ([int](!$cleanup.stageRemoved)) $cleanup
    }
    $code = Get-Verdict @($report.checks | ForEach-Object { $_.exitCode })
    if (!$report.finished -and $code -eq 0) { $code=2 }
    $report.exitCode = $code
    $report.result = ('pass','fail','incomplete')[$code]
    [IO.File]::WriteAllText("$out\report.json",($report | ConvertTo-Json -Depth 6))
    Write-Host "017 $id $($report.result)"
    if ($code -eq 1) { Write-Host 'Stop here. Restore the clean VM snapshot before retrying.' }
}
exit $code
