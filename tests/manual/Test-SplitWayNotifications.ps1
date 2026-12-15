# Compatibility entry point for the original checkout command. Never drive a live VPN on the host.
[CmdletBinding()]
param(
    [ValidateSet('All','Auto','Manual','Build')][string]$Mode='All',
    [string]$ProjectRoot,
    [switch]$UseExistingDist
)
$ErrorActionPreference='Stop'
if (!$ProjectRoot) { $ProjectRoot=[IO.Path]::GetFullPath([IO.Path]::Combine($PSScriptRoot,'..','..')) }
$dir=[IO.Path]::Combine($ProjectRoot,'tests','lab')
$lab='\\tsclient\D\Projects\Vibecoded\CustomVPNClient-lab'
if ($Mode -eq 'Build') {
    $out=[IO.Path]::Combine($ProjectRoot,'tools','lab',('012-'+[guid]::NewGuid().ToString('N')))
    & "$dir\prepare-012.ps1" -OutputDirectory $out -UseExistingDist:$UseExistingDist
    Write-Host "Prepared lab kit: $out"
    exit 0
}
if ($Mode -in 'Manual','All') {
    $flags=if ($Mode -eq 'Manual') {'-Interactive'} else {'-NonInteractive'}
    $shell=if ($Mode -eq 'Manual') {''} else {$flags}
    $extra=if ($Mode -eq 'Manual') {$flags} else {''}
    Write-Host 'Run inside the ready Windows 11 guest, on the signed-in desktop. An elevated shell uses Explorer for the test.'
    Write-Host "powershell.exe -NoProfile $shell -ExecutionPolicy Bypass -File '$lab\run\012\run-012.ps1' -VM -LabRoot '$lab' $extra"
    if ($Mode -eq 'Manual') { exit 2 }
}
& powershell.exe -NoProfile -NonInteractive -ExecutionPolicy Bypass -File "$dir\run-012.ps1" -Development
$rc=$LASTEXITCODE
exit $rc
