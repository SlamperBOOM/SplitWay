# Splitway Constitution

## Core Principles

### I. Wrap Proven Cores, Never Custom Crypto (NON-NEGOTIABLE)
The client MUST NOT implement VPN protocols or cryptographic primitives itself. Each protocol is
provided by an existing, maintained engine: AmneziaWG, OpenVPN, and a sing-box/Xray-class core for
VLESS, VMess, Trojan, and Shadowsocks. The project owns profile management, routing policy, the
privileged service, and the GUI.
Rationale: protocol and crypto bugs are security bugs; maintained cores receive upstream fixes.

### II. Protocol Adapter Boundary
Every engine MUST sit behind one common adapter contract (start, stop, status, traffic stats, error
events). Core code MUST NOT contain protocol-specific branches outside its adapter. Adding a
protocol MUST NOT require changes to the routing engine or the GUI.
Rationale: keeps split tunneling protocol-independent and engines replaceable.

### III. Split Tunneling Is Fail-Closed and Protocol-Independent
Routing policy supports two modes: blacklist (listed targets bypass the VPN, all else tunnels) and
whitelist (only listed targets use the VPN, all else bypasses). Targets include domains, IP/CIDR,
and applications. The rule evaluator MUST be a pure, deterministic function with no I/O so it is
testable alone. If the policy cannot be applied or verified, the client MUST NOT report
"connected"; it MUST either block traffic or disconnect, per a user-visible kill-switch setting.
Rationale: a silent leak defeats the purpose of a VPN.

### IV. Test-First for Routing and Config Parsing (NON-NEGOTIABLE)
Tests MUST be written and observed failing before implementation of: rule matching, rule
conflict resolution, profile/config import and validation, and platform route/filter planning.
Platform effects (routes, firewall filters, adapters) MUST be behind interfaces so planning logic
is tested without administrator rights.
Rationale: routing logic is where correctness bugs hide and where manual testing is slowest.

### V. Least Privilege
The GUI MUST run unprivileged. Network changes (adapters, routes, firewall filters, engine
processes) MUST be done by a separate privileged component reached over an authenticated
local channel. Windows uses a Windows service. Linux uses a systemd service with a restricted
Unix socket and peer credentials. Android requires user consent through VpnService and
MUST release the tunnel on revocation. The service MUST validate every request and MUST NOT execute arbitrary
commands or paths supplied by the GUI.
Rationale: a GUI exploit must not become local privilege escalation.

### VI. Secrets and Privacy
Private keys, passwords, and tokens MUST be stored using OS-protected storage (DPAPI or
equivalent), never in plain text profiles or logs. Logs MUST NOT contain secrets, full
destination lists, or traffic content. No telemetry or network calls other than those the user
configured.
Rationale: the tool handles the user's most sensitive network data.

### VII. Simplicity
Start with the smallest design that meets the spec. New abstractions, dependencies, and settings
MUST be justified by a current requirement, not a future one.

## Technology Constraints

- Windows 11 remains the v1 release target. Post-v1 ports can target Ubuntu LTS x86_64 (022)
  and Android arm64 (023). Each requires independent platform acceptance before release.
- Core language: Go. GUI: Wails (web UI over Go backend), unless the plan documents a justified change.
- Windows virtual adapter: Wintun (or the engine's own TUN support). Traffic steering via routes and the
  Windows Filtering Platform where required.
- Engine binaries MUST be pinned to a version and verified by checksum or signature at build time.
- Profiles are stored as versioned files; import accepts each engine's native format
  (`.conf`, `.ovpn`, share links such as `vless://`).

## Development Workflow

- Spec-driven: constitution, spec, plan, tasks, then implementation, using Spec Kit.
- Every change MUST pass `go vet`, linting, and the unit test suite before merge.
- Features that touch routing or the privileged service MUST include a leak-test scenario
  (traffic to a bypassed target and to a tunneled target observed on the correct interface).
- Dependency additions MUST state license and maintenance status in the plan.

## Governance

This constitution supersedes other practices. Amendments require a written change with
rationale, a version bump, and review of dependent specs and plans. Versioning is semantic:
MAJOR for removed or redefined principles, MINOR for added principles or sections, PATCH for
clarifications. Every plan MUST include a Constitution Check against these principles, and any
violation MUST be justified in the plan's complexity table.

**Version**: 2.0.0 | **Ratified**: 2026-11-08 | **Last Amended**: 2026-12-31
