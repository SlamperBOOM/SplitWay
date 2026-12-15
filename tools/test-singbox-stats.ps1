# Local release smoke test. Run from either shell with both shells on PATH.
[CmdletBinding()]
param([string]$SourceArchive, [switch]$Child)
$ErrorActionPreference = 'Stop'

if ($Child) {
    Write-Output "Testing $($PSVersionTable.PSEdition) $($PSVersionTable.PSVersion)"
    function Get-FileHash { throw 'Unexpected dependency on Get-FileHash' }
    $build = Join-Path $PSScriptRoot 'build-singbox-stats.ps1'
    $out = Join-Path ([IO.Path]::GetTempPath()) ('splitway-check-' + [guid]::NewGuid().ToString('N'))
    [void](New-Item -ItemType Directory -Path $out)
    try {
        $bad = Join-Path $out 'invalid archive.tar.gz'
        [IO.File]::WriteAllText($bad, 'invalid')
        try {
            & $build -Destination $out -SourceArchive $bad
            throw 'Invalid source archive accepted'
        } catch {
            if ($_.Exception.Message -ne 'Upstream SHA-256 mismatch.') { throw }
            Write-Output 'Invalid source archive rejected'
        }
        Remove-Item -LiteralPath $bad
        & $build -Destination $out -SourceArchive $SourceArchive
        if (!(Test-Path -LiteralPath "$out\splitway-core.exe" -PathType Leaf)) { throw 'Missing core' }
    } finally {
        Remove-Item -LiteralPath $out -Recurse -Force
    }
    exit 0
}

foreach ($shell in 'powershell.exe','pwsh.exe') {
    $options = @('-NoProfile','-NonInteractive','-ExecutionPolicy','Bypass','-File',$PSCommandPath,'-Child')
    if ($SourceArchive) { $options += @('-SourceArchive', $SourceArchive) }
    & $shell @options
    if ($LASTEXITCODE -ne 0) { throw "$shell failed with exit code $LASTEXITCODE" }
}
