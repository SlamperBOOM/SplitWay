# Windows PowerShell 5.1. Synthetic observations only, no service, GUI or registry operations.
$ErrorActionPreference='Stop'
$runner=[IO.Path]::Combine($PSScriptRoot,'run-012.ps1')
$tokens=$null; $errors=$null
$ast=[Management.Automation.Language.Parser]::ParseFile($runner,[ref]$tokens,[ref]$errors)
if ($errors.Count) { throw 'Syntax error in runner' }
foreach ($name in 'Measure-Notice','Merge-Code','Safe-Error','Restore-Guest','Cleanup-Step','Confirm-Notice',
    'Get-BannerCode','Get-DesktopRoute','Get-DesktopArguments','Get-DesktopCode','Get-RunHint','Start-ExistingService','Receive-DesktopRun','Wait-DesktopRun') {
    $def=$ast.Find({ param($n) $n -is [Management.Automation.Language.FunctionDefinitionAst] -and $n.Name -eq $name },$true)
    if (!$def) { throw "Missing $name" }
    . ([scriptblock]::Create($def.Extent.Text))
}
$count=0
function Check([bool]$Ok,[string]$Label) {
    if (!$Ok) { throw "Fixture failed: $Label" }
    $script:count++
}
function Expect([string]$Rule,[int]$Code,[string[]]$Events,[string]$State='Connected',[string]$Lang='en') {
    $r=Measure-Notice $Events $State $Lang $Rule
    Check ($r.exitCode -eq $Code) "$Rule expected $Code got $($r.exitCode) $($r.reason)"
}
$call='CALL connected en'; $ok='OK connected en'; $snap='SNAP Connected en false'
$front='VIEW Connected true'; $back='VIEW Connected false'
Expect Window 0 @($front,$snap)
Expect Window 0 @('VIEW Disconnected true','SNAP Disconnected ru false') Disconnected ru
Expect Window 1 @($front,$call,$ok,$snap)
Expect Window 1 @($snap,$front)
Expect Window 2 @($snap)
Expect Window 2 @($back,$call,$ok,$snap)
Expect Window 2 @($front)
Expect Tray 0 @($back,$call,$ok,$snap)
Expect Tray 1 @($back,$snap)
Expect Tray 1 @($call,$back,$ok,$snap)
Expect Tray 2 @($front,$snap)
Expect Tray 2 @($call,$ok,$snap)
Check ((Get-BannerCode Window one) -eq 1) 'focused banner is wrong'
Check ((Get-BannerCode Window hidden) -eq 0) 'focused window remains silent'
Check ((Get-BannerCode Tray one) -eq 0) 'one background banner'
Check ((Get-BannerCode Tray hidden) -eq 0) 'Windows may hide banners'
Check ((Get-BannerCode Window unknown) -eq 2) 'uncertain visual observation'
Expect Send 0 @($back,$call,$ok,$snap)
Expect Send 0 @($call,$ok,$snap)
Expect Send 0 @('CALL disconnected ru','OK disconnected ru','SNAP Disconnected ru false') Disconnected ru
Expect Send 1 @($call,$ok,$call,$ok,$snap)
Expect Send 1 @('CALL connected ru','OK connected ru',$snap)
Expect Send 1 @($call,'ERROR connected en',$snap)
Expect Send 1 @($snap)
Expect Send 1 @($ok,$call,$snap)
Expect Send 1 @($snap,$call,$ok)
Expect Send 2 @($call,$ok)
Expect Send 2 @($call,$snap)
Expect Mute 0 @('SNAP Connected en true')
Expect Mute 1 @($call,'SNAP Connected en true')
Expect Mute 2 @()
Expect Blocked 0 @('BLOCKED connected en',$snap)
Expect Blocked 1 @($call,$ok,$snap)
Expect Blocked 1 @($snap)
Expect Restart 0 @('BASE Connected en false')
Expect Restart 1 @('BASE Connected en false',$call,$ok)
Expect Restart 2 @()
Expect Baseline 0 @('BASE Disconnected en false') Disconnected
Expect MutedBaseline 0 @('BASE Disconnected en true') Disconnected
Expect Auto 0 @('BASE Connecting en false',$call,$ok,$snap)
Expect Auto 2 @('BASE Connected en false')
Expect Auto 1 @('BASE Connected en false',$call,$ok)
Expect Auto 1 @($call,$ok,'BASE Disconnected en false',$snap)
Expect Auto 2 @($call,$ok,$snap)
Check ((Merge-Code 2 1) -eq 1 -and (Merge-Code 1 2) -eq 1) 'failure precedence'
Check ((Merge-Code 0 2) -eq 2 -and (Merge-Code 2 0) -eq 2) 'missing evidence precedence'
Check ((Merge-Code 0 0) -eq 0) 'success'
try { throw 'raw message with a private value' } catch { Check ((Safe-Error $_) -match '^EXECUTION_LINE_') 'redaction' }

# Desktop routing is tested without launching Explorer or modifying a user's session.
function Check-Throws([scriptblock]$Action,[string]$Expected) {
    $caught=$null
    try { $null=& $Action } catch { $caught=$_.Exception.Message }
    Check ($caught -ceq $Expected) "expected $Expected got $caught"
}
Check ((Get-DesktopRoute 1 $true $false $false) -eq 'Direct') 'ordinary user'
Check ((Get-DesktopRoute 1 $true $true $false) -eq 'Explorer') 'elevated console'
Check ((Get-DesktopRoute 1 $true $false $true) -eq 'Direct') 'normal desktop after relay'
Check-Throws { Get-DesktopRoute 1 $true $true $true } 'DESKTOP_STILL_ELEVATED'
Check-Throws { Get-DesktopRoute 0 $false $true $false } 'DESKTOP_SESSION_REQUIRED'
Check-Throws { Get-DesktopRoute 1 $false $true $false } 'EXPLORER_NOT_RUNNING'
foreach ($category in 'DESKTOP_STILL_ELEVATED','EXPLORER_NOT_RUNNING','DESKTOP_SESSION_REQUIRED','DESKTOP_START_TIMEOUT','SERVICE_NOT_RUNNING') {
    Check ([bool](Get-RunHint $category)) "actionable hint for $category"
}

$root='\\tsclient\D\Lab Folder'
$entry="$root\run\012\run-012.ps1"
$dest="$root\run\012\runs"
$id='20261215T010203456Z-abcdef01'
$cmd=Get-DesktopArguments $entry "$root\" "$dest\" $id 'Restart' '1.0.0-lab.012' $false
Check ($cmd -ceq ('-NoProfile -NonInteractive -ExecutionPolicy Bypass -File "{0}" -DesktopRun {3} -Suite Restart -VM -LabRoot "{1}" -ResultsDirectory "{2}" -ExpectedVersion 1.0.0-lab.012' -f $entry,$root,$dest,$id)) 'quoted desktop command'
$cmd=Get-DesktopArguments $entry $root $dest $id 'All' '' $true
Check ($cmd.Contains(' -Suite All ') -and $cmd.EndsWith(' -Interactive') -and !$cmd.Contains('-NonInteractive') -and !$cmd.Contains('-ExpectedVersion')) 'interactive stays interactive'
Check-Throws { Get-DesktopArguments $entry $root 'bad"path' $id 'All' '' $false } 'INVALID_DESKTOP_ARGUMENT'
Check-Throws { Get-DesktopArguments $entry $root $dest $id 'All' 'two words' $false } 'INVALID_DESKTOP_ARGUMENT'

$requested=@{run=$id;mode='VM';suite='Restart'}
$sample=@{feature='012';run=$id;mode='VM';suite='Restart';desktop=@{relayed=$true};finishedUtc='2026-12-15T01:03:00Z'}
foreach ($rc in 0,1,2) {
    $sample.checks=@(@{exitCode=$rc})
    $sample.result=@('pass','fail','incomplete')[$rc]
    $sample.exitCode=$rc
    $parsed=$sample | ConvertTo-Json -Depth 5 | ConvertFrom-Json
    Check ((Get-DesktopCode $parsed $requested) -eq $rc) "propagate desktop code $rc"
}
$sample.exitCode=0; $sample.result='pass'; $sample.checks=@()
Check ((Get-DesktopCode $sample $requested) -eq 2) 'no evidence cannot pass'
$sample.checks=@(@{exitCode=2},@{exitCode=1})
Check ((Get-DesktopCode $sample $requested) -eq 1) 'failed check takes precedence'
$sample.run='another'
Check-Throws { Get-DesktopCode $sample $requested } 'INVALID_DESKTOP_REPORT'
$sample.run=$id; $sample.finishedUtc=$null
Check-Throws { Get-DesktopCode $sample $requested } 'INVALID_DESKTOP_REPORT'
$sample.finishedUtc='2026-12-15T01:03:00Z'; $sample.suite='All'
Check-Throws { Get-DesktopCode $sample $requested } 'INVALID_DESKTOP_REPORT'

# Local rendezvous only. No shell is started, no real results directory is touched.
$temp=[IO.Path]::Combine([IO.Path]::GetTempPath(),[guid]::NewGuid().ToString('N'))
[void][IO.Directory]::CreateDirectory($temp)
$stubTicket=[IO.Path]::Combine($temp,'test')
function Get-DesktopTicket { return $stubTicket }
$file=[IO.Path]::Combine($temp,'report.json')
$report=$requested
try {
    [IO.File]::WriteAllText("$stubTicket.request",$id)
    Check-Throws { Receive-DesktopRun $stubTicket $file } 'DESKTOP_REPORT_ACCESS'
    Check ([IO.File]::Exists("$stubTicket.denied") -and ![IO.File]::Exists("$stubTicket.started")) 'no write access prevents handoff'
    [IO.File]::Delete("$stubTicket.denied")
    [IO.File]::WriteAllText($file,'initial')
    Check-Throws { Receive-DesktopRun $stubTicket $file } 'INVALID_DESKTOP_REQUEST'
    [IO.File]::WriteAllText("$stubTicket.request",$id)
    [IO.File]::SetLastWriteTimeUtc("$stubTicket.request",[datetime]::UtcNow.AddMinutes(-1))
    Check-Throws { Receive-DesktopRun $stubTicket $file } 'INVALID_DESKTOP_REQUEST'
    [IO.File]::SetLastWriteTimeUtc("$stubTicket.request",[datetime]::UtcNow)
    Receive-DesktopRun $stubTicket $file
    Check ([IO.File]::Exists("$stubTicket.started") -and [IO.File]::ReadAllText($file) -ceq 'initial') 'handoff does not truncate report'
    Check-Throws { Receive-DesktopRun $stubTicket $file } 'INVALID_DESKTOP_REQUEST'
    $sample.suite='Restart'; $sample.checks=@(@{exitCode=0})
    [IO.File]::WriteAllText($file,($sample | ConvertTo-Json -Depth 5))
    [IO.File]::Move("$stubTicket.started","$stubTicket.done")
    Check ((Wait-DesktopRun) -eq 0) 'completed report read by original console'
    Check (![IO.File]::Exists("$stubTicket.done")) 'desktop marker removed'
    [IO.File]::WriteAllText($file,'{')
    [IO.File]::WriteAllText("$stubTicket.done",'')
    Check-Throws { Wait-DesktopRun } 'INVALID_DESKTOP_REPORT'
} finally { [IO.Directory]::Delete($temp,$true) }

# A running SCM entry alone cannot establish that the IPC endpoint is ready.
function Get-Service {
    $fake=[pscustomobject]@{Status='Running'}
    $fake | Add-Member ScriptMethod Refresh {}
    $fake | Add-Member ScriptMethod WaitForStatus {}
    return $fake
}
function Find-Service { $script:identified=$true }
function Invoke-Rpc($Method,$Params,$ConnectMs) {
    if (!$script:identified -or $Method -ne 'hello' -or $ConnectMs -ne 30000) { throw 'INVALID_HELLO' }
    $script:handshake=$true
    if ($script:unavailable) { throw 'PIPE_CONNECT_TIMEOUT' }
}
$identified=$false; $handshake=$false; $unavailable=$false
Start-ExistingService
Check ($identified -and $handshake) 'wait for verified IPC after service restart'
$unavailable=$true
Check-Throws { Start-ExistingService } 'PIPE_CONNECT_TIMEOUT'

# A good UI trace alone cannot override an incorrect independent service read-back.
function Start-Sleep { param($Milliseconds) }
function Read-Rows { $call; $ok; $snap }
function Status { return @{state='Disconnected'} }
function Wait-State { return @{state='Disconnected'} }
function Record($Name,$ExitCode,$Data) {
    $script:verdict=Merge-Code $script:verdict $ExitCode
    $script:recorded+=$Name
}
$recorded=@();$verdict=0
try { Confirm-Notice 0 Connected en Send } catch { if ($_.Exception.Message -ne 'RECORDED') { throw } }
Check ($verdict -eq 1) 'independent service read-back'

# A failed disconnect must not prevent settings restoration. Never contact an actual service.
function Set-Options($Changes) {
    if ($Changes.Count -eq 1) { throw 'SYNTHETIC_DISCONNECT_FAILURE' }
    $script:restored=$true
}
$gui=$null;$dirty=$true;$restarting=$false;$regSaved=@();$tempCreated=$false
$fields=@('language','muteNotifications');$original=@{language='ru';muteNotifications=$true}
$restored=$false;$recorded=@();$verdict=2
Restore-Guest
Check ($verdict -eq 1 -and $restored -and $recorded -contains 'settings') 'cleanup continues after error'
Check ($recorded -contains 'disconnect') 'disconnect after setup error'
function Record { throw 'REDIRECTED_DISK_LOST' }
$WarningPreference='SilentlyContinue'
$code=0;$restored=$false
Restore-Guest
Check ($code -eq 1 -and $restored) 'offline cleanup'
Write-Host "PASS $count synthetic checks"
