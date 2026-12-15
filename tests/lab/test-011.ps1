# Windows PowerShell 5.1. No accounts, network traffic or VPN changes.
[CmdletBinding()]
param([string]$ScratchPath = [IO.Path]::GetTempPath())
$ErrorActionPreference = 'Stop'
$file = [IO.Path]::Combine($PSScriptRoot, 'run-011.ps1')
$tokens = $errors = $null
$ast = [Management.Automation.Language.Parser]::ParseFile($file, [ref]$tokens, [ref]$errors)
if ($errors.Count) { throw $errors[0] }
foreach ($name in 'New-AccessProbe','Get-ProbeResult','Get-CounterCheck','Get-ListenerCheck','Get-RunCode','New-CoreConfig') {
    $def = $ast.Find({
        param($node)
        $node -is [Management.Automation.Language.FunctionDefinitionAst] -and $node.Name -eq $name
    }, $true)
    if (!$def) { throw "Missing $name" }
    . ([scriptblock]::Create($def.Extent.Text))
}

# Compile and exercise the actual probe in the current account. A wrong SID
# must fail before either target PID can be checked.
$path = [IO.Path]::Combine($ScratchPath, ('sw011-' + [guid]::NewGuid().ToString('N') + '.exe'))
try {
    New-AccessProbe $path
    $info = [Diagnostics.ProcessStartInfo]::new($path, "S-1-0-0 $PID $PID")
    $info.WorkingDirectory = $ScratchPath
    $info.UseShellExecute = $false
    $child = [Diagnostics.Process]::Start($info)
    try {
        if (!$child.WaitForExit(10000)) { $child.Kill(); throw 'Probe timeout' }
        if ($child.ExitCode -ne 21) { throw "Probe identity check failed ($($child.ExitCode))" }
    } finally { $child.Dispose() }
} finally { [IO.File]::Delete($path) }

foreach ($code in 1,21,22,23,24,26,27,28,29) {
    if ((Get-ProbeResult $code) -eq 'denied-both') { throw 'False positive on access check' }
}
if ((Get-ProbeResult 25) -ne 'denied-both') { throw 'Denial code was lost' }

$ticket = [guid]::NewGuid().ToString('N')
function Check-Frame([string]$line, [string]$expected, [int]$code) {
    $check = Get-CounterCheck $line $ticket $expected
    if ($check.code -ne $code) { throw 'Incorrect counter verdict' }
}
Check-Frame "SWSTATS/1 $ticket 0 0 0 0" '0 0 0 0' 0
Check-Frame "SWSTATS/1 $ticket 5 7 11 13" '5 7 11 13' 0
Check-Frame "SWSTATS/1 $ticket 16 20 0 0" '5 7 11 13' 1
Check-Frame "SWSTATS/1 $ticket 5 7" '5 7 11 13' 1
Check-Frame ('SWSTATS/1 ' + ('f' * 32) + ' 0 0 0 0') '0 0 0 0' 1
Check-Frame '' '0 0 0 0' 2

function Endpoint([int]$port,[int]$state=2,[string]$address='127.0.0.1') {
    [pscustomobject]@{ LocalPort=$port; State=$state; LocalAddress=$address }
}
$ports = @(40001,40002)
$pair = @((Endpoint 40002),(Endpoint 40001))
if ((Get-ListenerCheck $ports $pair $pair) -ne 0) { throw 'Missing listeners' }
if ((Get-ListenerCheck $ports ($pair + (Endpoint 40003)) $pair) -ne 1) { throw 'Extra listener' }
if ((Get-ListenerCheck $ports @((Endpoint 40001 2 '0.0.0.0'),(Endpoint 40002)) $pair) -ne 1) { throw 'External listener' }
if ((Get-ListenerCheck $ports $pair @()) -ne 2) { throw 'No UDP evidence' }
if ((Get-ListenerCheck $ports ($pair + (Endpoint 40003 5)) $pair) -ne 2) { throw 'Open TCP' }
if ((Get-ListenerCheck $ports $pair ($pair + (Endpoint 40003))) -ne 2) { throw 'Open UDP' }

$six = $pair + @((Endpoint 40005),(Endpoint 40006),(Endpoint 40007),(Endpoint 40008))
if ((Get-ListenerCheck $ports $pair $six) -ne 2) { throw 'Four UDP flows still open' }
Check-Frame "SWSTATS/1 $ticket 5209 1813 1598 2518" '5209 1813 1598 2518' 0
Check-Frame "SWSTATS/1 $ticket 5210 1813 1599 2518" '5209 1813 1598 2518' 1

if ((Get-RunCode @()) -ne 2 -or (Get-RunCode @(0,0)) -ne 0 -or
    (Get-RunCode @(0,2,0)) -ne 2 -or (Get-RunCode @(2,1,0)) -ne 1) { throw 'Run verdict' }
$cfg = (New-CoreConfig $ports 40003 40004) | ConvertFrom-Json
if ($cfg.experimental.v2ray_api.listen -ne 'splitway-stdio' -or
    ($cfg.experimental.v2ray_api.stats.outbounds -join ',') -ne 'vpn,bypass' -or
    $cfg.inbounds.Count -ne 2 -or $cfg.inbounds[1].override_port -ne 40003 -or
    $cfg.route.rules.Count -ne 3 -or
    $cfg.route.rules[0].network -ne 'udp' -or
    ($cfg.route.rules[0].source_ip_cidr -join ',') -ne '127.0.0.1/32' -or
    ($cfg.route.rules[0].source_port -join ',') -ne '40004' -or
    $cfg.route.rules[0].action -ne 'reject' -or $cfg.route.rules[0].method -ne 'drop' -or
    $cfg.route.rules[1].outbound -ne 'vpn' -or $cfg.route.rules[2].outbound -ne 'bypass') {
    throw 'Unexpected lab configuration'
}
Write-Host '011 source fixtures passed'
