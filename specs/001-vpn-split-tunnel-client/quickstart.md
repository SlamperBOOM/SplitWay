# Quickstart: Validation Guide

How to prove the feature works end to end. Contracts: [ipc-api.md](contracts/ipc-api.md), [engine-adapter.md](contracts/engine-adapter.md). Entities: [data-model.md](data-model.md).

## Prerequisites

- Windows 11 x64, a **VM or spare machine** for leak tests (the tests change routes and firewall filters).
- Go 1.26+ (Wails v3 requirement; 1.27.1 is installed on the dev machine), Node.js for the frontend, Wails v3 CLI.
- Pinned engines fetched and verified: `go run ./tools/fetchengines` (reads `engines/engines.lock`).
- Client configs for existing servers: an AmneziaWG 3.1 `.conf` and an OpenVPN `.ovpn` with inline certificates (the only v1 protocols), kept outside the repo in `CustomVPNClient-lab\`.
- Probe targets: two public services that return the caller's source IP on different addresses (for example `api.ipify.org` and `ifconfig.me`), so one can be bypassed and one tunneled. Used by tests only; the client itself calls no third-party hosts.

## Build and unit tests (no admin rights)

```bash
go vet ./...
go test ./internal/... ./tests/contract/...
```

Expected: all pass. Rules, parsers, config compilers, and WFP planner tests run without administrator rights (Constitution IV).

## Spikes (first, before feature work)

Run in order and record results in `research.md`: S-1 AmneziaWG 3.1 handshake, S-2 process-tree rules and rule-set reload time, S-3 OpenVPN adapter with `bind_interface`, S-4 WFP permit-by-app with sleep/wake. A failed spike changes the plan; update the plan before continuing.

## Validation scenarios

| # | Scenario | Steps | Expected | Spec |
|---|----------|-------|----------|------|
| V1 | Connect per protocol | Import a profile of each protocol, connect, query the probe server | Source IP equals the VPN server IP; after disconnect it is the original IP | US1, SC-001, SC-007 |
| V2 | Bad import | Import malformed and script-injecting `.ovpn`, bad share links | Specific error, nothing stored | FR-002 |
| V3 | Blacklist | Mode blacklist with a probe-server domain, a CIDR, and an app; request each, and a non-listed target | Listed: own IP. Non-listed: VPN IP | US2, SC-002 |
| V4 | Whitelist | Same lists in whitelist mode | Listed: VPN IP. Non-listed: own IP. Empty list: warning, no tunnel | US3, SC-002 |
| V5 | Live edit | While connected, add a rule and time the change | Applied in <= 5 s, unrelated connection stays up | FR-011, SC-004 |
| V6 | Rule import | Import 5,000-line list, one with bad lines | < 5 s, errors listed with line numbers | FR-012, SC-005 |
| V7 | Explain | Run `rules.explain` for domain, IP, app | Action, matching rule, resolved IPs, shared-IP warning | FR-013 |
| V8 | DNS split | Capture DNS on physical NIC while browsing a bypassed and a tunneled domain | Bypassed domain queries on physical NIC; tunneled domain queries only through the tunnel | FR-014 |
| V9 | IPv6 | Use a server without IPv6; request an IPv6 literal on the probe server | Blocked or tunneled per policy, never leaks | FR-015 |
| V10 | Kill switch on | Kill the VPN server link | Tunneled-class traffic blocked, bypassed targets work, zero packets on physical NIC from non-sidecar processes | US5, SC-003 |
| V11 | Kill switch off | Same with kill switch off | "Disconnected", direct routing restored with a notice | US5 |
| V12 | Reconnect | Switch Wi-Fi to Ethernet; sleep and wake | State shows Reconnecting, then Connected; filters active throughout | FR-023 |
| V13 | Crash recovery | Kill the service and the GUI mid-session, reboot | Internet works with no manual repair; `vpnsvc --repair` also works | FR-018, SC-006 |
| V14 | Secrets | Grep profile store and logs after V1-V13 for keys and passwords | No plain-text secrets | FR-019, SC-008 |
| V15 | Autostart | Enable both settings, reboot | Client starts and connects last profile | FR-024 |

## Leak test harness

The leak checks are PowerShell lab scripts in `tests/lab/`, not Go test binaries (Defender quarantines small unsigned Go executables in the VM); `tests/leak/` holds only the package doc. `run-t106.ps1` runs them all against the build installed by `CustomVPNClientSetup.exe`:

| Script | Scenarios |
|--------|-----------|
| `run-installer.ps1` | install, upgrade, uninstall, V14, V15, V13 after a reboot |
| `run-us1.ps1` | V1 (SC-007), V2, crash recovery |
| `run-us2.ps1` | V3, V5 (SC-004) |
| `run-us3.ps1` | V4 |
| `run-us4.ps1` | V6 (SC-005), V7 |
| `run-us5.ps1` | V10, V11, V12 network change, V13 crash |
| `run-dns.ps1` | V8 (pktmon capture of DNS on the physical NIC), V9 |

V12 sleep/wake and SC-001 (a timed first connect in the window) stay manual.

## T106 results (2026-11-29, VM CVPN-Lab, build 0.1.3 installed by CustomVPNClientSetup.exe)

`run-t106.ps1`, both parts: **0 failures**. A first attempt the same evening is void: a VPN on the host to the same server made the VM's own address equal the exit address and the server dropped duplicate sessions; the script now refuses to start in that case.

| Scenario | Result |
|----------|--------|
| V1 | OpenVPN and AmneziaWG connect, exit through the VPN, DNS works, a request bound to the physical NIC is blocked, nothing left after disconnect |
| V2 | Script-bearing `.ovpn` rejected (`PROFILE_INVALID`), nothing stored |
| V3, V5 | Listed domain, wildcard, CIDR, app, app subfolder direct; unlisted via VPN; live rule applied in 0.5-0.6 s without reconnect |
| V4 | Listed targets via VPN, unlisted direct, empty whitelist warns, mode switch keeps both lists |
| V6, V7 | 5,000 lines in 0.10 s with line-numbered errors; explain for domain, IP, app |
| V8 | pktmon on the physical NIC: a fresh unlisted name never appeared, a fresh listed name went to the local resolver (both exits) |
| V9 | The VM has no IPv6 of its own, so a leak cannot show; OpenVPN carries IPv6 through the exit, AmneziaWG refuses it |
| V10, V11 | Kill switch on: tunneled traffic never direct while reconnecting, bypassed traffic works, physical-NIC requests blocked; off: direct routing restored, cancel ends Disconnected |
| V12 | Adapter restart reconnects (both exits); sleep/wake checked by hand |
| V13 | Service killed while connected: no direct traffic, SCM restart, recovery restores direct internet; `vpnsvc --repair` exits 0; killed service and GUI followed by a reboot: internet works |
| V14 | Three lab secrets searched in 15 data files and a 182,874-character log export after all runs: no hits |
| V15 | GUI started in the tray at logon; the last profile connected 24.5 s after connect on start began |

Measurements: SC-004 0.5-0.6 s (target 5 s); SC-005 0.10 s for 5,000 lines (target 5 s); SC-007 OpenVPN 6.1 s, AmneziaWG 5.4 s (target 10 s); at boot the first connect took 24.5 s here and 74.7 s in an earlier run that needed the retry. SC-001 (import and connect in the window under 2 minutes) and V12 sleep/wake (VM saved and resumed while connected, back to Connected): checked by hand by the user, both work; no time was recorded for SC-001.
