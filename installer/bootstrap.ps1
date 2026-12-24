# Uses installed build tools and downloads missing ones into a temporary directory.
param(
    [ValidateNotNullOrEmpty()][string]$Version,
    [ValidateNotNullOrEmpty()][string]$OutputDirectory,
    [ValidateNotNullOrEmpty()][string]$GoTestPattern
)

$ErrorActionPreference = 'Stop'
$ProgressPreference = 'SilentlyContinue'
[Net.ServicePointManager]::SecurityProtocol = [Net.SecurityProtocolType]::Tls12
Add-Type -AssemblyName System.IO.Compression.FileSystem

function Invoke-BuildTool($Tool) {
    & $Tool @args
    if ($LASTEXITCODE -ne 0) { throw "$Tool exited with code $LASTEXITCODE." }
}

function Get-ToolCandidates($Name, $DefaultDirectory) {
    $paths = (Get-Command $Name -CommandType Application -All -ErrorAction SilentlyContinue).Source
    @($paths; (Join-Path $DefaultDirectory $Name)) |
        Where-Object { $_ -and (Test-Path -LiteralPath $_ -PathType Leaf) } |
        Select-Object -Unique
}

function Get-ToolOutput($Tool) {
    # An installed tool that cannot start should fall through to the portable copy.
    $ErrorActionPreference = 'Continue'
    $output = & $Tool @args 2>$null
    if ($LASTEXITCODE -eq 0) { $output }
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
. (Join-Path $PSScriptRoot 'toolchain.ps1')
$PSBoundParameters['Version'] = Get-InstallerVersion $Version
$toolsDir = Join-Path ([IO.Path]::GetTempPath()) "splitway-build-$([guid]::NewGuid().ToString('N'))"
New-Item -ItemType Directory -Path $toolsDir | Out-Null
Push-Location $toolsDir
try {
    $env:GOTOOLCHAIN = 'local'
    $env:GOROOT = $null
    $env:GOWORK = 'off'
    $env:GOOS = 'windows'
    $env:GOARCH = 'amd64'
    $env:GOMODCACHE = Join-Path $toolsDir 'go-mod'
    $env:GOCACHE = Join-Path $toolsDir 'go-cache'
    $env:npm_config_cache = Join-Path $toolsDir 'npm-cache'
    $env:TEMP = (New-Item -ItemType Directory -Path (Join-Path $toolsDir 'tmp')).FullName
    $env:TMP = $env:TEMP
    $env:DOTNET_MULTILEVEL_LOOKUP = '0'
    $env:DOTNET_CLI_HOME = $toolsDir
    $env:DOTNET_NOLOGO = 'true'
    $env:DOTNET_CLI_TELEMETRY_OPTOUT = '1'
    $env:DOTNET_ADD_GLOBAL_TOOLS_TO_PATH = 'false'
    $env:DOTNET_GENERATE_ASPNET_CERTIFICATE = 'false'
    $env:DOTNET_CLI_WORKLOAD_UPDATE_NOTIFY_DISABLE = 'true'
    $env:NUGET_PACKAGES = Join-Path $toolsDir 'nuget-packages'
    $env:NUGET_HTTP_CACHE_PATH = Join-Path $toolsDir 'nuget-cache'

    $goVersion = Get-ReleaseGoVersion
    $go = Get-ToolCandidates 'go.exe' (Join-Path $env:ProgramW6432 'Go\bin') | Where-Object {
        (Get-ToolOutput $_ version) -ceq "go version $goVersion windows/amd64"
    } | Select-Object -First 1
    if ($go) {
        Write-Host "[setup] Using Go at $go"
    } else {
        $goArchive = "$goVersion.windows-amd64.zip"
        $goReleases = Invoke-RestMethod 'https://go.dev/dl/?mode=json&include=all'
        $goFile = ($goReleases | Where-Object version -eq $goVersion).files | Where-Object filename -eq $goArchive
        if (-not $goFile.sha256) { throw "Go archive $goArchive is missing from the release index." }
        Expand-ToolArchive "https://go.dev/dl/$goArchive" $toolsDir $goFile.sha256
        $go = Join-Path $toolsDir 'go\bin\go.exe'
    }

    $nodeVersion = '24.23.0'
    $node = Get-ToolCandidates 'node.exe' (Join-Path $env:ProgramW6432 'nodejs') | Where-Object {
        $versionOutput = Get-ToolOutput $_ --version
        $versionOutput -match '^v(\d+\.\d+\.\d+)$' -and [version]$Matches[1] -ge [version]$nodeVersion -and
            (Test-Path -LiteralPath (Join-Path (Split-Path $_) 'npm.cmd') -PathType Leaf)
    } | Select-Object -First 1
    if ($node) {
        Write-Host "[setup] Using Node.js at $node"
    } else {
        $nodeDir = "node-v$nodeVersion-win-x64"
        Expand-ToolArchive "https://nodejs.org/dist/v$nodeVersion/$nodeDir.zip" $toolsDir `
            '7f8cb5585b380e593928948c25f94dedea987f5f5a8d51fbbf3b2a1511cc8772'
        $node = Join-Path (Join-Path $toolsDir $nodeDir) 'node.exe'
    }
    $env:PATH = "$(Split-Path $go);$(Split-Path $node);$env:PATH"
    Assert-ReleaseGo

    # Zig supplies the C compiler, Windows headers and linker without installing an SDK.
    $zig = Get-Command zig.exe -CommandType Application -ErrorAction SilentlyContinue | Select-Object -First 1
    if (!$zig -or (Get-ToolOutput $zig.Source version) -cne $releaseZigVersion) {
        $zigDir = "zig-x86_64-windows-$releaseZigVersion"
        Expand-ToolArchive "https://ziglang.org/download/$releaseZigVersion/$zigDir.zip" $toolsDir `
            '3a0ed1e8799a2f8ce2a6e6290a9ff22e6906f8227865911fb7ddedc3cc14cb0c'
        $env:PATH = "$(Join-Path $toolsDir $zigDir);$env:PATH"
    }
    $env:ZIG_GLOBAL_CACHE_DIR = Join-Path $toolsDir 'zig-cache'

    $wix = Get-ToolCandidates 'wix.exe' (Join-Path $env:USERPROFILE '.dotnet\tools') | Where-Object {
        (Get-ToolOutput $_ --version) -match "^$([regex]::Escape($releaseWixVersion))(\+.*)?$"
    } | Select-Object -First 1
    if ($wix) {
        Write-Host "[setup] Using WiX at $wix"
    } else {
        $dotnet = Get-ToolCandidates 'dotnet.exe' (Join-Path $env:ProgramW6432 'dotnet') | Where-Object {
            (Get-ToolOutput $_ --list-sdks) -and
                (Get-ToolOutput $_ --list-runtimes | Where-Object { $_ -match '^Microsoft\.NETCore\.App (?:[6-9]|[1-9]\d+)\.\d+\.\d+ \[' })
        } | Select-Object -First 1
        if ($dotnet) {
            Write-Host "[setup] Using .NET at $dotnet"
            $env:DOTNET_ROOT = Split-Path $dotnet
        } else {
            $dotnetVersion = '6.0.428'
            $env:DOTNET_ROOT = Join-Path $toolsDir 'dotnet'
            Expand-ToolArchive "https://builds.dotnet.microsoft.com/dotnet/Sdk/$dotnetVersion/dotnet-sdk-$dotnetVersion-win-x64.zip" $env:DOTNET_ROOT `
                'c027cb47b264a13e529f8c7f3ba33ac91152b56749c8681fede1d6cd48723ae1e5f04a43bac1302ee81e35a5383f3e169654e5bb7c1d331dc11cce5a95052e32' SHA512
            $dotnet = Join-Path $env:DOTNET_ROOT 'dotnet.exe'
        }
        $env:DOTNET_ROOT_X64 = $env:DOTNET_ROOT
        $wixDir = Join-Path $toolsDir 'wix'
        Write-Host "[setup] Installing WiX $releaseWixVersion..."
        Invoke-BuildTool $dotnet tool install wix --version $releaseWixVersion --tool-path $wixDir
        $wix = Join-Path $wixDir 'wix.exe'
    }
    $env:PATH = "$(Split-Path $wix);$env:PATH"

    $extensionDirectories = @(
        (Join-Path $root '.wix\extensions')
        (Join-Path $env:USERPROFILE '.wix\extensions')
        (Join-Path $toolsDir '.wix\extensions')
    )
    $wixExtensions = Get-WixExtensionFiles
    foreach ($package in $wixExtensions.Keys) {
        if (-not (Find-WixExtension $extensionDirectories $wixExtensions[$package])) {
            Write-Host "[setup] Installing WiX extension $package..."
            Invoke-BuildTool $wix extension add "$package/$releaseWixVersion"
        }
    }

    Set-Location $root
    Write-Host '[setup] Installing frontend packages...'
    Invoke-BuildTool npm.cmd --prefix frontend ci
    Write-Host '[setup] Fetching and verifying engines...'
    Invoke-BuildTool go.exe run ./tools/fetchengines

    # Reuse the pinned Go toolchain and module cache before they are removed.
    if ($GoTestPattern) {
        Write-Host '[test] Running selected Go tests...'
        Invoke-BuildTool go.exe test -count=1 -v -run $GoTestPattern ./...
    }
    [void]$PSBoundParameters.Remove('GoTestPattern')
    Write-Host '[build] Building installer...'
    & (Join-Path $PSScriptRoot 'build.ps1') -WixExtensionsDirectory $extensionDirectories @PSBoundParameters
} finally {
    Pop-Location
    Write-Host '[cleanup] Removing temporary build tools...'
    Remove-Item -LiteralPath $toolsDir -Recurse -Force
}
