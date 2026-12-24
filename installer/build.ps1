# Builds installer\out\SplitwaySetup-X.Y.Z.exe and its fixed-name copy for updates.
# The Burn bundle wraps Splitway.msi
# (service, GUI, and every engine privately: sing-box, OpenVPN files, ovpn-dco, wintun.dll).
# Every engine file is verified against engines\engines.lock first; a mismatch stops the build.
# Needs: Go, Node (frontend), Zig 0.15.2 (setup window), WiX 5 (`dotnet tool install -g wix`) with the Bal extension
# and Util extensions (`wix extension add -g WixToolset.Bal.wixext/5.0.2 WixToolset.Util.wixext/5.0.2`),
# and the engines fetched with
# `go run ./tools/fetchengines`.
param(
    [ValidateNotNullOrEmpty()][string]$Version,
    [string]$OutputDirectory,
    [string[]]$WixExtensionsDirectory = (Join-Path $env:USERPROFILE '.wix\extensions')
)
$ErrorActionPreference = "Stop"
$root = Split-Path $PSScriptRoot -Parent
. (Join-Path $PSScriptRoot 'toolchain.ps1')
$Version = Get-InstallerVersion $Version
$out = if ($OutputDirectory) { [IO.Path]::GetFullPath($OutputDirectory) } else { Join-Path $PSScriptRoot "out" }
$bin = Join-Path $out "bin"
$engines = Join-Path $root "engines"

function Assert-Hash([string]$path, [string]$want) {
    if (-not (Test-Path $path)) { throw "missing $path (run: go run ./tools/fetchengines)" }
    $got = (Get-FileHash -Algorithm SHA256 $path).Hash.ToLower()
    if ($got -ne $want.ToLower()) { throw "hash mismatch for ${path}: got $got, engines.lock has $want" }
    Write-Host "verified $(Split-Path $path -Leaf)"
}

# --- verify engines against the lock
$lock = Get-Content -Raw (Join-Path $engines "engines.lock") | ConvertFrom-Json
foreach ($e in $lock.engines) {
    $dir = Join-Path $engines "bin\$($e.name)"
    $artifact = Join-Path $dir ([IO.Path]::GetFileName(([uri]$e.url).AbsolutePath))
    Assert-Hash $artifact $e.sha256
    # Every shipped file, extracted under its base name, must match too.
    foreach ($b in $e.binaries.PSObject.Properties) { Assert-Hash (Join-Path $dir (Split-Path $b.Name -Leaf)) $b.Value }
}

# Verify the release toolchain before changing any existing output.
Push-Location $root
$previousToolchain = $env:GOTOOLCHAIN
try {
    $env:GOTOOLCHAIN = 'local'
    Assert-ReleaseGo
    $zigVersion = zig.exe version
    if ($LASTEXITCODE -or $zigVersion -cne $releaseZigVersion) { throw "Expected Zig $releaseZigVersion." }
    if ($OutputDirectory) {
        # A separate build must not overwrite an existing installer or directory.
        New-Item -ItemType Directory -Path $out | Out-Null
    } elseif (Test-Path -LiteralPath $bin) {
        # Keep previous versioned installers and Linux packages in the output directory.
        Remove-Item -LiteralPath $bin -Recurse -Force
    }
    New-Item -ItemType Directory -Force $bin | Out-Null
    # Only the bootstrapper loads this DLL. Keep the client MSI independent of it.
    $cc = @('cc','-target','x86_64-windows-gnu','-Os','-Wall','-Wextra','-Werror')
    $focusTest = Join-Path $bin 'focus-test.exe'
    $focusObject = Join-Path $bin 'focus.obj'
    $focusDll = Join-Path $bin 'SplitwayFocus.dll'
    zig.exe @cc -s -o $focusTest (Join-Path $PSScriptRoot 'focus-test.c')
    if ($LASTEXITCODE) { throw 'Failed to build setup focus tests.' }
    & $focusTest
    if ($LASTEXITCODE) { throw 'Setup focus tests failed.' }
    zig.exe @cc -c -o $focusObject (Join-Path $PSScriptRoot 'focus.c')
    if ($LASTEXITCODE) { throw 'Failed to compile setup focus module.' }
    zig.exe cc -target x86_64-windows-gnu -shared -s -nostdlib '-Wl,--entry,DllMain' -o $focusDll $focusObject -luser32 -lkernel32
    if ($LASTEXITCODE) { throw 'Failed to link setup focus module.' }

    npm.cmd --prefix frontend run build
    if ($LASTEXITCODE) { throw "frontend build failed" }
    go build -trimpath "-ldflags=-X main.version=$Version" -o (Join-Path $bin "splitway-svc.exe") ./cmd/vpnsvc
    if ($LASTEXITCODE) { throw "go build splitway-svc failed" }
    go build -trimpath "-ldflags=-H=windowsgui -X main.clientVersion=$Version" -o (Join-Path $bin "splitway-ui.exe") ./cmd/vpnui
    if ($LASTEXITCODE) { throw "go build splitway-ui failed" }
    go build -trimpath "-ldflags=-H=windowsgui -X main.clientVersion=$Version" -o (Join-Path $bin "splitway-update.exe") ./cmd/updatehelper
    if ($LASTEXITCODE) { throw "go build splitway-update failed" }
    Assert-ReleaseBinary (Join-Path $bin 'splitway-update.exe')
    Assert-ReleaseBinary (Join-Path $bin 'splitway-svc.exe')
    Assert-ReleaseBinary (Join-Path $bin 'splitway-ui.exe')
} finally {
    $env:GOTOOLCHAIN = $previousToolchain
    Pop-Location
}

# --- MSI, then the bundle around it
$extensions = Get-WixExtensionFiles
$extensionPaths = @{}
foreach ($package in $extensions.Keys) {
    $extensionPaths[$package] = Find-WixExtension $WixExtensionsDirectory $extensions[$package]
    if (-not $extensionPaths[$package]) {
        throw "missing WiX extension: $($extensions[$package])"
    }
}
$bal = $extensionPaths['WixToolset.Bal.wixext']
$util = $extensionPaths['WixToolset.Util.wixext']
$msi = Join-Path $bin "Splitway.msi"
wix build -arch x64 -ext $util -d "Version=$Version" -d "BinDir=$bin" -d "EnginesDir=$engines" -d "LicensesDir=$(Join-Path $root 'licenses')" `
    -o $msi (Join-Path $PSScriptRoot "Splitway.wxs")
if ($LASTEXITCODE) { throw "wix build (msi) failed" }
$bundle = Join-Path $bin 'SplitwaySetup.exe'
wix build -arch x64 -ext $bal -ext $util -d "Version=$Version" -d "ClientMsi=$msi" -d "FocusDll=$focusDll" `
    -o $bundle (Join-Path $PSScriptRoot "Bundle.wxs")
if ($LASTEXITCODE) { throw "wix build (bundle) failed" }
if ([Diagnostics.FileVersionInfo]::GetVersionInfo($bundle).ProductVersion -cne $Version) {
    throw "Expected installer version $Version."
}
# The signed manifest and existing Windows clients require SplitwaySetup.exe.
$versioned = [IO.Path]::Combine($out, "SplitwaySetup-$Version.exe")
[IO.File]::Copy($bundle, $versioned, $true)
[IO.File]::Copy($bundle, [IO.Path]::Combine($out, 'SplitwaySetup.exe'), $true)
Remove-Item -LiteralPath $bin -Recurse -Force
Write-Host "installer ready: $versioned"
