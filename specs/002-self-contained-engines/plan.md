# Implementation Plan: Self-Contained Engines

**Branch**: `master` (no feature branch; folder `002-self-contained-engines`) | **Date**: 2026-11-29 | **Spec**: [spec.md](spec.md)

**Input**: Feature specification from `specs/002-self-contained-engines/spec.md`

## Summary

The client stops installing the official OpenVPN and AmneziaWG programs. AmneziaWG runs inside `vpnsvc` on `amneziawg-go/v3` with a private `wintun.dll` and its own `cvpn-awg` adapter (research R1, R2). OpenVPN stays a separate process, but its pinned files are extracted from the official MSI at build time and installed under `engines\openvpn\`; the service installs the MIT ovpn-dco driver from `engines\ovpn-dco\` and uses its own `cvpn-ovpn` adapter (R3, R4). The Burn bundle chains only the client MSI; recovery stops touching anything outside the client's own paths; licences and a GPL source offer ship in `licenses\` (R5, R6). Everything else from feature 001 stays as is and is rerun in the lab VM (R7).

## Technical Context

**Language/Version**: Go 1.26 (service, GUI backend), TypeScript (GUI, unchanged)

**Primary Dependencies**: as feature 001, plus the table below; minus the OpenVPN and AmneziaWG MSIs

| Dependency | Role | Licence | Maintenance | Status |
|------------|------|---------|-------------|--------|
| `github.com/amnezia-vpn/amneziawg-go/v3` v3.1.20261116 | AmneziaWG 3.1 core linked into `vpnsvc` | MIT | Amnezia, tags Jul-Nov 2026, 3.1 line active | known (R1) |
| `golang.zx2c4.com/wintun` (pulled by amneziawg-go) | Go loader for `wintun.dll` | MIT | WireGuard LLC | known |
| Wintun 0.14.1 `wintun.dll` (amd64) | Virtual adapter for the AWG exit | Wintun prebuilt binaries licence (redistribution of unmodified DLL allowed) | WireGuard LLC, stable | known (R2) |
| `golang.zx2c4.com/wireguard/windows` (`tunnel/winipcfg` only) | Set addresses on `cvpn-awg` (and on `cvpn-ovpn` in the R3 fallback) | MIT | WireGuard LLC, tagged | known |
| OpenVPN 2.7.9-I001 files from the pinned MSI: `openvpn.exe`, `libcrypto-3-x64.dll`, `libssl-3-x64.dll`, `libpkcs11-helper-1.dll`, `vcruntime140.dll`, `tapctl.exe` | OpenVPN exit (separate process), adapter creation | GPL-2.0 (OpenVPN, tapctl; separate processes only), Apache-2.0 (OpenSSL), BSD (pkcs11-helper), MS VC++ redistributable terms | unchanged from 001 | known (R3) |
| ovpn-dco-win 2.8.15 (signed driver, `win11` folder) | OpenVPN data channel driver | MIT | OpenVPN Inc, release Nov 2026 | known, compatibility with 2.7.9 checked in S-B (R4) |

Changed: `github.com/tailscale/wf` is now a patched copy in `third_party/wf` (go.mod `replace`): its arena allocator returned unaligned memory, and the Go runtime threw `bulkBarrierPreWrite: unaligned arguments` when GC ran while kill-switch filters were added (the service crashes in 001 us5 run 2 and 002 runs 2 and 7). The patch rounds every allocation up to 8 bytes; BSD-3-Clause, upstream has no newer version (2024-02-14). Drop the copy when upstream aligns `Alloc`.

Dropped: `amneziawg-windows 3.1.0` MSI, OpenVPN MSI as an installed package.

**Storage**: unchanged (`%ProgramData%\CustomVPNClient`); one new registry value `HKLM\SOFTWARE\CustomVPNClient\DcoDriver` (published driver name)

**Testing**: `go test` (unit, test-first for `BuildUAPI` and the lock/extract changes), `tools/check.ps1`, VM lab scripts (`tests/lab/*.ps1`) for spikes S-A, S-B and the full rerun

**Target Platform**: Windows 11 x64

**Project Type**: desktop app (privileged Windows service + Wails GUI) with WiX installer

**Performance Goals**: connect within 10 s on a healthy server (001 SC-007) for both exits

**Constraints**: no GPL code linked into our binaries; every shipped engine file pinned and hash-checked; no Windows services besides `vpnsvc`; nothing outside the client's own files, adapters and driver package is changed or removed

**Scale/Scope**: two adapter packages rewritten in part (`internal/engine/awg`, `internal/engine/openvpn`), engine wiring and recovery, lock format and fetch tool, installer, lab scripts, licences

## Constitution Check

*GATE: Must pass before Phase 0 research. Re-check after Phase 1 design.*

| Principle | Gate | Status |
|-----------|------|--------|
| I. Wrap proven cores | AmneziaWG is the upstream `amneziawg-go` core (MIT), OpenVPN the upstream signed binaries, the driver upstream ovpn-dco-win; the project writes only config translation (INI fields to UAPI keys) and lifecycle code | PASS |
| II. Adapter boundary | Both exits stay behind `engine.Adapter`; `Exit` is unchanged; only `cmd/vpnsvc/wiring.go` maps protocol to engine, as before | PASS |
| III. Fail-closed | WFP filters and their permits are unchanged except that the AWG permit names `vpnsvc.exe` (R1); a crashed service leaves no AWG adapter and the persistent filters keep blocking | PASS, verified in S-A and the US5 rerun |
| IV. Test-first | `BuildUAPI` (config translation), lock parsing of the new fields and the uninstall decision for the driver get failing tests first; device, Wintun, pnputil and tapctl stay behind small interfaces | PASS |
| V. Least privilege | Driver and adapter work runs only in `vpnsvc install`/`uninstall` (MSI deferred custom actions as SYSTEM) and in the service; the GUI cannot trigger it; all paths are fixed under the install folder | PASS |
| VI. Secrets and privacy | Keys go to `IpcSet` in memory and are never written to disk any more (001 wrote a `.conf` with the private key to the work dir); the OpenVPN config handling is unchanged | PASS (improves) |
| VII. Simplicity | One new library dependency set (amneziawg-go, winipcfg) justified by FR-001/FR-002; no new settings or IPC | PASS, see Complexity Tracking |

Technology constraint "engine binaries pinned and verified at build": OpenVPN files, the driver and `wintun.dll` are pinned in `engines.lock`; `amneziawg-go` is pinned by `go.sum`. PASS.

Post-design re-check (after data-model, contracts, quickstart): no change; all gates PASS.

## Project Structure

### Documentation (this feature)

```text
specs/002-self-contained-engines/
├── plan.md              # This file
├── research.md          # Phase 0
├── data-model.md        # Phase 1
├── quickstart.md        # Phase 1
├── contracts/
│   ├── engines-lock.md      # engines.lock schema with file lists, extract modes, source pins
│   └── vpnsvc-install.md    # install/uninstall/repair duties for driver, adapters, leftovers
├── checklists/requirements.md
└── tasks.md             # /speckit-tasks
```

### Source Code (repository root)

```text
cmd/vpnsvc/
├── main.go              # install/uninstall gain driver + adapter steps (contracts/vpnsvc-install.md)
└── wiring.go            # findEngines: private paths; AWG Sidecar = own exe; staleExits per R5

internal/engine/
├── verify.go            # Lock: per-file pins, extract mode, source pins (contracts/engines-lock.md)
├── awg/
│   ├── uapi.go          # BuildUAPI (replaces conf.go BuildConf), pure, test-first
│   ├── device.go        # amneziawg-go device + Wintun + winipcfg behind a small interface
│   └── adapter.go       # Start/Stop/monitor on the in-process device
└── openvpn/
    ├── config.go        # DCOAdapter = "cvpn-ovpn", --dev-node
    └── adapter.go       # ensure adapter via tapctl before start

internal/platform/windows/
└── dcodriver.go         # pnputil add/delete, device presence check, registry record

tools/fetchengines/      # msi extract mode (msiexec /a), wintun and ovpn-dco zips

engines/engines.lock     # openvpn file list, ovpn-dco, wintun; amneziawg entry removed

installer/
├── Bundle.wxs           # only CustomVPNClient.msi
├── CustomVPNClient.wxs  # engines\openvpn, engines\ovpn-dco, wintun.dll, licenses\
└── build.ps1

licenses/                # licence texts and the GPL written offer (R6)

tests/lab/               # spike-sa.ps1, spike-sb.ps1; existing scripts drop Program Files engine paths
```

**Structure Decision**: Same single Go module and layout as feature 001; changes stay inside the existing adapter packages, the service wiring, the platform layer, the fetch tool and the installer.

## Complexity Tracking

| Violation | Why Needed | Simpler Alternative Rejected Because |
|-----------|------------|-------------------------------------|
| Linking a VPN core library into `vpnsvc` (001 plan said "no library linking") | FR-001: no separate AmneziaWG program or per-tunnel service; MIT licence allows linking | A private `amneziawg.exe` still installs a Windows service per tunnel and is built for a GUI app (R1) |
| `vpnsvc.exe` becomes a WFP-permitted process on the physical interface | The AWG UDP socket now lives in the service | Running the AWG core in a helper child process would keep the permit narrow but adds a process, IPC and its own crash handling for no protection gain: the service already runs as SYSTEM and makes no other outbound connections |
