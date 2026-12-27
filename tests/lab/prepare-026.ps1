# Windows host. Build the clipboard probe, never run it against the host desktop.
[CmdletBinding()]
param(
    [string]$LabRoot='D:\Projects\Vibecoded\CustomVPNClient-lab',
    [string]$InstalledBuildPath,
    [switch]$CheckOnly
)
$ErrorActionPreference = 'Stop'

function Get-Hash026([string]$Path) {
    $stream = [IO.File]::OpenRead($Path)
    $sha = [Security.Cryptography.SHA256]::Create()
    try { return [BitConverter]::ToString($sha.ComputeHash($stream)).Replace('-','') }
    finally { $sha.Dispose(); $stream.Dispose() }
}

function New-Build026([string]$Source, [string]$Kit, $Existing) {
    $scripts = [ordered]@{}
    foreach ($name in 'run-026.ps1','network-026.ps1','packets-026.ps1','clipboard-026.ps1','state-016.ps1') {
        $path = "$Source\tests\lab\$name"
        if ([IO.File]::GetAttributes($path) -band [IO.FileAttributes]::ReparsePoint) { throw 'SOURCE_LINK' }
        $scripts[$name] = Get-Hash026 $path
        [IO.File]::Copy($path,"$Kit\$name")
        if ((Get-Hash026 "$Kit\$name") -ne $scripts[$name]) { throw 'STAGING_HASH' }
    }
    $engines = [IO.File]::ReadAllText("$Source\engines\engines.lock") | ConvertFrom-Json
    $open = ($engines.engines | Where-Object name -EQ 'openvpn').binaries.'openvpn.exe'
    $core = ($engines.engines | Where-Object name -EQ 'sing-box').binaries.'splitway-core.exe'
    if ($core -ne $Existing.coreSha256 -or $open -notmatch '^[a-f0-9]{64}\z') { throw 'ENGINE_PIN' }
    $record = [ordered]@{
        suite='026'; version=$Existing.version
        serviceSha256=$Existing.serviceSha256; uiSha256=$Existing.uiSha256; helperSha256=$Existing.helperSha256
        coreSha256=$core; openvpnSha256=$open; scripts=$scripts
        probeSha256=(Get-Hash026 "$Kit\probe-026.exe")
        clipboardSourceSha256=(Get-Hash026 "$Source\cmd\vpnui\clipboard_windows.go")
    }
    [IO.File]::WriteAllText("$Kit\build.json",($record | ConvertTo-Json -Depth 4))
}

function Invoke-Host026([string]$File, [string]$Options, [int]$Seconds) {
    $info = [Diagnostics.ProcessStartInfo]::new($File,$Options)
    $info.UseShellExecute = $false
    $info.WorkingDirectory = $repo
    $process = [Diagnostics.Process]::Start($info)
    try {
        if (!$process.WaitForExit($Seconds*1000)) { $process.Kill(); throw 'HOST_TIMEOUT' }
        if ($process.ExitCode -ne 0) { throw "Host command failed with exit $($process.ExitCode)." }
    } finally { $process.Dispose() }
}

if ($PSVersionTable.PSVersion.Major -ne 5 -or $PSVersionTable.PSVersion.Minor -ne 1 -or ![Environment]::Is64BitProcess) {
    throw 'Use 64-bit Windows PowerShell 5.1.'
}
$repo = [IO.Path]::GetFullPath("$PSScriptRoot\..\..")
$ps = "$PSHOME\powershell.exe"
$tests = '-NoProfile -NonInteractive -ExecutionPolicy Bypass -File "{0}\test-026.ps1"' -f $PSScriptRoot
Invoke-Host026 $ps $tests 90
if ($CheckOnly) { return }
if ($LabRoot -notmatch '^[A-Za-z]:\\' -or $LabRoot.Contains("'") -or ![IO.Directory]::Exists($LabRoot)) { throw 'LOCAL_LAB_REQUIRED' }
$LabRoot = [IO.Path]::GetFullPath($LabRoot).TrimEnd('\')
if (!$InstalledBuildPath) { $InstalledBuildPath="$LabRoot\run\027-028\build.json" }
$existing = [IO.File]::ReadAllText($InstalledBuildPath) | ConvertFrom-Json
$work = [IO.Path]::Combine([IO.Path]::GetTempPath(),('SW026-'+[guid]::NewGuid().ToString('N')))
$kit = "$work\kit"
$destination = "$LabRoot\run\026"
[void][IO.Directory]::CreateDirectory($kit)
try {
    $overlay = @{Replace=@{'cmd/vpnui/probe_026_test.go'='tests/lab/probe-026.go.in'}}
    [IO.File]::WriteAllText("$work\overlay.json",($overlay | ConvertTo-Json))
    $flags = 'test -c -trimpath "-ldflags=-s -w" "-overlay={0}\overlay.json" -o "{1}\probe-026.exe" ./cmd/vpnui' -f $work,$kit
    Invoke-Host026 'go.exe' $flags 900
    Invoke-Host026 "$kit\probe-026.exe" '-test.run=^Test(Lab026Fixtures|SharedClipboardPublish|ShareConsent|ShareQRReview|ShareApprovedExport)$ -test.timeout=30s' 45
    New-Build026 $repo $kit $existing
    Invoke-Host026 $ps ($tests + ' -StagedDirectory "' + $kit + '"') 90
    foreach ($dir in "$LabRoot\run",$destination) {
        [void][IO.Directory]::CreateDirectory($dir)
        if ([IO.File]::GetAttributes($dir) -band [IO.FileAttributes]::ReparsePoint) { throw 'OUTPUT_LINK' }
    }
    # Publish the manifest last. Never replace previous runs or lab inputs.
    foreach ($name in 'run-026.ps1','network-026.ps1','packets-026.ps1','clipboard-026.ps1','state-016.ps1','probe-026.exe','build.json') {
        $dest = "$destination\$name"
        if ([IO.File]::Exists($dest) -and ([IO.File]::GetAttributes($dest) -band [IO.FileAttributes]::ReparsePoint)) {
            throw 'OUTPUT_LINK'
        }
        [IO.File]::Copy("$kit\$name",$dest,$true)
    }
    Invoke-Host026 $ps ($tests + ' -StagedDirectory "' + $destination + '"') 90
} finally { [IO.Directory]::Delete($work,$true) }
$unc = '\\tsclient\' + $LabRoot.Remove(1,1)
Write-Host "Ready for the VM with verified Splitway $($existing.version) installed."
Write-Host "powershell.exe -NoProfile -NonInteractive -ExecutionPolicy Bypass -File '$unc\run\026\run-026.ps1' -VM -UseInstalled -LabRoot '$unc'"
