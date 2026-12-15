# Host-only fixtures. Never load the VM entry point or the network functions.
$ErrorActionPreference = 'Stop'
$file = [IO.Path]::Combine($PSScriptRoot, 'run-004.ps1')
$tokens = $errors = $null
$ast = [Management.Automation.Language.Parser]::ParseFile($file, [ref]$tokens, [ref]$errors)
if ($errors.Count) { throw 'run-004.ps1 did not parse' }
foreach ($name in 'Get-DirectControls','Incomplete') {
    $definition = $ast.Find({
        param($node)
        $node -is [Management.Automation.Language.FunctionDefinitionAst] -and $node.Name -eq $name
    }, $true)
    if (!$definition) { throw "Missing $name" }
    . ([scriptblock]::Create($definition.Extent.Text))
}

function Log([string]$line) { $script:lines += $line }
function Start-Sleep([int]$Seconds) { if ($Seconds -ne 2) { throw 'Unexpected delay' } }
function Ok([string]$method) {
    if ($method -ne 'session.status') { throw 'Unexpected IPC' }
    return @{state=$state}
}
function Browse([string[]]$targets, [hashtable]$answers) {
    if (@($targets | Where-Object { $_ -in $reserved }).Count) { throw 'Reserved target queried' }
    foreach ($target in $targets) {
        if ($sample.replies[$target]) { $answers[$target] = $sample.replies[$target] }
    }
}
function Capture([string]$name, [string[]]$sources, [scriptblock]$action) {
    if ($name -ne 'baseline' -or $script:captures -ge $rounds.Count) { throw 'Unexpected capture' }
    $sample = $rounds[$script:captures]
    $script:captures++
    & $action
    return @{Destinations=$sample.seen; IPPackets=$sample.seen.Count}
}
function Measure-Controls([object[]]$rounds, [string]$state = 'Disconnected') {
    $script:captures = 0
    $script:lines = @()
    $script:incomplete = $false
    $script:captureMode = 'circular'
    Get-DirectControls $candidates $reserved @('192.0.2.10')
}

$a = '192.0.2.1'
$b = '192.0.2.2'
$reserved = '192.0.2.3'
$candidates = @(@{Family='IPv4'; Addresses=@($reserved,$a,$b)})
$both = @{$a=1; $b=1; $reserved=1}
$first = @{seen=$both; replies=@{$a='198.51.100.1'}}
$second = @{seen=$both; replies=@{$b='198.51.100.2'}}
$ok = @{seen=$both; replies=@{$a='198.51.100.3'; $b='198.51.100.4'}}
$none = @{seen=@{}; replies=$ok.replies}

$groups = @(Measure-Controls @($ok))
if ($captures -ne 1 -or $incomplete -or $groups.Count -ne 1) { throw 'Healthy baseline retried' }
$groups = @(Measure-Controls @($first,$ok))
if ($captures -ne 2 -or $incomplete -or $groups.Count -ne 1 -or
    $groups[0].OwnListed -ne $ok.replies[$a] -or $groups[0].OwnControl -ne $ok.replies[$b] -or
    $lines -notcontains 'Q3 IPv4 physical baseline answering probes=2') { throw 'Incorrect retry evidence' }
$groups = @(Measure-Controls @($none,$ok))
if ($captures -ne 2 -or $incomplete -or $groups.Count -ne 1 -or $captureMode -ne 'memory') { throw 'Empty baseline retry' }
$groups = @(Measure-Controls @($first,$second))
if ($captures -ne 2 -or !$incomplete -or $groups.Count) { throw 'Merged responses across attempts' }
$unseen = @{seen=@{$a=1}; replies=$ok.replies}
$groups = @(Measure-Controls @($unseen,$unseen))
if (!$incomplete -or $groups.Count) { throw 'Counted an uncaptured response' }
try {
    $null = Measure-Controls @($first,$ok) 'Connected'
    throw 'Retried while connected'
} catch {
    if ($_.Exception.Message -ne 'Q3 baseline retry requires a disconnected session' -or $captures -ne 1) { throw }
}
Write-Host '004 direct control fixtures passed.'
