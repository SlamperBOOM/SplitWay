# Research: Self-Contained Engines

Feature 002. Supersedes feature 001 research R3 (AmneziaWG exit) and R4 (OpenVPN exit) for how the engines are shipped and started; the data plane design of 001 (sing-box TUN, `bind_interface` exits, metric-9000 route on the exit adapter, WFP kill switch) is unchanged. Sources read 2026-11-29 are listed at the end.

## R1. AmneziaWG inside the service

- **Findings**: `github.com/amnezia-vpn/amneziawg-go/v3` (MIT, WireGuard LLC copyright) has tags `v3.1.20260812` ("awg 3.1 features": RandomTrailers, DisableCookie) through `v3.1.20261116` (rejects `jmin > jmax`). Its `device/uapi.go` accepts every key of the real 3.1 export recorded in 001 R3: device keys `jc`, `jmin`, `jmax`, `s1`-`s4`, `h1`-`h4` (ranges), `i1`-`i5`, `header_protection_key` (**hex**), `content_padding_addition`, `rekey_after_time`, `rekey_timeout`, `reject_after_time`, `keepalive_timeout`, `max_handshake_attempts` (ranges), `random_trailers`, `disable_cookies` (bool); peer key `persistent_keepalive_interval` (range). `IpcGet` reports `last_handshake_time_sec`, `rx_bytes`, `tx_bytes` per peer. `tun.CreateTUN(name, mtu)` creates a Wintun adapter through `golang.zx2c4.com/wintun` (tunnel type "WireGuard"). `amneziawg-windows` (the code behind amneziawg.exe 3.1.0) maps INI keys to these UAPI keys by plain rename and pins `amneziawg-go v3.1.20260814`; it parses `HeaderProtectionKey` as base64.
- **Decision**: Run AmneziaWG in `vpnsvc` with `amneziawg-go/v3 v3.1.20261116`: `tun.CreateTUN("cvpn-awg", mtu)`, `conn.NewDefaultBind()`, `device.NewDevice`, then `IpcSet` with a UAPI text built from the stored profile (new pure function `BuildUAPI`, replacing `BuildConf`). `HeaderProtectionKey` and the WireGuard keys are converted from base64 to hex; range values (`100-120`) are passed as written; AllowedIPs `0.0.0.0/0` (and `::/0` with IPv6) with no routes, as `Table = off` did. Interface addresses are set with `winipcfg` (`LUID.SetIPAddresses`) from `golang.zx2c4.com/wireguard/windows` (MIT). The adapter name stays `cvpn-awg`, so routes, WFP and recovery keep their names.
- **Liveness** (as built 2026-11-30): the monitor reads the peer's `rx_bytes`/`tx_bytes` from `IpcGet` instead of the adapter's interface counters and keeps the 001 rule (down when tx grows while rx stays still for 90 s). Unlike the adapter counters, these include handshakes and keepalives, so an idle tunnel with PersistentKeepalive is no longer a blind spot; handshake age was not needed.
- **Kill switch**: the UDP socket to the server now belongs to `vpnsvc.exe`, so the AWG `session.Engine.Sidecar` becomes the service's own path and the WFP planner permits it on the physical interface. The service makes no other outbound connections besides server name lookups (through the DNS client service, not its own socket) and the exit probe, so this widens nothing in practice.
- **Rationale**: Removes the separate program and its tunnel service; we own the tunnel lifecycle (no SCM round trip, no 5 s wait for a dying adapter); still a maintained upstream core (Constitution I), MIT so linking is fine.
- **Alternatives considered**: Ship a private `amneziawg.exe` and keep `/installtunnelservice`: still installs a Windows service per tunnel and depends on an exe built for a GUI app. Use `amneziawg-windows/v3/tunnel` as a library: it is built around its own service and config store, more code than the five calls above. Amnezia sing-box fork: rejected in 001 T012.
- **Risks to verify (spike S-A)**: (1) ~~the range syntax `a-b`~~ confirmed in the module source 2026-11-30: `UintRange.FromString` splits on `-` and requires lo <= hi; (2) Wintun removes the adapter when the creating process dies (expected for Wintun 0.14 non-persistent adapters), so a crashed service leaves no `cvpn-awg`; (3) the server's own traffic is not captured by the sing-box TUN (001 excludes `ServerIPs` in the data plane; if it loops, bind the socket to the physical interface with the bind's `BindSocketToInterface4/6`).

## R2. Wintun

- **Decision**: Pin `wintun-0.14.1.zip` (wintun.net) in `engines.lock`, ship `bin/amd64/wintun.dll` next to `vpnsvc.exe` (the `wintun` package loads it from the application directory or System32). The service hashes it against the lock before the first `CreateTUN` of each connect.
- **Licence**: Wintun prebuilt binaries licence: redistribution of the unmodified, signed DLL with an application is allowed. Text ships in `licenses\`.
- **Note**: sing-box opens its TUN with its own embedded Wintun; the two do not share a DLL.

## R3. OpenVPN as a private process

- **Findings**: The OpenVPN 2.7 MSI (openvpn-build `windows-msi/msi.wxs`) installs into `bin\` `openvpn.exe`, `libcrypto-3-x64.dll`, `libssl-3-x64.dll`, `libpkcs11-helper-1.dll`, `vcruntime140.dll`, `tapctl.exe`, plus the GUI, the interactive service and PLAP files we do not need. In 2.7, `tun.c` asks the interactive service to create a DCO adapter on demand (`do_create_adapter_service`); the MSI also pre-creates one DCO adapter with `tapctl`. Lab spike 001 S-3 ran `openvpn.exe` elevated with `--windows-driver ovpn-dco` on that pre-created adapter and it set the pushed address itself.
- **Decision**: Extract the six files above from the pinned 2.7.9-I001 MSI at build time (`msiexec /a`, administrative install into a temp folder; `tools/fetchengines` gains an `msi` extract mode), pin each file's SHA-256 in `engines.lock`, and install them to `<install>\engines\openvpn\`. The service creates its own DCO adapter named `cvpn-ovpn` (`tapctl.exe create --hwid ovpn-dco --name cvpn-ovpn`) if it is missing, before each start, and runs `openvpn.exe` with `--dev-node cvpn-ovpn` in addition to the 001 arguments. `openvpn.DCOAdapter` becomes `cvpn-ovpn`. No interactive service is installed.
- **Fallback if S-B shows openvpn.exe cannot set the address without the interactive service**: add `--ip-win32 manual`, read `ifconfig`/`ifconfig-ipv6` from the `PUSH_REPLY` line the adapter already parses for DNS, and set the addresses through `winipcfg` (already a dependency after R1).
- **Rationale**: Same proven binary as 001, no Apps entry, no GUI, no interactive service; a separate process keeps our binary out of the GPL.
- **Alternatives considered**: Build OpenVPN ourselves from source: a C toolchain and OpenSSL builds for no gain over the signed upstream files. Ship the interactive service privately: another Windows service, against FR-001. OpenVPN3 core library: C++, GPL-3/AGPL-like terms for linking, and no DCO parity.

## R4. ovpn-dco driver

- **Findings**: `OpenVPN/ovpn-dco-win` is MIT (`COPYRIGHT.MIT`, "Copyright 2021 OpenVPN, Inc"); the README says VPN providers ship it in their own apps. Latest release 2.8.15 (fix for traffic stopping after hibernation) publishes `ovpn-dco-win-<ver>-amd64.zip` ("the signed driver", `win10` and `win11` folders), a merge module and a sample installer. Documented install: `pnputil /add-driver ovpn-dco.inf /install`. OpenVPN 2.7 opens `\\.\ovpn-dco-ver`, then `\\.\ovpn-dco`.
- **Decision**: Pin the 2.8.15 amd64 zip; ship its `win11` folder (`.inf`, `.sys`, `.cat`) to `<install>\engines\ovpn-dco\`. `vpnsvc install` runs `pnputil /add-driver <inf> /install` and records the published name (`oemNN.inf`) in `HKLM\SOFTWARE\CustomVPNClient\DcoDriver`. Plug and Play binds the best-ranked installed version, so a newer driver from another program is never replaced (FR-006). Failure to add the driver fails the install with pnputil's message.
- **Uninstall rule (FR-006)**: `vpnsvc uninstall` deletes the `cvpn-ovpn` adapter, then deletes the recorded driver package (`pnputil /delete-driver oemNN.inf`, no `/force`) only if (a) no other device with hardware ID `ovpn-dco` exists and (b) no OpenVPN installation is registered (`HKLM\SOFTWARE\OpenVPN` absent). Otherwise the package stays. Without `/force`, pnputil itself refuses while a device uses it.
- **To confirm in S-B**: 2.8.15 works with openvpn.exe 2.7.9 (the official 2.7.9 MSI bundles its own dco build; pin that one instead if 2.8.15 misbehaves); the driver signature is accepted on Windows 11 without test signing.

## R5. Upgrade from 0.1.x and recovery

- **Decision**: The Burn bundle stays (same UpgradeCode) so the 0.1.x bundle entry in Apps is replaced, but it chains only `CustomVPNClient.msi`. The old engine packages were Permanent and stay installed (spec Assumptions); the client stops using them. Recovery (`staleExits`) kills only processes started from the private engine paths (today it kills `%ProgramFiles%\OpenVPN\bin\openvpn.exe`, which could be the user's own OpenVPN, a conflict with FR-003), removes the metric-9000 routes on `cvpn-ovpn`, `cvpn-awg` and, once, on the 0.1.x adapter `OpenVPN Data Channel Offload`, and deletes a leftover `AmneziaWGTunnel$cvpn-awg` service through the service manager (no amneziawg.exe needed).
- **Rationale**: Data formats are unchanged (spec Assumptions), so the upgrade is a file swap plus one-time cleanup.

## R6. Licences and source offer

- **Decision**: Install `<install>\licenses\` with: OpenVPN GPL-2.0 text and a written offer (GPL-2 §3(b)) naming the exact upstream sources: `openvpn-2.7.9.tar.gz` and the `openvpn-build` tag for 2.7.9-I001, with their SHA-256 in `engines.lock` (`source` field) so the matching source is unambiguous; OpenSSL (Apache-2.0), pkcs11-helper (BSD), Microsoft VC++ runtime redistribution terms, ovpn-dco-win MIT, Wintun prebuilt licence, amneziawg-go and wireguard-windows MIT, sing-box GPL-3.0 with its existing offer. The client makes no network call for this (FR-011).
- **Alternatives considered**: Ship the source tarballs inside the installer (§3(a)): about 2 MB more for OpenVPN alone and still not the full build tree; the offer plus pinned hashes is enough for a single-developer release.

## R7. Lab validation

- **Spike S-A (AmneziaWG in-process)**: in the VM, with the official AmneziaWG program uninstalled (or a fresh checkpoint), connect a real 3.1 profile through the new service; check handshake (public IP = server), all 3.1 keys accepted, `cvpn-awg` gone after `taskkill /f` of vpnsvc, kill switch still blocks during that crash, 10 s connect budget.
- **Spike S-B (private OpenVPN)**: on a VM without official OpenVPN: install driver from our folder, create `cvpn-ovpn`, connect as SYSTEM without the interactive service, confirm address and IPv6 on the adapter, management SIGTERM stop, adapter persists and is reused, uninstall rule leaves no driver.
- **Full rerun**: `tests/lab/run-us1..us5.ps1`, `run-installer.ps1` (install, upgrade from 0.1.3, uninstall) and `run-t106.ps1` for both exits. Lab scripts drop their `%ProgramFiles%\AmneziaWG` / `OpenVPN` paths.

## Sources (read 2026-11-29)

- https://github.com/amnezia-vpn/amneziawg-go/tags, `go.mod`, `LICENSE`, `device/uapi.go`, `tun/tun_windows.go`
- https://github.com/amnezia-vpn/amneziawg-windows (`go.mod`, `conf/parser.go`, `conf/config.go`)
- https://github.com/OpenVPN/ovpn-dco-win (README, `COPYRIGHT.MIT`, releases 2.8.15)
- https://github.com/OpenVPN/openvpn/tree/release/2.7 (`Changes.md`, `doc/man-sections/windows-options.rst`, `src/openvpn/dco_win.c`, `src/openvpn/tun.c`)
- https://github.com/OpenVPN/openvpn-build/blob/release/2.7/windows-msi/msi.wxs

## R8. Lab validation results (2026-12-02 to 2026-12-04)

Ten T106 runs (0.2.0-0.2.11), first on the 0.1.3 VM (upgrade path, official programs present, then removed), then on a VM without official programs (fresh install). Final run 10: part 1 with 0 failures on both exits; uninstall and reinstall clean. Spikes S-A and S-B passed in run 1: AmneziaWG 3.1 runs in-process with every 3.1 key, and openvpn.exe as SYSTEM sets its address on `cvpn-ovpn` without the interactive service (the R3 fallback was not needed). Defects found only in the VM and fixed:

- Wintun: a random adapter GUID changed the interface index on every reconnect (fixed GUID); its asynchronous orphan sweep deleted sing-box's TUN while it was being installed (1.5 s wait after the AmneziaWG adapter is up).
- amneziawg-go: `CreateTUN`'s MTU does not set the Windows interface MTU (set 1420 or the profile's via winipcfg, as amneziawg-windows did); the WinRIO bind drops datagrams over 2016 bytes (standard socket bind).
- Session: during a kill-switch reconnect the physical resolver is hidden by the TUN, so the compiled config changed and sing-box restarted (keep the last resolver); every failed probe restarted the data plane (once per outage, on the second failure).
- `tailscale/wf`: unaligned arena memory crashed the service under GC while adding filters, also the unexplained 001 crash (patched copy, `third_party/wf`).
- Install: the upgrade's old uninstall raced the new adapter (no uninstall on major upgrade); `tapctl list` is the reliable presence check (three columns); a rollback action unregisters the service on a failed fresh install; the driver record now leaves only with the package.
- `openvpn.conf` with the private key no longer stays on disk while connected (V14).

V15 "GUI started at logon" failing since run 8 was a test timing defect, not a product one: Explorer starts the Run key 1-2.5 min after logon and the check ran earlier; see quickstart Results.

