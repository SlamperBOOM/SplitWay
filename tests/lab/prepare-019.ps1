# Host only. Build the isolated notification probe without starting the client or any service.
[CmdletBinding()]
param(
    [Parameter(Mandatory=$true)][string]$OutputDirectory,
    [switch]$Offline
)
$ErrorActionPreference = 'Stop'
$root = [IO.Path]::GetFullPath([IO.Path]::Combine($PSScriptRoot, '..', '..'))
$main = "$root\cmd\vpnui\main.go"
$driver = "$PSScriptRoot\driver-019.go.in"
$version = '1.3.0-lab.019'

function Get-ProbeHash([string]$Path) {
    $stream = [IO.File]::OpenRead($Path)
    try {
        $hash = [Security.Cryptography.SHA256]::Create()
        try { [BitConverter]::ToString($hash.ComputeHash($stream)).Replace('-', '') }
        finally { $hash.Dispose() }
    } finally { $stream.Dispose() }
}

if ($OutputDirectory -notmatch '^(?:[A-Za-z]:[\\/]|\\\\[^\\/]+\\[^\\/]+\\)') {
    throw 'OutputDirectory must be an absolute path.'
}
$out = [IO.Path]::GetFullPath($OutputDirectory)
if ([IO.Directory]::Exists($out) -or [IO.File]::Exists($out)) { throw 'Use an unused output directory.' }
if (![IO.File]::Exists($main) -or ![IO.File]::Exists($driver)) { throw 'Missing main.go or driver-019.go.in.' }
$driverHash = Get-ProbeHash $driver
$exe = "$out\splitway-notify-019.exe"
$overlay = "$out\overlay.json"
$work = $null
$start = New-Object Diagnostics.ProcessStartInfo
$start.FileName = 'go.exe'
$start.UseShellExecute = $false
$start.WorkingDirectory = $root
$start.Arguments = 'build -buildvcs=false -overlay="{0}" "-ldflags=-X main.clientVersion={1}" -o "{2}" ./cmd/vpnui' -f $overlay,$version,$exe

[void][IO.Directory]::CreateDirectory($out)
try {
    $mapping = @{ Replace = @{ $main = $driver } } | ConvertTo-Json -Compress
    [IO.File]::WriteAllText($overlay, $mapping)
    if ($Offline) {
        # Keep the workspace beside vendor so relative use and replace directives stay valid.
        $kit = "$root\tools\lab\015-go"
        if (![IO.File]::Exists("$kit\vendor\modules.txt")) { throw 'Missing offline Go vendor tree.' }
        $template = [IO.File]::ReadAllText("$kit\go.work")
        $work = "$kit\notify-019-$([guid]::NewGuid().ToString('N')).work"
        [IO.File]::WriteAllText($work, $template.Replace('go 1.27.1', 'go 1.27.5'))
        $temp = "$root\bin\test-temp"
        [void][IO.Directory]::CreateDirectory($temp)
        $envs = $start.EnvironmentVariables
        $envs['GOWORK'] = $work
        $envs['GOFLAGS'] = '-mod=vendor'
        $envs['GOTOOLCHAIN'] = 'local'
        $envs['GOPROXY'] = 'off'
        $envs['TEMP'] = $temp
        $envs['TMP'] = $temp
    }
    $process = [Diagnostics.Process]::Start($start)
    try {
        if (!$process.WaitForExit(600000)) {
            $process.Kill()
            if (!$process.WaitForExit(5000)) { throw 'go.exe did not stop after the build timeout.' }
            throw 'go.exe build timed out after 600 seconds.'
        }
        if ($process.ExitCode -ne 0) { throw "go.exe build failed with code $($process.ExitCode)." }
    } finally { $process.Dispose() }
} finally {
    [IO.File]::Delete($overlay)
    if ($work) {
        [IO.File]::Delete("$work.sum")
        [IO.File]::Delete($work)
    }
}

if ((Get-ProbeHash $driver) -ne $driverHash) { throw 'The probe driver changed during the build.' }
if (![IO.File]::Exists($exe) -or ([IO.FileInfo]::new($exe)).Length -eq 0) { throw 'Missing or empty probe executable.' }
foreach ($name in 'run-019.ps1', 'test-019.ps1') {
    $source = "$PSScriptRoot\$name"
    [IO.File]::Copy($source, "$out\$name")
    if ((Get-ProbeHash $source) -ne (Get-ProbeHash "$out\$name")) { throw "Hash mismatch for $name." }
}
$build = [ordered]@{
    feature = '019'
    version = $version
    probeSha256 = (Get-ProbeHash $exe)
    driverSha256 = $driverHash
    runnerSha256 = (Get-ProbeHash "$out\run-019.ps1")
}
[IO.File]::WriteAllText("$out\build.json", ($build | ConvertTo-Json))
Write-Host "Ready $exe SHA256=$($build.probeSha256)"
# When staging the complete kit in a fresh lab, print the guest invocation.
if ($out.TrimEnd('\') -match '^([A-Za-z]):(\\.+)\\run\\019$') {
    $lab = "\\tsclient\$($Matches[1])$($Matches[2])".Replace("'", "''")
    Write-Host "powershell.exe -NoProfile -NonInteractive -ExecutionPolicy Bypass -File '$lab\run\019\run-019.ps1' -VM -LabRoot '$lab' -ProbePath '$lab\run\019\splitway-notify-019.exe'"
}
