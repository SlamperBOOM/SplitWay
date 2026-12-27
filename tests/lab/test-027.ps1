# Windows PowerShell 5.1. No service, live profiles, firewall, or network access.
[CmdletBinding()]
param([string]$Source)
if (!$Source) { $Source = "$PSScriptRoot\check-027.ps1" }
$ErrorActionPreference = 'Stop'
$tokens = $errors = $null
$ast = [Management.Automation.Language.Parser]::ParseFile($Source,[ref]$tokens,[ref]$errors)
if ($errors.Count) { throw $errors[0] }
# Load just the functions under test, never the main script or real RPC helpers.
foreach ($statement in $ast.EndBlock.Statements) {
    if ($statement -is [Management.Automation.Language.FunctionDefinitionAst] -and
        $statement.Name -in 'Measure-Transition027','Get-Result027','Invoke-Outage027','Get-Code027') {
        . ([scriptblock]::Create($statement.Extent.Text))
    }
}
function Assert-Test027($Ok,$Label) {
    if (!$Ok) { throw "027 self-test failed: $Label" }
}
function New-Event027($Role,$State,$Attempt,$Ms) {
    return @{kind='session.state';data=@{profileId=$Role;state=$State;attempt=$Attempt};ms=$Ms}
}
function New-Sequence027($Mode='initial') {
    New-Event027 'alpha' 'Connecting' 0 0
    if ($Mode -eq 'drop') { New-Event027 'alpha' 'Connected' 0 1000 }
    New-Event027 'alpha' 'Reconnecting' 1 2000
    New-Event027 'alpha' 'Reconnecting' 2 3000
    New-Event027 'alpha' 'Reconnecting' 3 5000
    @{kind='session.failover';data=@{from='alpha';to='beta'};ms=35000}
    New-Event027 'beta' 'Reconnecting' 4 35001
    New-Event027 'beta' 'Connected' 0 49000
}
function Test-Verdict027($Sequence,$Expected,$Label,$Bound=15000,$Blocked=$true,$Correct=$true) {
    $outcome = Measure-Transition027 $Sequence 'initial' 'alpha' 'beta' $Bound $Blocked $Correct
    Assert-Test027 ($outcome.code -eq $Expected) $Label
    Assert-Test027 (($outcome | ConvertTo-Json -Depth 8) -notmatch 'alpha|beta') 'no raw profile IDs'
}
$good = @(New-Sequence027)
Test-Verdict027 $good 0 '15 s inclusive'
Test-Verdict027 $good 2 'upper bound exceeds threshold' 15001
Test-Verdict027 $good 2 'missing long attempt bound' $null
Test-Verdict027 $good 2 'blocked probe inconclusive' 14500 $false
Test-Verdict027 $good 1 'wrong exit' 14500 $true $false
Test-Verdict027 $good[0,1,3,4,5,6] 1 'early switch'
Test-Verdict027 $good[0,1,2,3,4,4,5,6] 1 'duplicate switch'
Test-Verdict027 $good[0,1,2,3,5,6] 1 'missing switch'
Test-Verdict027 $good[0,1,2,3,5,4,6] 1 'late switch event'
Test-Verdict027 @(New-Sequence027 'drop') 1 'unexpected initial connection'
$bad = @(New-Sequence027)
$bad[4].data.to = 'wrong'
Test-Verdict027 $bad 1 'wrong backup'
$bad = @(New-Sequence027)
$bad[6].ms = 50001
Test-Verdict027 $bad 1 'late connection' 15001
$short = @(New-Sequence027)
$short[3].ms = 34000
Test-Verdict027 $short 0 'short unobserved process' $null
$checks = @('preflight','endpoints','initial','drop','restored' | ForEach-Object { @{name=$_;exitCode=0} })
Assert-Test027 ((Get-Result027 $checks $true) -eq 0) 'complete'
Assert-Test027 ((Get-Result027 $checks $false) -eq 1) 'cleanup failed'
Assert-Test027 ((Get-Result027 $checks[0,1,3,4] $true) -eq 2) 'missing initial'
$checks[2].exitCode = 2
Assert-Test027 ((Get-Result027 $checks $true) -eq 2) 'inconclusive'
$checks[2].exitCode = 1
Assert-Test027 ((Get-Result027 $checks $false) -eq 1) 'regression takes precedence'
try { throw 'sensitive endpoint and profile' } catch {
    Assert-Test027 ((Get-Code027 $_) -ceq 'EXECUTION') 'sanitize errors'
}

# Exercise the scenario loop with a synthetic service and an in-memory child.
function Get-State027 { return $states.Dequeue() }
function Invoke-Rpc027 { return }
function Connect-Profile027 { return $primaryExit }
function Disconnect-Profile027 { $effects.disconnected = $true }
function Block-Primary027 { $effects.blocked = $true }
function Unblock-Primary027 { $effects.unblocked = $true }
function Get-PrimaryProcess027 {
    $p = [pscustomobject]@{HasExited=$false}
    Add-Member -InputObject $p -MemberType ScriptMethod -Name Kill -Value { $effects.killed = $true }
    Add-Member -InputObject $p -MemberType ScriptMethod -Name WaitForExit -Value { return $true }
    Add-Member -InputObject $p -MemberType ScriptMethod -Name Dispose -Value {}
    return $p
}
function Start-Trace027 { return @{mock=$true} }
function Complete-Trace027($Trace,[switch]$Blocked) {
    if ($Blocked) {
        if ($Leak) { throw 'PHYSICAL_LEAK' }
        return $true
    }
    foreach ($ev in @(New-Sequence027 $Mode)) { [void]$events.Add($ev) }
    $events[$events.Count-4].ms = 34000
    return $backup.address
}
function Test-Outage027($Mode,[switch]$Leak) {
    $primary = @{id='alpha'}
    $backup = @{profile=@{id='beta'};address='exit-B'}
    $primaryExit = 'exit-A'
    $watch = [Diagnostics.Stopwatch]::StartNew()
    $events = [Collections.ArrayList]::new()
    $channel = @{mock=$true}
    $effects = @{}
    $states = [Collections.Queue]::new()
    $states.Enqueue(@{state='Disconnected'})
    $states.Enqueue(@{state='Reconnecting';profileId='alpha';attempt=1})
    1..2 | ForEach-Object { $states.Enqueue(@{state='Connected';profileId='beta';attempt=0;startedAt='now'}) }
    try {
        $summary = Invoke-Outage027 $Mode
        Assert-Test027 (!$Leak -and $summary.code -eq 0) $Mode
    } catch {
        if (!$Leak -or $_.Exception.Message -cne 'PHYSICAL_LEAK') { throw }
    }
    Assert-Test027 ($effects.blocked -and $effects.unblocked -and $effects.disconnected) 'always clean up'
    Assert-Test027 (([bool]$effects.killed) -eq ($Mode -eq 'drop')) 'kill only in drop scenario'
}
Test-Outage027 'initial'
Test-Outage027 'drop'
Test-Outage027 'drop' -Leak
Write-Output '027 synthetic tests passed (events, deadlines, exit, protection, cleanup)'
