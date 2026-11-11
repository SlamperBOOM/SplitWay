# Merge gate (constitution: go vet, linting, and unit tests must pass before merge).
$ErrorActionPreference = 'Stop'
Set-Location (Join-Path $PSScriptRoot '..')

function Step($name, [scriptblock]$cmd) {
    Write-Host "==> $name"
    & $cmd
    if ($LASTEXITCODE -ne 0) { Write-Error "$name failed (exit $LASTEXITCODE)" }
}

Step 'go vet' { go vet ./... }
if (-not (Get-Command golangci-lint -ErrorAction SilentlyContinue)) {
    Write-Error 'golangci-lint not found; install: go install github.com/golangci/golangci-lint/v2/cmd/golangci-lint@latest'
}
Step 'golangci-lint' { golangci-lint run }
Step 'go test' { go test ./... }
Write-Host 'All checks passed.'
