# The Linux entry point uses the same default and MSI version limits.
function Get-InstallerVersion([string]$Version) {
    if (!$Version) {
        $Version = [IO.File]::ReadAllText([IO.Path]::Combine($PSScriptRoot, 'VERSION')).TrimEnd([char]13, [char]10)
    }
    if ($Version -cnotmatch '^(0|[1-9][0-9]{0,2})\.(0|[1-9][0-9]{0,2})\.(0|[1-9][0-9]{0,4})\z' -or
        [int]$Matches[1] -gt 255 -or [int]$Matches[2] -gt 255 -or [int]$Matches[3] -gt 65535) {
        throw 'Expected X.Y.Z without leading zeros (maximum 255.255.65535).'
    }
    return $Version
}

# go.mod is the single source of the Windows release toolchain version.
function Get-ReleaseGoVersion {
    $module = Join-Path (Split-Path $PSScriptRoot -Parent) 'go.mod'
    $directive = Select-String -LiteralPath $module -Pattern '^go\s+(\d+\.\d+\.\d+)\s*$' | Select-Object -First 1
    if (-not $directive) { throw 'Expected an exact Go patch version in go.mod.' }
    $version = $directive.Matches[0].Groups[1].Value
    if ([version]$version -lt [version]'1.26.12') { throw 'The release requires Go 1.26.12 or later.' }
    return "go$version"
}

$releaseWixVersion = '5.0.2'
$releaseZigVersion = '0.15.2'

function Get-WixExtensionFiles {
    # Bal's DLL has a different name from its NuGet package.
    @{
        'WixToolset.Bal.wixext' = "WixToolset.Bal.wixext\$releaseWixVersion\wixext5\WixToolset.BootstrapperApplications.wixext.dll"
        'WixToolset.Util.wixext' = "WixToolset.Util.wixext\$releaseWixVersion\wixext5\WixToolset.Util.wixext.dll"
    }
}

function Find-WixExtension($Directories, $RelativePath) {
    foreach ($directory in $Directories) {
        $file = Join-Path $directory $RelativePath
        if (Test-Path -LiteralPath $file -PathType Leaf) { return $file }
    }
}

function Assert-ReleaseGo {
    $expected = Get-ReleaseGoVersion
    $actual = go.exe env GOVERSION
    if ($LASTEXITCODE -ne 0 -or $actual -cne $expected) {
        throw "Expected $expected for packaging, got $actual."
    }
    Write-Host "Release compiler $actual"
}

function Assert-ReleaseBinary([string]$Path) {
    $expected = Get-ReleaseGoVersion
    $metadata = go.exe version $Path
    if ($LASTEXITCODE -ne 0 -or -not $metadata -or -not $metadata.EndsWith(": $expected")) {
        throw "Expected $expected in $Path, got $metadata."
    }
    $hash = (Get-FileHash -LiteralPath $Path -Algorithm SHA256).Hash
    Write-Host "$metadata SHA256=$hash"
}
