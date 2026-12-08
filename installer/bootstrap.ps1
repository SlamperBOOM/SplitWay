# Downloads a portable toolchain for build-installer.bat and removes it after the build.
param([ValidatePattern('^[0-9]+\.[0-9]+\.[0-9]+$')][string]$Version)

$ErrorActionPreference = 'Stop'
$ProgressPreference = 'SilentlyContinue'
[Net.ServicePointManager]::SecurityProtocol = [Net.SecurityProtocolType]::Tls12
Add-Type -AssemblyName System.IO.Compression.FileSystem

function Invoke-BuildTool($Tool) {
    & $Tool @args
    if ($LASTEXITCODE -ne 0) { throw "$Tool exited with code $LASTEXITCODE." }
}

function Expand-ToolArchive($Url, $Destination, $Hash, $Algorithm = 'SHA256') {
    $name = [IO.Path]::GetFileName(([uri]$Url).AbsolutePath)
    $archive = Join-Path $toolsDir $name
    Write-Host "[setup] Downloading $name..."
    Invoke-BuildTool curl.exe --fail --location --retry 3 --silent --show-error --output $archive $Url
    if ((Get-FileHash -LiteralPath $archive -Algorithm $Algorithm).Hash -ne $Hash) {
        throw "Checksum mismatch for $name."
    }

    [IO.Compression.ZipFile]::ExtractToDirectory($archive, $Destination)
    Remove-Item -LiteralPath $archive
}

$root = Split-Path $PSScriptRoot -Parent
$toolsDir = Join-Path ([IO.Path]::GetTempPath()) "splitway-build-$([guid]::NewGuid().ToString('N'))"
New-Item -ItemType Directory -Path $toolsDir | Out-Null
Push-Location $toolsDir
try {
    $goDirective = Select-String -LiteralPath (Join-Path $root 'go.mod') -Pattern '^go\s+(\S+)' | Select-Object -First 1
    if (-not $goDirective) { throw 'Missing Go version in go.mod.' }
    $goVersion = 'go' + $goDirective.Matches[0].Groups[1].Value
    $goArchive = "$goVersion.windows-amd64.zip"
    $goReleases = Invoke-RestMethod 'https://go.dev/dl/?mode=json&include=all'
    $goFile = ($goReleases | Where-Object version -eq $goVersion).files | Where-Object filename -eq $goArchive
    if (-not $goFile.sha256) { throw "Go archive $goArchive is missing from the release index." }
    Expand-ToolArchive "https://go.dev/dl/$goArchive" $toolsDir $goFile.sha256

    $nodeVersion = '24.23.0'
    $nodeDir = "node-v$nodeVersion-win-x64"
    Expand-ToolArchive "https://nodejs.org/dist/v$nodeVersion/$nodeDir.zip" $toolsDir `
        '7f8cb5585b380e593928948c25f94dedea987f5f5a8d51fbbf3b2a1511cc8772'

    $dotnetVersion = '6.0.428'
    $env:DOTNET_ROOT = Join-Path $toolsDir 'dotnet'
    Expand-ToolArchive "https://builds.dotnet.microsoft.com/dotnet/Sdk/$dotnetVersion/dotnet-sdk-$dotnetVersion-win-x64.zip" $env:DOTNET_ROOT `
        'c027cb47b264a13e529f8c7f3ba33ac91152b56749c8681fede1d6cd48723ae1e5f04a43bac1302ee81e35a5383f3e169654e5bb7c1d331dc11cce5a95052e32' SHA512

    $wixDir = Join-Path $toolsDir 'wix'
    $env:PATH = "$(Join-Path $toolsDir 'go\bin');$(Join-Path $toolsDir $nodeDir);$env:DOTNET_ROOT;$wixDir;$env:PATH"
    $env:GOTOOLCHAIN = 'local'
    $env:GOOS = 'windows'
    $env:GOARCH = 'amd64'
    $env:GOMODCACHE = Join-Path $toolsDir 'go-mod'
    $env:GOCACHE = Join-Path $toolsDir 'go-cache'
    $env:npm_config_cache = Join-Path $toolsDir 'npm-cache'
    $env:TEMP = (New-Item -ItemType Directory -Path (Join-Path $toolsDir 'tmp')).FullName
    $env:TMP = $env:TEMP
    $env:DOTNET_ROOT_X64 = $env:DOTNET_ROOT
    $env:DOTNET_MULTILEVEL_LOOKUP = '0'
    $env:DOTNET_CLI_HOME = $toolsDir
    $env:DOTNET_NOLOGO = 'true'
    $env:DOTNET_CLI_TELEMETRY_OPTOUT = '1'
    $env:DOTNET_ADD_GLOBAL_TOOLS_TO_PATH = 'false'
    $env:DOTNET_GENERATE_ASPNET_CERTIFICATE = 'false'
    $env:DOTNET_CLI_WORKLOAD_UPDATE_NOTIFY_DISABLE = 'true'
    $env:NUGET_PACKAGES = Join-Path $toolsDir 'nuget-packages'
    $env:NUGET_HTTP_CACHE_PATH = Join-Path $toolsDir 'nuget-cache'

    Write-Host '[setup] Installing WiX and its extensions...'
    $wixVersion = '5.0.2'
    Invoke-BuildTool (Join-Path $env:DOTNET_ROOT 'dotnet.exe') tool install wix --version $wixVersion --tool-path $wixDir
    Invoke-BuildTool wix.exe extension add "WixToolset.Bal.wixext/$wixVersion" "WixToolset.Util.wixext/$wixVersion"

    Set-Location $root
    Write-Host '[setup] Installing frontend packages...'
    Invoke-BuildTool npm.cmd --prefix frontend ci
    Write-Host '[setup] Fetching and verifying engines...'
    Invoke-BuildTool go.exe run ./tools/fetchengines

    Write-Host '[build] Building installer...'
    & (Join-Path $PSScriptRoot 'build.ps1') -WixExtensionsDirectory (Join-Path $toolsDir '.wix\extensions') @PSBoundParameters
} finally {
    Pop-Location
    Write-Host '[cleanup] Removing temporary build tools...'
    Remove-Item -LiteralPath $toolsDir -Recurse -Force
}
