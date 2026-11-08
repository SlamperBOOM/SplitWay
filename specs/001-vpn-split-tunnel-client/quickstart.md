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

`tests/leak/` drives V3, V4, V8-V10 automatically in the VM: a packet capture on the physical interface plus the probe server asserts expected paths. Run with `go test -tags leak ./tests/leak/...` as administrator.
