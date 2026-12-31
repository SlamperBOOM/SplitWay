# Host only. Build from the current checkout into a fresh output directory.
[CmdletBinding()]
param([string]$LabRoot='D:\Projects\Vibecoded\CustomVPNClient-lab',[string]$Version='1.3.21')
$ErrorActionPreference='Stop'
$root=(Resolve-Path "$PSScriptRoot\..\..").Path
$dest=Join-Path $LabRoot 'run\021'
[void][IO.Directory]::CreateDirectory($dest)
$zig=Join-Path $dest 'zig-x86_64-windows-0.15.2'
if(Test-Path "$zig\zig.exe"){$env:PATH="$zig;$env:PATH"}
$out=Join-Path $dest ('build-'+[guid]::NewGuid().ToString('N'))
$meta=[ordered]@{version=$Version}
& "$root\installer\build.ps1" -Version $Version -OutputDirectory $out 6>&1 | ForEach-Object {
    $msg="$_"
    Write-Host $msg
    if($msg -match 'splitway-(svc|ui)\.exe:.*SHA256=([0-9A-Fa-f]{64})'){
        $key=if($Matches[1] -eq 'svc'){'serviceSha256'}else{'uiSha256'}
        $meta[$key]=$Matches[2]
    }
}
$meta.coreSha256=(Get-FileHash "$root\engines\bin\sing-box\splitway-core.exe").Hash
if(!$meta.serviceSha256 -or !$meta.uiSha256){throw 'Missing binary hashes'}
$exe=Join-Path $out 'SplitwaySetup.exe'
if([Diagnostics.FileVersionInfo]::GetVersionInfo($exe).ProductVersion -ne $Version){throw 'Wrong build'}
$meta.installerSha256=(Get-FileHash $exe).Hash
Copy-Item -LiteralPath $exe -Destination "$dest\SplitwaySetup.exe"
if((Get-FileHash "$dest\SplitwaySetup.exe").Hash -ne $meta.installerSha256){throw 'Staging failed'}
$meta | ConvertTo-Json | Set-Content "$dest\build.json" -Encoding UTF8
Write-Host "Staged $dest"

& "$PSScriptRoot\stage-021.ps1" -LabRoot $LabRoot
