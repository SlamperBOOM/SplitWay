# Windows host, standard user. Only synthetic stores, in-process IPC and fake senders.
# Use -Offline for the prepared vendor tree. Both modes forbid dependency downloads.
[CmdletBinding()]
param([switch]$Offline)
$ErrorActionPreference = 'Stop'
$root = [IO.Path]::GetFullPath("$PSScriptRoot\..\..")
$id = [datetime]::UtcNow.ToString('yyyyMMddTHHmmssfffZ') + '-' + [guid]::NewGuid().ToString('N').Substring(0,8)
$out = "$PSScriptRoot\runs\$id"
[void][IO.Directory]::CreateDirectory($out)
$required = [ordered]@{
    'cmd/vpnui' = @(
        'TestNotificationCenterKeepsWindowEvents', 'TestNotificationCenterTrayFailure',
        'TestNotificationCenterReleaseRetry', 'TestNotificationCenterLatestOffer',
        'TestConnectionNoteReadiness', 'TestConnectionNotesAfterLinkUp', 'TestConnectionNoteDelivery',
        'TestConnectionNoteFocus', 'TestNotification', 'TestConnectionNotifications',
        'TestNotificationRussian', 'TestFailoverNote', 'TestTrayDuringDisconnect',
        'TestNotificationCategoriesAfterRestart', 'TestNotificationCategoryIsolation',
        'TestSampleNotificationPermissions', 'TestReleaseNotificationActivation', 'TestReleaseNotificationFilter'
    )
    'internal/store' = @('TestSettingsDefaultsAndUpdate', 'TestSettingsV1DocumentGetsNewDefaults')
    'tests/contract' = @('TestNotificationPreferences')
    'internal/backup' = @('TestRestoreRestartPreservesLocalPreferences')
}
$report = [ordered]@{
    run = $id; suite = '019-core'; mode = 'host'; offline = [bool]$Offline
    scope = 'Notification policy, dispatch, IPC settings, restart, backup and release activation'
    excluded = @('Installed service', 'GUI', 'Windows delivery', 'Live VPN')
    sourceSha256 = $null; goExitCode = $null; checks = [ordered]@{}; packages = @{}
    errors = @(); result = 'incomplete'; exitCode = 2
}
$names = foreach ($pkg in $required.Keys) {
    $report.packages["splitway/$pkg"] = 'missing'
    foreach ($name in $required[$pkg]) {
        $report.checks["splitway/$pkg/$name"] = 'missing'
        $name
    }
}

# Keep the raw Go stream in memory. Report only known names and outcomes.
function Read-CoreEvidence([string]$JsonLines, $Report) {
    foreach ($line in $JsonLines.Split([char]10)) {
        if (!$line.Trim()) { continue }
        $event = ConvertFrom-Json -InputObject $line
        if ($event.Action -cnotin @('pass','fail','skip') -or !$Report.packages.ContainsKey($event.Package)) { continue }
        if (!$event.Test) {
            $Report.packages[$event.Package] = $event.Action
            continue
        }
        $test = $event.Test.Split('/')[0]
        $key = "$($event.Package)/$test"
        if ($key -cnotin $Report.checks.Keys) { continue }
        # A skipped subtest prevents a parent PASS from counting as complete.
        if ($Report.checks[$key] -eq 'fail') { continue }
        if ($event.Action -eq 'pass' -and ($test -cne $event.Test -or $Report.checks[$key] -eq 'skip')) { continue }
        $Report.checks[$key] = $event.Action
    }
}

function Get-CoreExitCode($Report) {
    $states = @($Report.checks.Values) + @($Report.packages.Values)
    if ($Report.errors.Count -or 'fail' -in $states) { return 1 }
    if (!$Report.checks.Count -or !$Report.packages.Count -or ($states | Where-Object { $_ -ne 'pass' })) { return 2 }
    return 0
}

$work = $null
$stage = 'identify tested sources'
try {
    $sha = [Security.Cryptography.SHA256]::Create()
    try {
        $files = @("$root\go.mod", "$root\internal\ipc\handlers_settings.go")
        foreach ($pkg in $required.Keys) { $files += [IO.Directory]::GetFiles("$root\$pkg", '*.go') }
        foreach ($file in ($files | Sort-Object)) {
            $bytes = [IO.File]::ReadAllBytes($file)
            [void]$sha.TransformBlock($bytes, 0, $bytes.Length, $bytes, 0)
        }
        [void]$sha.TransformFinalBlock([byte[]]@(), 0, 0)
        $report.sourceSha256 = [BitConverter]::ToString($sha.Hash).Replace('-','')
    } finally { $sha.Dispose() }

    $stage = 'prepare Go workspace'
    $packages = ($required.Keys | ForEach-Object { "./$_" }) -join ' '
    $filter = '^(' + ($names -join '|') + ')$'
    $psi = [Diagnostics.ProcessStartInfo]::new('go.exe', "test -count=1 -json -timeout=90s -run $filter $packages")
    $psi.WorkingDirectory = $root
    $psi.UseShellExecute = $false
    $psi.RedirectStandardOutput = $true
    $psi.RedirectStandardError = $true
    $envs = $psi.EnvironmentVariables
    $envs['GOWORK'] = 'off'
    $envs['GOFLAGS'] = '-mod=readonly'
    $envs['GOPROXY'] = 'off'
    $envs['GOTOOLCHAIN'] = 'local'
    if ($Offline) {
        $stage = 'locate tools/lab/015-go/vendor'
        $kit = "$root\tools\lab\015-go"
        if (![IO.File]::Exists("$kit\vendor\modules.txt")) { throw 'missing vendor' }
        $stage = 'create temporary vendor workspace'
        $temp = [IO.Directory]::CreateDirectory("$root\bin\test-temp").FullName
        $envs['TMP'] = $envs['TEMP'] = $temp
        $path = "$kit\019-$id.work"
        $stream = [IO.File]::Open($path, [IO.FileMode]::CreateNew)
        $work = $path
        try {
            $data = [Text.Encoding]::ASCII.GetBytes("go 1.27.5`nuse ../../..`nreplace github.com/tailscale/wf => ../../../third_party/wf`n")
            $stream.Write($data, 0, $data.Length)
        } finally { $stream.Dispose() }
        $envs['GOWORK'] = $work
        $envs['GOFLAGS'] = '-mod=vendor'
    }

    $stage = 'start go.exe'
    $process = [Diagnostics.Process]::Start($psi)
    try {
        $stdout = $process.StandardOutput.ReadToEndAsync()
        $stderr = $process.StandardError.ReadToEndAsync()
        $stage = 'go test timeout'
        if (!$process.WaitForExit(240000)) {
            $process.Kill()
            [void]$process.WaitForExit(5000)
            throw 'timeout'
        }
        $report.goExitCode = $process.ExitCode
        $stage = 'read Go output'
        if (!$stdout.Wait(5000) -or !$stderr.Wait(5000)) { throw 'timeout' }
        $stage = 'parse Go test events'
        Read-CoreEvidence $stdout.Result $report
        if ($report.goExitCode -ne 0) {
            $report.errors += 'go test failed'
            if ($stderr.Result -match 'module lookup disabled|cannot find module|inconsistent vendoring') {
                $report.errors += 'verify local Go dependencies'
            }
        }
    } finally { $process.Dispose() }
} catch {
    $report.errors += $stage
} finally {
    if ($work) {
        try {
            [IO.File]::Delete("$work.sum")
            [IO.File]::Delete($work)
        } catch { $report.errors += 'remove temporary vendor workspace' }
    }
    $report.exitCode = Get-CoreExitCode $report
    $report.result = @('pass','fail','incomplete')[$report.exitCode]
    [IO.File]::WriteAllText("$out\report.json", ($report | ConvertTo-Json -Depth 4))
    $log = @("019-core $id $($report.result) goExitCode=$($report.goExitCode)") + $report.errors
    foreach ($entry in $report.checks.GetEnumerator()) { $log += "$($entry.Value) $($entry.Key)" }
    [IO.File]::WriteAllLines("$out\core.log", [string[]]$log)
    $log | Where-Object { $_ -notlike 'pass *' } | ForEach-Object { Write-Host $_ }
    Write-Host "$out\report.json"
}
exit $report.exitCode
