# Functions used by run-008.ps1 after its VM and administrator checks.
function Get-Sha256([string]$Path) {
    $stream = [IO.File]::OpenRead($Path)
    $algo = [Security.Cryptography.SHA256]::Create()
    try {
        return [BitConverter]::ToString($algo.ComputeHash($stream)).Replace('-','')
    } finally { $stream.Dispose(); $algo.Dispose() }
}

function Assert-CandidateBase($Kit, $Baseline, [string]$Expected) {
    if ($Kit.version -notmatch '^\d+\.\d+\.\d+$' -or ($Expected -and $Expected -ne $Kit.version) -or
        $Kit.baseVersion -ne $Baseline.version -or $Kit.baseSha256 -ne $Baseline.serviceSha256 -or
        $Kit.serviceSha256 -eq $Baseline.serviceSha256 -or [version]$Kit.version -le [version]$Baseline.version) {
        throw 'WRONG_BASELINE_OR_KIT'
    }
}

function Get-KitMode($Kit, [string]$Expected, [string]$ServiceHash, [string]$UiHash) {
    if ($Expected -and $Expected -ne $Kit.version) { throw 'WRONG_BASELINE_OR_KIT' }
    if ($ServiceHash -eq $Kit.baseSha256 -and $Kit.baseSha256 -ne $Kit.serviceSha256) { return 'upgrade' }
    if ($ServiceHash -ne $Kit.serviceSha256) { throw 'WRONG_BASELINE_OR_KIT' }
    if ($UiHash -ne $Kit.uiSha256) { throw 'WRONG_UI' }
    return 'retest'
}

# Quit in the tray may already have requested a stop. Never start a service
# based on its name alone. Check the command registered by mgr.CreateService.
function Wait-KitService([string]$Path, [string]$Hash) {
    $clock = [Diagnostics.Stopwatch]::StartNew()
    $started = $false
    do {
        $svc = Get-CimInstance Win32_Service -Filter "Name='splitway-svc'" -OperationTimeoutSec 5
        if (!$svc) { throw 'SERVICE_MISSING' }
        if ($svc.State -eq 'Running' -and $svc.ProcessId) {
            $image = Get-ServiceBuild
            if ($image.path -ne $Path -or $image.hash -ne $Hash) { throw 'UNEXPECTED_SERVICE_IMAGE' }
            return $image
        }
        if ($svc.State -eq 'Stopped' -and !$started) {
            if ($svc.PathName -ne ('"{0}" run' -f $Path) -or (Get-Sha256 $Path) -ne $Hash) {
                throw 'UNEXPECTED_SERVICE_IMAGE'
            }
            $controller = Get-Service -Name 'splitway-svc'
            try {
                if ($controller.Status -eq 'Stopped') {
                    $controller.Start()
                    $started = $true
                    Add-Result 'service startup' 0 'START_REQUESTED'
                }
            } finally { $controller.Dispose() }
        } elseif ($svc.State -notin 'Stopped','Start Pending','Stop Pending','Running') {
            throw 'UNEXPECTED_SERVICE_STATE'
        }
        Start-Sleep -Milliseconds 250
    } while ($clock.Elapsed.TotalSeconds -lt 60)
    if ($svc.State -eq 'Stop Pending') { throw 'SERVICE_STOP_TIMEOUT' }
    throw 'SERVICE_START_TIMEOUT'
}

# The MSI closes splitway-ui.exe by name. Verify every matching instance
# before setup. On a retest there is no MSI, and WM_CLOSE only hides the UI.
function Get-KitGui([string]$Path, $Processes = [Diagnostics.Process]::GetProcessesByName('splitway-ui')) {
    $sessionId = [Diagnostics.Process]::GetCurrentProcess().SessionId
    foreach ($process in $processes) {
        if ($process.HasExited) { continue }
        if ($process.SessionId -ne $sessionId -or $process.MainModule.FileName -ne $Path) {
            throw 'UNEXPECTED_GUI_INSTANCE'
        }
        $process
    }
}

function Disconnect-KitProfile([string]$ProfileId) {
    $current = Invoke-Service 'session.status'
    if ($current.state -eq 'Disconnected') { return }
    if (!$ProfileId -or $current.profileId -ne $ProfileId -or
        $current.state -notin 'Connected','Connecting','Reconnecting') { throw 'OTHER_SESSION' }
    $null = Invoke-Service 'session.disconnect'
    if ((Invoke-Service 'session.status').state -ne 'Disconnected') { throw 'VPN_ACTIVE' }
    Add-Result 'guest VPN' 0 'TEST_PROFILE_DISCONNECTED'
}

function Close-KitGui([string]$Path) {
    $processes = @(Get-KitGui $Path)
    foreach ($process in $processes) {
        if ($process.HasExited) { continue }
        try { $process.Kill() } catch { if (!$process.HasExited) { throw } }
        if (!$process.WaitForExit(10000)) { throw 'GUI_CLOSE_TIMEOUT' }
    }
    if (@(Get-KitGui $Path).Count) { throw 'GUI_STILL_RUNNING' }
    if ($processes.Count) { Add-Result 'client' 0 'GUI_CLOSED' }
}

function Expand-CandidateKit([string]$Source, [string]$Hash, [string]$Dir) {
    if ($Source -notmatch '^(\\\\|[A-Za-z]:\\)' -or ![IO.File]::Exists($Source)) { throw 'KIT_PATH' }
    $archive = [IO.Path]::Combine($Dir, 'kit.zip')
    [IO.File]::Copy($Source, $archive)
    if ((Get-Sha256 $archive) -ne $Hash) { throw 'KIT_HASH' }
    Add-Type -AssemblyName System.IO.Compression.FileSystem
    [IO.Compression.ZipFile]::ExtractToDirectory($archive, $Dir)
    $info = [IO.File]::ReadAllText([IO.Path]::Combine($Dir, 'candidate.json')) | ConvertFrom-Json
    if ($info.platform -ne 'windows/amd64' -or
        (Get-Sha256 ([IO.Path]::Combine($Dir, 'bin\splitway-svc.exe'))) -ne $info.serviceSha256 -or
        (Get-Sha256 ([IO.Path]::Combine($Dir, 'bin\splitway-ui.exe'))) -ne $info.uiSha256) { throw 'KIT_BINARY_HASH' }
    $lock = [IO.File]::ReadAllText([IO.Path]::Combine($Dir, 'engines\engines.lock')) | ConvertFrom-Json
    foreach ($engine in $lock.engines) {
        foreach ($b in $engine.binaries.psobject.Properties) {
            $file = [IO.Path]::Combine($Dir, 'engines\bin', $engine.name, [IO.Path]::GetFileName($b.Name))
            if ((Get-Sha256 $file) -ne $b.Value) { throw 'ENGINE_HASH' }
        }
    }
    return $info
}

# Each invocation owns a process, a deadline and a working directory in the guest.
# Only fixed error codes and test names are copied to the report.
function Invoke-CandidateProcess([string]$Name, [string]$File, [string]$Dir, [string[]]$Arguments, [int]$Seconds) {
    $start = [Diagnostics.ProcessStartInfo]::new()
    $start.FileName = $File
    $start.WorkingDirectory = $Dir
    $start.UseShellExecute = $false
    $start.CreateNoWindow = $true
    $start.RedirectStandardOutput = $true
    $start.RedirectStandardError = $true
    $start.EnvironmentVariables['TEMP'] = $temp
    $start.EnvironmentVariables['TMP'] = $temp
    $start.EnvironmentVariables['DOTNET_MULTILEVEL_LOOKUP'] = '0'
    $start.EnvironmentVariables['DOTNET_CLI_TELEMETRY_OPTOUT'] = '1'
    $start.Arguments = ($Arguments | ForEach-Object {
        if ($_ -match '["\r\n]|\\$') { throw 'INVALID_ARGUMENT' }
        '"' + $_ + '"'
    }) -join ' '
    Write-Host "Running $Name"
    $p = [Diagnostics.Process]::Start($start)
    try {
        $stdout = $p.StandardOutput.ReadToEndAsync()
        $stderr = $p.StandardError.ReadToEndAsync()
        if (!$p.WaitForExit($Seconds * 1000)) {
            $p.Kill()
            [void]$p.WaitForExit(10000)
            throw 'TIMEOUT_RESTORE_VM_SNAPSHOT'
        }
        if (!$stdout.Wait(10000) -or !$stderr.Wait(10000)) { throw 'OUTPUT_TIMEOUT' }
        $text = $stdout.Result + [Environment]::NewLine + $stderr.Result
        if ($p.ExitCode -ne 0) {
            $reason = 'PROCESS_FAILED'
            if ($text -match '\b(WIX\d{4})\b') { $reason = $Matches[1] }
            if ($text -match 'MSI error: (\d+)') { $reason = 'MSI_' + $Matches[1] }
            if ($Name -eq 'setup' -and [IO.File]::Exists("$Dir\setup.log")) {
                $burn = [IO.File]::ReadAllText("$Dir\setup.log")
                if ($burn -match 'Error (0x[0-9a-f]{8})\b') { $reason = 'BURN_' + $Matches[1] }
            }
            if ($p.ExitCode -eq 3010) { $reason = 'RESTART_REQUIRED' }
            if ($text -match '(?m)^--- FAIL: (Test\w+) ') { $reason = $Matches[1] }
            Add-Result $Name 1 $reason $p.ExitCode
            throw 'CANDIDATE_PROCESS_FAILED'
        }
        return $text
    } finally { $p.Dispose() }
}

function New-CandidateInstaller([string]$Dir, $Kit) {
    $dotnet = [IO.Path]::Combine($Dir, 'dotnet\dotnet.exe')
    $baseArgs = @("$Dir\wix\wix.dll",'build','-arch','x64','-d',"Version=$($Kit.version)")
    $msi = $baseArgs + @('-ext',"$Dir\wixext\WixToolset.Util.wixext.dll",
        '-d',"BinDir=$Dir\bin",'-d',"EnginesDir=$Dir\engines",'-d',"LicensesDir=$Dir\licenses",
        '-o',"$Dir\bin\Splitway.msi","$Dir\installer\Splitway.wxs")
    $bundle = $baseArgs + @('-ext',"$Dir\wixext\WixToolset.BootstrapperApplications.wixext.dll",
        '-ext',"$Dir\wixext\WixToolset.Util.wixext.dll",
        '-d',"ClientMsi=$Dir\bin\Splitway.msi",'-o',"$Dir\SplitwaySetup.exe","$Dir\installer\Bundle.wxs")
    $null = Invoke-CandidateProcess 'MSI' $dotnet $Dir $msi 300
    $null = Invoke-CandidateProcess 'bundle' $dotnet $Dir $bundle 180
    $setup = [IO.Path]::Combine($Dir, 'SplitwaySetup.exe')
    if ([Diagnostics.FileVersionInfo]::GetVersionInfo($setup).ProductVersion -ne $Kit.version) { throw 'INSTALLER_VERSION' }
    return $setup
}

function Install-Candidate([string]$InstallerPath, [string]$InstallerHash) {
    if ((Get-Sha256 $InstallerPath) -ne $InstallerHash) { throw 'INSTALLER_HASH' }
    $dir = [IO.Path]::GetDirectoryName($InstallerPath)
    $null = Invoke-CandidateProcess 'setup' $InstallerPath $dir @('/quiet','/norestart','/log',"$dir\setup.log") 600
}

function Test-GoEvidence([string]$Text, [string[]]$Expected) {
    if ($Text -match '(?m)^(\s*--- FAIL:|FAIL\b|panic:)') { return 1 }
    if (!$Expected.Count -or $Text -notmatch '(?m)^PASS\r?$' -or $Text -match '(?m)^\s*--- SKIP:') { return 2 }
    $found = @([regex]::Matches($Text, '(?m)^--- PASS: (Test\w+) \(') | ForEach-Object { $_.Groups[1].Value })
    if ($found.Count -ne $Expected.Count -or (Compare-Object $Expected $found -CaseSensitive)) { return 2 }
    return 0
}

function Invoke-GuestTests([string]$Dir, [string]$Group, [string[]]$Expected) {
    $cwd = [IO.Path]::Combine($Dir, 'tests', $Group)
    $exe = [IO.Path]::Combine($cwd, "$Group.test.exe")
    $filter = if ($Group -eq 'contract') { '^TestIPC' } else { '^TestService' }
    $log = Invoke-CandidateProcess $Group $exe $cwd @('-test.v','-test.count=1','-test.timeout=3m',"-test.run=$filter") 210
    $code = Test-GoEvidence $log $Expected
    $reason = @('ALL_TESTS_OBSERVED','GO_TEST_FAILED','MISSING_GO_EVIDENCE')[$code]
    Add-Result $Group $code $reason 0
    $report.checks[-1].passed = @([regex]::Matches($log, '(?m)^--- PASS: (Test\w+) \(') | ForEach-Object { $_.Groups[1].Value })
    if ($code -eq 1) { throw 'GUEST_TEST_FAILED' }
}
