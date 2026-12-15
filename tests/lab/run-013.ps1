[CmdletBinding()]
param([switch]$VM,[string]$LabRoot)
$ErrorActionPreference = 'Stop'
$cases = 'TestEmptyUsage','TestExpiryEvidence','TestAddFailureStoresNothing','TestRefreshFailureKeepsProfiles','TestRejectedOnlyPreservesLastGoodRefresh','TestRefreshRefusesSilentTLSChange','TestFetch'
$uiCases = 'legacy,manual403,retry,background,english,limit,unknown,tls,form,input,add,addRU'

function Read-Observation($stage,[string]$text,[int]$native) {
    $result = [ordered]@{stage=$stage;nativeExit=$native;code=2;checks=@();failed=$null}
    if ($stage -eq 'go') {
        foreach ($name in $cases) {
            if ($text -cmatch "(?m)^--- PASS: $name ") { $result.checks += $name }
            if ($text -cmatch "(?m)^--- FAIL: $name ") { $result.failed = $name }
        }
        if ($result.checks.Count -eq $cases.Count) { $result.code = 0 }
    } elseif ($text -cmatch '<output>(pass|fail):([A-Za-z0-9,]*):([A-Za-z0-9]*)</output>') {
        $state,$names,$last = $Matches[1],$Matches[2],$Matches[3]
        if ($names) { $result.checks = @($names.Split(',')) }
        if ($state -eq 'fail') { $result.failed = $last; $result.code = 1 }
        elseif ($names -ceq $uiCases -and $last -ceq 'addRU') { $result.code = 0 }
    }
    if ($stage -eq 'ui') {
        $result.diagnostics = @($text -split '\r?\n' | Where-Object { $_ -match '^(loaded|edgeExit|reason|profile|cleanupRetry)=[a-zA-Z0-9 -]+$' })
        if ($result.diagnostics -notcontains 'profile=pass') { $result.code = 1 }
        if ($result.code -eq 0 -and ($result.diagnostics -notcontains 'loaded=true' -or $result.diagnostics -notcontains 'edgeExit=0')) { $result.code = 2 }
    }
    if ($native -ne 0 -or $result.failed) { $result.code = 1 }
    return $result
}

function Invoke-MockStage($stage,$exe,$arguments,$work) {
    $stdout = Join-Path $work "$stage.txt"
    $proc = Start-Process -FilePath $exe -ArgumentList $arguments -WindowStyle Hidden -WorkingDirectory $work -PassThru -RedirectStandardOutput $stdout -RedirectStandardError "$work\$stage.err"
    try {
        # Keep the native handle open for Windows PowerShell 5.1 ExitCode.
        $null = $proc.Handle
        if (!$proc.WaitForExit(60000)) { $proc.Kill(); throw 'timeout' }
        $proc.WaitForExit()
        $native = $proc.ExitCode
        if ($null -eq $native) {throw 'missing-exit'}
        # Windows can briefly retain the redirected output handle.
        for ($i=0; ; $i++) {
            try {
                $text = [IO.File]::ReadAllText($stdout)
                break
            } catch [IO.IOException] {
                if ($i -ge 40 -or ($_.Exception.HResult -band 65535) -ne 32) {throw}
                if ($i -eq 0) { $firstRead = 'sharing-violation' }
                Start-Sleep -Milliseconds 250
            }
        }
        $observation = Read-Observation $stage $text $native
        if ($i) { $observation.firstRead = $firstRead; $observation.readRetries = $i }
        return $observation
    } finally { $proc.Dispose() }
}

if ($MyInvocation.InvocationName -eq '.') {return}
if (!$VM -or !$LabRoot -or $PSScriptRoot.TrimEnd('\') -ne "$($LabRoot.TrimEnd('\'))\run\013-v2") {throw 'Use -VM and the staged lab root'}
$id = [datetime]::UtcNow.ToString('yyyyMMddTHHmmssfffZ') + '-' + [guid]::NewGuid().ToString('N').Substring(0,8)
$out = "$PSScriptRoot\runs\$id"
[void][IO.Directory]::CreateDirectory($out)
$report = [ordered]@{id=$id;mode='VM';suite='013-mock';build=$null;stages=@();cleanup='unused';excluded=@('installed client','real IPC','VPN','network routing');exitCode=1;status='fail'}
$report.revision = 2
$report.browserCleanup = 'unused'
$stage = 'preflight'
$work = $null
try {
    $guest = Get-CimInstance Win32_ComputerSystem -OperationTimeoutSec 10
    if ($guest.Manufacturer -ne 'Microsoft Corporation' -or $guest.Model -ne 'Virtual Machine' -or ![Environment]::Is64BitProcess -or [Environment]::OSVersion.Version.Build -lt 22000) {throw 'requires-win11-hyperv-x64'}
    $edge = Join-Path ${env:ProgramFiles(x86)} 'Microsoft\Edge\Application\msedge.exe'
    if (!(Test-Path -LiteralPath $edge)) {throw 'edge-missing'}
    $report.edge = (Get-Item $edge).VersionInfo.ProductVersion
    $report.build = Get-Content "$PSScriptRoot\build.json" -Raw | ConvertFrom-Json
    $work = Join-Path ([IO.Path]::GetTempPath()) "splitway013-$id"
    [void](New-Item -ItemType Directory -Path $work)
    $report.cleanup = 'pending'
    foreach ($file in 'run-013.ps1','test-013.ps1','subscriptions.test.exe','ui.html','edge013.exe') {
        Copy-Item -LiteralPath "$PSScriptRoot\$file" -Destination $work
        if ((Get-FileHash -LiteralPath "$work\$file").Hash -ne $report.build.$file) {throw "hash-$file"}
    }
    "Verified SHA256 and Edge $($report.edge)" | Set-Content "$out\preflight.log"
    $code = 0
    foreach ($stage in 'go','ui') {
        if ($stage -eq 'go') {
            $result = Invoke-MockStage go "$work\subscriptions.test.exe" ("-test.v -test.timeout=45s -test.run=^(" + ($cases -join '|') + ')$') $work
        } else {
            $report.browserCleanup = 'unconfirmed'
            $result = Invoke-MockStage ui "$work\edge013.exe" ('"{0}"' -f $edge) $work
            if ($result.diagnostics -contains 'profile=pass') { $report.browserCleanup = 'pass' }
        }
        $report.stages += $result
        $result | ConvertTo-Json | Set-Content "$out\$stage.log"
        if ($result.code -eq 1) {throw 'assertion-or-process'}
        if ($result.code -eq 2) {$code = 2}
    }
    $report.exitCode = $code
} catch {
    $report.failedStage = $stage
    $report.reason = if ($_.Exception.Message -match '^[a-zA-Z0-9.-]+$') {$_.Exception.Message} else {$_.Exception.GetType().Name}
    $report.reason | Add-Content "$out\$stage.log"
} finally {
    if ($report.cleanup -eq 'pending') {
        $report.cleanup = 'fail'
        for ($i=0; $i -lt 10; $i++) {
            try {
                if ($work -ne (Join-Path ([IO.Path]::GetTempPath()) "splitway013-$id")) {throw 'unexpected-path'}
                Remove-Item -LiteralPath $work -Recurse -Force
                $report.cleanup = 'pass'
                break
            } catch {
                if ($i -eq 0) { $report.cleanupFirstError = $_.Exception.GetType().Name }
                Start-Sleep -Milliseconds 500
            }
        }
        if ($report.cleanup -ne 'pass') { $report.exitCode = 1 }
    }
    if ($report.browserCleanup -eq 'unconfirmed') { $report.cleanup = 'fail'; $report.exitCode = 1 }
    "overall=$($report.cleanup) browser=$($report.browserCleanup)" | Set-Content "$out\cleanup.log"
    $report.status = @('pass','fail','incomplete')[$report.exitCode]
    $report | ConvertTo-Json -Depth 6 | Set-Content "$out\report.json" -Encoding UTF8
    Write-Output "$($report.status) $out\report.json"
}
exit $report.exitCode
