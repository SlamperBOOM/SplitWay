# Windows host, ordinary user. Run the full Go suite outside the Windows MCP
# AppContainer. Save only package outcomes and top-level test names, never stdout.
[CmdletBinding()]
param([switch]$Offline)
$ErrorActionPreference = 'Stop'
$root = [IO.Path]::GetFullPath("$PSScriptRoot\..\..")
$stamp = [datetime]::UtcNow.ToString('yyyyMMddTHHmmssfffZ') + '-' + [guid]::NewGuid().ToString('N').Substring(0,8)
$out = "$PSScriptRoot\runs\015-host\$stamp"
[void][IO.Directory]::CreateDirectory($out)
$report = [ordered]@{run=$stamp;suite='015-host';offline=[bool]$Offline;result='incomplete';packages=@{};failed=@();skipped=@()}
$exit = 2
try {
    $psi = [Diagnostics.ProcessStartInfo]::new('go.exe','test -count=1 -json -timeout=3m ./...')
    $psi.WorkingDirectory = $root
    $psi.UseShellExecute = $false
    $psi.RedirectStandardOutput = $true
    $psi.EnvironmentVariables['GOWORK'] = 'off'
    $psi.EnvironmentVariables['GOFLAGS'] = '-mod=readonly'
    if ($Offline) {
        $workspace = "$root\tools\lab\015-go"
        if (![IO.File]::Exists("$workspace\go.work") -or ![IO.File]::Exists("$workspace\vendor\modules.txt")) {
            throw 'Missing local vendor workspace. Run without -Offline to use the standard module cache.'
        }
        $psi.EnvironmentVariables['GOWORK'] = "$workspace\go.work"
        $psi.EnvironmentVariables['GOFLAGS'] = '-mod=vendor'
        $psi.EnvironmentVariables['GOPROXY'] = 'off'
        $psi.EnvironmentVariables['GOTOOLCHAIN'] = 'local'
    }
    $proc = [Diagnostics.Process]::Start($psi)
    try {
        $data = $proc.StandardOutput.ReadToEndAsync()
        if (!$proc.WaitForExit(600000)) {
            $proc.Kill()
            throw 'Go tests timed out. Check for any remaining test processes.'
        }
        $report.goExitCode = $proc.ExitCode
        if (!$data.Wait(5000)) { throw 'Go output timed out.' }
        $lines = $data.Result.Split([char]10)
    } finally { $proc.Dispose() }
    foreach ($line in $lines) {
        if (!$line -or $line -notmatch '"Action"\s*:\s*"(pass|skip|fail)"') { continue }
        $item = $line | ConvertFrom-Json
        if ($item.Package -notmatch '^splitway/[\w./-]+$') { continue }
        if (!$item.Test) {
            $report.packages[$item.Package]=$item.Action
            Write-Host "$($item.Action) $($item.Package)"
        } elseif ($item.Test -cmatch '^Test[A-Za-z0-9_]+$') {
            if ($item.Action -eq 'fail') { $report.failed += "$($item.Package)/$($item.Test)" }
            if ($item.Action -eq 'skip') { $report.skipped += "$($item.Package)/$($item.Test)" }
        }
    }
    if ($report.goExitCode -ne 0 -or $report.failed.Count -or $report.packages.Values -contains 'fail') {
        $exit = 1
    } elseif ($report.packages.Count -and !(@('splitway/cmd/vpnui','splitway/cmd/vpnsvc','splitway/internal/ipc',
        'splitway/internal/profile','splitway/internal/subscription','splitway/tests/contract','splitway/tests/integration') |
        Where-Object { $report.packages[$_] -ne 'pass' })) { $exit = 0 }
} finally {
    $report.result = @('pass','fail','incomplete')[$exit]
    $report.exitCode = $exit
    [IO.File]::WriteAllText("$out\report.json",($report | ConvertTo-Json -Depth 4))
    Write-Host "$($report.result) $out\report.json"
}
exit $exit
