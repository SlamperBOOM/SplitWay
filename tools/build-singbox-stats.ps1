# Build the pinned SplitWay core. Called by go run ./tools/fetchengines.
# Standalone: .\tools\build-singbox-stats.ps1 -Destination <empty directory>
# Windows x64, tar.exe and a Go toolchain supporting GOTOOLCHAIN are required.
# Only this child build selects Go 1.27.3. The service and UI keep their release Go.
[CmdletBinding()]
param(
    [Parameter(Mandatory)][string]$Destination,
    [string]$SourceArchive
)
$ErrorActionPreference = 'Stop'

# The Windows PowerShell child launched from pwsh may lack Get-FileHash.
function Get-CoreFileSha256([string]$Path) {
    $file = (Resolve-Path -LiteralPath $Path).ProviderPath
    $sha = [System.Security.Cryptography.SHA256]::Create()
    try {
        $stream = [System.IO.File]::OpenRead($file)
        try {
            return [System.BitConverter]::ToString($sha.ComputeHash($stream)).Replace('-', '')
        } finally { $stream.Dispose() }
    } finally { $sha.Dispose() }
}

$root = Split-Path -Parent $PSScriptRoot
$lock = Get-Content -Raw -LiteralPath (Join-Path $root 'engines\engines.lock') | ConvertFrom-Json
$engine = $lock.engines | Where-Object name -eq 'sing-box'
$source = $engine.source[0]
if ($engine.version -ne '1.14.4-splitway.1' -or $source.sha256 -ne '0958ccd23b1ea9a141d715d15478b1e040fd04bcca19d8ff5529636b1b753e18') {
    throw 'Revalidate the stats overlay before changing upstream.'
}
$out = Join-Path (Resolve-Path -LiteralPath $Destination).Path 'splitway-core.exe'
if (Test-Path -LiteralPath $out) { throw 'Use an empty output directory.' }
$work = Join-Path ([IO.Path]::GetTempPath()) ('splitway-build-' + [guid]::NewGuid().ToString('N'))
$settings = @{
    GOOS='windows'; GOARCH='amd64'; GOAMD64='v1'; CGO_ENABLED='0'
    GOWORK='off'; GOFLAGS=''; GOTOOLCHAIN='go1.27.3'; GOROOT=''; GOEXPERIMENT=''
}
$old = @{}
[void](New-Item -ItemType Directory -Path $work)
try {
    foreach ($key in $settings.Keys) {
        $old[$key] = [Environment]::GetEnvironmentVariable($key)
        [Environment]::SetEnvironmentVariable($key, $settings[$key])
    }
    $version = & go env GOVERSION
    if ($LASTEXITCODE -ne 0 -or $version -ne 'go1.27.3') { throw 'Go 1.27.3 required.' }
    if (!$SourceArchive) {
        $SourceArchive = Join-Path $work 'source.tar.gz'
        Invoke-WebRequest -UseBasicParsing -Uri $source.url -OutFile $SourceArchive -TimeoutSec 300
    }
    if ((Get-CoreFileSha256 $SourceArchive) -ne $source.sha256) { throw 'Upstream SHA-256 mismatch.' }
    & tar.exe -xzf $SourceArchive -C $work --strip-components=1
    if ($LASTEXITCODE -ne 0) { throw 'Could not extract upstream.' }
    $overlay = Join-Path $PSScriptRoot 'testdata\stats'
    if ((Get-CoreFileSha256 (Join-Path $overlay 'server.go')) -ne 'b27975299157bc6ecdc6bc284db449a61689e76cec0ed5de04f914e913d1666a') {
        throw 'Stats transport SHA-256 mismatch.'
    }
    foreach ($file in 'server.go','splitway_test.go','splitway_counters_test.go') {
        Copy-Item -LiteralPath (Join-Path $overlay $file) -Destination (Join-Path $work 'experimental\v2rayapi') -Force
    }
    Push-Location $work
    try {
        & go test -mod=readonly -count=1 -tags with_v2ray_api -v ./experimental/v2rayapi
        if ($LASTEXITCODE -ne 0) { throw 'Counter or transport tests failed.' }
        $tags = (Get-Content -Raw release/DEFAULT_BUILD_TAGS_WINDOWS).Trim() + ',with_v2ray_api'
        $ld = '-X github.com/sagernet/sing-box/constant.Version=1.14.4-splitway.1 ' +
            (Get-Content -Raw release/LDFLAGS).Trim() + ' -s -w -buildid='
        & go build -mod=readonly -trimpath -buildvcs=false -tags $tags -ldflags $ld -o splitway-core.exe ./cmd/sing-box
        if ($LASTEXITCODE -ne 0) { throw 'Core build failed.' }
        $hash = Get-CoreFileSha256 'splitway-core.exe'
        if ($hash -ne $engine.binaries.'splitway-core.exe') {
            throw "Unexpected output SHA-256 $hash"
        }
        [IO.File]::Copy((Join-Path $work 'splitway-core.exe'), $out, $false)
        Write-Output "$out $hash"
    } finally { Pop-Location }
} finally {
    foreach ($key in $old.Keys) { [Environment]::SetEnvironmentVariable($key, $old[$key]) }
    Remove-Item -LiteralPath $work -Recurse -Force
}
