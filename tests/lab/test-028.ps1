# Host-safe PowerShell 5.1 regression test. No executable, WMI or GUI access.
$ErrorActionPreference = 'Stop'
. "$PSScriptRoot\check-028.ps1"

$names = foreach ($group in $tests028.Values) { $group }
$options = Get-Options028
if ($options -cnotmatch '^-lab028 -test.v -test.timeout=120s -test.run=(.+)$') { throw 'INVALID_ARGUMENTS' }
$selection = $Matches[1]
foreach ($test in $names) {
    if ($test -cnotmatch $selection) { throw 'TEST_NOT_SELECTED' }
}
if ($names.Count -ne 14 -or 'TestReleaseOther' -cmatch $selection -or 'TestLab028DesktopExtra' -cmatch $selection) {
    throw 'UNEXPECTED_SELECTION'
}
$lines = foreach ($group in $steps028.Values) { foreach ($step in $group) { "LAB028 $step" } }
$lines += foreach ($test in $names) { "--- PASS: $test (0.01s)" }
$lines += 'PASS'
$good = $lines -join [Environment]::NewLine
$report = Get-Report028 'synthetic' $good 0 $true
if ($report.exitCode -ne 0 -or $report.result -cne 'pass' -or $report.checks.Count -ne 8 -or
    $report.run -cne 'synthetic' -or $report.suite -cne '028' -or !$report.cleanup) { throw 'EXPECTED_PASS' }
function Assert-Code028($Log,$Native,$Clean,$Expected) {
    $outcome = Get-Report028 'synthetic' $Log $Native $Clean
    if ($outcome.exitCode -ne $Expected) { throw "EXPECTED_$Expected" }
}
Assert-Code028 $good 1 $true 1
Assert-Code028 $good $null $true 1
Assert-Code028 $good 2 $true 1
Assert-Code028 $good 0 $false 1
Assert-Code028 '' $null $true 1
Assert-Code028 ($good.Replace('LAB028 cancelled','')) 0 $true 2
Assert-Code028 'PASS' 0 $true 2
Assert-Code028 ($good.Replace('PASS: TestReleaseReminders','FAIL: TestReleaseReminders')) 0 $true 1
Assert-Code028 ($good.Replace('LAB028 hidden','LAB028 skipped')) 0 $true 2
Assert-Code028 ($good.Replace('TestReleaseSkipAcrossRestart','TestUnrelated')) 0 $true 2
Assert-Code028 ($good + [Environment]::NewLine + 'LAB028 visible') 0 $true 2
$polluted = $good + [Environment]::NewLine + 'LAB028 unexpected-private-data'
$exported = Get-Report028 'synthetic' $polluted 0 $true | ConvertTo-Json -Depth 6
if ($exported.Contains('private-data')) { throw 'UNFILTERED_EVIDENCE' }
Write-Host '028 host: PASS (selection and synthetic evidence only)'
