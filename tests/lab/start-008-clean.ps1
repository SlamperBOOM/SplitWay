# Use in the disposable standalone Windows 11 guest, from elevated PowerShell.
[CmdletBinding()]
param(
    [switch]$VM,
    [ValidatePattern('^\d{8}T\d{9}Z-[0-9a-f]{8}$')][string]$ResumeRun,
    [ValidateSet('dns','004','Failover','Subscription','Proxy')][string]$Only
)
$ErrorActionPreference = 'Stop'
if (!$VM) { throw 'Pass -VM only inside the disposable Hyper-V guest.' }
$lab = [IO.Path]::GetFullPath([IO.Path]::Combine($PSScriptRoot, '..', '..'))
$runner = [IO.Path]::Combine($PSScriptRoot, 'run-008.ps1')
$setup = [IO.Path]::Combine($PSScriptRoot, 'SplitwaySetup.exe')
$options = @('-NoProfile','-NonInteractive','-ExecutionPolicy','Bypass','-File',$runner,
    '-VM','-Phase','Candidate','-ExpectedVersion','1.0.1','-LabRoot',$lab)
if ($ResumeRun) {
    $options += @('-ResumeRun',$ResumeRun)
    if ($Only) { $options += @('-Only',$Only) }
} elseif ($Only) { throw 'RESUME_RUN_REQUIRED' }
else { $options += @('-InstallerPath',$setup) }
$start = [Diagnostics.ProcessStartInfo]::new()
$start.FileName = [IO.Path]::Combine($PSHOME, 'powershell.exe')
$start.UseShellExecute = $false
$start.Arguments = ($options | ForEach-Object { '"' + $_ + '"' }) -join ' '
$child = [Diagnostics.Process]::Start($start)
try {
    if (!$child.WaitForExit(14400000)) { throw 'RUNNER_STILL_ACTIVE_DO_NOT_RETRY_RESTORE_VM_SNAPSHOT' }
    $code = $child.ExitCode
} finally { $child.Dispose() }
exit $code
