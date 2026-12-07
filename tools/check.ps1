# Merge gate (constitution: go vet, linting, and unit tests must pass before merge), plus the
# frontend typecheck and a check that licenses/THIRD-PARTY-NOTICES.txt matches the dependencies.
# -Race adds the race detector on the concurrent packages; it needs gcc (cgo).
param([switch]$Race)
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
Step 'frontend typecheck' { Push-Location frontend; try { npm run typecheck } finally { Pop-Location } }
Step 'licence notices' { go run ./tools/notices -check }
if ($Race) {
    if (-not (Get-Command gcc -ErrorAction SilentlyContinue)) {
        Write-Error 'go test -race needs gcc (MinGW-w64) on PATH; install: winget install BrechtSanders.WinLibs.POSIX.UCRT, then open a new terminal'
    }
    $env:CGO_ENABLED = '1'
    Step 'go test -race' { go test -race ./internal/session/... ./internal/ipc/... ./tests/contract/... ./tests/integration/... }
}
Write-Host 'All checks passed.'
