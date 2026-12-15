# Host only. run-012.ps1 supplies one fresh results directory per run.
[CmdletBinding()]
param([string]$ResultsDirectory)

$ErrorActionPreference = 'Stop'
if (!$ResultsDirectory -or ![IO.Directory]::Exists($ResultsDirectory)) {
    Write-Error 'Expected an existing per-run -ResultsDirectory.' -ErrorAction Continue
    exit 1
}
$root = [IO.Path]::GetFullPath([IO.Path]::Combine($PSScriptRoot, '..', '..'))
$report = [ordered]@{
    mode='development'; suite='T011'; build=[ordered]@{}; checks=@()
    result='incomplete'; exitCode=2
}

function Get-TestEvidence([string]$OutputText) {
    $expected = @(
        'TestConnectionNoteReadiness','TestConnectionNoteFocus','TestConnectionNotesAfterLinkUp','TestConnectionNoteDelivery',
        'TestConnectionNotifications','TestConnectionNotifications/normal_connect',
        'TestConnectionNotifications/user_disconnect','TestNotification','TestNotificationRussian',
        'TestFailoverNote','TestTranslationTables','TestSnapshotFollowsStateEvents'
    )
    $passed = @()
    $failures = @()
    $packages = 0
    foreach ($line in ($OutputText -split '\r?\n')) {
        if ($line -notmatch '"Action"\s*:\s*"(pass|fail)"') { continue }
        $event = ConvertFrom-Json -InputObject $line
        if ($event.Action -eq 'fail') {
            # Never include subtest labels, process output, paths or failure messages.
            $name = if ($event.Test -cmatch '^Test[A-Za-z0-9_]+$') { $event.Test } else { 'test-or-package' }
            $failures += $name
        } elseif ($event.Action -eq 'pass') {
            if (!$event.Test) { $packages++ }
            if ($event.Package -ceq 'splitway/cmd/vpnui' -and $event.Test -cin $expected) {
                $passed += $event.Test
            }
        }
    }
    return [ordered]@{
        passedPackages=$packages; notificationChecks=$passed
        missing=@($expected | Where-Object { $_ -cnotin $passed })
        failed=@($failures | Select-Object -Unique)
    }
}

function Invoke-HostCheck([string]$Name, [string]$File, [string]$Arguments) {
    $step = [ordered]@{
        name=$Name; result='fail'; exitCode=1; nativeExitCode=$null; reason='TOOL_START'
    }
    $timer = [Diagnostics.Stopwatch]::StartNew()
    $proc = $null
    try {
        $info = New-Object Diagnostics.ProcessStartInfo
        $info.FileName = $File
        $info.Arguments = $Arguments
        $info.WorkingDirectory = $root
        $info.UseShellExecute = $false
        $info.RedirectStandardInput = $true
        $info.RedirectStandardOutput = $true
        $info.RedirectStandardError = $true
        $proc = [Diagnostics.Process]::Start($info)
        $step.reason = 'TOOL_EXECUTION'
        $proc.StandardInput.Close()
        $stdout = $proc.StandardOutput.ReadToEndAsync()
        $stderr = $proc.StandardError.ReadToEndAsync()
        if (!$proc.WaitForExit(600000)) {
            $step.reason = 'TIMEOUT'
            return
        }
        $step.nativeExitCode = $proc.ExitCode
        if (!$stdout.Wait(5000) -or !$stderr.Wait(5000)) { $step.reason='OUTPUT_TIMEOUT'; return }
        if ($Name -eq 'test') {
            $step.reason = 'INVALID_TEST_RESULTS'
            $step.evidence = Get-TestEvidence $stdout.Result
        }
        if ($step.nativeExitCode -ne 0) { $step.reason='NATIVE_EXIT'; return }
        if ($Name -eq 'test') {
            if ($step.evidence.failed.Count) { $step.reason='TEST_FAILURE'; return }
            if (!$step.evidence.passedPackages -or $step.evidence.missing.Count) {
                $step.result='incomplete'; $step.exitCode=2; $step.reason='MISSING_TEST_PASSES'
                return
            }
        }
        $step.result='pass'; $step.exitCode=0; $step.reason='OK'
    } catch {
        # The reason identifies the last operation without exposing command output.
    } finally {
        if ($proc) {
            if (!$proc.HasExited) {
                $step.cleanup = 'fail'
                try {
                    $stop = [Diagnostics.Process]::Start("$env:SystemRoot\System32\taskkill.exe", "/T /F /PID $($proc.Id)")
                    try {
                        if ($stop.WaitForExit(5000) -and $stop.ExitCode -eq 0 -and $proc.WaitForExit(5000)) {
                            $step.cleanup = 'pass'
                        }
                    } finally {
                        if (!$stop.HasExited) { $stop.Kill() }
                        $stop.Dispose()
                    }
                } catch { $step.reason='PROCESS_CLEANUP' }
                if (!$proc.HasExited) { $proc.Kill() }
            }
            $proc.Dispose()
        }
        $step.elapsedMs = $timer.ElapsedMilliseconds
        $report.checks += $step
        $report.result = $step.result
        $report.exitCode = $step.exitCode
        [IO.File]::WriteAllText([IO.Path]::Combine($ResultsDirectory,"dev-$Name.log"), ($step | ConvertTo-Json -Depth 6))
        Write-Host "$Name $($step.result) $($step.reason)"
    }
}

try {
    $hash = [Security.Cryptography.SHA256]::Create()
    try {
        foreach ($file in 'main.go','cache.go','service.go','notify.go','notify_test.go','i18n.go') {
            $bytes = [IO.File]::ReadAllBytes([IO.Path]::Combine($root,'cmd','vpnui',$file))
            $report.build[$file] = [BitConverter]::ToString($hash.ComputeHash($bytes)).Replace('-','')
        }
    } finally { $hash.Dispose() }
    Invoke-HostCheck vet 'go.exe' 'vet ./...'
    if ($report.exitCode -eq 0) { Invoke-HostCheck lint 'golangci-lint.exe' 'run' }
    if ($report.exitCode -eq 0) { Invoke-HostCheck test 'go.exe' 'test -count=1 -json ./...' }
} catch {
    $report.result='fail'; $report.exitCode=1
    $report.checks += @{name='host'; result='fail'; exitCode=1; reason='CHECKOUT_OR_IO'}
} finally {
    [IO.File]::WriteAllText([IO.Path]::Combine($ResultsDirectory,'dev.json'), ($report | ConvertTo-Json -Depth 8))
}
exit $report.exitCode
