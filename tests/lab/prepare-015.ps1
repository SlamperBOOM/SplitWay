# Windows host only. Use the same bootstrap as build-installer.bat with a fresh output directory.
# -CheckOnly validates local inputs without downloads. A real build needs internet access.
[CmdletBinding()]
param(
    [string]$LabRoot = 'D:\Projects\Vibecoded\CustomVPNClient-lab',
    [switch]$CheckOnly
)
$ErrorActionPreference = 'Stop'
$version = '1.2.16'
$root = [IO.Path]::GetFullPath("$PSScriptRoot\..\..")
$files = 'run-015.ps1','run-011-client.ps1','test-015.ps1','test-011-client.ps1','access-015.ps1','checks-015.ps1','manual-015.ps1','prepare-015.ps1',
    'etl-015.ps1','test-etl-015.ps1','run-015-desktop.ps1','test-015-desktop.ps1'

function Get-Digest([string]$Path) {
    if (![IO.File]::Exists($Path)) { throw "Missing file $Path" }
    $digest = [Security.Cryptography.SHA256]::Create()
    $stream = [IO.File]::OpenRead($Path)
    try { return [BitConverter]::ToString($digest.ComputeHash($stream)).Replace('-','') }
    finally { $stream.Dispose(); $digest.Dispose() }
}

function Test-ScriptFile([string]$Path) {
    $tokens = $errors = $null
    $null = [Management.Automation.Language.Parser]::ParseFile($Path,[ref]$tokens,[ref]$errors)
    if ($errors.Count) { throw "Syntax error in $Path at line $($errors[0].Extent.StartLineNumber)" }
    Get-Digest $Path
}

function Invoke-HostTool([string]$Step,[string]$File,[string]$Arguments,[int]$Seconds) {
    Write-Host "Checking $Step"
    $start = [Diagnostics.ProcessStartInfo]::new()
    $start.FileName = $File
    $start.Arguments = $Arguments
    $start.WorkingDirectory = $root
    $start.UseShellExecute = $false
    $start.RedirectStandardOutput = $true
    $start.RedirectStandardError = $true
    # Let Windows PowerShell load its own built-in modules when launched from pwsh.
    $start.EnvironmentVariables.Remove('PSModulePath')
    $proc = [Diagnostics.Process]::Start($start)
    try {
        $stdout = $proc.StandardOutput.ReadToEndAsync()
        $stderr = $proc.StandardError.ReadToEndAsync()
        if (!$proc.WaitForExit($Seconds * 1000)) {
            $proc.Kill()
            [void]$proc.WaitForExit(5000)
            throw "$Step timed out after $Seconds seconds. Check for remaining build processes."
        }
        $code = $proc.ExitCode
        if (!$stdout.Wait(5000) -or !$stderr.Wait(5000)) { throw "$Step output timed out" }
        if ($code -ne 0) {
            # Only the host sees build diagnostics. Never stage tool output.
            Write-Host $stdout.Result
            Write-Host $stderr.Result
            throw "$Step failed with exit code $code"
        }
        return $stdout.Result
    } finally { $proc.Dispose() }
}

function Assert-ShareTestEvidence([string]$Text) {
    foreach ($case in 'TestExportShareRoundTrip','TestShareSubscription','TestShareMember','TestShareAuthorization',
        'TestQRExactURI','TestQRMemberRoundTrip','TestQRDenied','TestQRSize','TestClipboardOrigin','TestShareConsent',
        'TestShareHandoff','TestShareScope','TestShareDescription','TestShareApprovedExport','TestQRLayout','TestQRSeconds') {
        if ($Text -cnotmatch "(?m)^--- PASS: $case ") { throw "Missing Go test evidence for $case" }
    }
}

function Get-ReleaseHash([string]$Text,[string]$Name,[string]$Compiler) {
    $pattern = '(?im)^.*[\\/]' + [regex]::Escape($Name) + ': ' +
        [regex]::Escape($Compiler) + ' SHA256=([0-9a-f]{64})\s*$'
    $found = [regex]::Matches($Text,$pattern)
    if ($found.Count -ne 1) { throw "Expected one Assert-ReleaseBinary hash for $Name ($Compiler)" }
    return $found[0].Groups[1].Value
}

if ($PSVersionTable.PSVersion.Major -ne 5 -or $PSVersionTable.PSVersion.Minor -ne 1 -or
    $env:PROCESSOR_ARCHITECTURE -ne 'AMD64') { throw 'Use Windows PowerShell 5.1 x64 on the build host.' }
if ($LabRoot -notmatch '^[A-Za-z]:\\' -or $LabRoot.Contains("'") -or $root -notmatch '^[A-Za-z]:\\') {
    throw 'Use absolute local paths on the Windows host.'
}
$LabRoot = [IO.Path]::GetFullPath($LabRoot).TrimEnd('\')
$target = "$LabRoot\run\015-r3"
if (!$CheckOnly -and ![IO.Directory]::Exists($LabRoot)) { throw 'LabRoot not found.' }
if ([IO.File]::Exists("$target\SplitwaySetup.exe") -or [IO.File]::Exists("$target\build.json")) {
    throw 'Kit 015 exists. Use the existing kit or prepare a fresh lab directory.'
}
$hashes = [ordered]@{}
foreach ($file in $files) {
    $hashes[$file] = Test-ScriptFile "$PSScriptRoot\$file"
    if ([IO.File]::Exists("$target\$file") -and (Test-ScriptFile "$target\$file") -ne $hashes[$file]) {
        throw "Different script already staged in 015: $file"
    }
}

$bootstrap = "$root\installer\bootstrap.ps1"
foreach ($path in $bootstrap,"$root\installer\build.ps1","$root\installer\toolchain.ps1") {
    $null = Test-ScriptFile $path
}
foreach ($inputFile in 'go.mod','frontend\package-lock.json','engines\engines.lock') {
    if (![IO.File]::Exists("$root\$inputFile")) { throw "Missing $inputFile in the checkout." }
}
$lock = [IO.File]::ReadAllText("$root\engines\engines.lock") | ConvertFrom-Json
$core = ($lock.engines | Where-Object name -eq 'sing-box').binaries.'splitway-core.exe'
if ($core -notmatch '^[0-9a-fA-F]{64}$') { throw 'Missing splitway-core.exe hash in engines.lock' }
if ($CheckOnly) {
    Write-Host 'Local inputs passed. No downloads, tests, build or staging requested.'
    return
}
. "$root\installer\toolchain.ps1"
$compiler = Get-ReleaseGoVersion

$psArgs = '-NoProfile -NonInteractive -ExecutionPolicy Bypass -File'
foreach ($test in 'test-011-client.ps1','test-015.ps1','test-etl-015.ps1','test-015-desktop.ps1') {
    $null = Invoke-HostTool $test "$PSHOME\powershell.exe" "$psArgs ""$PSScriptRoot\$test""" 120
}
$filter = '^(TestExportShare.*|TestShare.*|TestQR.*|TestClipboard.*)$'

$work = [IO.Path]::Combine([IO.Path]::GetTempPath(),'Splitway015-'+[guid]::NewGuid().ToString('N'))
try {
    $arguments = "$psArgs ""$bootstrap"" -Version $version -OutputDirectory ""$work"" -GoTestPattern ""$filter"""
    Write-Host 'Project bootstrap will download missing tools and dependencies, run tests and build the installer.'
    $log = Invoke-HostTool 'installer/bootstrap.ps1' "$PSHOME\powershell.exe" $arguments 2700
    Assert-ShareTestEvidence $log
    $setup = "$work\SplitwaySetup.exe"
    $product = [Diagnostics.FileVersionInfo]::GetVersionInfo($setup).ProductVersion
    if ($product -notin @($version,"$version.0")) { throw "Wrong installer version $product" }
    $record = [ordered]@{
        version = $version
        revision = 3
        installerSha256 = Get-Digest $setup
        serviceSha256 = Get-ReleaseHash $log 'splitway-svc.exe' $compiler
        uiSha256 = Get-ReleaseHash $log 'splitway-ui.exe' $compiler
        coreSha256 = $core
        scripts = $hashes
        automatedTests = 'pass'
    }
    [void][IO.Directory]::CreateDirectory($target)
    foreach ($file in $files) {
        if (![IO.File]::Exists("$target\$file")) {
            [IO.File]::Copy("$PSScriptRoot\$file","$target\$file",$false)
        }
        if ((Test-ScriptFile "$target\$file") -ne $hashes[$file]) { throw "Staged file mismatch for $file" }
    }
    [IO.File]::Copy($setup,"$target\SplitwaySetup.exe",$false)
    if ((Get-Digest "$target\SplitwaySetup.exe") -ne $record.installerSha256) { throw 'Staged installer mismatch' }
    [IO.File]::WriteAllText("$work\build.json",($record | ConvertTo-Json -Depth 4))
    [IO.File]::Copy("$work\build.json","$target\build.json",$false)
    if ((Get-Digest "$target\build.json") -ne (Get-Digest "$work\build.json")) { throw 'Staged metadata mismatch' }
} finally {
    if ([IO.Directory]::Exists($work)) { [IO.Directory]::Delete($work,$true) }
}
$unc = '\\tsclient\' + $LabRoot[0] + $LabRoot.Substring(2)
Write-Host "Ready $version SHA256=$($record.installerSha256)"
Write-Host 'Use a clean disposable Windows 11 x64 VM with VPN off. The test client and subscription will remain in the VM.'
Write-Host 'Run in elevated Windows PowerShell 5.1. Open SplitWay normally when prompted.'
$review = "powershell.exe $psArgs '$unc\run\015-r3\run-015-desktop.ps1' -VM -Interactive -Section Review -LabRoot '$unc'"
Write-Host "$review -FreshInstall -ImportTestSubscription -InstallerPath '$unc\run\015-r3\SplitwaySetup.exe'"
Write-Host 'For a repeat on the same verified 1.2.16 installation use only the following command.'
Write-Host $review
