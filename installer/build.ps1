# Builds installer\out\SplitwaySetup.exe: a Burn bundle around Splitway.msi
# (service, GUI, and every engine privately: sing-box, OpenVPN files, ovpn-dco, wintun.dll).
# Every engine file is verified against engines\engines.lock first; a mismatch stops the build.
# Needs: Go, Node (frontend), WiX 5 (`dotnet tool install -g wix`) with the Bal extension
# and Util extensions (`wix extension add -g WixToolset.Bal.wixext/5.0.2 WixToolset.Util.wixext/5.0.2`),
# and the engines fetched with
# `go run ./tools/fetchengines`.
param(
    [ValidatePattern('^\d+\.\d+\.\d+$')][string]$Version = "1.0.0",
    [string]$OutputDirectory,
    [string]$WixExtensionsDirectory = (Join-Path $env:USERPROFILE '.wix\extensions')
)
$ErrorActionPreference = "Stop"
$root = Split-Path $PSScriptRoot -Parent
. (Join-Path $PSScriptRoot 'toolchain.ps1')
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
    if ($OutputDirectory) {
        # A separate build must not overwrite an existing installer or directory.
        New-Item -ItemType Directory -Path $out | Out-Null
    } else {
        Remove-Item -LiteralPath $out -Recurse -Force -ErrorAction SilentlyContinue
    }
    New-Item -ItemType Directory -Force $bin | Out-Null
    npm.cmd --prefix frontend run build
    if ($LASTEXITCODE) { throw "frontend build failed" }
    go build -trimpath "-ldflags=-X main.version=$Version" -o (Join-Path $bin "splitway-svc.exe") ./cmd/vpnsvc
    if ($LASTEXITCODE) { throw "go build splitway-svc failed" }
    go build -trimpath "-ldflags=-H=windowsgui -X main.clientVersion=$Version" -o (Join-Path $bin "splitway-ui.exe") ./cmd/vpnui
    if ($LASTEXITCODE) { throw "go build splitway-ui failed" }
    Assert-ReleaseBinary (Join-Path $bin 'splitway-svc.exe')
    Assert-ReleaseBinary (Join-Path $bin 'splitway-ui.exe')
} finally {
    $env:GOTOOLCHAIN = $previousToolchain
    Pop-Location
}

# --- MSI, then the bundle around it
# The 5.0.x Bal package names its dll differently from the package, so `-ext <name>` misses it.
$bal = Join-Path $WixExtensionsDirectory 'WixToolset.Bal.wixext\5.0.2\wixext5\WixToolset.BootstrapperApplications.wixext.dll'
$util = Join-Path $WixExtensionsDirectory 'WixToolset.Util.wixext\5.0.2\wixext5\WixToolset.Util.wixext.dll'
foreach ($extension in @($bal, $util)) {
    if (-not (Test-Path -LiteralPath $extension)) { throw "missing WiX extension: $extension" }
}
$msi = Join-Path $bin "Splitway.msi"
wix build -arch x64 -ext $util -d "Version=$Version" -d "BinDir=$bin" -d "EnginesDir=$engines" -d "LicensesDir=$(Join-Path $root 'licenses')" `
    -o $msi (Join-Path $PSScriptRoot "Splitway.wxs")
if ($LASTEXITCODE) { throw "wix build (msi) failed" }
wix build -arch x64 -ext $bal -d "Version=$Version" -d "ClientMsi=$msi" `
    -o (Join-Path $out "SplitwaySetup.exe") (Join-Path $PSScriptRoot "Bundle.wxs")
if ($LASTEXITCODE) { throw "wix build (bundle) failed" }
Remove-Item (Join-Path $out "*.wixpdb") -ErrorAction SilentlyContinue
Remove-Item $bin -Recurse -Force
Write-Host "installer ready: $(Join-Path $out 'SplitwaySetup.exe')"
