# Upgrade the lab snapshot or retest an already verified 1.0.1 installation.
[CmdletBinding()]
param(
    [switch]$VM,
    [ValidateSet('All','DNS','Routes')][string]$Suite = 'All',
    [switch]$RequireDualStack
)
$ErrorActionPreference = 'Stop'
if (!$VM) { throw 'Pass -VM only inside the disposable Hyper-V guest.' }

$LabRoot = [IO.Path]::GetFullPath([IO.Path]::Combine($PSScriptRoot, '..', '..'))
$runner = [IO.Path]::Combine($PSScriptRoot, 'run-008.ps1')
$kit = [IO.Path]::Combine($PSScriptRoot, 'Candidate-1.0.1.zip')
$options = @(
    '-NoProfile', '-NonInteractive', '-ExecutionPolicy', 'Bypass', '-File', $runner,
    '-VM', '-Phase', 'Candidate', '-LabRoot', $LabRoot, '-Suite', $Suite,
    '-CandidateKitPath', $kit, '-ExpectedVersion', '1.0.1',
    '-KitSha256', '63D1334588A81FCC53F812839B8C6B45C70CD61EF3A0547443580EEEEF4F120E'
)
if ($RequireDualStack) { $options += '-RequireDualStack' }
$start = [Diagnostics.ProcessStartInfo]::new()
$start.FileName = [IO.Path]::Combine($PSHOME, 'powershell.exe')
$start.UseShellExecute = $false
$start.Arguments = ($options | ForEach-Object { '"' + $_ + '"' }) -join ' '
$child = [Diagnostics.Process]::Start($start)
try {
    if (!$child.WaitForExit(5400000)) { throw 'RUNNER_TIMEOUT_RESTORE_VM_SNAPSHOT' }
    $code = $child.ExitCode
} finally { $child.Dispose() }
exit $code
