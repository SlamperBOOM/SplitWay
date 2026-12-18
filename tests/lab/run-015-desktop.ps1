# Windows PowerShell 5.1. Observe the installed client in an interactive test VM.
# Only the tester can approve UAC or read the phone. Do not record user input.
[CmdletBinding()]
param(
    [switch]$VM, [switch]$Interactive,
    [Parameter(Mandatory)][string]$LabRoot,
    [string]$InstallerPath,
    [switch]$FreshInstall,
    [switch]$ImportTestSubscription,
    [ValidateSet('All','Clipboard','QR','Busy','Remaining','Review')][string]$Section = 'All'
)
$ErrorActionPreference = 'Stop'

function Get-ReviewMode([string]$KitPath) {
    if ($ImportTestSubscription -and !$FreshInstall) { throw 'IMPORT_MODE' }
    if (!$InstallerPath) {
        if ($FreshInstall) { throw 'INSTALLER_PATH' }
        return 'installed'
    }
    if ($Section -ne 'Review' -or $InstallerPath -ne "$KitPath\SplitwaySetup.exe" -or
        [IO.Path]::GetFullPath($InstallerPath) -ne $InstallerPath) { throw 'INSTALLER_PATH' }
    if ($FreshInstall) { return 'install' }
    return 'upgrade'
}

# Keep Burn's upgrade and taskkill actions off machines with another installation.
function Assert-ReviewCleanGuest {
    if (Get-Process -Name splitway-ui,splitway-core,splitway-svc -ErrorAction SilentlyContinue) { throw 'CLOSE_CLIENT' }
    if ((Get-CimInstance Win32_Service -Filter "Name='splitway-svc' OR Name='Splitway'" -OperationTimeoutSec 5) -or
        (Test-Path -LiteralPath "$env:ProgramFiles\Splitway") -or
        (Test-Path -LiteralPath "$env:ProgramData\Splitway")) { throw 'CLEAN_GUEST_REQUIRED' }
    foreach ($root in 'HKLM:\SOFTWARE\Microsoft\Windows\CurrentVersion\Uninstall',
        'HKLM:\SOFTWARE\WOW6432Node\Microsoft\Windows\CurrentVersion\Uninstall') {
        if (!(Test-Path -LiteralPath $root)) { continue }
        foreach ($entry in Get-ChildItem -LiteralPath $root -ErrorAction Stop) {
            if ($entry.GetValue('DisplayName') -match '^(Splitway|CustomVPNClient)(\s|$)') { throw 'CLEAN_GUEST_REQUIRED' }
        }
    }
}

function Assert-ReviewSetup($Kit,[string]$Product,[string]$Digest) {
    if ($Kit.version -cne '1.2.16' -or $Product -notin '1.2.16','1.2.16.0') { throw 'INSTALLER_VERSION' }
    if ($Digest -notmatch '^[a-f0-9]{64}$' -or $Digest -ne $Kit.installerSha256) { throw 'INSTALLER_HASH' }
}

function Assert-ReviewFiles($Manifest) {
    foreach ($k in $files.Keys) {
        if (!(Test-Path -LiteralPath $files[$k] -PathType Leaf)) { throw 'CLIENT_MISSING' }
        $h = (Get-FileHash -LiteralPath $files[$k] -Algorithm SHA256).Hash
        if (!$h -or $h -ne $Manifest.$k) { throw 'BUILD_HASH' }
    }
}

function Get-SubscriptionAddCode([string]$Code) {
    # Only public error codes from the service. Never persist provider text.
    if ($Code -cin 'SUBSCRIPTION_ACCESS','SUBSCRIPTION_MISSING','SUBSCRIPTION_LIMIT',
        'SUBSCRIPTION_SERVER','SUBSCRIPTION_NETWORK','SUBSCRIPTION_EMPTY','SUBSCRIPTION_REJECTED',
        'SUBSCRIPTION_EXPIRED','SUBSCRIPTION_FETCH_FAILED','BAD_REQUEST','INSUFFICIENT_RIGHTS') { return $Code }
    return 'UNKNOWN'
}

function Read-ReviewReply([string]$Method,$Data) {
    $request = @{v=1;id=[guid]::NewGuid().ToString('N');method=$Method;params=$Data}
    $timer = [Diagnostics.Stopwatch]::StartNew()
    $send = $writer.WriteLineAsync(($request | ConvertTo-Json -Compress))
    if (!$send.Wait(3000)) { throw 'SERVICE_TIMEOUT' }
    $limit = if ($Method -eq 'subscription.add') { 35000 } else { 6000 }
    do {
        $remaining = $limit - [int]$timer.ElapsedMilliseconds
        if ($remaining -le 0) { throw 'SERVICE_TIMEOUT' }
        $read = $reader.ReadLineAsync()
        if (!$read.Wait($remaining) -or !$read.Result) { throw 'SERVICE_TIMEOUT' }
        $reply = $read.Result | ConvertFrom-Json
    } until ($reply.id -ceq $request.id)
    if ($Method -eq 'subscription.add' -and $reply.error) {
        $report.subscriptionCode = Get-SubscriptionAddCode $reply.error.code
        throw 'SUBSCRIPTION_FETCH'
    }
    if ($reply.error -or $reply.v -ne 1 -or $null -eq $reply.result) { throw 'SERVICE_REPLY' }
    return $reply.result
}

function Import-ReviewSubscription([string]$TestUrl) {
    # Provision this disposable snapshot once. Do not retry a mutating RPC or
    # write the URL, the response, or any profile identifiers to the report.
    Assert-LabUrl $TestUrl
    if (@(Read-ReviewReply 'subscription.list' @{}).Count) { throw 'SUBSCRIPTION_EXISTS' }
    $added = (Read-ReviewReply 'subscription.add' @{url=$TestUrl}).subscription
    if (!$added.id -or !$added.profileIds) { throw 'SUBSCRIPTION_EMPTY' }
    $saved = @(Read-ReviewReply 'subscription.list' @{})
    if ($saved.Count -ne 1 -or $saved[0].id -cne $added.id -or !$saved[0].profileIds) { throw 'SUBSCRIPTION_VERIFY' }
    $profiles = @(Read-ReviewReply 'profile.list' @{} | Where-Object {
        $_.subscriptionId -ceq $added.id -and $_.id -in $saved[0].profileIds -and
        $_.protocol -in 'vless','vmess','trojan','shadowsocks','hysteria2'
    })
    if (!$profiles.Count) { throw 'SUBSCRIPTION_EMPTY' }
    return $profiles.Count
}

function Assert-ReviewService($Manifest,[switch]$BeforeUpgrade,[switch]$Provision) {
    Assert-ReviewFiles $Manifest
    $timer = [Diagnostics.Stopwatch]::StartNew()
    do {
        $svc = Get-CimInstance Win32_Service -Filter "Name='splitway-svc'" -OperationTimeoutSec 5
        if (!$svc -or $svc.PathName -ne ('"{0}" run' -f $files.serviceSha256)) { throw 'SERVICE_PATH' }
        # The GUI normally stops the service on quit. Do not start it just for this check.
        if ($svc.State -eq 'Stopped' -and !$svc.ProcessId) {
            if ($BeforeUpgrade) { return }
            if (!$InstallerPath) { throw 'OPEN_CLIENT' }
        }
        if ($svc.State -eq 'Running' -and $svc.ProcessId) { break }
        if ($timer.ElapsedMilliseconds -gt 60000) { throw 'SERVICE_TIMEOUT' }
        Start-Sleep -Milliseconds 500
    } while ($true)
    if ((Get-Process -Id $svc.ProcessId).Path -ne $files.serviceSha256) { throw 'SERVICE_PATH' }
    $pipe = [IO.Pipes.NamedPipeClientStream]::new('.', 'Splitway',[IO.Pipes.PipeDirection]::InOut,
        [IO.Pipes.PipeOptions]::Asynchronous,[Security.Principal.TokenImpersonationLevel]::Identification)
    try {
        $pipe.Connect(5000)
        $server = 0
        if (![Desk015]::GetNamedPipeServerProcessId($pipe.SafePipeHandle,[ref]$server) -or
            $server -ne $svc.ProcessId) { throw 'PIPE_OWNER' }
        $utf8 = [Text.UTF8Encoding]::new($false)
        $writer = [IO.StreamWriter]::new($pipe,$utf8,1024,$true)
        $writer.AutoFlush = $true
        $reader = [IO.StreamReader]::new($pipe,$utf8,$false,1024,$true)
        $hello = Read-ReviewReply 'hello' @{clientVersion='1.2.16-lab.015'}
        if ($hello.serviceVersion -cne $Manifest.version -or $hello.protocol -ne 1) { throw 'SERVICE_VERSION' }
        if ((Read-ReviewReply 'session.status' @{}).state -cne 'Disconnected' -or
            ($BeforeUpgrade -and (Read-ReviewReply 'settings.get' @{}).connectOnStart -ne $false)) { throw 'VPN_BUSY' }
        if ($Provision) {
            if (!$FreshInstall -or !$ImportTestSubscription -or $BeforeUpgrade) { throw 'IMPORT_MODE' }
            $report.testProfiles = Import-ReviewSubscription $url
        }
    } finally { $pipe.Dispose() }
}

function Assert-ReviewSource([string]$Mode) {
    if ($Mode -eq 'install') {
        Assert-ReviewCleanGuest
        return
    }
    if ($Mode -ne 'upgrade') { throw 'INSTALLER_PATH' }
    if (!(Test-Path -LiteralPath "$LabRoot\run\015-r2\build.json" -PathType Leaf)) { throw 'UPGRADE_SOURCE' }
    $previous = [IO.File]::ReadAllText("$LabRoot\run\015-r2\build.json") | ConvertFrom-Json
    if ($previous.version -cne '1.2.15' -or $previous.automatedTests -cne 'pass') { throw 'UPGRADE_SOURCE' }
    if (Get-Process -Name splitway-ui,splitway-core -ErrorAction SilentlyContinue) { throw 'CLOSE_CLIENT' }
    Assert-ReviewService $previous -BeforeUpgrade
}

function Invoke-ReviewSetup {
    $mode = Get-ReviewMode $kit
    if ($mode -eq 'installed') { throw 'INSTALLER_PATH' }
    $os = Get-CimInstance Win32_OperatingSystem -OperationTimeoutSec 10
    if ($os.ProductType -ne 1 -or [int]$os.BuildNumber -lt 22000 -or $env:PROCESSOR_ARCHITECTURE -ne 'AMD64') { throw 'GUEST' }
    $report.setupStep = 'source'
    Assert-ReviewSource $mode
    $report.setupStep = 'stage'
    $dir = [IO.Path]::Combine($env:SystemRoot,'Temp',"SplitwayReview-$id")
    if ([IO.Directory]::Exists($dir) -or $dir -notmatch '^[A-Za-z]:\\') { throw 'LOCAL_STAGE' }
    $acl = [Security.AccessControl.DirectorySecurity]::new()
    $acl.SetSecurityDescriptorSddlForm('D:P(A;OICI;FA;;;BA)(A;OICI;FA;;;SY)')
    [void][IO.Directory]::CreateDirectory($dir,$acl)
    $report.stageRemoved = $false
    try {
        $exe = [IO.Path]::Combine($dir,'SplitwaySetup.exe')
        [IO.File]::Copy($InstallerPath,$exe,$false)
        $product = [Diagnostics.FileVersionInfo]::GetVersionInfo($exe).ProductVersion
        $digest = (Get-FileHash -LiteralPath $exe -Algorithm SHA256).Hash
        Assert-ReviewSetup $meta $product $digest
        $report.build.installerSha256 = $digest
        $report.setupStep = 'launch'
        $setup = [Diagnostics.ProcessStartInfo]::new()
        $setup.FileName = $exe
        $setup.WorkingDirectory = $dir
        $setup.UseShellExecute = $false
        $setup.Arguments = '/quiet /norestart /log "' + $dir + '\setup.log"'
        if ($FreshInstall) { Write-Host 'Устанавливаю SplitWay 1.2.16 на чистой ВМ.' }
        else { Write-Host 'Обновляю тестовую установку SplitWay с 1.2.15 до 1.2.16 в ВМ.' }
        $proc = [Diagnostics.Process]::Start($setup)
        $report.setupStep = 'wait'
        try {
            if (!$proc.WaitForExit(600000)) {
                $proc.Kill()
                [void]$proc.WaitForExit(10000)
                throw 'SETUP_TIMEOUT_RESET_GUEST'
            }
            $report.installCode = $proc.ExitCode
            if ($proc.ExitCode -eq 3010) { throw 'SETUP_RESTART_REQUIRED' }
            if ($proc.ExitCode -ne 0) { throw 'SETUP_FAILED' }
        } finally { $proc.Dispose() }
    } finally {
        try {
            [IO.Directory]::Delete($dir,$true)
            $report.stageRemoved = $true
        } catch { $report.stageRemoved = $false }
    }
    if (!$report.stageRemoved) { throw 'STAGE_CLEANUP' }
    $report.setupStep = 'verify'
    Assert-ReviewService $meta
    $report.setupStep = 'verified'
}

function Add-Observation([string]$Name,[int]$Code,[hashtable]$Evidence) {
    $row = [ordered]@{name=$Name;exitCode=$Code;evidence=$Evidence}
    $report.checks += $row
    [IO.File]::WriteAllText("$out\$Name.log",($row | ConvertTo-Json -Compress -Depth 4))
    Write-Host "$Name $(('PASS','FAIL','INCOMPLETE')[$Code])"
    # A failed manual cleanup must still be recorded as a failure. Read only the
    # already produced log delta after it, without making further client changes.
    if ($Code -eq 1 -and $Name -ne 'finish') { throw 'CHECK_FAILED' }
}

function Get-DesktopVerdict($Checks) {
    if ($Checks.exitCode -contains 1) { return 1 }
    if (!$Checks.Count -or $Checks.exitCode -contains 2) { return 2 }
    return 0
}

function Get-ObservationCode([int]$Answer,$Facts) {
    if ($Answer -eq 1 -or $Facts.changedWhenForbidden -or $Facts.invalidCopy -or
        $Facts.unexpectedWindow -or $Facts.badTimeout) { return 1 }
    if ($Answer -ne 0 -or !$Facts.measured) { return 2 }
    return 0
}

function Measure-ClipboardItem($Before,[hashtable]$Facts) {
    $after = Get-ClipboardSample
    $Facts.clipboard = Compare-ClipboardSample $Before $after
    $Facts.changedWhenForbidden = $Facts.clipboard -eq 'changed'
    $Facts.measured = $Facts.clipboard -ne 'unknown'
    if ($Before -and $after) { $Facts.sequenceChanged = $Before.seq -ne $after.seq }
    if (!$Facts.measured) {
        Write-Host 'Не удалось надёжно сравнить содержимое буфера. Эта проверка останется без результата.'
    }
}

function Test-DesktopCopy([string]$Kind,[string]$Value,[string]$Url) {
    if (!$Value -or !$Url) { return $false }
    if ($Kind -eq 'subscription') { return [string]::Equals($Value,$Url,[StringComparison]::Ordinal) }
    return ($Kind -eq 'member' -and $Value -cmatch '\A(?:vless|vmess|trojan|ss|hy2|hysteria2)://\S+\z' -and
        !$Value.Contains($Url) -and $Value -notmatch 'https?://')
}

function Get-QRWindow {
    $window = [Desk015]::FindWindow('SplitWay.ShareQR',[IntPtr]::Zero)
    if ($window -eq [IntPtr]::Zero -or ![Desk015]::IsWindowVisible($window)) { return [IntPtr]::Zero }
    return $window
}

function Read-Observation([string]$Prompt,[hashtable]$Trace,[int]$Seconds=180) {
    Write-Host $Prompt -ForegroundColor Cyan
    Write-Host 'Вернитесь в консоль и нажмите 1 — получилось, 2 — ошибка, 0 — пропустить. Без Enter.'
    $timer = [Diagnostics.Stopwatch]::StartNew()
    while ($timer.Elapsed.TotalSeconds -lt $Seconds) {
        if ($null -ne $Trace) {
            $window = Get-QRWindow
            if ($window -ne [IntPtr]::Zero -and !$Trace.shown) {
                [uint32]$owner = 0
                $null = [Desk015]::GetWindowThreadProcessId($window,[ref]$owner)
                $proc = Get-Process -Id $owner -ErrorAction SilentlyContinue
                if (!$owner -or !$proc -or $proc.Path -ne $ui) { throw 'UNKNOWN_WINDOW' }
                $Trace.shown = $true
                $start = $timer.ElapsedMilliseconds
            } elseif ($Trace.shown -and !$Trace.closed -and $window -eq [IntPtr]::Zero) {
                $Trace.closed = $true
                $Trace.visibleMs = $timer.ElapsedMilliseconds - $start
            }
        }
        if ([Console]::KeyAvailable) {
            switch ([Console]::ReadKey($true).KeyChar) {
                '1' { return 0 }
                '2' { return 1 }
                '0' { return 2 }
            }
        }
        Start-Sleep -Milliseconds 80
    }
    return 2
}

function Invoke-BusyStep {
    $script:stage = 'busy'
    $ready = Read-Observation 'Выберите «Копировать ссылку подписки». Оставьте открытым предупреждение SplitWay. Пока не нажимайте «Скопировать ссылку». Вернитесь в консоль и нажмите 1, когда видите этот вопрос.' $null
    if ($ready -ne 0) {
        Add-Observation 'busy' $ready @{readyCode=$ready;opened=$false}
        return
    }

    $before = Get-ClipboardSample
    $facts = @{readyCode=$ready;manualCode=2;opened=$false;released=$false;ownerLost=$false}
    try {
        [Desk015]::ObserveBusy($facts,[Func[int]]{
            return Read-Observation 'Сейчас буфер занят. Подтвердите копирование в окне SplitWay, затем разрешите UAC. Появилась ошибка записи в буфер?' $null 90
        })
    } catch { $facts.observerError = $true }
    finally {
        if ($facts.opened) { $report.clipboardReleased = $facts.released }
    }
    if ($facts.opened -and $facts.released -and !$facts.ownerLost) { Measure-ClipboardItem $before $facts }
    $code = Get-ObservationCode $facts.manualCode $facts
    if ($facts.ContainsKey('windowError')) { $facts.reason='WINDOW_FAILED' }
    elseif ($facts.ContainsKey('openError')) { $facts.reason='OPEN_FAILED' }
    elseif ($facts.ownerLost) { $facts.reason='LOCK_LOST' }
    elseif (!$facts.released) { $facts.reason='UNLOCK_FAILED' }
    elseif ($facts.ContainsKey('destroyError')) { $facts.reason='WINDOW_CLEANUP' }
    elseif ($facts.observerError) { $facts.reason='OBSERVATION_FAILED' }
    if ($facts.reason) {
        $code=1
        Write-Host "busy $($facts.reason). Если окно копирования осталось открытым, нажмите «Отмена»."
    }
    Add-Observation 'busy' $code $facts
}

function Invoke-DesktopStep([string]$Name,[string]$Prompt) {
    $script:stage = $Name
    $copy = $Name -in 'subscription','member'
    $show = $Name -in 'qr-close','qr-focus','qr-timer'
    if ((Get-QRWindow) -ne [IntPtr]::Zero) { throw 'DESKTOP_NOT_READY' }
    # A successful copy needs a fresh write, even if the same URI was already there.
    if ($copy) { $before = [Desk015]::GetClipboardSequenceNumber() }
    else { $before = Get-ClipboardSample }
    $trace = @{shown=$false;closed=$false}
    $answer = Read-Observation $Prompt $trace
    $facts = @{manualCode=$answer;measured=$false;unexpectedWindow=(!$show -and $trace.shown);qr=$trace}
    if (!$copy) { Measure-ClipboardItem $before $facts }
    if ($show) {
        $facts.measured = $facts.measured -and $trace.shown -and $trace.closed
        if ($Name -eq 'qr-timer' -and $trace.closed) {
            # Include polling and scheduling jitter. Switching windows must not reset the timer.
            $facts.badTimeout = ($trace.visibleMs -lt 59000 -or $trace.visibleMs -gt 63000)
        }
    } elseif ($copy -and $answer -eq 0) {
        $after = [Desk015]::GetClipboardSequenceNumber()
        $facts.sequenceChanged = $before -ne $after
        $format = [Desk015]::RegisterClipboardFormat('SplitWay.SharedURI')
        $facts.marker = ($format -and [Desk015]::IsClipboardFormatAvailable($format))
        $facts.measured = $after -and $format -and $facts.sequenceChanged
        if ($facts.measured -and $facts.marker) {
            # Never include clipboard text, even on failure, in records or console output.
            $value = Get-Clipboard -Format Text -Raw -ErrorAction Stop
            $facts.measured = $after -eq [Desk015]::GetClipboardSequenceNumber()
            $facts.matches = Test-DesktopCopy $Name $value $url
            $value = $null
        }
        $facts.invalidCopy = ($after -and !$facts.sequenceChanged) -or ($facts.measured -and (!$facts.marker -or !$facts.matches))
    }
    Add-Observation $Name (Get-ObservationCode $answer $facts) $facts
}

function Confirm-ManualStep([string]$Name,[string]$Prompt) {
    $script:stage = $Name
    $code = Read-Observation $Prompt $null
    Add-Observation $Name $code @{source='tester'}
}

if (!$VM -or !$Interactive -or $LabRoot -notmatch '^\\\\tsclient\\[A-Za-z]\\' -or
    $PSScriptRoot -notin @([IO.Path]::GetFullPath("$LabRoot\run\015-r3"),[IO.Path]::GetFullPath("$LabRoot\run\015-r4"))) {
    throw 'Use -VM -Interactive and the staged UNC path.'
}
$id = [datetime]::UtcNow.ToString('yyyyMMddTHHmmssfffZ') + '-' + [guid]::NewGuid().ToString('N').Substring(0,8)
$out = "$PSScriptRoot\runs\$id"
[void][IO.Directory]::CreateDirectory($out)
$report = [ordered]@{run=$id;mode='VM';suite='015-desktop';revision=4;section=$Section
    scope='Manual observations and Windows desktop measurements on the installed client'
    installRequested=[bool]$FreshInstall;upgradeRequested=([bool]$InstallerPath -and !$FreshInstall)
    importRequested=[bool]$ImportTestSubscription
    excluded=@('Routing and PktMon','Other logs and unobserved values','Oversize QR on installed client')
    checks=@();build=@{};finished=$false;result='incomplete';exitCode=2}
if (!$InstallerPath) { $report.excluded += 'Installation' }
if ($Section -eq 'QR') { $report.excluded += 'Clipboard actions' }
if ($Section -in 'Clipboard','Busy') { $report.excluded += 'QR and phone' }
if ($Section -eq 'Busy') { $report.excluded += 'Other clipboard actions' }
if ($Section -eq 'Review') { $report.excluded += @('Busy clipboard','Self-copy','QR subscription','Phone import') }
if ($Section -eq 'Remaining') { $report.excluded += 'UAC cancellation for copy' }
$stage = 'preflight'
try {
    if ($PSVersionTable.PSVersion.ToString() -notlike '5.1.*' -or ![Environment]::Is64BitProcess -or
        ![Environment]::UserInteractive -or [Console]::IsInputRedirected) { throw 'CONSOLE' }
    $user = [Security.Principal.WindowsPrincipal]::new([Security.Principal.WindowsIdentity]::GetCurrent())
    if (!$user.IsInRole([Security.Principal.WindowsBuiltInRole]::Administrator)) { throw 'ADMIN' }
    $machine = Get-CimInstance Win32_ComputerSystem -OperationTimeoutSec 10
    if ($machine.Model -ne 'Virtual Machine' -or $machine.Manufacturer -ne 'Microsoft Corporation' -or
        $machine.PartOfDomain) { throw 'GUEST' }
    $kit = $PSScriptRoot
    $setupMode = Get-ReviewMode $kit
    $report.setupMode = $setupMode
    if (![IO.File]::Exists("$kit\build.json") -or ($InstallerPath -and ![IO.File]::Exists("$kit\SplitwaySetup.exe"))) {
        throw 'KIT_NOT_READY'
    }
    $meta = [IO.File]::ReadAllText("$kit\build.json") | ConvertFrom-Json
    $kitRevision = if ($kit -like '*\015-r4') { 4 } else { 3 }
    if ($meta.version -ne '1.2.16' -or $meta.revision -ne $kitRevision -or $meta.automatedTests -ne 'pass') { throw 'BUILD' }
    $ui = "$env:ProgramFiles\Splitway\splitway-ui.exe"
    $files = @{uiSha256=$ui;serviceSha256="$env:ProgramFiles\Splitway\splitway-svc.exe"
        coreSha256="$env:ProgramFiles\Splitway\engines\sing-box\splitway-core.exe"}
    $report.build.version = $meta.version
    $report.build.runnerSha256 = (Get-FileHash -LiteralPath $PSCommandPath).Hash
    if (!$report.build.runnerSha256 -or $report.build.runnerSha256 -ne $meta.scripts.'run-015-desktop.ps1') { throw 'BUILD_HASH' }
    $helper = "$kit\checks-015.ps1"
    $hash = (Get-FileHash -LiteralPath $helper).Hash
    if (!$hash -or $hash -ne $meta.scripts.'checks-015.ps1') { throw 'HELPER_HASH' }
    $report.build.helperSha256 = $hash
    . $helper
    $inputFile = [IO.FileInfo]::new("$LabRoot\subscription-url.txt")
    if (!$inputFile.Exists -or $inputFile.Length -gt 1MB) { throw 'SUBSCRIPTION_INPUT' }
    $urls = @([IO.File]::ReadAllLines($inputFile.FullName) | ForEach-Object { $_.Trim() } |
        Where-Object { $_ -and !$_.StartsWith('#') })
    if ($urls.Count -ne 1) { throw 'SUBSCRIPTION_INPUT' }
    $url = $urls[0]
    Assert-LabUrl $url
    Add-Type -TypeDefinition @'
using System;
using System.Runtime.InteropServices;
public static class Desk015 {
    [DllImport("kernel32.dll",SetLastError=true)]
    public static extern bool GetNamedPipeServerProcessId(Microsoft.Win32.SafeHandles.SafePipeHandle pipe,out int pid);
    [DllImport("kernel32.dll",CharSet=CharSet.Unicode)] static extern IntPtr GetModuleHandle(string name);
    [DllImport("user32.dll",CharSet=CharSet.Unicode,SetLastError=true)]
    static extern IntPtr CreateWindowEx(uint ex,string cls,string text,uint style,int x,int y,int w,int h,
        IntPtr parent,IntPtr menu,IntPtr module,IntPtr data);
    [DllImport("user32.dll",SetLastError=true)] static extern bool DestroyWindow(IntPtr window);
    [DllImport("user32.dll",SetLastError=true)] static extern bool OpenClipboard(IntPtr owner);
    [DllImport("user32.dll",SetLastError=true)] static extern bool CloseClipboard();
    [DllImport("user32.dll")] static extern IntPtr GetOpenClipboardWindow();

    [DllImport("user32.dll")] public static extern uint GetClipboardSequenceNumber();
    [DllImport("user32.dll")] public static extern int CountClipboardFormats();
    [DllImport("user32.dll",CharSet=CharSet.Unicode)] public static extern uint RegisterClipboardFormat(string name);
    [DllImport("user32.dll")] public static extern bool IsClipboardFormatAvailable(uint format);
    [DllImport("user32.dll",CharSet=CharSet.Unicode)] public static extern IntPtr FindWindow(string cls,IntPtr title);
    [DllImport("user32.dll")] public static extern bool IsWindowVisible(IntPtr hwnd);
    [DllImport("user32.dll")] public static extern uint GetWindowThreadProcessId(IntPtr hwnd,out uint pid);

    // All native operations run synchronously on the thread that owns the hidden window.
    public static void ObserveBusy(System.Collections.IDictionary result, Func<int> observe) {
        IntPtr z = IntPtr.Zero;
        IntPtr window = CreateWindowEx(0,"STATIC",null,0x80000000,0,0,0,0,z,z,GetModuleHandle(null),z);
        if (window == z) {
            result["windowError"] = Marshal.GetLastWin32Error();
            return;
        }
        try {
            if (!OpenClipboard(window)) {
                result["openError"] = Marshal.GetLastWin32Error();
                return;
            }
            result["opened"] = true;
            try {
                if (GetOpenClipboardWindow() == window) result["manualCode"] = observe();
                else result["ownerLost"] = true;
            } finally {
                if (GetOpenClipboardWindow() != window) {
                    result["ownerLost"] = true;
                } else if (CloseClipboard()) {
                    result["released"] = true;
                } else {
                    result["closeError"] = Marshal.GetLastWin32Error();
                }
            }
        } finally {
            if (!DestroyWindow(window)) result["destroyError"] = Marshal.GetLastWin32Error();
        }
    }
}
'@
    if ($InstallerPath) {
        $stage = $setupMode
        Invoke-ReviewSetup
        $setupEvidence = @{verified=$true;installCode=$report.installCode;stageRemoved=$report.stageRemoved}
        if ($setupMode -eq 'upgrade') { $setupEvidence.sourceVersion = '1.2.15' }
        Add-Observation $stage 0 $setupEvidence
        $stage = 'preflight'
    } else { Assert-ReviewFiles $meta }
    foreach ($k in $files.Keys) { $report.build[$k] = $meta.$k }
    $mark = Get-ServiceLogMark
    Add-Observation $stage 0 @{hashesVerified=$true;logPresent=[bool]$mark}
    if ($ImportTestSubscription) {
        $stage = 'test-subscription'
        Write-Host 'Добавляю тестовую подписку через службу SplitWay. Она останется в этой ВМ.'
        Assert-ReviewService $meta -Provision
        Add-Observation $stage 0 @{profiles=$report.testProfiles;verified=$true}
    } elseif ($FreshInstall) {
        Write-Host 'Перед проверкой добавьте в SplitWay тестовую подписку из subscription-url.txt.'
    }
    Write-Host 'Если точное сравнение с телефоном недоступно, нажмите 0. Не отправляйте ссылки и снимки QR.'
    Write-Host 'Очищать буфер не нужно. Во время шага ничего не копируйте из других приложений. Команды копирования SplitWay заменят текущий элемент.'
    Write-Host 'Используйте только тестовую подписку из subscription-url.txt. Не вставляйте ссылки в консоль.'
    Write-Host 'На шаг даётся 3 минуты, на занятый буфер — 90 секунд. Если не проверили, нажмите 0.'
    Confirm-ManualStep 'ready' 'Откройте SplitWay обычным способом. VPN отключён, тестовая подписка с профилем видна, окно QR закрыто?'
    if ($report.checks[-1].exitCode -ne 0) { throw 'NOT_READY' }
    $stage = 'service'
    Assert-ReviewService $meta
    Add-Observation $stage 0 @{pipeVerified=$true;disconnected=$true;version=$meta.version}
    if ($Section -in 'All','Clipboard','Review') {
        Invoke-DesktopStep 'review-cancel' 'Выберите «Копировать ссылку подписки». В окне SplitWay проверьте название, доступ ко всей подписке, риски и объяснение запроса прав. Нажмите Esc. Окно закрылось без UAC?'
        Invoke-DesktopStep 'uac-cancel' 'Выберите «Копировать ссылку подписки». Нажмите «Скопировать ссылку» в SplitWay, затем «Нет» в UAC. Клиент сообщил об отмене?'
    }
    if ($Section -in 'All','Remaining','Clipboard','Review') {
        Invoke-DesktopStep 'subscription' 'Скопируйте ссылку подписки. Сначала появилось окно SplitWay, затем UAC. После разрешения ссылка скопировалась без второго вопроса?'
        Invoke-DesktopStep 'member' 'Выберите один профиль. Окно указывает именно на него? Подтвердите действие и UAC. Конфигурация скопировалась без второго вопроса?'
        if ($Section -ne 'Review') { Confirm-ManualStep 'self-copy' 'Сверните и снова откройте SplitWay. Предложение импортировать собственную копию отсутствует?' }
    }
    if ($Section -in 'All','Remaining','QR') {
        Invoke-DesktopStep 'qr-cancel' 'Запросите QR подписки. В SplitWay нажмите «Показать QR-код». Отмените UAC. Клиент сообщил об отмене и код не появился?'
        Invoke-DesktopStep 'qr-close' 'Светлая тема. Откройте QR подписки. Если телефон доступен, отсканируйте без сети. Закройте крестиком. Код и предупреждение были видны, окно закрылось?'
        Confirm-ManualStep 'phone-subscription' 'На телефоне без сети ссылка подписки совпала с исходной целиком, включая параметры?'
    }
    if ($Section -in 'All','Remaining','QR','Review') {
        Invoke-DesktopStep 'qr-focus' 'Откройте QR профиля и проверьте предупреждение до UAC. Переключитесь в другое окно через Alt+Tab и вернитесь. Если удобно, отсканируйте код без сети. Код остался открытым, отсчёт продолжился, а Esc закрыл окно?'
        Confirm-ManualStep 'phone-member' 'Ссылка с телефона без сети совпала с конфигурацией выбранного профиля?'
        if ($Section -ne 'Review') { Confirm-ManualStep 'phone-import' 'В тестовом клиенте без подключения импортирован ровно один профиль с ожидаемыми настройками?' }
        Invoke-DesktopStep 'qr-timer' 'Снова откройте QR профиля. Можно переключаться между окнами. Окно QR закрылось само через минуту с момента открытия?'
    }
    if ($Section -in 'All','Busy','Clipboard','Remaining') { Invoke-BusyStep }
    Confirm-ManualStep 'finish' 'Верните исходную тему и выйдите из SplitWay через меню в трее. Если импортировали профиль на телефон, удалите тестовый профиль. Готово?'
    $stage = 'service-log'
    Start-Sleep -Seconds 2
    $log = Read-LogEvidence $mark $url
    Add-Observation $stage $log.code $log
    $report.finished = $true
} catch {
    $why = [string]$_.Exception.Message
    if ($why -notin 'CHECK_FAILED','NOT_READY') {
        if ($why -cnotin 'KIT_NOT_READY','SECRET_IN_OUTPUT','BUILD_HASH','BUILD','HELPER_HASH','GUEST','ADMIN','CONSOLE',
            'CLEAN_GUEST_REQUIRED','CLIENT_MISSING','IMPORT_MODE','STAGE_CLEANUP',
            'SUBSCRIPTION_EXISTS','SUBSCRIPTION_EMPTY','SUBSCRIPTION_FETCH','SUBSCRIPTION_VERIFY',
            'INSTALLER_VERSION','INSTALLER_HASH','INSTALLER_PATH','UPGRADE_SOURCE','CLOSE_CLIENT','LOCAL_STAGE',
            'SERVICE_VERSION','SERVICE_TIMEOUT','SERVICE_PATH','PIPE_OWNER','VPN_BUSY','SERVICE_REPLY','OPEN_CLIENT',
            'SETUP_TIMEOUT_RESET_GUEST','SETUP_RESTART_REQUIRED','SETUP_FAILED','DESKTOP_NOT_READY','UNKNOWN_WINDOW','UNLOCK_FAILED','ALREADY_BUSY','SUBSCRIPTION_INPUT') { $why='CHECK_ERROR' }
        # Never log exception text or command lines. Both may include the input URL.
        $evidence = @{reason=$why;line=$_.InvocationInfo.ScriptLineNumber}
        if ($why -eq 'SUBSCRIPTION_FETCH') { $evidence.serviceCode = $report.subscriptionCode }
        if ($why -eq 'CHECK_ERROR') { $evidence.hresult = $_.Exception.GetBaseException().HResult }
        if ($stage -in 'install','upgrade') {
            $evidence.step = $report.setupStep
            $evidence.stageRemoved = $report.stageRemoved
        }
        $report.checks += [ordered]@{name=$stage;exitCode=1;evidence=$evidence}
        [IO.File]::WriteAllText("$out\$stage.log",($report.checks[-1] | ConvertTo-Json -Compress))
        Write-Host "$stage FAIL $why (строка $($evidence.line))"
        if ($why -eq 'KIT_NOT_READY') {
            Write-Host 'На хосте запустите tests\lab\prepare-015.ps1 из корня проекта и дождитесь сообщения Ready 1.2.16.'
        } elseif ($why -in 'CLIENT_MISSING','UPGRADE_SOURCE') {
            Write-Host 'На чистой ВМ используйте -FreshInstall вместе с -InstallerPath. Обновление требует установленную версию 1.2.15.'
        } elseif ($why -eq 'CLEAN_GUEST_REQUIRED') {
            Write-Host 'Найдены файлы или служба предыдущей установки. Для повтора на 1.2.16 уберите -FreshInstall, -ImportTestSubscription и -InstallerPath с путём.'
        } elseif ($stage -eq 'test-subscription') {
            if ($evidence.serviceCode) { Write-Host "Код службы $($evidence.serviceCode)" }
            Write-Host 'Проверьте тестовую подписку в установленном клиенте. Для повтора уберите -FreshInstall, -ImportTestSubscription и -InstallerPath с путём.'
        }
        if ($report.stageRemoved -eq $false) { Write-Host 'Временная папка установки не удалена. Восстановите снимок ВМ.' }
    }
} finally {
    $code = Get-DesktopVerdict $report.checks
    if ($report.checks | Where-Object { $_.name -in 'subscription','member' -and $_.evidence.marker }) {
        Write-Host 'Если в буфере осталась тестовая ссылка, удалите только её. Остальные записи трогать не нужно.'
    }
    if (!$report.finished) {
        if (!$code) { $code=2 }
        if ($stage -notin 'preflight','upgrade','install','test-subscription') {
            Write-Host 'Проверка прервалась. Восстановите тему и удалите тестовый импорт с телефона, если делали его.'
        }
    }
    $report.exitCode = $code
    $report.result = ('pass','fail','incomplete')[$code]
    [IO.File]::WriteAllText("$out\report.json",($report | ConvertTo-Json -Depth 7))
    Write-Host "015-desktop $Section $id $($report.result)"
}
exit $code
