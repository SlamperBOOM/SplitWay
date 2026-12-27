# Windows PowerShell 5.1 on the Windows host. Do not install or run the client here.
[CmdletBinding()]
param(
    [string]$LabRoot='D:\Projects\Vibecoded\CustomVPNClient-lab',
    [switch]$CheckOnly
)
$ErrorActionPreference = 'Stop'

function Assert-LabSyntax([string]$Path) {
    $tokens = $errors = $null
    [void][Management.Automation.Language.Parser]::ParseInput([IO.File]::ReadAllText($Path), [ref]$tokens, [ref]$errors)
    if ($errors.Count) { throw "PowerShell syntax error in $Path at line $($errors[0].Extent.StartLineNumber)." }
}

function Get-LabHash([string]$Path) {
    $file = [IO.File]::OpenRead($Path)
    $sha = [Security.Cryptography.SHA256]::Create()
    try { [BitConverter]::ToString($sha.ComputeHash($file)).Replace('-', '') }
    finally { $sha.Dispose(); $file.Dispose() }
}

function Copy-LabSource([string]$Source, [string]$Destination) {
    if ([IO.File]::GetAttributes($Source) -band [IO.FileAttributes]::ReparsePoint) { throw "Unexpected link: $Source" }
    [void][IO.Directory]::CreateDirectory([IO.Path]::GetDirectoryName($Destination))
    [IO.File]::Copy($Source, $Destination)
}

function Copy-LabTree([string]$Repo, [string]$Scratch) {
    # Include the current working tree, including new Go files. Never mirror the
    # repository root, ignored files, developer tools, local keys or old outputs.
    $paths = @('go.mod','go.sum','cmd','frontend','installer','internal','licenses','rules/presets',
        'engines/engines.lock','third_party/wf','tools/build-singbox-stats.ps1','tools/testdata/stats',
        'tools/fetchengines','tools/mkicon')
    $files = & git.exe -C $Repo ls-files --cached --others --exclude-standard -- @paths
    if ($LASTEXITCODE -ne 0 -or !$files) { throw 'Git could not enumerate the SplitWay working tree.' }
    foreach ($rel in $files) {
        if ($rel -cnotmatch '^[A-Za-z0-9_./-]+$' -or $rel -match '(^|/)\.\.(/|$)') { throw "Unsupported source path: $rel" }
        if ([IO.File]::Exists("$Repo\$rel")) { Copy-LabSource "$Repo\$rel" "$Scratch\$rel" }
    }

    # The stock fetcher verifies cached inputs or fetches and builds them again.
    $lock = [IO.File]::ReadAllText("$Scratch\engines\engines.lock") | ConvertFrom-Json
    foreach ($engine in $lock.engines) {
        $archive = [IO.Path]::GetFileName(([uri]$engine.url).AbsolutePath)
        $rel = "engines\bin\$($engine.name)\$archive"
        if ([IO.File]::Exists("$Repo\$rel") -and (Get-LabHash "$Repo\$rel") -eq $engine.sha256) {
            Copy-LabSource "$Repo\$rel" "$Scratch\$rel"
        }
    }
    $core = 'engines\bin\sing-box\splitway-core.exe'
    $corePin = ($lock.engines | Where-Object name -eq 'sing-box').binaries.'splitway-core.exe'
    if ([IO.File]::Exists("$Repo\$core") -and (Get-LabHash "$Repo\$core") -eq $corePin) {
        Copy-LabSource "$Repo\$core" "$Scratch\$core"
    }
    Copy-LabSource "$Repo\tests\lab\probe-028.go.in" "$Scratch\probe-028.go.in"
    $overlay = @{Replace=@{'cmd/vpnui/probe_028_test.go'='probe-028.go.in'}}
    [IO.File]::WriteAllText("$Scratch\overlay.json",($overlay | ConvertTo-Json))
    $bootstrap = [IO.File]::ReadAllText("$Scratch\installer\bootstrap.ps1")
    [IO.File]::WriteAllText("$Scratch\installer\bootstrap-lab.ps1",(Add-ProbeBuild $bootstrap))
    Assert-LabSyntax "$Scratch\installer\bootstrap-lab.ps1"
    return $corePin
}

function Add-ProbeBuild([string]$Source) {
    # Use the same temporary Go, module cache and built frontend after the
    # standard Burn build. Only the test binary sees the extra test file.
    $anchor = "& (Join-Path " + '$PSScriptRoot' + " 'build.ps1') -WixExtensionsDirectory " + '$extensionDirectories @PSBoundParameters'
    if ([regex]::Matches($Source,[regex]::Escape($anchor)).Count -ne 1) { throw 'Unexpected bootstrap script.' }
    $extra = @'
    # Quote dotted flags so Windows PowerShell 5.1 passes each as one argument.
    Write-Host '[lab] Building the 028 UI probe...'
    Invoke-BuildTool go.exe test -c -trimpath '-overlay=overlay.json' -o probe-028.exe ./cmd/vpnui
    Write-Host '[lab] Checking embedded UI assets...'
    Invoke-BuildTool (Join-Path $root 'probe-028.exe') '-test.run=^TestLab028Assets$' '-test.timeout=30s'
'@
    return $Source.Replace($anchor,($anchor + [Environment]::NewLine + $extra))
}

function Read-BinaryHashes([string]$Log) {
    $hashes = @{}
    foreach ($line in $Log.Split([char]10)) {
        if ($line.Trim() -match '(?:^|[\\/])splitway-(svc|ui|update)\.exe: go[\d.]+ SHA256=([0-9a-f]{64})$') {
            $hashes.Add($Matches[1],$Matches[2])
        }
    }
    if ($hashes.Count -ne 3) { throw 'Missing release binary hashes.' }
    return $hashes
}

function Invoke-HostScript($File,$Options,$Seconds) {
    $argsHost = '-NoProfile -NonInteractive -ExecutionPolicy Bypass -File "{0}" {1}' -f $File,$Options
    $info = [Diagnostics.ProcessStartInfo]::new("$PSHOME\powershell.exe",$argsHost)
    $info.WorkingDirectory = [IO.Path]::GetDirectoryName($File)
    $info.UseShellExecute = $false
    $info.RedirectStandardOutput = $true
    $info.RedirectStandardError = $true
    $process = [Diagnostics.Process]::Start($info)
    try {
        $stdout = $process.StandardOutput.ReadToEndAsync()
        $stderr = $process.StandardError.ReadToEndAsync()
        if (!$process.WaitForExit($Seconds * 1000)) {
            $script:timedOut = $true
            throw "Timed out waiting for PID $($process.Id). Inspect the host before removing $work."
        }
        $code = $process.ExitCode
        if (!$stdout.Wait(5000) -or !$stderr.Wait(5000)) { throw 'Could not collect build output.' }
        Write-Host $stdout.Result.TrimEnd()
        # Keep the actual compiler diagnostic next to the failing child exit code.
        if ($stderr.Result) { [Console]::Error.WriteLine($stderr.Result.TrimEnd()) }
        if ($code -ne 0) { throw "$File exited with code $code." }
        return $stdout.Result
    } finally { $process.Dispose() }
}

function Publish-Kit($Kit,$Destination,$Build) {
    $assets = [ordered]@{'SplitwaySetup.exe'=$Build.installerSha256;'probe-028.exe'=$Build.probeSha256}
    foreach ($name in $Build.scripts.Keys) { $assets[$name] = $Build.scripts[$name] }
    [IO.File]::WriteAllText("$Kit\build.json",($Build | ConvertTo-Json -Depth 4))
    $assets['build.json'] = Get-LabHash "$Kit\build.json"
    foreach ($path in ([IO.Path]::GetDirectoryName($Destination)),$Destination) {
        [void][IO.Directory]::CreateDirectory($path)
        if ([IO.File]::GetAttributes($path) -band [IO.FileAttributes]::ReparsePoint) { throw "Unexpected output link: $path" }
    }
    # Publish only verified files, manifest last. Never replace runs or inputs.
    foreach ($name in $assets.Keys) {
        $output = "$Destination\$name"
        if ([IO.File]::Exists($output) -and ([IO.File]::GetAttributes($output) -band [IO.FileAttributes]::ReparsePoint)) {
            throw "Unexpected output link: $output"
        }
        [IO.File]::Copy("$Kit\$name",$output,$true)
        if ((Get-LabHash $output) -ne $assets[$name]) { throw "Staged file mismatch: $name" }
        if ($name.EndsWith('.ps1')) { Assert-LabSyntax $output }
    }
}

if ($PSVersionTable.PSVersion.Major -ne 5 -or $PSVersionTable.PSVersion.Minor -ne 1 -or ![Environment]::Is64BitProcess) {
    throw 'Use 64-bit Windows PowerShell 5.1 on the Windows host.'
}
$repo = [IO.Path]::GetFullPath([IO.Path]::Combine($PSScriptRoot,'..','..'))
$version = '1.4.270'
$timedOut = $false
foreach ($test in 'test-027-028','test-027','test-028','test-011-client') {
    [void](Invoke-HostScript "$PSScriptRoot\$test.ps1" '' 120)
}
if ($CheckOnly) { Write-Host 'Checks passed. No installer built.'; return }
if ($repo -notmatch '^[A-Za-z]:\\' -or $LabRoot -notmatch '^[A-Za-z]:\\' -or $LabRoot.Contains("'")) {
    throw 'Use local Windows host paths without single quotes.'
}
$LabRoot = [IO.Path]::GetFullPath($LabRoot).TrimEnd('\')
if ($LabRoot -eq $repo -or $LabRoot.StartsWith("$repo\", [StringComparison]::OrdinalIgnoreCase) -or
    ![IO.Directory]::Exists($LabRoot)) { throw 'Expected an existing lab root outside the checkout.' }
$work = [IO.Path]::Combine([IO.Path]::GetTempPath(), 'SW027-' + [guid]::NewGuid().ToString('N'))
$kit = "$work\kit"
$target = "$LabRoot\run\027-028"
[void][IO.Directory]::CreateDirectory($kit)
try {
    $scripts = [ordered]@{}
    foreach ($file in 'run-027-028.ps1','check-027.ps1','check-028.ps1','state-016.ps1','run-011-client.ps1','etl-015.ps1') {
        Assert-LabSyntax "$PSScriptRoot\$file"
        $scripts[$file] = Get-LabHash "$PSScriptRoot\$file"
        Copy-LabSource "$PSScriptRoot\$file" "$kit\$file"
    }
    Write-Host "Building Splitway $version and offline UI probe in an isolated copy. Downloads can take several minutes."
    $core = Copy-LabTree $repo "$work\src"
    $options = '-Version {0} -OutputDirectory "{1}\candidate"' -f $version,$work
    $log = Invoke-HostScript "$work\src\installer\bootstrap-lab.ps1" $options 7200
    $hashes = Read-BinaryHashes $log
    $installer = "$work\candidate\SplitwaySetup.exe"
    if ([Diagnostics.FileVersionInfo]::GetVersionInfo($installer).ProductVersion -cne $version) { throw 'Unexpected installer version.' }
    if ($core -notmatch '^[0-9a-f]{64}$' -or (Get-LabHash "$work\src\engines\bin\sing-box\splitway-core.exe") -ne $core) {
        throw 'Unexpected installed engine hash.'
    }
    Copy-LabSource $installer "$kit\SplitwaySetup.exe"
    Copy-LabSource "$work\src\probe-028.exe" "$kit\probe-028.exe"
    $build = [ordered]@{
        version=$version; installerSha256=(Get-LabHash $installer); coreSha256=$core
        serviceSha256=$hashes.svc; uiSha256=$hashes.ui; helperSha256=$hashes.update
        probeSha256=(Get-LabHash "$work\src\probe-028.exe"); scripts=$scripts
    }
    Publish-Kit $kit $target $build
} finally {
    if (!$timedOut) { [IO.Directory]::Delete($work,$true) }
}
$unc = '\\tsclient\' + $LabRoot.Remove(1,1)
$folder = "$unc\run\027-028"
Write-Host "Ready. Run in elevated Windows PowerShell 5.1 in the clean VM:"
Write-Host "powershell.exe -NoProfile -NonInteractive -ExecutionPolicy Bypass -File '$folder\run-027-028.ps1' -VM -LabRoot '$unc' -InstallerPath '$folder\SplitwaySetup.exe'"
