# Research: VPN Client with Split Tunneling

**Date**: 2026-11-08 | Findings come from web searches on this date. Items marked **SPIKE** are not verified and must be proven before dependent work starts.

## R1. Data plane for split tunneling

- **Decision**: Run sing-box as a sidecar owning the system TUN adapter (`auto_route`, strict routing). All flows enter it, and its route rules choose a `direct` outbound (bypass) or the VPN exit (tunnel).
- **Rationale**: One place enforces blacklist, whitelist, per-application, CIDR, and DNS-split rules for every protocol, so engines stay interchangeable (Constitution II). sing-box supports process matching (`process_name`, `process_path`) on Windows, and strict routing on Windows blocks the multihomed-DNS leak.
- **Alternatives considered**:
  - Per-engine OS routes (AllowedIPs, `route` directives): works for CIDR only, cannot do per-application rules without our own kernel driver.
  - Own WFP callout/redirect driver: needs a signed kernel driver; far too large for v1.
  - Link sing-box as a Go library: its licence (GPL-3.0-or-later plus a name-use clause) would apply to our binary; a sidecar keeps the boundary clean.
- **SPIKE S-2**: confirm sing-box process rules cover child processes (FR-008a) on Windows, and that the local `rule_set` reloads on file change within 5 s (FR-011, SC-004).

## R2. Proxy protocols (VLESS, VMess, Trojan, Shadowsocks) - deferred after v1

- **Decision**: Native sing-box outbounds. Share links (`vless://`, `vmess://`, `trojan://`, `ss://`) are parsed by our importer into an internal profile and compiled to sing-box outbound JSON.
- **Rationale**: First-class support, no extra engine.
- **Alternatives considered**: Xray-core sidecar: would add a fourth engine with no benefit.

## R3. AmneziaWG 3.1

- **Findings**: AmneziaWG 3.1 is announced by Amnezia (self-hosted servers; Amnezia VPN 5.0.1.5+). It targets statistical analysis (varying packet sizes and timing) and uses dynamic headers H1-H4 plus header protection. `amneziawg-go` (MIT) is the userspace core and on Windows is used through `amneziawg-windows` (Wintun-based). Upstream sing-box has no AmneziaWG; Amnezia's sing-box fork adds an `awg` endpoint type carrying the obfuscation fields (Jc, Jmin, Jmax, S1-S4, H1-H4, I1-I5), reported for protocol 2.0. No official source found for 3.1 support in that fork.
- **Decision**: Prefer the Amnezia sing-box fork as the single sidecar (it also carries all proxy protocols) **if** it passes the 3.1 test. Fallback: run the AmneziaWG Windows tunnel as its own adapter with routes disabled, and let upstream sing-box send tunneled flows to it via `bind_interface` on a `direct` outbound.
- **Rationale**: One sidecar is simpler and keeps the pure-sing-box routing path; the fallback keeps the product unblocked if the fork lags protocol 3.1.
- **SPIKE S-1 (first task)**: handshake a real AmneziaWG 3.1 server with (a) the fork's `awg` endpoint and (b) `amneziawg-windows` with routes disabled. Record which version/tag works. Also verify the fork tracks upstream sing-box security fixes. If neither works, AmneziaWG 3.1 moves out of v1 and the spec's Assumptions are amended.
- **Alternatives considered**: Embed `amneziawg-go` in our service as a library and run its own netstack: possible but makes us own the tunnel lifecycle and obfuscation parameter handling.

## R4. OpenVPN

- **Findings**: OpenVPN 2.7 dropped Wintun; win-dco is the default Windows driver with tap-windows6 as fallback; adapters are created on demand. A GitHub issue (#1073) reports route-add errors in 2.7.5 for pushed 0.0.0.0/1 and 128.0.0.0/1 routes.
- **Decision**: Run `openvpn.exe` as a sidecar with `--route-nopull` and `--pull-filter ignore redirect-gateway` so it never edits system routes. Control and stats via the OpenVPN management interface bound to 127.0.0.1. sing-box sends tunneled flows to the OpenVPN adapter through `bind_interface`.
- **Rationale**: Keeps routing in one place; avoids the route-regression class of bugs.
- **SPIKE S-3**: verify that with win-dco, a `direct` outbound bound to the OpenVPN adapter reaches the server network and that `route-nopull` still brings the adapter up with its address. If not, test `--windows-driver tap-windows6`.
- **Open item**: pushed DNS servers are ignored by `route-nopull` flows; use the profile's DNS override or the pushed value read from the management interface, then give it to sing-box DNS rules (FR-014).

## R5. Kill switch and crash safety

- **Decision**: The service installs WFP filters (persistent only while connected) that permit on the physical interface just the sidecar processes (by application ID), loopback, DHCP, and optionally the local network (FR-021), and block everything else. If the service stops or crashes, a WFP provider/sublayer with a startup cleanup routine removes stale filters; a `vpnsvc --repair` command does the same manually.
- **Rationale**: Because every user application reaches the network only through the TUN, blocking direct physical-interface access for non-sidecar processes makes the leak case impossible, whichever side the policy sends a flow. If sing-box dies, apps lose connectivity instead of leaking (kill switch on). With the kill switch off, the service removes the filters and restores direct routing on drop.
- **Alternatives considered**: Rely on sing-box strict routing alone: it does not protect if the process dies and the TUN disappears.
- **SPIKE S-4**: measure that WFP permit-by-app-ID does not break sing-box's own `direct` bypass traffic or OpenVPN's UDP/TCP socket, and that filters survive sleep/wake.

## R6. Domain rules

- **Decision**: Per clarification 2026-11-08, domain rules apply by resolved IP for all protocols. The service resolves each rule's domain (wildcards through observed DNS answers) on connect and on TTL expiry, writes the address set to a sing-box local rule-set file, and relies on its file watch to apply changes. DNS routing is separate: bypassed domains use the local resolver, tunneled domains use the VPN resolver (FR-014).
- **Rationale**: Same behaviour for every protocol; matches the accepted limitation (shared IPs).
- **Alternatives considered**: sing-box domain matching through SNI sniffing: more precise, but it contradicts FR-013a ("identically for every protocol"). Recorded as a possible later spec amendment.
- **Risk**: wildcard domains (`*.example.com`) cannot be enumerated; resolution is learned from DNS answers passing the data plane. Test explicitly.

## R7. IPv6

- **Decision**: If the active exit has no IPv6 address, disable IPv6 on the TUN and add WFP block filters for IPv6 on the physical interface for non-sidecar processes (FR-015).

## R8. GUI and IPC

- **Decision**: Wails v3 (stable at 3.0.0; needs Go 1.26+) with system tray. GUI talks to the service over a named pipe `\\.\pipe\CustomVPNClient` with an ACL for the interactive user group; messages are typed JSON, see [contracts/ipc-api.md](contracts/ipc-api.md).
- **Rationale**: Wails keeps Go backend and web UI in one toolchain; named pipes give a per-user ACL without opening a TCP port.
- **Alternatives considered**: localhost HTTP/gRPC: any local process could connect; Tauri/WPF: rejected earlier by the user's stack choice.

## R9. Secrets

- **Decision**: The service (running as SYSTEM) encrypts secrets with machine-scope DPAPI into `%ProgramData%\CustomVPNClient\secrets\` under a SYSTEM/Administrators-only ACL. The GUI never reads secrets; it sends them once on import and receives opaque IDs.
- **Rationale**: User-scope DPAPI is not readable by the SYSTEM service. Machine scope plus the ACL is the practical option; the limit (any local admin can read) is documented.

## R10. Engine integrity

- **Decision**: `engines/engines.lock` pins each engine's version, download URL, and SHA-256. The build downloads and verifies; the installer ships verified binaries; the service re-verifies hashes before launching a sidecar.
- **Rationale**: Constitution technology constraint and Principle V.

## Open Spikes (run first, in this order)

| ID | Question | Blocks |
|----|----------|--------|
| S-1 | Does the Amnezia sing-box fork, or `amneziawg-windows`, handshake an AmneziaWG 3.1 server? | AmneziaWG support, single-sidecar choice |
| S-2 | Process rules cover child processes; local rule-set reloads within 5 s? | FR-008a, FR-011, SC-004 |
| S-3 | OpenVPN adapter plus `route-nopull` plus `bind_interface` works under win-dco? | OpenVPN support |
| S-4 | WFP permit-by-app-ID design leaves sidecar traffic working and survives sleep/wake? | Kill switch (FR-016, FR-023) |
