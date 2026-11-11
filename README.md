# CustomVPNClient

Windows 11 VPN client with per-profile split tunneling (blacklist / whitelist of domains,
IPs/CIDRs, and applications). v1 protocols: AmneziaWG 3.1 and OpenVPN.

Design documents: [specs/001-vpn-split-tunnel-client/](specs/001-vpn-split-tunnel-client/).

## Layout

- `cmd/vpnsvc` – privileged Windows service (data plane supervisor, WFP filters, IPC server)
- `cmd/vpnui` – unprivileged Wails v3 GUI
- `internal/` – all business logic, testable without administrator rights
- `engines/engines.lock` – pinned sidecar engines (version, URL, SHA-256)
- `tests/` – contract, integration, and VM leak tests

## Requirements

- Go 1.26+ (Wails v3 requirement)
- Node.js (frontend)
- Wails v3 CLI: `go install github.com/wailsapp/wails/v3/cmd/wails3@latest`
- golangci-lint (merge gate)

## Build and test

```powershell
# Fetch and verify pinned engine binaries into engines/bin/
go run ./tools/fetchengines

# Unit and contract tests (no admin rights needed)
go vet ./...
go test ./internal/... ./tests/contract/...

# Full merge gate: vet + lint + tests
./tools/check.ps1

# Leak tests (VM only, as administrator)
go test -tags leak ./tests/leak/...
```

## Service

```powershell
vpnsvc install     # register the Windows service (administrator)
vpnsvc uninstall
vpnsvc --repair    # remove stale filters/adapters and restore network state
```
