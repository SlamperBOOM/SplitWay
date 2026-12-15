# Windows PowerShell 5.1. Use a disposable ready Hyper-V snapshot, signed-in desktop, GUI at normal user privileges.
# The installed service owns the VPN. The pinned 012 lab GUI records its own Windows submissions.
# -Interactive is the only mode that asks for window/tray actions and visible banner observations.
[CmdletBinding(DefaultParameterSetName='Guest')]
param(
    [Parameter(ParameterSetName='Guest')][switch]$VM,
    [Parameter(ParameterSetName='Guest')][string]$LabRoot,
    [Parameter(ParameterSetName='Guest')][string]$ExpectedVersion,
    [Parameter(ParameterSetName='Guest')][ValidateSet('All','Russian','English','Restart','Mute','Blocked','Auto')][string]$Suite='All',
    [Parameter(ParameterSetName='Guest')][switch]$Interactive,
    [Parameter(ParameterSetName='Guest',DontShow=$true)][ValidatePattern('^\d{8}T\d{9}Z-[a-f0-9]{8}$')][string]$DesktopRun,
    [Parameter(ParameterSetName='Host')][switch]$Development,
    [string]$ResultsDirectory
)
$ErrorActionPreference = 'Stop'
if (!$ResultsDirectory) { $ResultsDirectory = [IO.Path]::Combine($PSScriptRoot,'runs') }
$id = [datetime]::UtcNow.ToString('yyyyMMddTHHmmssfffZ')+'-'+[guid]::NewGuid().ToString('N').Substring(0,8)
$ResultsDirectory=[IO.Path]::GetFullPath($ResultsDirectory)
$delegated=$false
function Get-DesktopRoute([int]$SessionId,[bool]$HasExplorer,[bool]$Elevated,[bool]$Relayed) {
    if ($SessionId -le 0) { throw 'DESKTOP_SESSION_REQUIRED' }
    if (!$HasExplorer) { throw 'EXPLORER_NOT_RUNNING' }
    if (!$Elevated) { return 'Direct' }
    if ($Relayed) { throw 'DESKTOP_STILL_ELEVATED' }
    return 'Explorer'
}

function Get-RunHint([string]$Category) {
    switch ($Category) {
        'USE_STAGED_VM_UNC_PATH' { 'Подключите диск D хоста в расширенном сеансе Hyper-V и запустите команду из README в ВМ.' }
        'DESKTOP_SESSION_REQUIRED' { 'Войдите в Windows в ВМ и запустите команду на рабочем столе этого пользователя.' }
        'EXPLORER_NOT_RUNNING' { 'Откройте Проводник в том же сеансе ВМ и повторите команду.' }
        'DESKTOP_STILL_ELEVATED' { 'Проводник тоже запустил PowerShell с повышенными правами. Войдите в ВМ под обычным пользователем с тестовым профилем.' }
        'DESKTOP_LAUNCH_FAILED' { 'Не удалось запустить сценарий через Проводник. Откройте обычный Windows PowerShell в ВМ и повторите команду.' }
        'DESKTOP_START_TIMEOUT' { 'За 30 секунд Проводник не запустил сценарий. Войдите под тем же пользователем, который подготовил профиль, и повторите команду в обычном PowerShell с доступом к диску D хоста.' }
        'DESKTOP_REPORT_ACCESS' { 'Обычный пользователь ВМ не может записать отчёт. Проверьте права на каталог runs на перенаправленном диске.' }
        'CLOSE_UI_BEFORE_RUN' { 'Отключите VPN и закройте SplitWay через «Выход» в трее. Служба должна продолжить работу.' }
        'SERVICE_NOT_INSTALLED' { 'Используйте снимок ВМ с установленным SplitWay.' }
        'SERVICE_NOT_RUNNING' { 'Запустите службу splitway-svc в ВМ при отключённом автоподключении. Дождитесь запуска и отключите VPN.' }
        'OPEN_INSTALLED_UI_ONCE_BEFORE_SNAPSHOT' { 'Один раз откройте установленный SplitWay под текущим пользователем ВМ и выйдите через трей.' }
        'ONE_DEDICATED_AWG_PROFILE_REQUIRED' { 'Используйте снимок с одним тестовым профилем AmneziaWG без резервного профиля.' }
        'USE_TEST_PROFILE_ONCE_BEFORE_SNAPSHOT' { 'В установленном SplitWay подключите и отключите тестовый профиль один раз, затем выйдите через трей.' }
        'DISCONNECT_BEFORE_RUN' { 'Сначала отключите VPN в ВМ.' }
        'ENABLE_NOTIFICATIONS_BEFORE_SNAPSHOT' { 'Разрешите уведомления в Windows и отдельно для SplitWay.' }
        'PIPE_CONNECT_TIMEOUT' { 'Служба не ответила вовремя. Проверьте состояние splitway-svc в ВМ.' }
    }
}

function Get-DesktopArguments([string]$Entry,[string]$Root,[string]$Results,[string]$Run,[string]$Selection,[string]$Version,[bool]$Manual) {
    foreach ($value in $Entry,$Root,$Results,$Run,$Selection,$Version) {
        if ($value -match '["%\x00-\x1f]') { throw 'INVALID_DESKTOP_ARGUMENT' }
    }
    if ($Version -and $Version -notmatch '^[a-zA-Z0-9._+][a-zA-Z0-9._+-]{0,59}$') { throw 'INVALID_DESKTOP_ARGUMENT' }
    $line='-NoProfile'
    if (!$Manual) { $line+=' -NonInteractive' }
    $line+=' -ExecutionPolicy Bypass -File "{0}" -DesktopRun {3} -Suite {4} -VM -LabRoot "{1}" -ResultsDirectory "{2}"' -f $Entry,$Root.TrimEnd('\'),$Results.TrimEnd('\'),$Run,$Selection
    if ($Version) { $line+=' -ExpectedVersion '+$Version }
    if ($Manual) { $line+=' -Interactive' }
    return $line
}

# One local request per account and session. A late or repeated shortcut cannot take over a run.
function Get-DesktopTicket([string]$Run) {
    $sid=[Diagnostics.Process]::GetCurrentProcess().SessionId
    $base=[Environment]::GetFolderPath('LocalApplicationData')
    if (!$base -or $base.StartsWith('\\')) { throw 'LOCAL_TEMP_REQUIRED' }
    return [IO.Path]::Combine($base,"Splitway012-$sid-$Run")
}

function Receive-DesktopRun([string]$Ticket,[string]$ReportPath) {
    if (![IO.File]::Exists("$Ticket.request") -or [IO.File]::GetLastWriteTimeUtc("$Ticket.request") -lt [datetime]::UtcNow.AddSeconds(-30)) {
        throw 'INVALID_DESKTOP_REQUEST'
    }
    try {
        # The regular account must have write access before taking ownership of this run.
        $stream=[IO.File]::Open($ReportPath,'Open','Write','Read')
        $stream.Dispose()
    } catch {
        [IO.File]::Move("$Ticket.request","$Ticket.denied")
        throw 'DESKTOP_REPORT_ACCESS'
    }
    [IO.File]::Move("$Ticket.request","$Ticket.started")
}

function Start-DesktopRun {
    $ticket=Get-DesktopTicket $id
    $arguments=Get-DesktopArguments $PSCommandPath $LabRoot $ResultsDirectory $id $Suite $ExpectedVersion $Interactive
    Write-Host 'PowerShell запущен с повышенными правами. Передаю проверку Проводнику в этом сеансе ВМ.'
    try {
        try {
            $shell=New-Object -ComObject WScript.Shell
            $link=$shell.CreateShortcut("$ticket.lnk")
            $link.TargetPath="$env:SystemRoot\System32\WindowsPowerShell\v1.0\powershell.exe"
            $link.WorkingDirectory=$env:SystemRoot
            $link.Arguments=$arguments
            $link.Save()
            if ($shell.CreateShortcut("$ticket.lnk").Arguments -cne $arguments) { throw 'DESKTOP_LAUNCH_FAILED' }
            [IO.File]::WriteAllText("$ticket.request",$id)
            $null=[Diagnostics.Process]::Start("$env:SystemRoot\explorer.exe",('"{0}.lnk"' -f $ticket))
        } catch { throw 'DESKTOP_LAUNCH_FAILED' }
        $clock=[Diagnostics.Stopwatch]::StartNew()
        while ([IO.File]::Exists("$ticket.request") -and $clock.Elapsed.TotalSeconds -lt 30) {
            Start-Sleep -Milliseconds 250
        }
    } finally {
        # Either we revoke the request, or the desktop has already claimed it by rename.
        [IO.File]::Delete("$ticket.request")
        $script:delegated=[IO.File]::Exists("$ticket.started") -or [IO.File]::Exists("$ticket.done")
        [IO.File]::Delete("$ticket.lnk")
        if ([IO.File]::Exists("$ticket.denied")) {
            [IO.File]::Delete("$ticket.denied")
            throw 'DESKTOP_REPORT_ACCESS'
        }
    }
    if (!$script:delegated) { throw 'DESKTOP_START_TIMEOUT' }
}

function Get-DesktopCode($Result,$Requested) {
    if (!$Result.finishedUtc -or $Result.feature -cne '012' -or $Result.run -cne $Requested.run -or
        $Result.mode -cne $Requested.mode -or $Result.suite -cne $Requested.suite -or !$Result.desktop.relayed -or
        ($Result.exitCode -isnot [int] -and $Result.exitCode -isnot [long]) -or $Result.exitCode -notin 0,1,2 -or
        $Result.result -cne @('pass','fail','incomplete')[$Result.exitCode]) { throw 'INVALID_DESKTOP_REPORT' }
    $rc=$Result.exitCode
    if (!$Result.checks) { return (Merge-Code $rc 2) }
    foreach ($row in $Result.checks) {
        if (($row.exitCode -isnot [int] -and $row.exitCode -isnot [long]) -or $row.exitCode -notin 0,1,2) { throw 'INVALID_DESKTOP_REPORT' }
        $rc=Merge-Code $rc $row.exitCode
    }
    return $rc
}

function Wait-DesktopRun {
    $ticket=Get-DesktopTicket $id
    $clock=[Diagnostics.Stopwatch]::StartNew()
    try {
        # Wait locally. Reading the redirected report while the child writes can lock it.
        while (![IO.File]::Exists("$ticket.done")) {
            if ($clock.Elapsed.TotalMinutes -ge 20) { throw 'DESKTOP_RESULT_TIMEOUT' }
            Start-Sleep -Milliseconds 500
        }
        try { $child=[IO.File]::ReadAllText($file) | ConvertFrom-Json } catch { throw 'INVALID_DESKTOP_REPORT' }
        $rc=Get-DesktopCode $child $report
        if ($rc -and $child.stoppedAt) {
            $problem=$child.checks | Where-Object { $_.exitCode -ne 0 } | Select-Object -First 1
            $category=[string]$problem.data.category
            if ($category -cmatch '^[A-Z][A-Z_0-9]{2,64}$') { Write-Host $category (Get-RunHint $category) }
        }
        return $rc
    } finally {
        [IO.File]::Delete("$ticket.started")
        [IO.File]::Delete("$ticket.done")
    }
}

if ($DesktopRun) { $id=$DesktopRun }
$out = [IO.Path]::Combine($ResultsDirectory,$id)
$file = [IO.Path]::Combine($out,'report.json')
if ($DesktopRun) {
    if (!$VM) { throw 'INVALID_DESKTOP_REQUEST' }
    $ticket=Get-DesktopTicket $id
    Receive-DesktopRun $ticket $file
} else { [void][IO.Directory]::CreateDirectory($out) }
$report = [ordered]@{
    feature='012'; run=$id; startedUtc=[datetime]::UtcNow.ToString('o')
    mode=$(if ($Development) {'Development'} elseif ($Interactive) {'VM-Interactive'} else {'VM'})
    suite=$(if ($Development) {'T011'} elseif ($Interactive) {'WindowAndTray'} else {$Suite})
    scope='Connection notifications. No network protection or dual-stack certification.'
    desktop=@{relayed=[bool]$DesktopRun}; build=@{}; result='incomplete'; exitCode=2; checks=@(); skipped=@(); manual=@(); cleanup=@()
}
$stage='preflight'
$code=0
$observations=0
$gui=$null
$original=$null
$owned=$false
$dirty=$false
$restarting=$false
$local=$null
$regSaved=@()
$opt='Software\Microsoft\Windows\CurrentVersion\Notifications\Settings\Splitway'
$fields=@('language','muteNotifications','connectOnStart','keepRunning','updateCheck','presetUpdates')

function Save-Report {
    [IO.File]::WriteAllText($file, ($report | ConvertTo-Json -Depth 10))
}
function Merge-Code([int]$A,[int]$B) {
    if ($A -notin 0,2 -or $B -notin 0,2) { return 1 }
    if ($A -eq 2 -or $B -eq 2) { return 2 }
    return 0
}
function Record([string]$Name,[int]$ExitCode,$Data=@{}) {
    if ($Data.category) {
        $hint=Get-RunHint $Data.category
        if ($hint) { $Data.hint=$hint; Write-Host $hint }
    }
    $script:code = Merge-Code $script:code $ExitCode
    $row = [ordered]@{
        utc=[datetime]::UtcNow.ToString('o');stage=$stage;name=$Name;exitCode=$ExitCode
        result=@('pass','fail','incomplete')[$ExitCode];data=$Data
    }
    $report.checks += $row
    if ($stage -eq 'cleanup') { $report.cleanup += $Name }
    [IO.File]::AppendAllText("$out\$stage.log",($row | ConvertTo-Json -Depth 6 -Compress)+[Environment]::NewLine)
    Write-Host "$stage $Name $($row.result) $($Data.category) $($Data.error) $($Data.reason)"
    Save-Report
}
function Safe-Error($Failure) {
    $msg=$Failure.Exception.Message
    if ($msg -cmatch '^[A-Z][A-Z_0-9]{2,64}$') { return $msg }
    return ('EXECUTION_LINE_'+$Failure.InvocationInfo.ScriptLineNumber)
}
function Sha([string]$Path) {
    $hash=[Security.Cryptography.SHA256]::Create()
    $stream=[IO.File]::OpenRead($Path)
    try { [BitConverter]::ToString($hash.ComputeHash($stream)).Replace('-','') }
    finally { $hash.Dispose(); $stream.Dispose() }
}

# The probe records a snapshot only after the notification decision has returned.
# A missing snapshot or missing confirmation is not proof of silence.
function Measure-Notice([string[]]$Rows,[string]$State,[string]$Lang,[string]$Rule) {
    $snap=@($Rows -cmatch '^(BASE|SNAP) ')
    $calls=@($Rows -cmatch '^CALL ')
    $ok=@($Rows -cmatch '^OK ')
    $blocks=@($Rows -cmatch '^BLOCKED ')
    $label=$State.ToLowerInvariant()+' '+$Lang
    $result=[ordered]@{state=$State;language=$Lang;rule=$Rule;calls=$calls.Count;accepted=$ok.Count;blocked=$blocks.Count;snapshots=$snap.Count;exitCode=0;reason='OK'}
    $mute=if ($Rule -in 'Mute','MutedBaseline') {'true'} else {'false'}
    $isBase=$Rule -in 'Baseline','MutedBaseline','Restart','Auto'
    $base=@($snap -cmatch '^BASE ')
    $early=$Rule -eq 'Auto' -and $base[0] -cmatch '^BASE Connected '
    $views=@($Rows -cmatch '^VIEW ')
    $visual=$Rule -in 'Window','Tray'
    $focused=$views.Count -eq 1 -and $views[0] -ceq "VIEW $State true"
    $expected=if ($Rule -eq 'Send' -or ($visual -and !$focused) -or ($Rule -eq 'Auto' -and !$early)) {1} else {0}
    $denied=if ($Rule -eq 'Blocked') {1} else {0}
    $wrong=@($Rows | Where-Object { $_ -cmatch '^(CALL|OK|BLOCKED|ERROR) ' -and $_ -cnotin @("CALL $label","OK $label","BLOCKED $label") })
    if ($wrong.Count -or $calls.Count -gt $expected -or $ok.Count -gt $expected -or $blocks.Count -gt $denied) {
        $result.exitCode=1; $result.reason='UNEXPECTED_DELIVERY'
    } elseif ($visual -and ($views.Count -ne 1 -or $views[0] -cnotmatch "^VIEW $State (true|false)$")) {
        $result.exitCode=2; $result.reason='MISSING_WINDOW_STATE'
    } elseif (!$snap.Count -or ($isBase -and !$base.Count)) {
        $result.exitCode=2; $result.reason='NO_SNAPSHOT'
    } elseif ($base.Count -gt [int]$isBase -or $snap[-1] -cnotmatch "^(BASE|SNAP) $State $Lang $mute$") {
        $result.exitCode=1; $result.reason='WRONG_SNAPSHOT'
    } elseif ($visual -and [array]::IndexOf($Rows,$views[0]) -ge [array]::LastIndexOf($Rows,"SNAP $State $Lang $mute")) {
        $result.exitCode=1; $result.reason='INVALID_WINDOW_SEQUENCE'
    } elseif ($visual -and $focused -ne ($Rule -eq 'Window')) {
        $result.exitCode=2; $result.reason='WINDOW_FOCUS_CHANGED'
    } elseif ($Rule -in 'Baseline','MutedBaseline','Restart' -and $base[0] -cne "BASE $State $Lang $mute") {
        $result.exitCode=1; $result.reason='WRONG_BASELINE'
    } elseif ($early) {
        $result.exitCode=2; $result.reason='CONNECTED_BEFORE_BASELINE'
    } elseif ($Rule -eq 'Auto' -and $base[0] -cnotmatch '^BASE (Disconnected|Connecting) ') {
        $result.exitCode=2; $result.reason='NO_AUTO_BASELINE'
    } elseif ($calls.Count -ne $expected -or $blocks.Count -ne $denied) {
        $result.exitCode=1; $result.reason='MISSING_NOTIFICATION'
    } elseif ($ok.Count -ne $calls.Count) {
        $result.exitCode=2; $result.reason='NO_SUBMISSION_RESULT'
    } elseif ($expected -or $denied) {
        $start=[array]::IndexOf($Rows,$(if ($denied) {"BLOCKED $label"} else {"CALL $label"}))
        $finish=if ($denied) {$start} else {[array]::IndexOf($Rows,"OK $label")}
        $last=[array]::LastIndexOf($Rows,"SNAP $State $Lang $mute")
        if (($expected -and $finish -le $start) -or $last -le $finish -or
            ($visual -and [array]::IndexOf($Rows,$views[0]) -ge $start) -or
            ($Rule -eq 'Auto' -and [array]::IndexOf($Rows,$base[0]) -ge $start)) {
            $result.exitCode=1; $result.reason='INVALID_EVENT_SEQUENCE'
        }
    }
    return $result
}

function Get-BannerCode([string]$Rule,[string]$Banner) {
    if ($Banner -eq 'unknown') { return 2 }
    if ($Banner -eq 'incorrect' -or ($Rule -eq 'Window' -and $Banner -eq 'one')) { return 1 }
    return 0
}

function Invoke-HostChecks {
    $script:stage='development'
    $helper=[IO.Path]::Combine($PSScriptRoot,'dev-012.ps1')
    if (![IO.File]::Exists($helper)) { throw 'DEVELOPMENT_REQUIRES_CHECKOUT' }
    $psi=New-Object Diagnostics.ProcessStartInfo
    $psi.FileName="$env:SystemRoot\System32\WindowsPowerShell\v1.0\powershell.exe"
    $psi.Arguments='-NoProfile -NonInteractive -ExecutionPolicy Bypass -File "{0}" -ResultsDirectory "{1}"' -f $helper,$out
    $psi.WorkingDirectory=[IO.Path]::GetFullPath([IO.Path]::Combine($PSScriptRoot,'..','..'))
    $psi.UseShellExecute=$false
    $p=[Diagnostics.Process]::Start($psi)
    try {
        if (!$p.WaitForExit(1860000)) { $p.Kill(); throw 'HOST_TIMEOUT' }
        $rc=$p.ExitCode
    } finally { $p.Dispose() }
    if ($rc -notin 0,1,2 -or ![IO.File]::Exists("$out\dev.json")) { throw 'HOST_REPORT_MISSING' }
    $dev=[IO.File]::ReadAllText("$out\dev.json") | ConvertFrom-Json
    if ($dev.exitCode -ne $rc -or !$dev.checks.Count) { throw 'HOST_REPORT_INVALID' }
    $report.build=$dev.build
    $report.skipped+= 'VM checks require a separate guest run.'
    $script:observations=$dev.checks.Count
    Record 'T011' $rc @{checks=$dev.checks}
}

# Only the verified local service receives requests. Events never reset the RPC deadline.
function Invoke-Rpc([string]$Method,$Params=@{},[int]$ConnectMs=5000) {
    $clock=[Diagnostics.Stopwatch]::StartNew()
    $pipe=[IO.Pipes.NamedPipeClientStream]::new('.', 'Splitway', [IO.Pipes.PipeDirection]::InOut,
        [IO.Pipes.PipeOptions]::Asynchronous,[Security.Principal.TokenImpersonationLevel]::Identification)
    try {
        try { $pipe.Connect($ConnectMs) } catch [TimeoutException] { throw 'PIPE_CONNECT_TIMEOUT' }
        $server=0
        if (![Splitway012Pipe]::GetNamedPipeServerProcessId($pipe.SafePipeHandle,[ref]$server) -or $server -ne $script:servicePid) {
            throw 'WRONG_PIPE_OWNER'
        }
        $enc=[Text.UTF8Encoding]::new($false)
        $writer=[IO.StreamWriter]::new($pipe,$enc,1024,$true)
        $writer.AutoFlush=$true
        $reader=[IO.StreamReader]::new($pipe,$enc,$false,1024,$true)
        $requests=@(@{v=1; id='hello'; method='hello'; params=@{clientVersion='1.0.0-lab.012-focus'}})
        if ($Method -ne 'hello') { $requests+=@{v=1;id='check';method=$Method;params=$Params} }
        foreach ($req in $requests) {
            $write=$writer.WriteLineAsync(($req | ConvertTo-Json -Depth 4 -Compress))
            if (!$write.Wait(5000)) { throw 'PIPE_WRITE_TIMEOUT' }
            do {
                $ms=15000+$ConnectMs-$clock.ElapsedMilliseconds
                if ($ms -le 0) { throw 'PIPE_TIMEOUT' }
                $line=$reader.ReadLineAsync()
                if (!$line.Wait([int]$ms) -or !$line.Result) { throw 'PIPE_READ_TIMEOUT' }
                $reply=$line.Result | ConvertFrom-Json
            } until ($reply.id -eq $req.id)
            if ($reply.error -or $reply.v -ne 1) { throw 'SERVICE_REJECTED_RPC' }
            if ($req.id -eq 'hello' -and ($reply.result.protocol -ne 1 -or $reply.result.serviceVersion -notmatch '^[a-zA-Z0-9._+-]{1,60}$' -or
                ($script:version -and $reply.result.serviceVersion -ne $script:version))) { throw 'SERVICE_VERSION_MISMATCH' }
        }
        return $reply.result
    } finally { $pipe.Dispose() }
}

function Find-Service {
    $svc=Get-CimInstance Win32_Service -Filter "Name='splitway-svc'" -OperationTimeoutSec 10
    if (!$svc) { throw 'SERVICE_NOT_INSTALLED' }
    if ($svc.State -ne 'Running' -or !$svc.ProcessId) { throw 'SERVICE_NOT_RUNNING' }
    $script:servicePid=[int]$svc.ProcessId
    $path=($svc.PathName -replace '^"([^"]+\.exe)".*$','$1' -replace '^([^"]+\.exe)\s+.*$','$1')
    if (![IO.File]::Exists($path) -or [IO.Path]::GetFileName($path) -ne 'splitway-svc.exe') { throw 'SERVICE_BINARY_NOT_FOUND' }
    $hash=Sha $path
    if ($report.build.serviceSha256 -and $hash -ne $report.build.serviceSha256) { throw 'SERVICE_BINARY_CHANGED' }
    $report.build.serviceSha256=$hash
}

function Status {
    $s=Invoke-Rpc 'session.status'
    if ($s.state -cnotin 'Connected','Connecting','Disconnected','Reconnecting','Failed') { throw 'INVALID_SERVICE_STATE' }
    $script:lastState=$s.state
    if ($s.state -ne 'Disconnected' -and $s.profileId -ne $script:testId) { throw 'UNRELATED_SESSION' }
    return $s
}
function Wait-State([string]$Target,[int]$Seconds=55) {
    $until=[datetime]::UtcNow.AddSeconds($Seconds)
    do {
        $s=Status
        if ($s.state -eq $Target) { return $s }
        if ($s.state -eq 'Failed' -and $Target -eq 'Connected') { throw 'CONNECT_FAILED' }
        Start-Sleep -Milliseconds 300
    } while ([datetime]::UtcNow -lt $until)
    throw 'STATE_TIMEOUT'
}
function Set-Options([hashtable]$Changes) {
    $null=Invoke-Rpc 'settings.set' $Changes
    $actual=Invoke-Rpc 'settings.get'
    foreach ($key in $Changes.Keys) {
        if ($null -eq $actual.$key -or $actual.$key -cne $Changes[$key]) { throw 'SETTINGS_READBACK' }
    }
    if ($actual.lastProfileId -ne $script:testId) { throw 'LAST_PROFILE_CHANGED' }
}

function Save-Value([string]$Key,[string]$Name) {
    $k=[Microsoft.Win32.Registry]::CurrentUser.OpenSubKey($Key)
    $v=@{key=$Key;name=$Name;existed=[bool]$k;present=$false}
    if ($k) {
        try {
            if ($k.GetValueNames() -contains $Name) {
                $v.present=$true; $v.value=$k.GetValue($Name,$null,'DoNotExpandEnvironmentNames')
                $v.kind=$k.GetValueKind($Name)
            }
        } finally { $k.Dispose() }
    }
    $script:regSaved+=$v
}
function Restore-Value($v) {
    $hk=[Microsoft.Win32.Registry]::CurrentUser
    $k=$hk.OpenSubKey($v.key,$true)
    if (!$k) {
        if ($v.present) { throw 'REGISTRY_KEY_MISSING' }
        return
    }
    try {
        if ($v.present) {
            $k.SetValue($v.name,$v.value,$v.kind)
            if ($k.GetValue($v.name,$null,'DoNotExpandEnvironmentNames') -cne $v.value -or $k.GetValueKind($v.name) -ne $v.kind) {
                throw 'REGISTRY_READBACK'
            }
        } else {
            $k.DeleteValue($v.name,$false)
            if ($k.GetValueNames() -contains $v.name) { throw 'REGISTRY_DELETE' }
        }
        $remove=(!$v.existed -and !$k.ValueCount -and !$k.SubKeyCount)
    } finally { $k.Dispose() }
    if ($remove) { $hk.DeleteSubKey($v.key,$false) }
}

function Assert-Guest {
    if (!$VM -or !$LabRoot -or $LabRoot -notmatch '^\\\\tsclient\\[A-Za-z]\\' -or
        [IO.Path]::GetFullPath("$LabRoot\run\012") -ne $PSScriptRoot -or ![IO.Directory]::Exists($LabRoot)) { throw 'USE_STAGED_VM_UNC_PATH' }
    if ($PSVersionTable.PSVersion.Major -ne 5 -or $PSVersionTable.PSVersion.Minor -ne 1) { throw 'WINDOWS_POWERSHELL_51_REQUIRED' }
    $machine=Get-CimInstance Win32_ComputerSystem -OperationTimeoutSec 10
    $os=Get-CimInstance Win32_OperatingSystem -OperationTimeoutSec 10
    if ($machine.Manufacturer -ne 'Microsoft Corporation' -or $machine.Model -ne 'Virtual Machine' -or $machine.PartOfDomain -or
        ![Environment]::Is64BitProcess -or $env:PROCESSOR_ARCHITECTURE -ne 'AMD64' -or [int]$os.BuildNumber -lt 22000 -or $os.ProductType -ne 1) { throw 'STANDALONE_HYPERV_WINDOWS_11_REQUIRED' }
    $user=[Security.Principal.WindowsPrincipal]::new([Security.Principal.WindowsIdentity]::GetCurrent())
    $session=[Diagnostics.Process]::GetCurrentProcess().SessionId
    $admin=$user.IsInRole([Security.Principal.WindowsBuiltInRole]::Administrator)
    $hasExplorer=[bool](Get-Process explorer -ErrorAction SilentlyContinue | Where-Object { $_.SessionId -eq $session })
    $report.desktop=@{session=$session; explorer=$hasExplorer; elevated=$admin; relayed=[bool]$DesktopRun}
    if ($Interactive -and $Suite -ne 'All') { throw 'INTERACTIVE_IS_A_SEPARATE_SUITE' }
    if ((Get-DesktopRoute $session $hasExplorer $admin ([bool]$DesktopRun)) -eq 'Explorer') {
        Save-Report
        Start-DesktopRun
        return
    }
    if (Get-Process splitway-ui -ErrorAction SilentlyContinue) { throw 'CLOSE_UI_BEFORE_RUN' }
    $routes=@(Get-NetRoute -ErrorAction Stop | Where-Object { $_.InterfaceAlias -notlike 'Splitway*' })
    if ($routes.DestinationPrefix -notcontains '0.0.0.0/0') { throw 'NO_DEFAULT_IPV4_ROUTE' }
    $report.networkScope='IPv4 default route available. No packet tests.'
    if ($routes.DestinationPrefix -notcontains '::/0') { $report.skipped+='IPv6: no physical default route. IPv4 only.' }
    $meta=[IO.File]::ReadAllText("$PSScriptRoot\build.json") | ConvertFrom-Json
    if ($meta.feature -ne '012' -or $meta.version -ne '1.0.0-lab.012-focus' -or $meta.uiSha256 -notmatch '^[A-F0-9]{64}$' -or
        (Sha "$PSScriptRoot\splitway-ui.exe") -ne $meta.uiSha256) { throw 'WRONG_GUI_BUILD' }
    $report.build=@{uiVersion=$meta.version; uiSha256=$meta.uiSha256; windowsBuild=$os.BuildNumber}
    $report.skipped+='Installer, settings hint, and unrelated notifications are outside this run.'
    if (!$Interactive) { $report.skipped+='Visual banner check and window/tray clicks require -Interactive.' }
    $hk=[Microsoft.Win32.Registry]::CurrentUser
    $aumid='Software\Classes\AppUserModelId\Splitway'
    $guid=[Microsoft.Win32.Registry]::GetValue("HKEY_CURRENT_USER\$aumid",'CustomActivator',$null)
    if ($guid -notmatch '^\{[a-fA-F0-9-]{36}\}$') { throw 'OPEN_INSTALLED_UI_ONCE_BEFORE_SNAPSHOT' }
    Save-Value "Software\Classes\CLSID\$guid\LocalServer32" ''
    Save-Value $opt 'Enabled'
    $globalToast=[Microsoft.Win32.Registry]::GetValue('HKEY_CURRENT_USER\Software\Microsoft\Windows\CurrentVersion\PushNotifications','ToastEnabled',1)
    if ($globalToast -eq 0 -or ($regSaved[-1].present -and $regSaved[-1].value -eq 0)) { throw 'ENABLE_NOTIFICATIONS_BEFORE_SNAPSHOT' }

    if (!('Splitway012Pipe' -as [type])) {
        Add-Type -TypeDefinition @'
using System.Runtime.InteropServices;
using Microsoft.Win32.SafeHandles;
public static class Splitway012Pipe {
    [DllImport("kernel32.dll", SetLastError=true)]
    public static extern bool GetNamedPipeServerProcessId(SafePipeHandle pipe, out int pid);
}
'@
    }
    Find-Service
    $script:version=(Invoke-Rpc 'hello' @{} 30000).serviceVersion
    $report.build.serviceVersion=$script:version
    if ($ExpectedVersion -and $ExpectedVersion -ne $script:version) { throw 'UNEXPECTED_SERVICE_VERSION' }
    $pset=@(Invoke-Rpc 'profile.list')
    if ($pset.Count -ne 1 -or $pset[0].protocol -ne 'amneziawg' -or !$pset[0].id -or $pset[0].failoverProfileId) { throw 'ONE_DEDICATED_AWG_PROFILE_REQUIRED' }
    $script:testId=$pset[0].id
    if ((Status).state -ne 'Disconnected') { throw 'DISCONNECT_BEFORE_RUN' }
    $script:original=Invoke-Rpc 'settings.get'
    if ($original.lastProfileId -ne $script:testId) { throw 'USE_TEST_PROFILE_ONCE_BEFORE_SNAPSHOT' }
    foreach ($key in $fields) { if ($null -eq $original.$key) { throw 'INCOMPATIBLE_SERVICE_SETTINGS' } }
    $script:local=[IO.Path]::Combine([IO.Path]::GetTempPath(),"Splitway012-$id")
    if ($local.StartsWith('\\') -or [IO.Directory]::Exists($local)) { throw 'LOCAL_TEMP_REQUIRED' }
    [void][IO.Directory]::CreateDirectory($local)
    $script:tempCreated=$true
    [IO.File]::Copy("$PSScriptRoot\splitway-ui.exe","$local\splitway-ui.exe")
    if ((Sha "$local\splitway-ui.exe") -ne $meta.uiSha256) { throw 'GUEST_COPY_MISMATCH' }
    Record 'ready' 0 @{service='running';profile='amneziawg';initialState='Disconnected'}
}

function Read-Rows {
    if (!$script:gui -or $script:gui.HasExited) { throw 'GUI_EXITED' }
    $path="$local\events.txt"
    if (![IO.File]::Exists($path)) { return }
    $f=[IO.File]::Open($path,'Open','Read','ReadWrite')
    try {
        $reader=[IO.StreamReader]::new($f)
        while (!$reader.EndOfStream) {
            $s=$reader.ReadLine()
            if ($s -cmatch '^((BASE|SNAP) (Connected|Disconnected|Connecting|Reconnecting|Failed) (en|ru) (true|false)|VIEW (Connected|Disconnected) (true|false)|(CALL|OK|ERROR|BLOCKED) (other|(connected|disconnected) (en|ru)))$') { $s }
            else { throw 'UNEXPECTED_TRACE_RECORD' }
        }
    } finally { $f.Dispose() }
}

function Confirm-Notice([int]$Offset,[string]$State,[string]$Lang,[string]$Rule) {
    $end=[datetime]::UtcNow.AddSeconds(15)
    do {
        $rows=@(Read-Rows | Select-Object -Skip $Offset)
        if ($rows -cmatch "^(BASE|SNAP) $State ") { break }
        Start-Sleep -Milliseconds 200
    } while ([datetime]::UtcNow -lt $end)
    # Capture delayed duplicate submissions as well as the first completion.
    Start-Sleep -Milliseconds 1250
    $rows=@(Read-Rows | Select-Object -Skip $Offset)
    $v=Measure-Notice $rows $State $Lang $Rule
    $v.serviceState=(Status).state
    $v.events=$rows
    if ($v.serviceState -ne $State) { $v.exitCode=1; $v.reason='SERVICE_STATE_CHANGED' }
    if ($v.reason -eq 'WINDOW_FOCUS_CHANGED') {
        Write-Host 'При смене статуса фокус окна отличался от ожидаемого. Повторите визуальную проверку.'
    }
    Record $Rule $v.exitCode $v
    $script:observations++
    if ($v.exitCode -ne 0) { throw 'RECORDED' }
}

function Stop-Probe {
    if (!$script:gui) { return }
    $p=$script:gui
    if (!$p.HasExited) {
        # This is the original Process object, not a lookup by name.
        $p.Kill()
        if (!$p.WaitForExit(10000)) { throw 'GUI_STOP_TIMEOUT' }
    }
    $p.Dispose()
    $script:gui=$null
}

function Start-Probe([string]$Lang,[bool]$Muted,[string]$Initial='Disconnected') {
    if (Get-Process splitway-ui -ErrorAction SilentlyContinue) { throw 'UNEXPECTED_GUI_RUNNING' }
    if ((Status).state -ne $Initial) { throw 'WRONG_INITIAL_STATE' }
    Set-Options @{language=$Lang;muteNotifications=$Muted}
    [IO.File]::Delete("$local\events.txt")
    $psi=New-Object Diagnostics.ProcessStartInfo
    $psi.FileName="$local\splitway-ui.exe"
    $psi.WorkingDirectory=$local
    $psi.UseShellExecute=$false
    $psi.EnvironmentVariables['WEBVIEW2_USER_DATA_FOLDER']="$local\webview"
    $psi.EnvironmentVariables['TEMP']=$local
    $psi.EnvironmentVariables['TMP']=$local
    if (!$Interactive) { $psi.Arguments='--tray' }
    $script:gui=[Diagnostics.Process]::Start($psi)
    $rule=if ($Initial -eq 'Connected') {'Restart'} elseif ($Muted) {'MutedBaseline'} else {'Baseline'}
    Confirm-Notice 0 $Initial $Lang $rule
}

function Invoke-Transition([string]$Target,[string]$Lang,[string]$Rule) {
    $before=Status
    $connect=$Target -eq 'Connected'
    $start=if ($connect) {'Disconnected'} else {'Connected'}
    if ($before.state -ne $start) { throw 'WRONG_TRANSITION_START' }
    $pos=@(Read-Rows).Count
    $seconds=60
    if ($connect) { $script:owned=$true }
    if ($Interactive) {
        $seconds=120
        $action=if ($connect) {'Подключите VPN'} else {'Отключите VPN'}
        if ($Rule -eq 'Window') {
            Write-Host "$action в окне SplitWay в течение 120 секунд. Оставьте окно в фокусе до смены статуса. Через 3 секунды после смены статуса вернитесь в PowerShell. Баннер появиться не должен."
        } else {
            Write-Host "$action через меню в трее в течение 120 секунд. Оставьте главное окно скрытым."
        }
    } elseif ($connect) {
        $null=Invoke-Rpc 'session.connect' @{profileId=$script:testId}
    } else {
        $null=Invoke-Rpc 'session.disconnect'
    }
    $null=Wait-State $Target $seconds
    Confirm-Notice $pos $Target $Lang $Rule
    if (!$connect) { $script:owned=$false }
    if ($Interactive) {
        $title=if ($Lang -eq 'ru') {
            if ($connect) {'VPN подключён'} else {'VPN отключён'}
        } elseif ($connect) {'VPN connected'} else {'VPN disconnected'}
        $answer=Read-Host "Баннер «$title» [1 — один верный, 0 — не появился, 2 — неверный или дубль, s — не уверен]"
        $banner=switch ($answer) { '1' {'one'} '0' {'hidden'} '2' {'incorrect'} default {'unknown'} }
        $report.manual+=@{stage=$stage;state=$Target;banner=$banner}
        $rc=Get-BannerCode $Rule $banner
        Record 'visual' $rc @{banner=$banner}
        if ($rc) { throw 'RECORDED' }
    }
}

function Start-ExistingService {
    $svc=Get-Service -Name 'splitway-svc'
    if ($svc.Status -eq 'StopPending') { $svc.WaitForStatus('Stopped',[timespan]::FromSeconds(25)) }
    $svc.Refresh()
    if ($svc.Status -eq 'Stopped') { $svc.Start() }
    $svc.WaitForStatus('Running',[timespan]::FromSeconds(25))
    Find-Service
    # SCM Running can precede the service pipe. Only wait for hello, never replay a transition.
    $null=Invoke-Rpc 'hello' @{} 30000
}

function Invoke-Auto {
    $pos=@(Read-Rows).Count
    Set-Options @{connectOnStart=$true}
    if ((Status).state -ne 'Disconnected') { throw 'AUTO_REQUIRES_DISCONNECTED' }
    $svc=Get-Service -Name 'splitway-svc'
    $script:restarting=$true
    $script:owned=$true
    $svc.Stop()
    $svc.WaitForStatus('Stopped',[timespan]::FromSeconds(25))
    Start-ExistingService
    $script:restarting=$false
    $null=Wait-State 'Connected' 95
    Set-Options @{connectOnStart=$false}
    Confirm-Notice $pos 'Connected' 'en' 'Auto'
    Invoke-Transition 'Disconnected' 'en' 'Send'
}

function Invoke-Suite([string]$Name) {
    $script:stage=$Name
    $lang=if ($Name -in 'Russian','Window') {'ru'} else {'en'}
    $rule=if ($Name -in 'Mute','Blocked','Window','Tray') {$Name} else {'Send'}
    if ($Name -eq 'Blocked') {
        $k=[Microsoft.Win32.Registry]::CurrentUser.CreateSubKey($opt)
        try {
            $k.SetValue('Enabled',0,[Microsoft.Win32.RegistryValueKind]::DWord)
            if ($k.GetValue('Enabled') -ne 0) { throw 'CANNOT_BLOCK_APP_NOTIFICATIONS' }
        } finally { $k.Dispose() }
    }
    if ($Name -eq 'Tray') {
        Write-Host 'Смените язык на English в течение 90 секунд. Закройте окно крестиком, чтобы скрыть SplitWay в трее. Дождитесь следующей подсказки.'
        $until=[datetime]::UtcNow.AddSeconds(90)
        do {
            $changed=(Invoke-Rpc 'settings.get').language -eq 'en' -and @(Read-Rows)[-1] -ceq 'SNAP Disconnected en false'
            if ($changed) { break }
            Start-Sleep -Milliseconds 400
        } while ([datetime]::UtcNow -lt $until)
        if (!$changed) { throw 'LANGUAGE_CHANGE_TIMEOUT' }
        Record 'languageChange' 0 @{language='en'}
    } else { Start-Probe $lang ($Name -eq 'Mute') }
    if ($Name -eq 'Auto') {
        Invoke-Auto
    } else {
        Invoke-Transition 'Connected' $lang $rule
        if ($Name -eq 'Restart') {
            $old=(Status).startedAt
            Stop-Probe
            Start-Probe $lang $false 'Connected'
            $new=(Status).startedAt
            if (!$old -or !$new) { Record 'sessionContinuity' 2 @{}; throw 'RECORDED' }
            if ($old -ne $new) { throw 'SESSION_REPLACED' }
            Record 'sessionContinuity' 0 @{sameStart=$true}
        }
        Invoke-Transition 'Disconnected' $lang $rule
    }
    if ($Name -ne 'Window') { Stop-Probe }
    if ($Name -eq 'Blocked') { Restore-Value $regSaved[-1] }
}

function Cleanup-Step([string]$Name,[scriptblock]$Action) {
    $rc=0
    $data=@{}
    try { & $Action }
    catch { $rc=1; $data.error=Safe-Error $_ }
    # The redirected share may disappear during a VPN transition. Always finish local cleanup.
    try { Record $Name $rc $data }
    catch { $script:code=1; Write-Warning "Could not report cleanup step $Name ($rc)" }
}
function Restore-Guest {
    $script:stage='cleanup'
    if ($gui) { Cleanup-Step 'stopOwnedGui' { Stop-Probe } }
    if ($dirty) {
        if ($restarting) { Cleanup-Step 'restartService' { Start-ExistingService } }
        Cleanup-Step 'disableAuto' { Set-Options @{connectOnStart=$false} }
        Cleanup-Step 'disconnect' {
            $s=Status
            if ($s.state -ne 'Disconnected') {
                if (!$owned) { throw 'UNOWNED_SESSION' }
                $null=Invoke-Rpc 'session.disconnect'
            }
            $null=Wait-State 'Disconnected' 30
        }
        Cleanup-Step 'settings' {
            $restore=@{}
            foreach ($key in $fields) { $restore[$key]=$original.$key }
            Set-Options $restore
            if ((Status).state -ne 'Disconnected') { throw 'SESSION_STILL_ACTIVE' }
        }
        foreach ($v in $regSaved) { Cleanup-Step ('restoreRegistry_'+$v.name) { Restore-Value $v } }
    }
    if ($script:tempCreated) {
        Cleanup-Step 'guestFiles' {
            # WebView2 can hold locks briefly after the owning window closes.
            $until=[datetime]::UtcNow.AddSeconds(12)
            do {
                try { [IO.Directory]::Delete($local,$true); return }
                catch [IO.IOException] {
                    if ([datetime]::UtcNow -ge $until) { throw 'TEMP_STILL_LOCKED' }
                    Start-Sleep -Milliseconds 350
                }
            } while ($true)
        }
    }
    if (!$dirty -and !$script:tempCreated) { Record 'noChanges' 0 }
}

try {
    Save-Report
    Write-Host "012 $($report.mode) $($report.suite) $file"
    if ($Development) {
        Invoke-HostChecks
    } else {
        Assert-Guest
        if ($delegated) {
            $code=Wait-DesktopRun
        } else {
            $stage='configure'
            $dirty=$true
            Set-Options @{keepRunning=$true;connectOnStart=$false;updateCheck='off';presetUpdates=$false}
            $plan=if ($Interactive) {'Window','Tray'} elseif ($Suite -eq 'All') {'Russian','English','Restart','Mute','Blocked','Auto'} else {$Suite}
            $report.stages=@($plan)
            if ($Suite -ne 'All' -or $Interactive) { $report.skipped+='Focused run. Only the listed stages are in scope.' }
            foreach ($part in $plan) { Invoke-Suite $part }
        }
    }
} catch {
    $why=Safe-Error $_
    if ($delegated) {
        $code=1
        Write-Warning "$why — проверьте окно PowerShell в ВМ и отчёт перед следующим запуском."
        [IO.File]::AppendAllText("$out\desktop.log",$why+[Environment]::NewLine)
    } else {
        if ($why -ne 'RECORDED') { Record 'error' 1 @{category=$why;lastState=$script:lastState} }
        $report.stoppedAt=$stage
        $report.skipped+=@($report.stages | Where-Object { $_ -and $_ -notin $report.checks.stage } | ForEach-Object { "$_ skipped after $stage" })
    }
} finally {
    try {
        if (!$delegated) {
            if (!$Development) { Restore-Guest }
            if (!$observations) { $code=Merge-Code $code 2 }
            $report.exitCode=$code
            $report.result=@('pass','fail','incomplete')[$code]
            $report.finishedUtc=[datetime]::UtcNow.ToString('o')
            Save-Report
        }
    } finally {
        if ($DesktopRun -and [IO.File]::Exists("$ticket.started")) {
            [IO.File]::Move("$ticket.started","$ticket.done")
        }
    }
    Write-Host "$(@('pass','fail','incomplete')[$code]) $file"
}
exit $code
