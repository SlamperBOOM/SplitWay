param([string]$LabRoot = 'D:\Projects\Vibecoded\CustomVPNClient-lab')
$ErrorActionPreference = 'Stop'
$kit = Join-Path $LabRoot 'run\013-v2'
[void][IO.Directory]::CreateDirectory($kit)
Push-Location "$PSScriptRoot\..\.."
try {
    node tests/lab/build-013.cjs "$kit\ui.html"
    if ($LASTEXITCODE) {throw 'UI build failed'}
    go test -c -o "$kit\subscriptions.test.exe" ./internal/subscription
    if ($LASTEXITCODE) {throw 'Go test build failed'}
    go build -o "$kit\edge013.exe" ./tests/lab/edge013
    if ($LASTEXITCODE) {throw 'Edge helper build failed'}
    $hashes = [ordered]@{}
    foreach ($file in 'run-013.ps1','test-013.ps1','ui.html','subscriptions.test.exe','edge013.exe') {
        if ($file.EndsWith('.ps1')) {
            Copy-Item -LiteralPath "$PSScriptRoot\$file" -Destination $kit -Force
            if ((Get-FileHash "$PSScriptRoot\$file").Hash -ne (Get-FileHash "$kit\$file").Hash) {throw "Mismatch $file"}
        }
        $hashes[$file] = (Get-FileHash "$kit\$file").Hash
    }
    $hashes | ConvertTo-Json | Set-Content "$kit\build.json" -Encoding ASCII
    foreach ($dir in $PSScriptRoot,$kit) {
        powershell.exe -NoProfile -NonInteractive -ExecutionPolicy Bypass -File "$dir\test-013.ps1"
        if ($LASTEXITCODE) {throw 'Fixture tests failed'}
    }
    $unc = '\\tsclient\' + $LabRoot.Replace(':','')
    Write-Output "Ready: powershell.exe -NoProfile -NonInteractive -ExecutionPolicy Bypass -File '$unc\run\013-v2\run-013.ps1' -VM -LabRoot '$unc'"
} finally { Pop-Location }
