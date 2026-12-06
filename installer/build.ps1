# Builds installer\out\CustomVPNClientSetup.exe: a Burn bundle around CustomVPNClient.msi
# (service, GUI, and every engine privately: sing-box, OpenVPN files, ovpn-dco, wintun.dll).
# Every engine file is verified against engines\engines.lock first; a mismatch stops the build.
# Needs: Go, Node (frontend), WiX 5 (`dotnet tool install -g wix`) with the Bal extension
# and Util extensions (`wix extension add -g WixToolset.Bal.wixext/5.0.2 WixToolset.Util.wixext/5.0.2`),
# and the engines fetched with
# `go run ./tools/fetchengines`.
param([string]$Version = "0.2.0")
$ErrorActionPreference = "Stop"
$root = Split-Path $PSScriptRoot -Parent
$out = Join-Path $PSScriptRoot "out"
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

# --- build the service and the GUI
Remove-Item $out -Recurse -Force -ErrorAction SilentlyContinue
New-Item -ItemType Directory -Force $bin | Out-Null
Push-Location (Join-Path $root "frontend")
try { npm run build; if ($LASTEXITCODE) { throw "frontend build failed" } } finally { Pop-Location }
Push-Location $root
try {
    go build -trimpath "-ldflags=-X main.version=$Version" -o (Join-Path $bin "vpnsvc.exe") ./cmd/vpnsvc
    if ($LASTEXITCODE) { throw "go build vpnsvc failed" }
    go build -trimpath "-ldflags=-H=windowsgui -X main.clientVersion=$Version" -o (Join-Path $bin "vpnui.exe") ./cmd/vpnui
    if ($LASTEXITCODE) { throw "go build vpnui failed" }
} finally { Pop-Location }

# --- MSI, then the bundle around it
# The 5.0.x Bal package names its dll differently from the package, so `-ext <name>` misses it.
$bal = Join-Path $env:USERPROFILE ".wix\extensions\WixToolset.Bal.wixext\5.0.2\wixext5\WixToolset.BootstrapperApplications.wixext.dll"
if (-not (Test-Path $bal)) { throw "missing the WiX Bal extension (run: wix extension add -g WixToolset.Bal.wixext/5.0.2)" }
$msi = Join-Path $bin "CustomVPNClient.msi"
wix build -arch x64 -ext WixToolset.Util.wixext -d "Version=$Version" -d "BinDir=$bin" -d "EnginesDir=$engines" -d "LicensesDir=$(Join-Path $root 'licenses')" `
    -o $msi (Join-Path $PSScriptRoot "CustomVPNClient.wxs")
if ($LASTEXITCODE) { throw "wix build (msi) failed" }
wix build -arch x64 -ext $bal -d "Version=$Version" -d "ClientMsi=$msi" `
    -o (Join-Path $out "CustomVPNClientSetup.exe") (Join-Path $PSScriptRoot "Bundle.wxs")
if ($LASTEXITCODE) { throw "wix build (bundle) failed" }
Remove-Item (Join-Path $out "*.wixpdb") -ErrorAction SilentlyContinue
Remove-Item $bin -Recurse -Force
Write-Host "installer ready: $(Join-Path $out 'CustomVPNClientSetup.exe')"
