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

## Installer and release

```powershell
# Builds the service, the GUI and the frontend, verifies every engine against engines.lock,
# then the MSI and the setup bundle: installer/out/CustomVPNClientSetup.exe
powershell -File installer/build.ps1 -Version 0.3.3
```

`-Version` is the only version that counts: it goes into both executables, the MSI and the
bundle. `frontend/package.json` stays at `0.0.0` on purpose. The build needs the WiX 5 CLI
(`dotnet tool install --global wix`) with the Util and Bal 5.0.2 extensions (see the header of
`installer/build.ps1`).

Release: build with the new version, run `tools/check.ps1` and the lab regression
(`tests/lab/run-t106.ps1`, see the feature quickstarts), then publish `CustomVPNClientSetup.exe`
as a GitHub release tagged `v<Version>`. The repository for releases does not exist yet
(003 T061); until then the setup file is handed over directly.

## Service

```powershell
vpnsvc install     # register the Windows service (administrator)
vpnsvc uninstall
vpnsvc --repair    # remove stale filters/adapters and restore network state
```
