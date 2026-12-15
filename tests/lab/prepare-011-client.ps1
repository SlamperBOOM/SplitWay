# Windows host only, ordinary PowerShell 5.1. No installation or service changes.
# Use the offline WiX packaging functions from 008 with the 011 release binaries.
[CmdletBinding()]
param(
    [string]$LabRoot = 'D:\Projects\Vibecoded\CustomVPNClient-lab',
    [switch]$CheckOnly
)
$ErrorActionPreference = 'Stop'
$root = [IO.Path]::GetFullPath([IO.Path]::Combine($PSScriptRoot,'..','..'))
$manifest = "$root\tools\lab\011-build\bundle.json"
$target = [IO.Path]::Combine($LabRoot,'run','011-client-1.0.12')
if ($root -notmatch '^[A-Za-z]:\\' -or $LabRoot -notmatch '^[A-Za-z]:\\') { throw 'Use local host paths.' }
if (!$CheckOnly -and ![IO.Directory]::Exists($LabRoot)) { throw 'LabRoot not found.' }
if (!$CheckOnly -and ([IO.File]::Exists("$target\SplitwaySetup.exe") -or [IO.File]::Exists("$target\build.json"))) {
    throw 'The output already exists. Use the prepared kit or a fresh lab directory.'
}

function Add-Result($Name,$Code,$Reason,$NativeCode) {
    throw "$Name failed ($Reason, exit $NativeCode)."
}
function Get-InputDigest([string]$Path) {
    $stream = [IO.File]::OpenRead($Path)
    $hash = [Security.Cryptography.SHA256]::Create()
    try { [BitConverter]::ToString($hash.ComputeHash($stream)).Replace('-','') }
    finally { $stream.Dispose(); $hash.Dispose() }
}
function Copy-Input([string]$Source,[string]$Destination,[string]$Sha) {
    [void][IO.Directory]::CreateDirectory([IO.Path]::GetDirectoryName($Destination))
    [IO.File]::Copy($Source,$Destination,$false)
    if ((Get-InputDigest $Destination) -ne $Sha) { throw "File mismatch: $Destination" }
}
function Assert-Syntax([string]$File) {
    $tokens = $errors = $null
    $null = [Management.Automation.Language.Parser]::ParseInput([IO.File]::ReadAllText($File),[ref]$tokens,[ref]$errors)
    if ($errors.Count) { throw $errors[0] }
}

# The pin covers the allowlist of source and destination names as well as file hashes.
if ((Get-InputDigest $manifest) -ne '2da30d36504ac1c6f3b918e8e6b1db78b1e90c6b1e17448d4cb4ca32f3401f58') {
    throw 'Wrong build inputs for 011.'
}
$kit = [IO.File]::ReadAllText($manifest) | ConvertFrom-Json
$work = [IO.Path]::Combine([IO.Path]::GetTempPath(),'SW011-'+[guid]::NewGuid().ToString('N'))
$temp = "$work\temp"
[void][IO.Directory]::CreateDirectory($temp)
try {
    Add-Type -AssemblyName System.IO.Compression.FileSystem
    foreach ($pin in $kit.files.psobject.Properties) {
        $path = $pin.Name.Replace('/','\')
        $dest = $path -replace '^tools\\lab\\011-build\\bin\\','bin\'
        Copy-Input "$root\$path" "$work\$dest" $pin.Value
    }
    foreach ($name in 'run-011-client.ps1','test-011-client.ps1') {
        Assert-Syntax "$PSScriptRoot\$name"
        if (!$CheckOnly -and [IO.File]::Exists("$target\$name") -and
            (Get-InputDigest "$PSScriptRoot\$name") -ne (Get-InputDigest "$target\$name")) {
            throw "Different script already exists: $name"
        }
    }
    # Reuse the same MSI and Burn definitions, theme, logo and version as installer/build.ps1.
    [IO.Compression.ZipFile]::ExtractToDirectory("$work\tools\lab\011-build\dotnet-runtime.zip","$work\dotnet")
    foreach ($pkg in 'wix','wixtoolset.util.wixext','wixtoolset.bal.wixext') {
        $pkgDir = "$work\packages\$pkg"
        [IO.Compression.ZipFile]::ExtractToDirectory("$work\tools\lab\008-build\packages\$pkg.5.0.2.nupkg",$pkgDir)
        if ($pkg -eq 'wix') {
            [IO.Directory]::Move("$pkgDir\tools\net6.0\any","$work\wix")
        } else {
            [void][IO.Directory]::CreateDirectory("$work\wixext")
            foreach ($dll in [IO.Directory]::GetFiles("$pkgDir\wixext5",'*.dll')) {
                [IO.File]::Copy($dll,"$work\wixext\$([IO.Path]::GetFileName($dll))")
            }
        }
    }
    Assert-Syntax "$work\tests\lab\candidate-008.ps1"
    . "$work\tests\lab\candidate-008.ps1"
    foreach ($file in 'wixext\WixToolset.BootstrapperApplications.wixext.dll','wixext\WixToolset.Util.wixext.dll',
        'installer\Bundle.wxs','installer\Splitway.wxs','bin\splitway-svc.exe','bin\splitway-ui.exe') {
        if (![IO.File]::Exists("$work\$file")) { throw "Missing $file" }
    }
    $version = Invoke-CandidateProcess 'WiX' "$work\dotnet\dotnet.exe" $work @("$work\wix\wix.dll",'--version') 30
    if ($version -notmatch '5\.0\.2\b') { throw 'Expected WiX 5.0.2' }
    if ($CheckOnly) { Write-Host 'PASS bundle inputs, scripts, offline runtime and WiX'; return }

    $setup = New-CandidateInstaller $work $kit
    $record = [ordered]@{
        version=$kit.version; installerSha256=(Get-Sha256 $setup)
        serviceSha256=$kit.serviceSha256; uiSha256=$kit.uiSha256; coreSha256=$kit.coreSha256
    }
    [void][IO.Directory]::CreateDirectory($target)
    foreach ($name in 'run-011-client.ps1','test-011-client.ps1') {
        if (![IO.File]::Exists("$target\$name")) {
            Copy-Input "$PSScriptRoot\$name" "$target\$name" (Get-Sha256 "$PSScriptRoot\$name")
        }
    }
    [IO.File]::WriteAllText("$work\build.json",($record | ConvertTo-Json))
    Copy-Input $setup "$target\SplitwaySetup.exe" $record.installerSha256
    Copy-Input "$work\build.json" "$target\build.json" (Get-Sha256 "$work\build.json")
    Write-Host "Ready: $target\SplitwaySetup.exe $($record.version) SHA256=$($record.installerSha256)"
    $unc = '\\tsclient\' + $LabRoot[0] + $LabRoot.Substring(2)
    $guest = "$unc\run\011-client-1.0.12"
    Write-Host "Run in elevated Windows PowerShell inside a clean Windows 11 guest:"
    Write-Host "powershell.exe -NoProfile -NonInteractive -ExecutionPolicy Bypass -File '$guest\run-011-client.ps1' -VM -LabRoot '$unc' -InstallerPath '$guest\SplitwaySetup.exe'"
} finally { [IO.Directory]::Delete($work,$true) }
