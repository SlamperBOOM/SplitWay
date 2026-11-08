# Implementation Plan: VPN Client with Split Tunneling

**Branch**: `master` (single-developer project, no feature branches) | **Date**: 2026-11-08 | **Spec**: [spec.md](spec.md)

**Input**: Feature specification from `/specs/001-vpn-split-tunnel-client/spec.md`

## Summary

A Windows 11 VPN client that imports profiles for AmneziaWG 3.1 and OpenVPN (VLESS, VMess, Trojan, and Shadowsocks are deferred after v1) and applies per-profile split tunneling in blacklist or whitelist mode (domains, IP/CIDR, applications).

Approach: one **data plane** decides, for every flow, "tunnel or bypass". A pinned **sing-box** sidecar owns the system TUN adapter and the route rules, because it already supports process-based, CIDR, and DNS-split rules. Protocol engines only provide an **exit**: native sing-box outbounds for proxy protocols, the Amnezia sing-box `awg` endpoint (or the AmneziaWG Windows adapter as fallback) for AmneziaWG, and `openvpn.exe` on its own adapter for OpenVPN. A privileged **Windows service** (Go) compiles the user's policy into engine configs, supervises the sidecars, applies Windows Filtering Platform (WFP) kill-switch filters, and restores network state. An unprivileged **Wails GUI** talks to it over a named pipe. See [research.md](research.md) for decisions and open spikes.

## Technical Context

**Language/Version**: Go 1.26+ (required by Wails v3); frontend TypeScript

**Primary Dependencies**: Wails v3 (GUI + tray); sing-box (sidecar, pinned; Amnezia fork if it supports AmneziaWG 3.1); OpenVPN 2.7.x (sidecar, win-dco or tap-windows6 driver); AmneziaWG Windows tunnel (fallback sidecar); a Go WFP binding for kill-switch filters; `golang.org/x/sys/windows`

**Storage**: Versioned JSON files in `%ProgramData%\CustomVPNClient\` (service-owned, ACL-restricted); secrets encrypted with machine-scope DPAPI; GUI keeps only UI preferences in the user profile

**Testing**: `go test` (table-driven unit tests for rules, parsers, config compilers, WFP planning); contract tests for the IPC protocol and each engine adapter against a fake engine; integration and leak tests in a Windows VM using a local test VPN server and a probe HTTP server

**Target Platform**: Windows 11 x64 only (v1)

**Project Type**: desktop-app (privileged service + GUI)

**Performance Goals**: connect <= 10 s on a healthy server (SC-007); rule edit applied <= 5 s (SC-004); 5,000-entry rule list imported <= 5 s (SC-005); no visible slowdown for normal browsing through the TUN data plane

**Constraints**: GUI unprivileged; service accepts only typed requests (no arbitrary paths or commands); fail-closed on policy failure; no telemetry; sidecar binaries pinned and checksum-verified; sing-box licence (GPL-3.0-or-later with a name-use clause) means it runs as a separate process, never linked

**Scale/Scope**: single user, 1-50 profiles, 0-5,000 rules per list, one active connection

### Dependencies (licence and maintenance, per constitution)

Status "known" = stated from upstream pages seen during research; "verify" = must be confirmed in task T007b before the dependency is added.

| Dependency | Role | Licence | Maintenance | Status |
|------------|------|---------|-------------|--------|
| Wails v3 | GUI, tray | MIT | v3.0.0 stable released | known |
| sing-box (upstream or Amnezia fork) | Data plane, proxy protocols, `awg` endpoint in fork | GPL-3.0-or-later with name-use clause; run as separate process only | upstream active (1.14.x line); fork 3.1 support unconfirmed | known; fork verify (S-1) |
| OpenVPN 2.7.x | OpenVPN exit | GPL-2.0 (separate process) | active; 2.7.5 route regression reported | verify |
| amneziawg-go / amneziawg-windows | AmneziaWG fallback exit | MIT | recent updates | known |
| go-winio | Named pipe server and ACLs | MIT | Microsoft-maintained | verify |
| Go WFP binding (candidate: `github.com/tailscale/wf`) | Kill-switch filters | BSD-3-Clause | maintained by Tailscale | verify |
| `golang.org/x/sys/windows` | Win32 calls, DPAPI, service | BSD-3-Clause | Go project | known |

Any dependency that fails the check is replaced before use; any addition later must extend this table.

## Constitution Check

*GATE: Must pass before Phase 0 research. Re-check after Phase 1 design.*

| Principle | Gate | Status |
|-----------|------|--------|
| I. Wrap proven cores | No own protocols or crypto; engines are sing-box, OpenVPN, AmneziaWG | PASS |
| II. Adapter boundary | One `engine.Adapter` contract; routing engine and GUI never branch on protocol | PASS ([contracts/engine-adapter.md](contracts/engine-adapter.md)) |
| III. Fail-closed, pure evaluator | `internal/rules` is pure; WFP block filters hold if the data plane dies; "Connected" requires a verification probe | PASS with one justified duplication (see Complexity Tracking) |
| IV. Test-first | Rules, parsers, compilers, WFP planner have tests written first; WFP behind an interface | PASS |
| V. Least privilege | Service is the only privileged component; named pipe ACL; typed IPC | PASS |
| VI. Secrets and privacy | Machine DPAPI, redacted logs, no telemetry | PASS |
| VII. Simplicity | One data plane instead of per-engine routing; no library linking | PASS |

Post-design re-check (after Phase 1): unchanged, all PASS. The open spikes in research.md are scheduled as the first tasks so a failed spike changes the plan before feature work starts.

## Project Structure

### Documentation (this feature)

```text
specs/001-vpn-split-tunnel-client/
├── plan.md              # This file
├── research.md          # Phase 0: decisions, alternatives, open spikes
├── data-model.md        # Phase 1: entities, validation, state machine
├── quickstart.md        # Phase 1: dev setup and validation scenarios
├── contracts/
│   ├── ipc-api.md           # GUI <-> service named-pipe protocol
│   ├── engine-adapter.md    # Engine adapter interface
│   ├── rules-text-format.md # Rule list import/export format
│   └── profile-import.md    # Accepted profile formats and validation
└── tasks.md             # Phase 2 (/speckit-tasks, not created here)
```

### Source Code (repository root)

```text
cmd/
├── vpnsvc/                  # Windows service entry point (privileged)
└── vpnui/                   # Wails app entry point (unprivileged)
internal/
├── rules/                   # Pure: parser, matcher, precedence, explain
├── policy/                  # Rule list + mode -> engine-neutral routing plan
├── profile/                 # Importers (conf, ovpn, share links), validation
├── store/                   # Versioned JSON store, settings, DPAPI-backed secrets
├── engine/
│   ├── adapter.go           # Adapter interface, state events
│   ├── singbox/             # sing-box config compiler + process supervisor
│   ├── openvpn/             # openvpn.exe supervisor + management interface client
│   └── awg/                 # AmneziaWG exit (sing-box awg endpoint or adapter fallback)
├── platform/windows/        # WFP filters, DNS, adapters, DPAPI, service, routes
├── session/                 # Connection state machine, reconnect, verification probe
├── ipc/                     # Named pipe server/client, message types
└── logging/                 # Redacting structured logger
frontend/                    # Wails web UI (profiles, rules, status, settings)
engines/                     # engines.lock (versions + sha256); binaries fetched at build
tools/                       # fetchengines (download and verify), check.ps1 (merge gate)
spikes/                      # Throwaway harnesses for spikes S-1..S-4
installer/                   # Installer for service, engines, GUI
docs/                        # User guide
tests/
├── fakeengine/              # Fake engine executable for adapter tests
├── contract/                # IPC and adapter contract tests
├── integration/             # Service + fake engine
├── leak/                    # VM-based leak scenarios
└── testdata/                # Profile samples, rule lists, config golden files
```

**Structure Decision**: Single Go module with two entry points (service and GUI). All business logic lives in `internal/` and is testable without administrator rights; only `internal/platform/windows` touches OS state, behind interfaces.

## Complexity Tracking

| Violation | Why Needed | Simpler Alternative Rejected Because |
|-----------|------------|-------------------------------------|
| Two representations of the policy: the pure `rules` evaluator and the compiled sing-box config | The evaluator powers "test a target" and unit tests (Principle III, FR-013); sing-box enforces traffic | Using sing-box alone would make explanations and fast tests impossible. Agreement is proven in three layers: the corpus `tests/testdata/rules/corpus.json` runs through the evaluator (unit), through the config compiler (golden JSON), and in the VM leak harness the observed path of each corpus target is compared with the evaluator's action. The evaluator takes an immutable resolved-address snapshot as input, so it stays pure |
| Three sidecar processes (sing-box, OpenVPN, optional AmneziaWG adapter) | Each protocol family needs its proven engine (Principle I) | A single custom engine would mean writing protocols ourselves, forbidden by the constitution |
