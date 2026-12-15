$ErrorActionPreference = 'Stop'
foreach ($file in Get-ChildItem "$PSScriptRoot\*-013.ps1") {
    $errors = $null
    [void][Management.Automation.Language.Parser]::ParseFile($file.FullName,[ref]$null,[ref]$errors)
    if ($errors) {throw "$errors"}
}
. "$PSScriptRoot\run-013.ps1"
$ok = '<output>pass:legacy,manual403,retry,background,english,limit,unknown,tls,form,input,add,addRU:addRU</output>'
$diag = "loaded=true`nedgeExit=0`nprofile=pass`n"
if ((Read-Observation ui ($diag + $ok) 0).code -ne 0) {throw 'pass'}
if ((Read-Observation ui ($ok + "`nprofile=fail") 0).code -ne 1) {throw 'cleanup failure'}
if ((Read-Observation ui ("profile=pass`n" + $ok) 0).code -ne 2) {throw 'missing browser exit'}
if ((Read-Observation ui '<output>fail:legacy:manual403</output>' 0).code -ne 1) {throw 'failure'}
if ((Read-Observation ui $diag 0).code -ne 2) {throw 'missing'}
if ((Read-Observation ui $ok 1).code -ne 1) {throw 'exit'}
$lines = ($cases | ForEach-Object {"--- PASS: $_ (0.01s)"}) -join [Environment]::NewLine
if ((Read-Observation go $lines 0).code -ne 0) {throw 'Go pass'}
if ((Read-Observation go 'PASS' 0).code -ne 2) {throw 'Go missing'}
if ((Read-Observation go $lines 1).code -ne 1) {throw 'Go failure'}
Write-Output "013 fixtures passed on $($PSVersionTable.PSVersion)"
