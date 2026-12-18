# Windows PowerShell 5.1. Synthetic events only. Do not execute the VM runner.
$ErrorActionPreference = 'Stop'
. "$PSScriptRoot\etl-015.ps1"
$tokens = $errors = $null
$ast = [Management.Automation.Language.Parser]::ParseFile("$PSScriptRoot\run-011-client.ps1",[ref]$tokens,[ref]$errors)
if ($errors.Count) { throw 'Runner syntax' }
$verdict = $ast.Find({
    param($node)
    $node -is [Management.Automation.Language.FunctionDefinitionAst] -and $node.Name -eq 'Get-RouteVerdict'
},$true)
. ([scriptblock]::Create($verdict.Extent.Text))

function New-EtlFixture([byte[]]$Frame,[string]$Provider='Microsoft-Windows-PktMon',[switch]$Ambiguous) {
    $fields = @([pscustomobject]@{Value=42},[pscustomobject]@{Value=$Frame})
    if ($Ambiguous) { $fields += [pscustomobject]@{Value=$Frame} }
    $item = [pscustomobject]@{ProviderName=$Provider;Properties=$fields;closed=$false}
    Add-Member -InputObject $item -MemberType ScriptMethod -Name Dispose -Value { $this.closed = $true }
    return $item
}
function New-EtlReader($Events) {
    $reader = [pscustomobject]@{items=[Collections.Queue]::new()}
    foreach ($item in $Events) { $reader.items.Enqueue($item) }
    Add-Member -InputObject $reader -MemberType ScriptMethod -Name ReadEvent -Value {
        param($Timeout)
        if ($this.items.Count) { return $this.items.Dequeue() }
    }
    return $reader
}

$tun = @('10.7.0.2')
$protected = '192.0.2.1'
$bypassed = '192.0.2.2'
$ports = @{'192.0.2.1'=@(50001);'192.0.2.2'=@(50002)}
[byte[]]$syn = 69,0,0,40,0,0,64,0,64,6,0,0,10,7,0,2,192,0,2,1,195,81,1,187,0,0,0,1,0,0,0,0,80,2,0,0,0,0,0,0
[byte[]]$ethernet = [byte[]]::new(12) + @(8,0) + $syn
$ethernet[33]=2
$ethernet[35]=82
$records = @((New-EtlFixture $syn),(New-EtlFixture $ethernet),(New-EtlFixture $syn 'Unrelated'))
$seen = Read-EtlProbeEvents (New-EtlReader $records) $tun $protected $bypassed $ports
if ($seen.status -ne 'measured' -or $seen.tunTunnel -ne 1 -or $seen.tunBypass -ne 1 -or
    $seen.records -ne 3 -or $seen.frames -ne 2 -or ($records.closed -contains $false)) { throw 'Event counts' }
$ambiguous = Read-EtlProbeEvents (New-EtlReader (New-EtlFixture $syn -Ambiguous)) $tun $protected $bypassed $ports
if ($ambiguous.status -ne 'unavailable' -or $ambiguous.tunTunnel) { throw 'Ambiguous frame' }
$limited = Read-EtlProbeEvents (New-EtlReader $records) $tun $protected $bypassed $ports -MaxRecords 2
if ($limited.status -ne 'limited') { throw 'Read limit' }
if ((Get-EtlTunEvidence '' $tun $protected $bypassed $ports).status -ne 'unavailable') { throw 'Empty path' }

# Reject bad lengths, fragments, UDP, wrong source/destination or port, and replies.
foreach ($change in @(@(0,68),@(3,41),@(6,32),@(9,17),@(15,3),@(19,4),@(21,82),@(23,80),@(32,64),@(33,18))) {
    $other = $syn.Clone()
    $other[$change[0]] = $change[1]
    if (Get-EtlProbeTarget $other $tun $protected $bypassed $ports) { throw "Accepted malformed SYN at $($change[0])" }
}
$baseline = @{physicalTunnel=1;physicalBypass=1}
$active = @{physicalTunnel=0;physicalBypass=1;tunTunnel=0;tunBypass=0}
$sockets = @{tunnelOnTun=$true;bypassOnTun=$true}
if ((Get-VerifiedRouteVerdict $baseline $active $sockets $seen) -ne 0 -or
    (Get-VerifiedRouteVerdict $baseline $active $sockets $limited) -ne 2 -or
    (Get-VerifiedRouteVerdict $baseline $active $null $seen) -ne 2 -or
    (Get-VerifiedRouteVerdict $baseline $active $sockets $null) -ne 2 -or
    (Get-VerifiedRouteVerdict $null $active $sockets $seen) -ne 2) { throw 'Incomplete controls' }
$active.physicalBypass=0
if ((Get-VerifiedRouteVerdict $baseline $active $sockets $seen) -ne 2) { throw 'Missing direct control' }
$active.physicalTunnel=1
if ((Get-VerifiedRouteVerdict $baseline $active $sockets $seen) -ne 1) { throw 'Leak precedence' }
Write-Host 'PASS 015 ETL synthetic checks'
