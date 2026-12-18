# Windows PowerShell 5.1, elevated in a standalone disposable Hyper-V guest.
[CmdletBinding(DefaultParameterSetName='Install')]
param(
    [switch]$VM,
    [Parameter(Mandatory)][string]$LabRoot,
    [Parameter(Mandatory,ParameterSetName='Install')][string]$InstallerPath,
    [Parameter(Mandatory,ParameterSetName='Retest')][switch]$UseInstalled,
    [Parameter(ParameterSetName='Retest')][switch]$StartIfStopped,
    [Parameter(ParameterSetName='Retest')][ValidateSet('vless','vmess','trojan','shadowsocks','hysteria2')][string]$RouteProtocol
)
$ErrorActionPreference = 'Stop'
$LabRoot = $LabRoot.TrimEnd('\')
if (!$VM -or $LabRoot -notmatch '^\\\\tsclient\\[A-Za-z]\\' -or $LabRoot -match '["\r\n]' -or
    [IO.Path]::GetFullPath("$LabRoot\run\015-r3") -ne $PSScriptRoot) { throw 'Use -VM from the staged UNC kit.' }
if (!$UseInstalled -and $InstallerPath -ne "$PSScriptRoot\SplitwaySetup.exe") { throw 'Use the staged SplitwaySetup.exe.' }

# The shared runner owns installation, capture, cleanup and the single report.
$start = [Diagnostics.ProcessStartInfo]::new()
$start.FileName = "$PSHOME\powershell.exe"
$start.UseShellExecute = $false
$start.Arguments = '-NoProfile -NonInteractive -ExecutionPolicy Bypass -File "{0}\run-011-client.ps1" -Sharing015 -VM -LabRoot "{1}" -InputKind Subscription' -f $PSScriptRoot,$LabRoot
if ($UseInstalled) {
    $start.Arguments += ' -UseInstalled'
    if ($StartIfStopped) { $start.Arguments += ' -StartIfStopped' }
    if ($RouteProtocol) { $start.Arguments += ' -RouteProtocol ' + $RouteProtocol }
}
else { $start.Arguments += ' -InstallerPath "' + $InstallerPath + '"' }
$child = [Diagnostics.Process]::Start($start)
try {
    if (!$child.WaitForExit(1800000)) {
        # The runner has its own deadlines and must finish its finally block.
        throw 'Runner timed out. Check the guest, pktmon status and cleanup before another run.'
    }
    $code = $child.ExitCode
} finally { $child.Dispose() }
exit $code
