# Windows host, ordinary x64 PowerShell 5.1. No installation or release publishing.
[CmdletBinding()]
param(
    [string]$LabRoot = 'D:\Projects\Vibecoded\CustomVPNClient-lab',
    [switch]$CheckOnly
)
$ErrorActionPreference = 'Stop'

# Written as a script into the scratch copy so both builds share one bootstrap
# (pinned toolchain, npm ci, verified engines and WiX extensions).
function Build-LabBundles {
    param([string]$SourceRoot, [string[]]$Extensions)
    $ErrorActionPreference = 'Stop'
    $kit = "$SourceRoot\kit"
    [void][IO.Directory]::CreateDirectory($kit)
    $lock = [IO.File]::ReadAllText("$SourceRoot\engines\engines.lock") | ConvertFrom-Json
    $core = ($lock.engines | Where-Object name -eq 'sing-box').binaries.'splitway-core.exe'
    if ($core -notmatch '^[0-9a-f]{64}$') { throw 'Missing core pin.' }

    # Test the original sources before adding the lab feed or changing the pin.
    Write-Host '[016] Testing scheduling, downloads, signatures, installer results and settings...'
    Invoke-BuildTool go.exe test -count=1 ./internal/selfupdate ./tools/signrelease ./internal/store ./cmd/updatehelper
    Invoke-BuildTool go.exe test -count=1 -run 'Release|Update|Download|Burn|AssetRedirect' ./cmd/vpnui
    Invoke-BuildTool node.exe --preserve-symlinks --preserve-symlinks-main --test --test-isolation=none frontend/selfUpdate.test.mjs

    # Restrict the ephemeral seed to the two operations requiring it. Never write it
    # to the checkout, scratch tree, command line, console, lab output or guest.
    $seed = [byte[]]::new(32)
    $rng = [Security.Cryptography.RandomNumberGenerator]::Create()
    try {
        $rng.GetBytes($seed)
        try {
            $env:SPLITWAY_UPDATE_SEED = [Convert]::ToBase64String($seed)
            $pin = & go.exe run ./key016.go
            if ($LASTEXITCODE -ne 0 -or $pin -isnot [string] -or $pin -cnotmatch '^[A-Za-z0-9+/]{43}=$') {
                throw 'Could not derive the lab public key.'
            }
        } finally { $env:SPLITWAY_UPDATE_SEED = $null }

        $manifest = "$SourceRoot\internal\selfupdate\manifest.go"
        $source = [IO.File]::ReadAllText($manifest)
        $pins = [regex]::Matches($source, 'publicKeyBase64 = "([A-Za-z0-9+/]{43}=)"')
        if ($pins.Count -ne 1 -or $pins[0].Groups[1].Value -ceq $pin) { throw 'Unexpected public key declaration.' }
        [IO.File]::WriteAllText($manifest, $source.Replace($pins[0].Groups[1].Value, $pin))
        [IO.File]::Move("$SourceRoot\feed016.go.in", "$SourceRoot\cmd\vpnui\feed016.go")
        [IO.File]::Copy("$SourceRoot\download016.go.in", "$SourceRoot\cmd\vpnui\download.go", $true)
        [IO.File]::Copy("$SourceRoot\update016.go.in", "$SourceRoot\cmd\vpnui\update.go", $true)

        $record = [ordered]@{}
        $versions = [ordered]@{A='1.3.160'; B='1.3.161'}
        foreach ($label in $versions.Keys) {
            $version = $versions[$label]
            Write-Host "[016] Building $label ($version)..."
            $out = "$kit\$label"
            $hashes = @{}
            & "$SourceRoot\installer\build.ps1" -WixExtensionsDirectory $Extensions -Version $version -OutputDirectory $out 6>&1 | ForEach-Object {
                $line = [string]$_
                Write-Host $line
                if ($line -match '(?:^|[\\/])splitway-(svc|ui|update)\.exe: go[\d.]+ SHA256=([0-9a-f]{64})$') {
                    $hashes.Add($Matches[1], $Matches[2])
                }
            }
            if ($hashes.Count -ne 3) { throw "Missing or duplicate binary hashes for $label." }
            $exe = "$out\SplitwaySetup.exe"
            $product = [Diagnostics.FileVersionInfo]::GetVersionInfo($exe).ProductVersion
            if ($product -notin @($version, "$version.0")) { throw "Wrong bundle version for $label." }
            $record[$label] = [ordered]@{
                version=$version; installerSha256=(Get-FileHash -LiteralPath $exe -Algorithm SHA256).Hash
                serviceSha256=$hashes.svc; uiSha256=$hashes.ui; helperSha256=$hashes.update; coreSha256=$core
            }
        }
        try {
            $env:SPLITWAY_UPDATE_SEED = [Convert]::ToBase64String($seed)
            Invoke-BuildTool go.exe run ./tools/signrelease -tag "v$($versions.B)" -dir "$kit\B"
        } finally { $env:SPLITWAY_UPDATE_SEED = $null }
    } finally {
        [Array]::Clear($seed, 0, $seed.Length)
        $rng.Dispose()
    }

    Invoke-BuildTool go.exe build -trimpath -o "$kit\driver.exe" ./cmd/lab016
    Assert-ReleaseBinary "$kit\driver.exe"
    [IO.File]::WriteAllText("$kit\build.json", ($record.B | ConvertTo-Json))
    $metadata = [ordered]@{
        a=$record.A; b=$record.B
        driverSha256=(Get-FileHash -LiteralPath "$kit\driver.exe" -Algorithm SHA256).Hash
        scripts=[ordered]@{}
    }
    [IO.File]::WriteAllText("$kit\kit.json", ($metadata | ConvertTo-Json -Depth 4))
}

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

function Write-LabPatch([string]$Source, [string]$Output, [string]$Before, [string]$After) {
    $content = [IO.File]::ReadAllText($Source)
    $pos = $content.IndexOf($Before, [StringComparison]::Ordinal)
    if ($pos -lt 0 -or $pos -ne $content.LastIndexOf($Before, [StringComparison]::Ordinal)) {
        throw "The 016 hook no longer matches $Source"
    }
    [IO.File]::WriteAllText($Output, $content.Replace($Before, $After))
}

function Copy-LabTree([string]$Repo, [string]$Scratch) {
    # Include the current working tree, including new Go files. Never mirror the
    # repository root, ignored files, developer tools, local keys or old outputs.
    $paths = @('go.mod','go.sum','cmd','frontend','installer','internal','licenses','rules/presets',
        'engines/engines.lock','third_party/wf','tools/build-singbox-stats.ps1','tools/testdata/stats',
        'tools/fetchengines','tools/signrelease')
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

    $lab = "$Repo\tests\lab"
    Copy-LabSource "$lab\key-016.go.in" "$Scratch\key016.go"
    Copy-LabSource "$lab\feed-016.go.in" "$Scratch\feed016.go.in"
    Copy-LabSource "$lab\driver-016.go.in" "$Scratch\cmd\lab016\main.go"
    foreach ($file in 'download.go','autodownload.go','release_check.go','install_windows.go') {
        Copy-LabSource "$Scratch\cmd\vpnui\$file" "$Scratch\cmd\lab016\$file"
    }
    Copy-LabSource "$Scratch\cmd\updatehelper\runner_windows.go" "$Scratch\cmd\lab016\runner_windows.go"
    # Redirect only the two update clients, leaving unrelated HTTP traffic alone.
    $package = 'packageSource{key: selfupdate.PublicKey(), cache: cache}'
    $fixture = 'packageSource{key: selfupdate.PublicKey(), cache: cache, transport: feed016{}}'
    Write-LabPatch "$Scratch\cmd\vpnui\download.go" "$Scratch\download016.go.in" $package $fixture
    $emit = 'v.app.Event.Emit(releaseProgressEvent, v.UpdateProgress())'
    Write-LabPatch "$Scratch\cmd\vpnui\update.go" "$Scratch\update016.go.in" $emit "recordLab016(v.UpdateProgress()); $emit"

    $installer = "$Scratch\installer"
    [IO.File]::WriteAllText("$installer\build-016.ps1", ${function:Build-LabBundles}.ToString())
    Write-LabPatch "$installer\bootstrap.ps1" "$installer\bootstrap-016.ps1" `
        '& (Join-Path $PSScriptRoot ''build.ps1'') -WixExtensionsDirectory $extensionDirectories @PSBoundParameters' `
        '& (Join-Path $PSScriptRoot ''build-016.ps1'') -SourceRoot $root -Extensions $extensionDirectories'
    foreach ($name in 'bootstrap-016.ps1','build-016.ps1','build.ps1','toolchain.ps1') { Assert-LabSyntax "$installer\$name" }
}

function Invoke-LabChild([string]$File, [string]$Arguments, [string]$Directory, [int]$Seconds) {
    $start = [Diagnostics.ProcessStartInfo]::new($File, $Arguments)
    $start.WorkingDirectory = $Directory
    $start.UseShellExecute = $false
    $start.EnvironmentVariables.Remove('SPLITWAY_UPDATE_SEED')
    $process = [Diagnostics.Process]::Start($start)
    try {
        if (!$process.WaitForExit($Seconds * 1000)) {
            & "$env:SystemRoot\System32\taskkill.exe" /PID $process.Id /T /F
            if ($LASTEXITCODE -ne 0) { throw "Timeout and cleanup failure for $File." }
            throw "Timeout after $Seconds seconds for $File."
        }
        if ($process.ExitCode -ne 0) { throw "$File failed with exit code $($process.ExitCode)." }
    } finally { $process.Dispose() }
}

function Publish-LabKit([string]$Kit, [string]$Destination, $ScriptHashes) {
    $metadata = [IO.File]::ReadAllText("$Kit\kit.json") | ConvertFrom-Json
    $metadata.scripts = $ScriptHashes
    [IO.File]::WriteAllText("$Kit\kit.json", ($metadata | ConvertTo-Json -Depth 4))
    $assets = [ordered]@{
        'A\SplitwaySetup.exe'=$metadata.a.installerSha256
        'B\SplitwaySetup.exe'=$metadata.b.installerSha256
        'driver.exe'=$metadata.driverSha256
    }
    foreach ($name in $ScriptHashes.Keys) { $assets[$name] = $ScriptHashes[$name] }
    foreach ($name in 'B\update.json','B\update.json.sig','build.json','kit.json') {
        $assets[$name] = Get-LabHash "$Kit\$name"
    }
    foreach ($path in ([IO.Path]::GetDirectoryName($Destination)), $Destination, "$Destination\A", "$Destination\B") {
        [void][IO.Directory]::CreateDirectory($path)
        if ([IO.File]::GetAttributes($path) -band [IO.FileAttributes]::ReparsePoint) { throw "Unexpected output link: $path" }
    }
    # Publish only named assets, kit.json last. Leave runs and lab inputs alone.
    foreach ($name in $assets.Keys) {
        $output = "$Destination\$name"
        if ([IO.File]::Exists($output) -and ([IO.File]::GetAttributes($output) -band [IO.FileAttributes]::ReparsePoint)) {
            throw "Unexpected output link: $output"
        }
        [IO.File]::Copy("$Kit\$name", $output, $true)
        if ((Get-LabHash $output) -ne $assets[$name]) { throw "Staged file mismatch: $name" }
        if ($name.EndsWith('.ps1')) { Assert-LabSyntax $output }
    }
}

if ($PSVersionTable.PSVersion.Major -ne 5 -or $PSVersionTable.PSVersion.Minor -ne 1 -or ![Environment]::Is64BitProcess) {
    throw 'Use 64-bit Windows PowerShell 5.1 on the Windows host.'
}
$repo = [IO.Path]::GetFullPath([IO.Path]::Combine($PSScriptRoot,'..','..'))
if ($repo -notmatch '^[A-Za-z]:\\' -or $LabRoot -notmatch '^[A-Za-z]:\\' -or $LabRoot.Contains("'")) {
    throw 'Use local Windows host paths without single quotes.'
}
$LabRoot = [IO.Path]::GetFullPath($LabRoot).TrimEnd('\')
if ($LabRoot -eq $repo -or $LabRoot.StartsWith("$repo\", [StringComparison]::OrdinalIgnoreCase)) {
    throw 'The lab must be outside the checkout.'
}
if (!$CheckOnly -and ![IO.Directory]::Exists($LabRoot)) { throw "Lab root not found: $LabRoot" }
& "$PSScriptRoot\test-016.ps1"
$target = "$LabRoot\run\016"
$work = [IO.Path]::Combine([IO.Path]::GetTempPath(), 'SW016-' + [guid]::NewGuid().ToString('N'))
$kit = "$work\kit"
[void][IO.Directory]::CreateDirectory($kit)
try {
    $scripts = [ordered]@{}
    foreach ($file in 'run-016.ps1','state-016.ps1','run-011-client.ps1','etl-015.ps1') {
        Assert-LabSyntax "$PSScriptRoot\$file"
        $scripts[$file] = Get-LabHash "$PSScriptRoot\$file"
        Copy-LabSource "$PSScriptRoot\$file" "$kit\$file"
    }
    Copy-LabTree $repo $work
    if ($CheckOnly) {
        Write-Host 'PASS source staging and PowerShell syntax. No build or VM checks performed.'
        return
    }

    $arguments = '-NoProfile -NonInteractive -ExecutionPolicy Bypass -File "' + "$work\installer\bootstrap-016.ps1" + '"'
    Invoke-LabChild "$PSHOME\powershell.exe" $arguments $work 7200
    Write-Host '[016] Verifying the signed fixture without executing the installer...'
    Invoke-LabChild "$kit\driver.exe" '' $kit 180
    Publish-LabKit $kit $target $scripts
} finally {
    if ($CheckOnly) { [IO.Directory]::Delete($work, $true) }
    else { Remove-Item -LiteralPath $work -Recurse -Force }
}

$unc = '\\tsclient\' + $LabRoot[0] + $LabRoot.Substring(2)
$guest = "$unc\run\016"
Write-Host "Ready $target (lab only, 1.3.160 -> 1.3.161). Do not publish these installers."
Write-Host 'Run in elevated Windows PowerShell in a clean Windows 11 guest'
Write-Host "powershell.exe -NoProfile -NonInteractive -ExecutionPolicy Bypass -File '$guest\run-016.ps1' -VM -LabRoot '$unc' -InstallerPath '$guest\A\SplitwaySetup.exe'"
