# Windows PowerShell 5.1. No guest launch, toast delivery, registry or service calls.
[CmdletBinding()]
param([string]$ProbeDirectory)
$ErrorActionPreference = 'Stop'
$runner = [IO.File]::ReadAllText("$PSScriptRoot\run-019.ps1")
. ([scriptblock]::Create($runner))

function Assert-Code019($Actual, [int]$Expected, [string]$Case) {
    if ($Actual -isnot [int] -or $Actual -ne $Expected) {
        throw "$Case expected exit $Expected, got '$Actual'."
    }
}

function New-Evidence019([string]$AppId) {
    $names = 'legacy control baseline persist filtered failure reset focus background all-filtered master blocked manual failover available ready'.Split(' ')
    $mode = '-fixture'
    if ($AppId) {
        $mode = '-desktop'
        $names = @('startup') + $names + @('shutdown')
    }
    $names = @('com') + $names
    [pscustomobject]@{
        version = '1.3.0-lab.019'; mode = $mode; id = $AppId; submitted = 8; attempts = 8
        checks = @($names | ForEach-Object { [pscustomobject]@{ name = $_; passed = $true } })
    }
}

$fixture = New-Evidence019 ''
$appId = 'Splitway.Lab019.' + [guid]::NewGuid().ToString('N')
$desktop = New-Evidence019 $appId
Assert-Code019 (Get-EvidenceCode $fixture '-fixture' '' 0) 0 'fixture'
Assert-Code019 (Get-EvidenceCode $desktop '-desktop' $appId 0) 0 'desktop'
Assert-Code019 (Get-EvidenceCode $null '-fixture' '' 0) 2 'no evidence'
Assert-Code019 (Get-EvidenceCode $fixture '-fixture' '' 1) 1 'native failure'
Assert-Code019 (Get-EvidenceCode $fixture '-desktop' $appId 0) 1 'wrong mode'
Assert-Code019 (Get-EvidenceCode $desktop '-desktop' ($appId + '0') 0) 1 'stale identity'
$desktop.checks = $desktop.checks[0..17]
Assert-Code019 (Get-EvidenceCode $desktop '-desktop' $appId 0) 2 'missing shutdown'
$fixture.checks = @($fixture.checks | Where-Object { $_.name -ne 'focus' })
Assert-Code019 (Get-EvidenceCode $fixture '-fixture' '' 0) 2 'missing focus'
$fixture = New-Evidence019 ''
$fixture.checks = @($fixture.checks | Where-Object { $_.name -ne 'com' })
Assert-Code019 (Get-EvidenceCode $fixture '-fixture' '' 0) 2 'missing COM evidence'
$fixture = New-Evidence019 ''
$fixture.checks[0].passed = $false
Assert-Code019 (Get-EvidenceCode $fixture '-fixture' '' 0) 1 'COM failure'
$fixture = New-Evidence019 ''
$fixture | Add-Member NoteProperty nativeCode '0x80010106'
Assert-Code019 (Get-EvidenceCode $fixture '-fixture' '' 0) 1 'unexpected native error'
$fixture = New-Evidence019 ''
$fixture.checks[2].passed = $false
Assert-Code019 (Get-EvidenceCode $fixture '-fixture' '' 0) 1 'failed control'
$fixture = New-Evidence019 ''
$fixture.checks += $fixture.checks[0]
Assert-Code019 (Get-EvidenceCode $fixture '-fixture' '' 0) 1 'duplicate check'
$fixture = New-Evidence019 ''
$fixture.attempts++
Assert-Code019 (Get-EvidenceCode $fixture '-fixture' '' 0) 1 'extra attempt'
$fixture = New-Evidence019 ''
$fixture.version = '1.2.0'
Assert-Code019 (Get-EvidenceCode $fixture '-fixture' '' 0) 1 'wrong version'

function New-Toast019($Toast, [string]$Version = '1.1.0', [string]$Id = $Toast.id) {
    $payload = @{ id = $Id; title = $Toast.title; body = 'Fixture body' }
    if ($Id -eq 'cvpn-update') { $payload.data = @{ version = $Version } }
    ConvertTo-ToastXml019 $payload
}

function ConvertTo-ToastXml019($Payload) {
    $json = @{ payload = $Payload } | ConvertTo-Json -Compress -Depth 6
    $launch = [Convert]::ToBase64String([Text.Encoding]::UTF8.GetBytes($json))
    $title = [Security.SecurityElement]::Escape($Payload.title)
    $body = if ($Payload.body) { '<text>' + [Security.SecurityElement]::Escape($Payload.body) + '</text>' } else { '' }
    '<toast launch="{0}"><visual><binding template="ToastGeneric"><text>{1}</text>{2}</binding></visual></toast>' -f $launch,$title,$body
}

$expected = @(Get-ExpectedToasts)
if ($expected.Count -ne 8) { throw 'Expected eight toast definitions.' }
$xml = @($expected | ForEach-Object { New-Toast019 $_ })
Assert-Code019 (Get-HistoryCode $xml) 0 'complete history'
Assert-Code019 (Get-HistoryCode @('<invalid/>')) 1 'malformed toast'
Assert-Code019 (Get-HistoryCode $xml[7..0]) 0 'reverse order'
Assert-Code019 (Get-HistoryCode @()) 2 'empty history'
Assert-Code019 (Get-HistoryCode $xml[0..6]) 2 'partial history'
Assert-Code019 (Get-HistoryCode ($xml + @($xml[0]))) 1 'extra toast'
Assert-Code019 (Get-HistoryCode ($xml[0..6] + @($xml[0]))) 1 'duplicate toast'
$wrong = $xml.Clone()
$wrong[0] = $wrong[0].Replace('Fixture body', 'Wrong body')
Assert-Code019 (Get-HistoryCode $wrong) 1 'display and payload differ'
$wrong[0] = New-Toast019 $expected[0] -Id 'unexpected'
Assert-Code019 (Get-HistoryCode $wrong) 1 'wrong notification ID'
$wrong = $xml.Clone()
$update = @($expected | Where-Object { $_.id -eq 'cvpn-update' })
if ($update.Count -ne 2) { throw 'Expected available and ready toasts.' }
$wrong[[array]::IndexOf($expected, $update[0])] = New-Toast019 $update[0] -Version '1.2.0'
Assert-Code019 (Get-HistoryCode $wrong) 1 'wrong update version'

foreach ($code in 0,1,2) {
    Assert-Code019 (Get-ResultCode $code $true) $code 'clean run'
    Assert-Code019 (Get-ResultCode $code $false) 1 'cleanup failure'
}
$valid = '\\tsclient\D\Lab\run\019\splitway-notify-019.exe'
if (!(Test-ProbePath $valid)) { throw 'Rejected the redirected probe path.' }
foreach ($path in '.\splitway-notify-019.exe','D:\Lab\splitway-notify-019.exe',
    '\\server\D\Lab\splitway-notify-019.exe','\\tsclient\D\Lab\other.exe') {
    if (Test-ProbePath $path) { throw "Accepted an invalid probe path: $path" }
}

# Record registry operations on in-memory keys only. Real HKCU belongs to the guest.
function New-Registry019([bool]$Parent, [bool]$Server, $Value, $Kind='String') {
    $root = [pscustomobject]@{ keys=@{}; writes=0 }
    $key = [pscustomobject]@{ ValueCount=0; SubKeyCount=0 }
    $key | Add-Member ScriptMethod Dispose {}
    $sub = [pscustomobject]@{ ValueCount=[int]($null -ne $Value); SubKeyCount=0; value=$Value; kind=$Kind }
    $sub | Add-Member ScriptMethod Dispose {}
    $sub | Add-Member ScriptMethod GetValueNames { if ($this.ValueCount) { '' } }
    $sub | Add-Member ScriptMethod GetValueKind { $this.kind }
    $sub | Add-Member ScriptMethod GetValue { $this.value }
    $sub | Add-Member ScriptMethod DeleteValue { $this.ValueCount=0; $this.value=$null }
    if ($Parent) { $root.keys['clsid']=$key }
    if ($Server) { $root.keys['clsid\LocalServer32']=$sub }
    $root | Add-Member ScriptMethod OpenSubKey {
        param($Name, $Writable)
        if ($Writable) { $this.writes++ }
        $this.keys[$Name]
    }
    $root | Add-Member ScriptMethod DeleteSubKey { param($Name) $this.writes++; $this.keys.Remove($Name) }
    return $root
}

function Assert-Refused019([scriptblock]$Action, $Reason) {
    try { & $Action } catch {
        if ($_.Exception.Message -ceq $Reason) { return }
        throw
    }
    throw "Expected $Reason."
}

$probe = 'C:\Temp\lab\probe.exe'
foreach ($kind in 'String','ExpandString') {
    $reg = New-Registry019 $true $true '%LOCALAPPDATA%\Other.exe' $kind
    $before = Get-ActivationState $reg 'clsid'
    Remove-DefaultActivation $reg 'clsid' $probe $before
    if (!$before.value -or $reg.writes) { throw 'Existing registration must stay read-only.' }
    $reg.keys['clsid\LocalServer32'].value = 'changed'
    Assert-Refused019 { Remove-DefaultActivation $reg 'clsid' $probe $before } 'ACTIVATOR_CHANGED'
    if ($reg.writes) { throw 'Changed registration must stay read-only.' }
}
foreach ($count in 0,1,2) {
    $initial = New-Registry019 ($count -ge 1) ($count -ge 2) $null
    $before = Get-ActivationState $initial 'clsid'
    $reg = New-Registry019 $true $true $probe
    Remove-DefaultActivation $reg 'clsid' $probe $before
    if ($reg.keys.Count -ne $count -or (Get-ActivationState $reg 'clsid').value) { throw 'Container state changed.' }
    $reg = New-Registry019 $true $true 'foreign'
    Assert-Refused019 { Remove-DefaultActivation $reg 'clsid' $probe $before } 'UNEXPECTED_ACTIVATOR'
    if ($reg.writes) { throw 'Unexpected registration must stay read-only.' }
}
$reg = New-Registry019 $true $true ''
Assert-Refused019 { Get-ActivationState $reg 'clsid' } 'UNSAFE_DEFAULT_ACTIVATOR'
$reg = New-Registry019 $true $true 1 'DWord'
Assert-Refused019 { Get-ActivationState $reg 'clsid' } 'UNSAFE_DEFAULT_ACTIVATOR'
Write-Host '019 registration and cleanup tests passed.'

if ($ProbeDirectory) {
    if ($ProbeDirectory -notmatch '^(?:[A-Za-z]:[\\/]|\\\\[^\\/]+\\[^\\/]+\\)') {
        throw 'ProbeDirectory must be absolute.'
    }
    $kit = [IO.Path]::GetFullPath($ProbeDirectory)
    $exe = "$kit\splitway-notify-019.exe"
    $build = [IO.File]::ReadAllText("$kit\build.json") | ConvertFrom-Json
    $stream = [IO.File]::OpenRead($exe)
    try {
        $hash = Get-Sha256 $exe
        if ($build.feature -ne '019' -or $build.version -ne '1.3.0-lab.019' -or $hash -ne $build.probeSha256) {
            throw 'Unexpected probe build or SHA-256.'
        }
        $dir = "$kit\fixture-$([guid]::NewGuid().ToString('N'))"
        if ([IO.Directory]::Exists($dir)) { throw 'Fixture directory already exists.' }
        [void][IO.Directory]::CreateDirectory($dir)
        try {
            $native = Invoke-NotificationProbe $exe $dir '-fixture' '' ''

            $evidence = [IO.File]::ReadAllText("$dir\evidence.json") | ConvertFrom-Json
            if ($native -ne 0) { throw "Probe failed at $($evidence.nativeStage) with code $($evidence.nativeCode)." }
            Assert-Code019 (Get-EvidenceCode $evidence '-fixture' '' $native) 0 'probe evidence'
            $actual = @($evidence.fixture | ForEach-Object { ConvertTo-ToastXml019 $_ })
            Assert-Code019 (Get-HistoryCode $actual) 0 'messages emitted by the compiled probe'
        } finally { [IO.Directory]::Delete($dir, $true) }
    } finally { $stream.Dispose() }
    Write-Host '019 COM initialization and probe fixture passed.'
}
Write-Host '019 synthetic runner tests passed.'
