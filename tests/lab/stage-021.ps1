param([string]$LabRoot)
$ErrorActionPreference='Stop'
$root=(Resolve-Path "$PSScriptRoot\..\..").Path
$dest=Join-Path $LabRoot 'run\021'
$meta=Get-Content "$dest\build.json" -Raw -Encoding UTF8 | ConvertFrom-Json
$inputs=@{}
Push-Location $root
try {
    go test -c -o "$dest\archive-tests.exe" ./cmd/vpnui
    if($LASTEXITCODE){throw 'Go test binary failed'}
}finally{Pop-Location}
foreach($file in 'awg-plain-wireguard.conf','ovpn-cert.ovpn'){
    Copy-Item "$root\tests\testdata\profiles\valid\$file" -Destination $dest
}
foreach($file in 'awg-plain-wireguard.conf','ovpn-cert.ovpn','archive-tests.exe'){
    $inputs[$file]=(Get-FileHash "$dest\$file").Hash
}
$meta | Add-Member -NotePropertyName inputs -NotePropertyValue $inputs -Force
$meta | ConvertTo-Json -Depth 5 | Set-Content "$dest\build.json" -Encoding UTF8
foreach($file in 'run-021.ps1','test-021.ps1','prepare-021.ps1','stage-021.ps1'){
    Copy-Item "$PSScriptRoot\$file" -Destination $dest
    if((Get-FileHash "$PSScriptRoot\$file").Hash -ne (Get-FileHash "$dest\$file").Hash){throw 'Staging mismatch'}
}
& "$dest\test-021.ps1"
