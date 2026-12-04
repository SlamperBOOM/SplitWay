# Implementation Plan: VPN Client with Split Tunneling

**Branch**: `master` (single-developer project, no feature branches) | **Date**: 2026-11-08 | **Spec**: [spec.md](spec.md)

**Input**: Feature specification from `/specs/001-vpn-split-tunnel-client/spec.md`

## Summary

A Windows 11 VPN client that imports profiles for AmneziaWG 3.1 and OpenVPN (VLESS, VMess, Trojan, and Shadowsocks are deferred after v1) and applies per-profile split tunneling in blacklist or whitelist mode (domains, IP/CIDR, applications).

Approach: one **data plane** decides, for every flow, "tunnel or bypass". A pinned **sing-box** sidecar owns the system TUN adapter and the route rules, because it already supports process-based, CIDR, and DNS-split rules. Protocol engines only provide an **exit**: the AmneziaWG Windows tunnel (`amneziawg.exe`, `Table = off`) and `openvpn.exe` (ovpn-dco, `--route-nopull`) each on their own adapter, reached by a sing-box `direct` outbound with `bind_interface` plus a metric-9000 default route on that adapter (spikes S-1 and S-3, 2026-11-11); proxy protocols, deferred, would be native sing-box outbounds. A privileged **Windows service** (Go) compiles the user's policy into engine configs, supervises the sidecars, applies Windows Filtering Platform (WFP) kill-switch filters, and restores network state. An unprivileged **Wails GUI** talks to it over a named pipe. See [research.md](research.md) for decisions and open spikes.

## Technical Context

**Language/Version**: Go 1.26+ (required by Wails v3); frontend TypeScript

**Primary Dependencies**: Wails v3 (GUI + tray); upstream sing-box 1.14.4 (sidecar, pinned); OpenVPN 2.7.9 (sidecar, ovpn-dco driver); amneziawg-windows 3.1.0 (sidecar exit); `github.com/tailscale/wf` for kill-switch filters; `golang.org/x/sys/windows`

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
| Wails v3 (pinned v3.1.0) | GUI, tray | MIT | v3.1.0 stable, active nightlies | known |
| sing-box 1.14.4 (upstream) | Data plane (TUN, rules, `bind_interface` exits) | GPL-3.0-or-later with name-use clause; run as separate process only | upstream active (1.14.x line); Amnezia fork not used (T012) | known |
| OpenVPN 2.7.9-I001 | OpenVPN exit (ovpn-dco); since feature 002 shipped privately (files from the MSI), see 002 plan | GPL-2.0 (separate process) | active: 2.7.9 built 2026-11-05 (`openvpn --version` in the lab VM); avoid 2.7.5 (route regression) | known (T007b) |
| amneziawg-windows 3.1.0 | AmneziaWG 3.1 exit (tunnel service, `Table = off`); replaced by in-process amneziawg-go in feature 002 | MIT | recent updates; passed S-1 | known |
| go-winio v0.6.4 | Named pipe server and ACLs | MIT (LICENSE checked 2026-11-08) | Microsoft-maintained, v0.6.4 current | known |
| Go WFP binding (candidate: `github.com/tailscale/wf`) | Kill-switch filters | BSD-3-Clause (LICENSE checked 2026-11-08) | last commit 2024-02-14 (pseudo-version only, no tags); stable but inactive. Accepted for v1 because the WFP API it wraps is frozen; fallback is direct `fwpuclnt.dll` calls through `golang.org/x/sys/windows` | known, revisit at T095 |
| `golang.org/x/sys/windows` | Win32 calls, DPAPI, service | BSD-3-Clause | Go project | known |
| `go4.org/netipx` | IP set arithmetic (exit resolver cut out of excluded private ranges) | BSD-3-Clause | stable; already pulled in by `tailscale/wf` | known (2026-11-28) |
| WiX Toolset 5.0 (`wix` dotnet tool) with WixToolset.Bal.wixext 5.0.2 | Build-time only: CustomVPNClient.msi and the Burn bundle CustomVPNClientSetup.exe (T105); the Burn engine and standard bootstrapper UI ship inside the setup exe | MS-RL (Microsoft Reciprocal License): redistribution allowed, source of MS-RL files stays public upstream; confirm whether WiX's Open Source Maintenance Fee terms apply before a commercial release | active (FireGiant / .NET Foundation); 5.0.x pinned | known (2026-11-29, T107) |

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
│   └── awg/                 # AmneziaWG exit: amneziawg-windows tunnel service, kind Interface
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
