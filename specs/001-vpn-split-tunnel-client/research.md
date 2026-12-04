# Research: VPN Client with Split Tunneling

**Date**: 2026-11-08 | Findings come from web searches on this date. Items marked **SPIKE** are not verified and must be proven before dependent work starts.

## R1. Data plane for split tunneling

- **Decision**: Run sing-box as a sidecar owning the system TUN adapter (`auto_route`, strict routing). All flows enter it, and its route rules choose a `direct` outbound (bypass) or the VPN exit (tunnel).
- **Rationale**: One place enforces blacklist, whitelist, per-application, CIDR, and DNS-split rules for every protocol, so engines stay interchangeable (Constitution II). sing-box supports process matching (`process_name`, `process_path`) on Windows, and strict routing on Windows blocks the multihomed-DNS leak.
- **Alternatives considered**:
  - Per-engine OS routes (AllowedIPs, `route` directives): works for CIDR only, cannot do per-application rules without our own kernel driver.
  - Own WFP callout/redirect driver: needs a signed kernel driver; far too large for v1.
  - Link sing-box as a Go library: its licence (GPL-3.0-or-later plus a name-use clause) would apply to our binary; a sidecar keeps the boundary clean.
- **S-2 result 2026-11-11 (VM, sing-box 1.14.4 TUN `auto_route` + `strict_route`, AWG exit per S-1)**: a `process_path` rule from a local source rule-set sends the listed app direct and everything else through the exit; editing the rule-set file (write + rename) took effect after **0.8 s** (SC-004 met); `auto_detect_interface` keeps the bypass on Ethernet despite the metric-9000 default route on the exit adapter; stopping sing-box removes the TUN and its `0.0.0.0/1`, `128.0.0.0/1` routes. **FR-008a fails as specified**: `curl.exe` started by a listed `launcher.exe` went through the tunnel; sing-box matches the process that owns the socket (log: `router: found process path: C:\Windows\System32\curl.exe`) and has no parent/process-tree condition. Options: (1) narrow FR-008a to "the executable and every executable in its folder and subfolders" (`process_path_regex`), which covers launchers, helpers, and crash reporters shipped with an app but not system tools it starts; (2) service watches process creation (WMI/ETW as SYSTEM) and adds descendants' paths to the rule-set while they run, which is path-wide (a child `cmd.exe` would make every `cmd.exe` bypass) and racy for the first connection. **Decision 2026-11-11 (user): option (1)**, spec FR-008a and data-model amended; the evaluator and the compiler both treat an `app` rule as its folder subtree.
- **DNS decision 2026-11-12 (T046)**: the client does not change system DNS. With `strict_route`, sing-box on Windows blocks DNS queries sent around the TUN (the multihomed-resolution leak), and its `hijack-dns` rule answers queries entering the TUN with the exit resolver. Quickstart V8 must confirm no DNS leaves the physical NIC; if it does, add a DNS override in the platform layer.
- **SPIKE S-2**: confirm sing-box process rules cover child processes (FR-008a) on Windows, and that the local `rule_set` reloads on file change within 5 s (FR-011, SC-004).

## R2. Proxy protocols (VLESS, VMess, Trojan, Shadowsocks) - deferred after v1

- **Decision**: Native sing-box outbounds. Share links (`vless://`, `vmess://`, `trojan://`, `ss://`) are parsed by our importer into an internal profile and compiled to sing-box outbound JSON.
- **Rationale**: First-class support, no extra engine.
- **Alternatives considered**: Xray-core sidecar: would add a fourth engine with no benefit.

## R3. AmneziaWG 3.1

> Superseded for shipping and lifecycle by feature 002 research R1 (2026-11-30): AmneziaWG runs inside vpnsvc on amneziawg-go; amneziawg.exe and its tunnel service are no longer used.

- **Findings**: AmneziaWG 3.1 is announced by Amnezia (self-hosted servers; Amnezia VPN 5.0.1.5+). It targets statistical analysis (varying packet sizes and timing) and uses dynamic headers H1-H4 plus header protection. `amneziawg-go` (MIT) is the userspace core and on Windows is used through `amneziawg-windows` (Wintun-based). Upstream sing-box has no AmneziaWG; Amnezia's sing-box fork adds an `awg` endpoint type carrying the obfuscation fields (Jc, Jmin, Jmax, S1-S4, H1-H4, I1-I5), reported for protocol 2.0. No official source found for 3.1 support in that fork.
- **Real config (2026-11-08, user lab, Amnezia export `protocol_version` 3.1, container `amnezia-awg2`)**: `[Interface]` carries, besides Jc/Jmin/Jmax, S1-S4, H1-H4 (small integers), I1: `HeaderProtectionKey` (32-byte base64, treated as a secret), `RekeyAfterTime`, `RekeyTimeout`, `RejectAfterTime`, `KeepaliveTimeout`, `MaxHandshakeAttempts` (all ranges such as `100-120`), `RandomTrailers` and `DisableCookies` (`on`); `[Peer] PersistentKeepalive` is a range (`25-35`). Whatever exit S-1 picks must accept all of these keys; a fork that only knows the 2.0 key set cannot speak 3.1.
- **S-1 run 2026-11-11 (VM CVPN-Lab, amneziawg-windows 3.1.0, partial)**: the MSI installs `amneziawg.exe`, `awg.exe`, `wintun.dll` into `C:\Program Files\AmneziaWG`; `/installtunnelservice` accepts the full 3.1 key set; `Table = off` is honoured (default routes unchanged with AllowedIPs 0.0.0.0/0); a sing-box `direct` outbound with `bind_interface` to a tunnel without any route fails with `connectex: A socket operation was attempted to an unreachable network`, so the fallback needs a route on the tunnel adapter (planned: 0.0.0.0/0 with a very high metric, platform layer). No handshake was seen, but the VM's own public IP equalled the VPN server address, so the lab traffic already went through that server; handshake result pending a rerun without that. Defender flagged only our unsigned helper (`Trojan:Win32/Bearfoos.A!ml`, ML heuristic) and none of the pinned engines; harnesses now avoid custom executables in the VM.
- **S-1 result 2026-11-11 23:06 (rerun with the host VPN off): PASS for (b), (a) not tested.** With AllowedIPs `1.1.1.1/32` the probe to 1.1.1.1 returned the VPN server address and 1.0.0.1 the own address, so amneziawg-windows 3.1.0 completes the AWG 3.1 handshake. With `Table = off`, AllowedIPs `0.0.0.0/0` and a `0.0.0.0/0` route of metric 9000 on the tunnel adapter, normal traffic stayed direct (own address) while sing-box 1.14.4 `direct` + `bind_interface: awgs2` came out with the VPN address: the fallback design works end to end. Without that route, bound sockets fail (`unreachable network`). `awg.exe show` from an elevated user shell fails with `Unable to access interface: protocol error`, so traffic counters come from the adapter's interface statistics (engine-neutral, also usable for OpenVPN), not from the CLI. The Amnezia sing-box fork (a) was not tested: no pinned binary is available.
- **Recommendation for T012**: adopt (b) for v1. Both v1 exits (AmneziaWG and OpenVPN) are then kind `Interface` and the data plane uses one pattern (`bind_interface` plus a high-metric default route on the exit adapter, added by the platform layer); upstream sing-box stays the only data-plane binary and keeps upstream security fixes. Risk to check in S-2: with that extra default route, sing-box auto-detection of the default interface must still pick the physical adapter (lower metric).
- **Final decision (T012, 2026-11-11)**: option (b), amneziawg-windows 3.1.0 with `Table = off` as an `Interface` exit; the Amnezia sing-box fork is not used. The paragraph below is the original pre-spike decision, kept for history.
- **Decision**: Prefer the Amnezia sing-box fork as the single sidecar (it also carries all proxy protocols) **if** it passes the 3.1 test. Fallback: run the AmneziaWG Windows tunnel as its own adapter with routes disabled, and let upstream sing-box send tunneled flows to it via `bind_interface` on a `direct` outbound.
- **Rationale**: One sidecar is simpler and keeps the pure-sing-box routing path; the fallback keeps the product unblocked if the fork lags protocol 3.1.
- **SPIKE S-1 (first task)**: handshake a real AmneziaWG 3.1 server with (a) the fork's `awg` endpoint and (b) `amneziawg-windows` with routes disabled. Record which version/tag works. Also verify the fork tracks upstream sing-box security fixes. If neither works, AmneziaWG 3.1 moves out of v1 and the spec's Assumptions are amended.
- **Alternatives considered**: Embed `amneziawg-go` in our service as a library and run its own netstack: possible but makes us own the tunnel lifecycle and obfuscation parameter handling.

## R4. OpenVPN

> Superseded for shipping by feature 002 research R3/R4 (2026-11-30): private openvpn.exe under engines\openvpn, own ovpn-dco adapter `cvpn-ovpn`, driver installed by `vpnsvc install`. The arguments below still apply, plus `--dev-node cvpn-ovpn`.

- **Findings**: OpenVPN 2.7 dropped Wintun; win-dco is the default Windows driver with tap-windows6 as fallback; adapters are created on demand. A GitHub issue (#1073) reports route-add errors in 2.7.5 for pushed 0.0.0.0/1 and 128.0.0.0/1 routes.
- **Decision**: Run `openvpn.exe` as a sidecar with `--route-nopull` and `--pull-filter ignore redirect-gateway` so it never edits system routes. Control and stats via the OpenVPN management interface bound to 127.0.0.1. sing-box sends tunneled flows to the OpenVPN adapter through `bind_interface`.
- **Rationale**: Keeps routing in one place; avoids the route-regression class of bugs.
- **SPIKE S-3**: verify that with win-dco, a `direct` outbound bound to the OpenVPN adapter reaches the server network and that `route-nopull` still brings the adapter up with its address. If not, test `--windows-driver tap-windows6`.
- **S-3 result 2026-11-11 (VM CVPN-Lab, OpenVPN 2.7.9-I001 with DCO, user's server): PASS with ovpn-dco.** `openvpn.exe --route-nopull --pull-filter ignore redirect-gateway --windows-driver ovpn-dco` connects in about 1 s, the "OpenVPN Data Channel Offload" adapter gets the pushed `10.8.0.2/24` (and `fd42:42:42:42::2/112`), no IPv4 route is added and the default route stays on Ethernet. As with S-1, sing-box `direct` + `bind_interface` to the adapter fails (`unreachable network`) until a `0.0.0.0/0` metric-9000 route is put on that adapter; then the probe exits with the VPN address while normal traffic stays direct. Management `signal SIGTERM` on 127.0.0.1 stops the process in under 1 s (rule 2). Adapter interface statistics give byte counters. The pushed `dhcp-option DNS` entries are rejected under `--route-nopull` (`Options error: option 'dhcp-option' cannot be used in this context ([PUSH-OPTIONS])`) and `route-ipv6 2000::/3` is dropped; the server pushes `ifconfig-ipv6`, so the exit has IPv6. The tap-windows6 fallback was not exercised: with `--windows-driver tap-windows6` the 2.7.9 log still shows `ovpn-dco device ... opened`; not needed while DCO works.
- **Open item**: pushed DNS servers are ignored by `route-nopull` flows; use the profile's DNS override or the pushed value read from the management interface, then give it to sing-box DNS rules (FR-014). S-3 showed the full `PUSH_REPLY` (with the DNS servers) in the service-owned `--log` file at `--verb 3`; parsing that line is the simplest source.

## R5. Kill switch and crash safety

- **Decision**: The service installs WFP filters (persistent only while connected) that permit on the physical interface just the sidecar processes (by application ID), loopback, DHCP, and optionally the local network (FR-021), and block everything else. If the service stops or crashes, a WFP provider/sublayer with a startup cleanup routine removes stale filters; a `vpnsvc --repair` command does the same manually.
- **Rationale**: Because every user application reaches the network only through the TUN, blocking direct physical-interface access for non-sidecar processes makes the leak case impossible, whichever side the policy sends a flow. If sing-box dies, apps lose connectivity instead of leaking (kill switch on). With the kill switch off, the service removes the filters and restores direct routing on drop.
- **Alternatives considered**: Rely on sing-box strict routing alone: it does not protect if the process dies and the TUN disappears.
- **S-4 result 2026-11-11 (VM, real `wfp.Plan` + `wfp/apply.go` over `tailscale/wf`, dynamic session, 20 filters): PASS for both exits.** With filters on, tunneled (`curl.exe`) and bypassed (`appcurl.exe`) traffic keep working and a process binding straight to the Ethernet address is blocked (`curl --interface`: leaked the own address without filters, failed with them). After killing sing-box, all three probes fail: nothing leaks. Killing `s4.exe` (crash) removes the dynamic filters at once. OpenVPN DCO kept working without a permit for the server address, so the kernel-sent data channel is not blocked by the ALE filters; that permit was removed from the planner. Not tested: sleep/wake (Hyper-V VM) and the persistent-filter mode R5 plans for crash safety (`wfp.Open(false)`); both are checks for T095/T101. Lesson: a killed `openvpn.exe` leaves the DCO adapter and the metric-9000 route added on it; the platform layer must remove that route on disconnect and in recovery (T046).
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

Results (2026-11-11, VM CVPN-Lab): S-1 PASS via amneziawg-windows (fork untested, not used); S-2 PASS except process tree, FR-008a amended to the app folder; S-3 PASS with ovpn-dco; S-4 PASS (sleep/wake and persistent mode still to check). Gate T012 closed.

## R11. US1 lab validation (T053, 2026-11-28)

Run with `tests/lab/run-us1.ps1` in VM CVPN-Lab against the user's real servers, service installed from the bundle, driven over the named pipe exactly like the GUI.

| Check | OpenVPN (DCO) | AmneziaWG 3.1 |
|-------|---------------|---------------|
| V1 connect time (SC-007, target <= 10 s) | 4.4 s | 5.4 s |
| Exit address | VPN server | VPN server |
| DNS through the tunnel | works | works |
| Leak attempt bound to the physical NIC (kill switch on) | blocked | blocked |
| Disconnect | own address back, no TUN, route, or engine left | same |
| V2 script-injecting `.ovpn` | `PROFILE_INVALID`, nothing stored | n/a |
| Service killed while connected | traffic stayed in the tunnel; after the automatic restart recovery removed sing-box, openvpn.exe, TUN, and the exit route | not run |

Defects the lab found and fixed on the way:
- AmneziaWG "up" was detected by bytes on the tunnel adapter, which stay at zero until data flows (handshake and keepalive packets never reach it). Start now waits for the adapter; the session probe proves the server answers.
- The exit resolver can sit in a private range (Amnezia `172.29.172.254`, OpenVPN `10.8.0.1`) and was excluded from the TUN with the local network. The compiler now cuts exit DNS addresses out of the excluded ranges.
- OpenVPN 2.7.9 mishandles several management commands arriving together (logged one command three times, ran none of the others). Commands now go one at a time, each after the previous SUCCESS/ERROR.
- sing-box adds its routes shortly after the TUN appears; the probe now waits up to 6 s for the route and resends its DNS query up to 3 times.
- A crashed service left sing-box and openvpn.exe running; recovery now kills engine processes by exact image path.

Not yet checked in the lab: DNS leak capture (V8), IPv6 (V9), reboot after a crash (V13 full), sleep/wake. (V11 and V12: see R14.)

## R12. Blacklist data plane (US2, 2026-11-28)

Checked against the pinned sing-box 1.14.4 (`sing-box check`, `rule-set compile`, `rule-set match` in the unit tests) and in VM CVPN-Lab with `tests/lab/run-us2.ps1` (see the run table below).

- **Rule-sets, not inline rules**: the config references two local source rule-sets in the service work dir, `cvpn-route.json` (route) and `cvpn-dns.json` (DNS split). A rule edit rewrites only these files (write, then rename), which sing-box reloads by itself (S-2: 0.8 s), so edits never restart anything (FR-011). Mode, local-network, or kill-switch changes do change the config; the session then reconnects (state `Reconnecting`, then `Connected`).
- **Domains match by address and by name**: the route rule-set holds the resolved addresses of exact domain rules (resolver, 5-minute refresh) plus `domain`/`domain_suffix` items. sing-box fills the name from sniffing (TLS SNI, HTTP host) or from its DNS answers (`dns.reverse_mapping`). Wildcard rules therefore need no lookup: their addresses are learned from DNS answers passing the data plane, as R6 planned, but inside sing-box rather than by parsing its logs. Name matching is a superset of address matching and works the same for every protocol, because all traffic passes sing-box.
- **`domain_suffix` with a leading dot** (`.example.com`) matches subdomains only, never the apex, as `domainWildcard` requires (confirmed with `rule-set match`).
- **Applications** compile to case-insensitive `process_path_regex` (folder subtree, or the exact path for top-level and Windows folders); `process_path` is case-sensitive. `route.find_process` is always on in blacklist mode: sing-box decides at start whether to look up processes, and a live edit may add the first app rule.
- **Headless rule semantics**: address and name items are ORed inside one rule; process items would be ANDed with them, so apps get their own rule.
- **DNS split** (FR-014): names in the blacklist go to `local-dns`, the physical network's resolver (the DNS servers of the adapter Windows picks for a public destination, read before the exit starts); all others to the exit's resolver. Without a local resolver everything stays on the VPN resolver. sing-box 1.14 refuses DNS rules without `route.default_domain_resolver`, set to `vpn-dns`. Per-application DNS is impossible: Windows resolves through the DNS Client service, so an app rule does not change which resolver answers that app.

VM run 2026-11-29 13:15 (`run-us2.ps1`, user's servers):

| Check | AmneziaWG 3.1 | OpenVPN (DCO, exit with IPv6) |
|-------|---------------|-------------------------------|
| Connect | 7.6 s | 6.0 s |
| Unlisted IP / domain / app | VPN | VPN (ifconfig.me answered with the exit's IPv6: tunneled; the script compared it with IPv4) |
| Listed domain `www.cloudflare.com` | own | **failed**, curl exit 35 |
| Listed wildcard, CIDR, app, app in a subfolder | own | own |
| V5 add rule, applied (SC-004 <= 5 s) | 0.6 s, `durationMs` 8, no reconnect | 0.5 s, `durationMs` 2, no reconnect |
| Disconnect | own address, no TUN, no rule-set files | same |

Defect: with an IPv6 exit the DNS strategy is no longer `ipv4_only`, so the local resolver also returned AAAA for bypassed names; curl chose IPv6, the TUN accepted the handshake, and the direct dial failed because the lab network has no IPv6. Fixed: the `local-dns` rule now uses `strategy: ipv4_only` (bypassed names get A records only). The script now compares IPv4 with IPv4 and logs the IPv6 probe separately.

Rerun 2026-11-29 13:26: **0 failures** for both exits. Connect 7.6 s (AWG) and 6.0 s (OpenVPN); every listed target (domain, wildcard, CIDR, app, app in a subfolder) left with the own address, every unlisted one through the VPN; `www.cloudflare.com` now bypasses over OpenVPN too; an IPv6 probe of an unlisted domain over OpenVPN came out with the exit's IPv6 (AWG: no IPv6, request fails, nothing leaks); live edit applied in 0.5 s without reconnect (`durationMs` 2-7); no TUN, engine, or rule-set file left after disconnect; no Defender detections. US2 accepted.

## R13. Whitelist data plane (US3, 2026-11-29)

- Same rule-set files as blacklist; the route rule sends them to `vpn` and `final` is `bypass`. The DNS rule sends listed names to `vpn-dns` and `final` is `local-dns` (FR-014); without a local resolver all names stay on `vpn-dns`.
- Whitelist DNS is `ipv4_only` in every case: unlisted traffic goes direct and the physical network may lack IPv6 (R12 defect); A records work through the tunnel too.
- The verification probe queries the exit resolver. In whitelist mode `hijack-dns` would hand that query to `local-dns` and prove nothing about the tunnel, so a rule before `hijack-dns` routes the exit resolver's address raw to `vpn` (FR-017). Applications query the system resolver, never that address.
- An empty whitelist connects normally (everything direct) and the session publishes `warning` `WHITELIST_EMPTY` on connect and after a live edit that empties the list; the GUI shows it as a notice.
- Limit: a listed CIDR inside a private range stays direct while "keep the local network reachable" is on, because those ranges are excluded from the TUN.

VM run 2026-11-29 13:48 (`run-us3.ps1`): both exits passed every whitelist check (listed domain, wildcard, CIDR, app, app subfolder through the VPN; unlisted IP, domain, app direct; live add applied in 0.5 s without reconnect; `WHITELIST_EMPTY` on the live edit and on connect, everything direct; both lists kept after a mode switch). One failure: on AmneziaWG the reconnect for the switch to blacklist ended `Disconnected`. Cause: `Stop` returned as soon as `/uninstalltunnelservice` did, while the tunnel service was still removing the `cvpn-awg` adapter; the immediate reconnect took the dying adapter for the new one. Fixed: `Stop` now waits (bounded by the stop timeout) until the adapter is gone.

Rerun 2026-11-29 13:52: **0 failures** for both exits. Connect 3.8 s (AWG) and 5.7 s (OpenVPN); the mode switch to blacklist reconnected on both (AWG included) with both lists kept and the blacklist active at once; IPv6 probes of unlisted names fail as designed (A records only), nothing leaks; no TUN or engine left after disconnect; no Defender detections. US3 accepted.

## R14. Fail-safe behavior (US5, 2026-11-29)

- **Reconnect**: an unexpected drop, a network change (the adapter carrying the IPv4 default route changes, disappears, or comes back) or a wake from sleep enters `Reconnecting`. The first attempt runs at once, later ones after 1, 2, 4 ... s, at most 60 s; a network change cuts the pause short. `AUTH_FAILED` during attempts ends in `Failed`; `session.cancelReconnect` ends in `Disconnected`.
- **Kill switch on**: the WFP filters stay between attempts and sing-box keeps running, so bypassed targets keep working while tunneled traffic fails at the missing exit (User Story 5, scenario 1). Only the engine and its exit route are restarted; sing-box is restarted only when its config changes, it died, or the probe failed.
- **Kill switch off**: everything stops between attempts and traffic goes direct. AmneziaWG reports "up" without a handshake, so before sing-box starts the service queries the exit resolver through the exit adapter itself (`IP_UNICAST_IF`); a fresh AWG adapter refuses sends for a moment, so that probe retries dial errors.
- **Crash safety**: the service's WFP session is no longer dynamic: filters outlive a crash (nothing leaks) and recovery at the restart the service manager performs removes them. Filters are replaced add-then-remove, so there is no moment without a kill switch (`tailscale/wf` has no transactions). Unhandled panics go to `logs\crash.log` (a service has no stderr).
- **AmneziaWG silent server**: the adapter counters show sent traffic but nothing received for 90 s: the exit is declared down.
- Server names are resolved with the last good answer as fallback, because the kill switch blocks the system resolver during attempts.

VM runs 2026-11-29 (`run-us5.ps1`, V10-V13; server down simulated by a firewall block on the engine binary plus an engine kill). Run 1 (14:14): V12 never reconnected (the watcher compared the default route only after 2 s of quiet, and an adapter restart went down and up inside that window) and V11 on AWG blackholed traffic during an attempt (sing-box started on an exit without a handshake); both fixed as above. Run 2 (14:27): the service ended unexpectedly during the fourth AWG attempt with no trace; crash output was added, and the crash did not recur in two later runs. Run 3 (14:46): the exit probe failed on the fresh AWG adapter; retry added.

Run 4 (14:53): **0 failures** for both exits. Kill switch on: Reconnecting at once, bypassed 1.0.0.1 direct, tunneled 1.1.1.1 and a request bound to the physical NIC blocked, back to Connected 3-17 s after the block was lifted. Adapter restart: Reconnecting, then Connected in 1-6 s. Killing `vpnsvc.exe`: no direct traffic until the service manager restarted it (5 s, then 30 s for the second failure), then direct internet with no TUN or engine left. Kill switch off: Reconnecting with direct routing; cancel ends Disconnected. `vpnsvc --repair` exits 0. US5 accepted.

Not checked in the lab: sleep/wake, a reboot right after a crash (V13 second half), DNS leak capture (V8), packet capture on the physical NIC (the leak check is a request bound to that NIC).

## R15. Rule management and per-profile policies (US4, 2026-11-29)

- `rules.import` (append or replace) and `rules.export` use the text format of contracts/rules-text-format.md; an import is saved like any list edit, so a connected session applies it live.
- `rules.explain` evaluates the target with the same `rules.Match` the plan is built from. Domain targets and listed domains missing from the session's resolver snapshot are looked up on a private resolver (3 s budget), so explaining never changes the running session's answers. The shared-address warning compares the target's addresses with those of the other known domains; there is no reverse lookup.
- A profile picks its policy in the split-tunneling view; a new policy gets two empty lists or shares the current policy's lists. `profile.update` checks that the policy exists and notifies the session, so a connected profile reconnects with its new policy or kill-switch setting.

VM run 2026-11-29 15:10 (`run-us4.ps1`): **0 failures**. V6: 5,001 lines imported in 0.09 s, invalid lines reported with their line numbers, export, replace-import, export identical. V7: listed domain, IP in a listed range, listed application, and an unlisted IP explained with the right action and rule. Two profiles with a blacklist and a whitelist policy over the same lists routed in opposite ways through the real tunnels (AmneziaWG and OpenVPN), and switching the connected profile's policy reconnected it with the new mode. Cloudflare's `cdnjs.cloudflare.com` and `www.cloudflare.com` did not share addresses in this run, so the warning was not exercised in the lab (unit tests cover it). US4 accepted.

## R16. Installer, settings, and logs (T102, T103, T105, 2026-11-29)

- The installer is one Burn bundle, `CustomVPNClientSetup.exe` (`installer/Bundle.wxs`): the pinned OpenVPN and AmneziaWG MSIs, then `CustomVPNClient.msi`. An engine that is already installed is skipped; the engines are Permanent, so uninstalling the client leaves them. The first attempt, a `setup.ps1` that ran each MSI with `msiexec /qn`, failed in the VM: the AmneziaWG MSI returned 1602 when run over an existing install.
- "Start with Windows" writes `"<dir>\vpnui.exe" --tray` to the HKLM Run key; `--tray` starts the window hidden in the tray, and opening the app again shows the running window.
- Two lab defects, both fixed: (1) right after an upgrade, the AWG exit reported its adapter (found by LUID) before the IP stack listed it, so the exit route failed with `no such network interface`; `AddExitRoute` now waits up to 5 s for the adapter. (2) At boot the first connect hit the 30 s connect timeout while sing-box was still opening the TUN adapter; connect on start now retries up to 3 times, 15 s apart, and stops as soon as the user acts.

VM runs 2026-11-29 (`run-installer.ps1`, 0.1.2 installed over 0.1.1): **0 failures**. Install: setup exit 0 in 48 s (upgrade), service running, automatic start, restart after 5 s and 30 s on failure, files, Start menu shortcut, Apps entry 0.1.2; connect after install 7.1 s. V14: three lab secrets searched in 13 data files and the log export (99,888 characters), no hits. V15 after a reboot: the GUI started at logon in the tray, the service connected the last profile (connect on start at 21:14:42, connected at 21:15:57, 74.7 s, so at least one retry was needed), both settings off again removed the logon entry. No Defender detections. Uninstall (21:24, `-Uninstall`): exit 0, Apps entry, service, program files, shortcut, and logon entry gone, no engine process left, OpenVPN and AmneziaWG kept, the data directory with the profiles kept.
