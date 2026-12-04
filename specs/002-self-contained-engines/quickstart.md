# Quickstart: Validating Self-Contained Engines

Validation runs in the lab VM `CVPN-Lab` with the workflow from feature 001: the agent builds a bundle into `CustomVPNClient-lab\run\<name>\`, the user runs it from an elevated PowerShell in the VM, the agent reads `CustomVPNClient-lab\results\<name>-<time>.txt`. Host VPN off.

## Prerequisites

- `go run ./tools/fetchengines` succeeds: OpenVPN files extracted from the MSI, driver and Wintun zips verified ([contracts/engines-lock.md](contracts/engines-lock.md)).
- `tools/check.ps1` passes on the host.
- Two VM states: **clean** (Hyper-V checkpoint without OpenVPN, AmneziaWG or the client) and **0.1.3** (current VM: 0.1.3 with both official programs).
- One real AmneziaWG 3.1 profile and one OpenVPN profile (lab files, never copied into the repo).

## Q1. Spike S-A: AmneziaWG in the service (clean VM)

Run `run-spike-sa.ps1` (service binary + `wintun.dll`, no installer).

Expected: connect reaches Connected in ≤ 10 s; probe IP = server IP; all 3.1 keys accepted (no UAPI error in the service log); `cvpn-awg` exists while connected and is gone after disconnect; after `taskkill /f /im vpnsvc.exe` with the kill switch on, a probe to a tunneled target fails (no leak) and `cvpn-awg` is gone; after service restart normal internet works.

## Q2. Spike S-B: private OpenVPN (clean VM)

Run `run-spike-sb.ps1` (`vpnsvc install` from the bundle folder, then connect).

Expected: pnputil adds the driver, `cvpn-ovpn` appears; no `OpenVPN*` service, folder or Apps entry exists; connect as SYSTEM without the interactive service reaches Connected in ≤ 10 s with the pushed IPv4 (and IPv6) address on `cvpn-ovpn`; disconnect stops `openvpn.exe` within 5 s; `vpnsvc uninstall` removes the adapter and the driver package (`pnputil /enum-drivers` no longer lists it). If the address is missing, apply the R3 fallback and rerun.

## Q3. Fresh install (clean VM) — US1, SC-001, SC-006

`run-installer.ps1` with the new setup exe. Expected: one consent prompt; Apps lists only CustomVPNClient; no OpenVPN/AmneziaWG folders, services, Start menu entries or tray icons; both profiles connect; `licenses\` contains the files listed in research R6.

## Q4. Upgrade from 0.1.3 — US2, SC-004

On the 0.1.3 VM: run the new setup exe. Expected: profiles, rules, policies, settings unchanged; both profiles connect; the official OpenVPN and AmneziaWG still start and are still in Apps; no `AmneziaWGTunnel$cvpn-awg` service; the client never starts `%ProgramFiles%\OpenVPN\bin\openvpn.exe` or `amneziawg.exe` (process list during connect). Then uninstall the official programs and connect both profiles again.

## Q5. Regression — US3, SC-002, SC-003

Rerun `run-us1..us5.ps1` and `run-t106.ps1` (V1-V15) for both exits on the new install. Expected: zero failures, connect ≤ 10 s per protocol.

## Q6. Uninstall — US4, SC-005

`run-installer.ps1 -Uninstall`. On the clean VM: no client files, service, `cvpn-*` adapters or ovpn-dco driver package remain; profile data folder kept. On the 0.1.3 VM (official OpenVPN still installed): the driver package stays and the official OpenVPN still connects.

Record results in this file under "Results" and in research.md as R8 after the runs.

## Results

### Run 1, 2026-12-02, 0.1.3 VM upgraded to 0.2.0 (`run\002\run-t106.ps1`)

11 failures in part 1, 0 in part 2 (after reboot).

- Upgrade 0.1.3 to 0.2.0: setup, service, private engine files, `cvpn-ovpn` adapter, driver record, official OpenVPN and AmneziaWG still installed, no 0.1.x tunnel service: pass. Both exits connect after install (OpenVPN 5.2 s, AmneziaWG 6.8 s). AmneziaWG 3.1 handshakes in-process with every 3.1 key (spike S-A: pass); openvpn.exe as SYSTEM without the interactive service gets its address on `cvpn-ovpn` (spike S-B: pass, the R3 fallback is not needed).
- US1: SC-007 OpenVPN 6.1 s, AmneziaWG 4.2 s; leak check pass. US2, US3, US4, DNS: 0 failures. V15 after reboot: pass (connect on start needed one retry, 40 s, as in 001).
- Failures and fixes (0.2.1):
  - "no official engine process used" (2): test bug, the official programs' own GUI and services were running on their own. The check now counts only their `openvpn.exe` or an `amneziawg.exe` for `cvpn-awg`.
  - US1 "V1 after disconnect" (2): test bug, it still matched the 0.1.x leftovers text.
  - US5 AmneziaWG (6): real bug. `Disable-NetAdapter cvpn-awg` leaves the in-process device running, so the exit stayed Connected with no traffic (the kill switch held: nothing leaked). The monitor now also checks that the adapter is operational (`windows.AdapterUp`) and reports "tunnel adapter down".
  - V14 (1): real finding. `openvpn.conf` with the private key stayed in `%ProgramData%\CustomVPNClient\run` while connected. The adapter now deletes it as soon as the management port answers (the config is parsed by then and never re-read).

### Run 2, 2026-12-02, 0.2.0 upgraded to 0.2.1

8 failures in part 1, 0 in part 2. US2, US3, US4, DNS, V14, V15: pass. The AmneziaWG adapter-down detection works ("tunnel adapter down" seen in US5), and `openvpn.conf` no longer stays on disk (V14 pass).

- The service crashed once right after the first AmneziaWG connect in the installer step; the lab scripts printed only the tail of crash.log (idle goroutines), so the panic is unknown. They now print the dump from its `panic`/`fatal error` line. US1's 4 failures follow from it: sing-box from the crashed service still held the TUN when US1 took its baseline, so the own address was unknown.
- US5, AmneziaWG with the kill switch on: during reconnect the bypassed target failed and attempts failed until the data plane settled. Cause: `tun.CreateTUN` gave `cvpn-awg` a random GUID, so each reconnect brought a new interface index and sing-box was restarted (its old TUN shows up as "Removed orphaned adapter cvpn-tun", which Wintun logs only for devices in a problem state). Fixed in 0.2.2: a fixed requested GUID, as amneziawg-windows used.
- "adapter cvpn-ovpn created" after the 0.2.0 to 0.2.1 upgrade: the old version's uninstall deleted the adapter during the upgrade while the new install still saw its alias. Fixed: the MSI no longer runs `vpnsvc uninstall` on a major upgrade (effective for upgrades from 0.2.2 on), and `uninstall` waits until the alias is gone.

### Run 3, 2026-12-02, 0.2.1 upgraded to 0.2.2

2 failures in part 1, 0 in part 2. No service crash. US1 (SC-007: OpenVPN 4.4/6.1 s, AmneziaWG 4.4 s), US2, US3, US4, DNS, V14, V15: pass. US5: OpenVPN fully passes; AmneziaWG now goes to Reconnecting on the drop, stays Reconnecting while blocked, reconnects, and V12/V13/V11 pass.

- "adapter cvpn-ovpn created": expected for this upgrade, since the 0.2.1 package's own uninstall still ran; the MSI fix applies to upgrades from 0.2.2 (checked by the next run, 0.2.2 to 0.2.3). OpenVPN connected anyway: the adapter recreates `cvpn-ovpn` before start.
- US5, AmneziaWG with the kill switch on: the bypassed target still fails 7 s into reconnecting (exit 7: no TUN, so the kill switch blocks), while OpenVPN keeps it working. The data plane is restarted during the AmneziaWG reconnect; the reason is not in the 80-line log tail. 0.2.3 logs "data plane restart" with its reason, and US5 prints the last 250 service log lines.

### Run 4, 2026-12-02, 0.2.2 upgraded to 0.2.3

3 failures in part 1, 0 in part 2. The upgrade now keeps `cvpn-ovpn` (MSI fix confirmed). US1, US2, US4, DNS, V14, V15: pass.

- US5, AmneziaWG, bypass during reconnect: the new log showed "data plane restart: config changed" on the first attempt, then a fresh sing-box on every failed attempt. Two causes, both fixed in 0.2.4 with session tests: (1) while sing-box's TUN is up, `DefaultDNS` finds no physical resolver, so the local DNS in the compiled config changed; the session now keeps the last one seen. (2) every failed probe stopped the kept data plane; an AmneziaWG start always succeeds (no handshake needed), so with the server blocked each attempt restarted sing-box. Now the plane restarts once per outage, on the second failed probe. OpenVPN was not affected: its start fails before the data plane while the server is blocked.
- Installer, AmneziaWG connect: `wfp: interface "cvpn-tun" not found`. Wintun's asynchronous orphan sweep, queued by our adapter create, removed sing-box's TUN while it was still being installed (0.4 s later). 0.2.4 waits 1.5 s after the AmneziaWG adapter is up before the data plane starts.
- US3, AmneziaWG live add: 5.0 s (limit 5 s); it was 4.3-4.7 s in runs 1-3 and 0.5 s with amneziawg-windows in 001. Cause: amneziawg-go's default WinRIO bind drops datagrams over 2016 bytes ("Failed to send data packets: short buffer"), and the 3.1 padding and trailers push full-size packets past that, so TCP stalls on retransmits. 0.2.4 uses the standard socket bind.

### Run 5, 2026-12-02, 0.2.3 upgraded to 0.2.4

1 failure in part 1, 0 in part 2. Installer (both exits connect, AmneziaWG 4.2 s with the kill switch on), US1 (SC-007 OpenVPN 6.2 s, AmneziaWG 4.0 s), US2, US3 (AmneziaWG live add 0.6 s, was 4.3-5.0 s), US4, DNS, V14, V15: pass. US5 AmneziaWG passes completely, including bypass during reconnect.

- US5 OpenVPN "reconnected: tunneled 1.1.1.1 uses the VPN": the single request sent right after "Connected" failed (its value was not logged). It passed in runs 1-4, where the data plane happened to be restarted on that attempt (the local DNS change fixed in 0.2.4); now it is kept, and the service probe had passed. The check now retries for up to 5 s and logs what it got and when.
- Found in the timings, not a failure: through the AmneziaWG exit the first request after a pause took about 5 s (US2: unlisted 1.1.1.1, unlisted app, V5 at 4.9 s against the 5 s limit), while 001 took 0.5 s. Cause: `tun.CreateTUN`'s MTU is internal to the device; nothing set the Windows interface MTU, so TCP used Wintun's huge default and oversized packets were dropped or fragmented (the earlier "short buffer" errors were the same cause). amneziawg-windows set 1420 (or the profile's MTU). 0.2.5 sets the interface MTU the same way.

### Before run 6 (0.2.6)

Code review of the whole 002 diff found one more defect: the AmneziaWG adapter used the first resolved server address, so a dual-stack name could pin the tunnel to IPv6 on an IPv4-only network. 0.2.6 prefers IPv4 (unit test added). `run-t106.ps1 -AfterReboot` now continues with `run-installer.ps1 -RemoveOfficial` (uninstalls the official OpenVPN and AmneziaWG, connects every profile), `-Uninstall` (Q6; checks the client's own recorded driver package against the FR-006 keep rule), and `-InstallOnly` (reinstall finds the profiles again).

### Run 6, 2026-12-02, 0.2.5 upgraded to 0.2.6 (the 0.1.3 VM, closing it out)

Part 1: 0 failures. Installer, US1 (SC-007 OpenVPN 6.6 s, AmneziaWG 4.1 s), US2 (V5 0.6 s on both exits: the MTU fix works), US3, US4, US5 (both exits, all scenarios), DNS, V14. Part 2: V15 pass (connect on start needed one retry, as in 001); AmneziaWG removed and both profiles connect without it; uninstall (Q6) pass: no service, files, adapters or engine processes left, the driver package kept because the official OpenVPN still uses it, profiles kept; reinstall: both profiles connect again (US4 scenario 3).

- 1 failure, test only: `-RemoveOfficial` did not find the official OpenVPN entry in Apps (`OpenVPN 2*`), so OpenVPN stayed installed. The script now matches by prefix in both registry views and logs what it found.
- Found in the log: "shared before install: True" for the client's own driver package. Each uninstall that kept the package also dropped its record, so the next install took it for someone else's and it would never be removed. Fixed in 0.2.7: the record is removed only together with the package; the uninstall check now requires exactly that.
- Reconnect after the server comes back: the first tunneled request works 2.9 s after "Connected" on OpenVPN (0.2 s on AmneziaWG). It recovers on its own; the kept data plane takes that long to use the restarted OpenVPN adapter.

### Run 7, 2026-12-02, fresh install of 0.2.7 (no official programs; the client had been removed by hand, the data folder kept)

Part 2: 0 failures: V15, `-RemoveOfficial` (nothing to remove), uninstall (Q6) with the driver package removed and its record gone, reinstall with both profiles connecting. Part 1: 2 failures; US2, US3, US4, US5 (all scenarios, both exits), DNS, V14: pass. Apps shows only the client; no OpenVPN or AmneziaWG program, folder or service.

- "adapter cvpn-ovpn created" after the fresh install: the adapter was missing, so the first OpenVPN connect created it and took 14.2 s (above SC-007; later connects 6.2 s). The install-time step had checked the adapter with an alias lookup and has no log, so the cause is unknown. 0.2.8 checks presence with `tapctl list` (present adapters only) in install, uninstall and before each OpenVPN start, waits up to 15 s for the created adapter, and writes `logs\install.log`.
- US1 aborted: the service crashed 1-2 s after an AmneziaWG start that directly followed an OpenVPN session (SCM event 7031), the same moment as the unexplained crash in run 2. US1 prints no crash.log. `run-t106.ps1` now prints every crash dump of the run from its panic line, and `install.log`.

### Crash found (crash.log copied from the run 7 VM)

All three dumps in the VM's crash.log are the same: `runtime.throw` in `bulkBarrierPreWrite` ("unaligned arguments") under `github.com/tailscale/wf.toFilter0`, called from `wfp.(*Manager).Apply` while a session adds the kill-switch filters. The library's arena allocator hands out C memory back to back without alignment, so after an odd-length string or blob a struct with pointers lands on an unaligned address; when the GC's write barrier is active at that moment the runtime aborts. This explains the crash in 001 (us5 run 2) and in 002 runs 2 and 7. Upstream has no newer version. 0.2.9 builds against a patched copy in `third_party/wf` (`replace` in go.mod) that rounds every allocation up to 8 bytes, with a test that failed before the patch.

### Run 8, 2026-12-04, 0.2.9 on the VM without official programs

No service crash in either part (the tailscale/wf alignment patch), and the install-time step now creates `cvpn-ovpn` (`install.log`: `tapctl create` returned the adapter). AmneziaWG passed everywhere it ran. But 9 + 7 failures, almost all from one 0.2.8 regression of mine: `tapctl list` prints three tab-separated columns (GUID, name, hardware ID) and the new parser took "name<tab>hwid" as the name, so the adapter never looked present. Every OpenVPN start then tried to create it again ("Adapter cvpn-ovpn already exists"), uninstall did not delete it, and the reinstall failed (1603). Fixed in 0.2.10; the unit test now uses the real three-column output.

- V15: the GUI was not running after the reboot (it passed in runs 1-7; GUI code unchanged in 002). The check now lists Application log events about `vpnui` since boot when the GUI is missing.
- The VM keeps a `cvpn-ovpn` adapter from this run and has no client installed; the next install finds the adapter present, and the uninstall at the end must remove it.

### Run 9, 2026-12-04, 0.2.10: did not get to test

The setup never ran: the 1603 rollback in run 8 had left the service registered with its files gone, and the scripts stopped when `vpnsvc.exe uninstall` was not there. That is a product defect: `InstallService` registers the service in a deferred action with no rollback counterpart, so any failure after it leaves an orphaned service. 0.2.11 adds a rollback action (`vpnsvc uninstall`) for fresh installs only (on an upgrade the service predates the package and a rolled-back upgrade restores the old version, which needs it), and the install step removes a service registration without files with `sc.exe delete`.

### Run 10, 2026-12-04, 0.2.11 on the VM without official programs (final)

Part 1: **0 failures**: install with no OpenVPN or AmneziaWG program (both exits connect, 5.0 s / 7.0 s), US1 (SC-007 OpenVPN 6.9 s, AmneziaWG 3.9 s), US2 (V5 0.6 s on both), US3, US4, US5 (all scenarios, both exits), DNS, V14. No service crash. Part 2: connect on start (V15) without a retry (12.7 s); `-RemoveOfficial` (nothing to remove); uninstall: no service, files, adapters or engine processes left, the driver record and package kept together (the package predates the 0.2.7 record fix on this VM, so it counts as shared); reinstall: `install.log` shows `cvpn-ovpn` created at install time, both profiles connect (OpenVPN 8.6 s, AmneziaWG 4.3 s).

- V15 "GUI started at logon" (failing since run 8) was a test defect. `run-v15diag.ps1` (2026-12-04) showed Explorer starts `vpnui.exe --tray` from the HKLM Run key 55-147 s after logon (Shell-Core 9707), and the GUI keeps running, both through a logging wrapper and with the real command. In runs 8-10 Explorer did start it (12:37:48, 13:42:34), but `-AfterReboot` had checked earlier (12:37:33, 13:42:22). The check now waits up to 5 min for Explorer to run the entry.

### V15 rerun, 2026-12-04, 0.2.11 (`run-installer.ps1 -Final`, reboot, `-AfterReboot`)

0 failures in both modes. V15: the GUI ran in the tray at logon, connect on start reached Connected in 13.0 s without a retry; both settings off again and the logon entry gone; V13 internet after the reboot; V14 no secrets. The check started after vpnui was already up (waited 1 s), so the new wait was not exercised.
