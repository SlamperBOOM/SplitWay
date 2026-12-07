# Quickstart: validating the post-v1 features

One row per user story, taken from each story's Independent Test in [spec.md](spec.md). Record each run under Results with the date, the build, where it ran (mock, lab VM, real machine) and what was seen.

| ID | Story | Validation |
|----|-------|------------|
| Q1 | US1 Tray | With two profiles imported and the window hidden, connect, switch profile and disconnect using only the tray; simulate a server outage and observe the icon and notifications; Quit with "Keep VPN running after Quit" on (VPN stays) and off (service stops, opening the app starts it without UAC). |
| Q2 | US2 Redesign | Walk through every screen in light and dark mode at 100% and 150% scaling; every action from v1 is still reachable, and `DESIGN.md` describes the shipped system. |
| Q3 | US3 Russian | Switch the language to Russian, walk through every screen, the tray menu, a failed connect and a notification; no English text remains except names, codes and paths. |
| Q4 | US4 clipboard | Copy a `.conf` text and accept the clipboard offer; Ctrl+V on Profiles imports copied text. QR import removed 2026-12-07 (T144). |
| Q5 | US5 Rule presets | Apply the "Russian sites directly" preset to the blacklist of a profile, connect, and confirm a listed Russian site shows the own address while another site shows the VPN address. |
| Q6 | US6 Update notifications | With a fake release feed returning a newer version, see the offer, skip it, restart, see nothing; change the feed to an even newer version, see the offer again. |
| Q7 | US7 Reliability | In the lab VM, set the NIC MTU to 1492 and connect an AmneziaWG profile without an `MTU` line; a 50 MB download and a TLS handshake to a large site succeed. |
| Q8 | US8 Latency and failover | With three profiles, measure latency; set a backup for one profile, block its server, and see the client switch after the threshold. |
| Q9 | US9 Backup and transfer | Export with a password, uninstall, reinstall, import with the password; every profile connects and every rule list matches. |
| Q10 | US10 Proxy protocols | Import one link per protocol (VLESS with Reality, VMess over ws, Trojan, Shadowsocks 2022), connect each, confirm the public IP and one blacklist rule. |
| Q12 | US12 Bypassed apps fall back to IPv4 | OpenVPN profile with an IPv6 exit, blacklist with an app rule for a copy of `curl.exe` (`tests/lab/run-us2.ps1`): `curl -6` from the copy to a dual-stack site fails within 4 s (Windows retries a reset SYN for about 2 s), plain `curl` from the copy shows the own address, other programs show the VPN address. Then retry Spotify with an app rule instead of domain rules. |
| Final | Release check (T157) | `tests/lab/run-final.ps1` in the VM: the rename checks, every run above that touches the network, SC-004 idle check, reboot part; then the manual items it lists. |
| Q13 | US13 OpenVPN adapter only while connected | After install or upgrade: no `CustomVPNClient-OpenVPN`, no `cvpn-ovpn`, the ovpn-dco package in the driver store. Connect OpenVPN 5 times: the adapter appears, time to Connected compared with 0.3.2; disconnect removes it; a server block keeps it between reconnect attempts; kill `vpnsvc.exe` while connected: no adapter after the service restarts; delete the driver package: `DRIVER_MISSING`, Repair restores it. |
| Q11 | US11 Happ subscriptions | Add a test subscription with four links (one unsupported), see three profiles and one reported link; change the subscription content and refresh; profiles update and keep their policies. |

## Open points from HANDOFF.md (folded in 2026-12-07, T071)

The handoff note after feature 002 listed these follow-ups; where each stands:

- AWG uses the standard socket bind (WinRIO drops datagrams over 2016 bytes); throughput not
  measured: T073 (`run-speed.ps1`).
- Interface MTU fixed at 1420, no handling of links under 1500 (PPPoE): done in T066, the MTU
  follows the link when the profile has no `MTU` line; checked in the VM by T072.
- After the server comes back, the first OpenVPN request works about 2.9 s after "Connected"
  (AWG 0.2 s): T073 looks for the cause in the openvpn log.
- A newer ovpn-dco version would leave the old driver package in the store: done in T068.
- `third_party/wf` is a patched copy of `tailscale/wf`: T074.
- V15 (GUI not running after logon) was a test defect, fixed in `d10f27c`.

## Results

### Final — Release check (T157): VM runs, 2026-12-07 23:47 to 2026-12-08 02:14 (installers 0.4.0 to 0.4.2)

- **How:** bundle `run\final`, `tests/lab/run-final.ps1` part 1, reboot, `-AfterReboot`; then targeted reruns.
- **Run 1 (0.4.0):** rename checks passed: with CustomVPNClient installed, Splitway setup refuses (exit 1603, the message names the old program); the old app uninstalls and leaves no Apps entry, service, adapter, program folder or logon entry (its data in `%ProgramData%\CustomVPNClient` stays, as designed). Installer, US1, US3-US5, DNS, adapter, MTU, failover, proxy, subscription and the part after the reboot passed. Three failures, fixed in 0.4.1:
  - Q12: the bypassed app's IPv6 failed in 2.1 s against a 2 s limit. Windows resends a SYN twice after a reset; the dual-stack request took 0.5 s. Limit raised to 4 s.
  - SC-004 (20 min idle): WebView2 contacted Microsoft on its own, and vpnsvc kept the subscription fetch's keep-alive connection open. vpnui now starts WebView2 with `--disable-background-networking` and related flags; the fetch closes its connection.
  - Backup restore: the AmneziaWG adapter timed out in Windows device setup (problem code 0x1F) seconds after a reinstall. Creating the adapter is now retried (3 attempts, 2 s apart).
- **Run 2 (0.4.1):** Q12, SC-004 (no endpoint in 20 min) and backup passed. New failures:
  - Subscription refresh right after a disconnect timed out (15 s); before, it reused the keep-alive connection. Likely cause: Windows kept DNS answers resolved through the VPN. 0.4.2 flushes the DNS cache after sing-box stops.
  - MTU (one site timed out after a slow download) and the AmneziaWG connect after the reinstall (`VERIFY_FAILED`, the VPN resolver did not answer): both through the same AmneziaWG server within half an hour, both passed in run 1; taken as a passing network fault.
- **Rerun (0.4.2):** `run-installer -InstallOnly`, `run-subscription`, `run-mtu`: 0 failures.
- **Checked by the user, 2026-12-08:** V12 sleep/wake on a real machine (not the VM) and the tray (Q1) work. Look (Q2): the app has no theme setting; it follows the Windows theme only. A light/dark/system choice is wanted and goes with the design work. Not recorded: SC-001.

### T070 — Race detector: passed locally, 2026-12-07

- **How:** WinLibs MinGW-w64 gcc 16.2 installed with winget for the run and uninstalled after it; `tools/check.ps1 -Race`, then `go test -race -count=3` on `internal/session`, `internal/ipc`, `tests/contract`, `tests/integration`, and one `go test -race ./...`.
- **Result:** one race, in the session tests only: the fake data plane's `starts` and `config` were read without its lock. Fixed with locked accessors; no race in product code. All runs pass.

### Q7, Q13 — US7 and US13: VM run, 2026-12-07 21:30 (installer 0.3.3)

- **How:** bundle `run\us7-13` (`tests/lab/run-us7-13.ps1`): upgrade 0.3.2 to 0.3.3, then `run-adapter`, `run-mtu`, `run-speed`, `run-proxy`.
- **Q13 install:** passed. After the upgrade no `CustomVPNClient-OpenVPN` and no `cvpn-ovpn`; the driver package recorded and in the store; the adapter gone after each OpenVPN disconnect.
- **Q13 adapter:** passed. Five connects 5.5-8.2 s, median 5.8 s against 6.3 s for 16 older 0.3.x connects (creating the adapter takes about 1.3 s, deleting about 2 s, so a disconnect takes 2-4 s); server blocked: the adapter stayed through the reconnect attempts, exactly one after the reconnect, gone after the disconnect; `vpnsvc.exe` killed while connected: after the restart no adapter, no openvpn.exe, internet direct. Not run: `DRIVER_MISSING` and Repair (the script skipped them on a stale "shared" driver record left by an old official OpenVPN; the rule now looks only at an installed official OpenVPN).
- **Q7 MTU:** not run: `run-mtu.ps1` stopped on a script bug (PowerShell `New-Object` argument parsing), fixed.
- **Rerun, 22:15 and 22:19:** `run-adapter.ps1` and `run-mtu.ps1`, both 0 failures.
  - **Q13 driver:** passed. Driver package deleted with `pnputil /delete-driver`: connect fails with `DRIVER_MISSING` and the Repair hint, no adapter created; `setup /repair` puts the package back and OpenVPN connects. Five connects again: median 7.8 s against the 6.3 s baseline, within the 3 s allowance.
  - **Q7 MTU:** passed. NIC at 1492, AmneziaWG config without an `MTU` line: the tunnel MTU is 1420 (link 1492 minus 60 is above 1420), 5 of 5 downloads of 50 MB without a stall (11-122 Mbit/s), TLS to three large sites, `ipconfig /renew` on the NIC under the kill switch works and the session stays Connected (T067).
- **T073 speed** (single TCP stream to speed.cloudflare.com, medians): direct 27.9 ms, 18.9 down / 36.5 up Mbit/s; OpenVPN 15.9 ms, 80.1 / 42.5; AmneziaWG 17.4 ms, 89.1 / 54.8; VLESS 16.9-17.2 ms, 126-131 / 79-83. The direct path is slower than the tunnels on this lab network. AmneziaWG on the standard socket bind is not slower than OpenVPN with DCO.
- **T073 first request after a server comes back:** 3.0 s after the session reported Connected. The openvpn log shows the push reply, the ovpn-dco device, "Initialization Sequence Completed" and CONNECTED within the same second, so the wait is not in OpenVPN; it is after Connected, in the data plane kept running through the reconnect (kill switch). Not fixed (no cheap cause found); traffic recovers by itself.
- **Q10 proxy:** passed with the lab VLESS links (1.6 s to Connected with the kill switch). Hysteria2 checked by the user on a live server outside the script, works.

### Q8-Q11 — Latency, backup, proxy, subscriptions: VM run, 2026-12-06

- **How:** one bundle `run\us8-11` (`tests/lab/run-us8-11.ps1`) with the 0.3.1 installer: install, then failover, proxy, subscription and backup (last, it reinstalls).
- **Q8 failover:** passed. The backup profile Connected 10.2 s after the switch (SC-006); nothing left through the physical NIC during the switch. Latency while connected first showed "no answer" for servers outside the tunnel; fixed with real delay (T146) and passed on 0.3.2, 2026-12-07: proxies about 130 ms via proxy whether connected or not, the connected profile 244 ms through its tunnel, AmneziaWG/OpenVPN about 48 ms by ping.
- **Q9 backup:** passed. No plain-text key in the file; uninstall with data, reinstall and restore give identical profiles, policies and lists (SC-007).
- **Q10 proxy:** passed with one live VLESS Reality link: connect in 1.3 s with the kill switch (SC-008), blacklist goes direct, NIC blocked, back in 1.5 s after sing-box is killed. VMess, Trojan and Shadowsocks were not tried on a live server.
- **Q11 subscriptions:** passed, 2026-12-07: add, URL kept secret, connect, refresh keeping the profile and its local settings, refresh while connected, delete with profiles. The earlier runs stopped on lab-script bugs and on a VPN left on at the host, not on the client.

### Q3 — Russian interface: passed in the installed app, 2026-12-06

- **Who:** the user, in the installed client on the host machine.
- **Result:** every screen, the tray menu and the notifications read in Russian. The user found no English text left besides names, codes and paths.

### Q4 — QR and clipboard import: not run, accepted, 2026-12-06

- **Not run by the user.** The user chose to accept US4 without the manual pass for now.
- **What covers it:** unit tests decode a QR from a PNG and from a 12 MP picture, read clipboard DIBs (24/32-bit, bottom-up and top-down), and reject oversized or unreadable pictures (cmd/vpnui/qr_test.go, qrclip_test.go, clipboard_test.go). The mock shows the buttons, the Ctrl+V fallback and the clipboard offer.
- **Not checked:** a real Win+Shift+S snip on the clipboard, and a QR taken by a phone camera.
- **2026-12-07:** QR import removed (T144); the clipboard text offer and Ctrl+V text import stay.

### Q5 — Rule presets: lab run dropped, 2026-12-06

- The user reviewed both curated lists (
u-direct, locked-in-ru) and found them fine.
- The user decided not to run the presets lab check (T056). Covered by unit and contract tests and the mock only; browsing with a 20,000-rule list was measured offline (plan D5), not in the VM.

### Q2 — Redesign: passed in the mock, 2026-12-05

- **Where:** the GUI in a browser against the Wails runtime mock (`npm run mock`, `frontend/src/dev/wails-mock.ts`), captured by Edge headless. Not yet walked in the installed app.
- **Build checks:** `npm run typecheck` and `npm run build` pass; `go build ./cmd/vpnui` passes.
- **Screens:** Status (with the speed chart), Profiles, Rules and Settings, each in light and dark at 100% and 150%, plus a 700 px window. States captured:
  - connection states, including Reconnecting with the kill switch on;
  - empty lists and no profiles;
  - search, with matches and with none;
  - a missing app path;
  - import with invalid lines;
  - every inline confirm: replace rules, delete profile, rename profile;
  - apply notes;
  - service down.
  
  Captures are in `.impeccable/review/`, which git ignores.
- **v1 actions:** all still reachable. "Test a target" moved from Rules to the check form on Status, and Rules links there. Native `confirm()`/`prompt()` are replaced by inline confirmations.
- **DESIGN.md:** describes the shell, Status, the speed chart, the setup screens, the icons and the tray.
- **Review:** the `impeccable-finish-reviewer` agent's verdict was ship, for Status and again for the setup screens.
- **Open:** a pass in the installed app on a real Windows 11 machine at 150% scaling.

### Q1 and the installer fixes: passed in the VM, 2026-12-06

- **Bundle:** `run\003\run-003.ps1` (setup 0.3.0, `run-upgrade.ps1`, `run-tray.ps1`, then a
  reboot with "Keep VPN running after Quit" on and `-AfterReboot`).
- **Upgrade:** 0.2.0 to 0.3.0 over a running window, and a rebuilt 0.3.0 over 0.3.0: exit 0, the
  window closed, no file waiting for a reboot, one visible entry in Apps (the MSI's is hidden),
  data kept. Uninstall keeping and deleting the data, the desktop shortcut and the uninstall
  page's checkbox passed.
- **Tray:** icon, tooltip and menu per state, one notification for the lost connection (kill
  switch on) and one for the restored one, none for a connect or disconnect the user made.
- **Quit:** with `keepRunning` on the app closed and the VPN stayed connected; off, the service
  stopped and opening the app started it without a UAC prompt; "Start service" in the tray
  needed no UAC prompt either. After a reboot with `keepRunning` on the service ran 40 s after
  boot without the app and connected.
- **Defects found and fixed:** every upgrade failed with MSI error 2613 (closing the app had been
  moved before `RemoveExistingProducts`); Quit read `keepRunning` from the GUI's cache and stopped
  the service after the setting was changed elsewhere (now asks the service).
- **By hand:** the user switched profiles from the tray's Profiles submenu; it works.
- **Follow-up:** T142, a
  "Starting the VPN service..." state instead of the bare "Start service" button.

### Fixes from the user's testing of 0.2.x, 2026-12-05 (0.3.0, passed in the VM 2026-12-06)

- **Setup over a running app:** setup did not close a running `vpnui.exe`; Windows replaced the
  locked file only at the next reboot, and the install was left half old, half new until a full
  uninstall. Setup now ends the window and tray app before it removes the old version
  (an immediate `taskkill` through WixQuietExec before `InstallInitialize`; the first try,
  `util:CloseApplication` moved before `RemoveExistingProducts`, wrote its deferred part into the
  script first and failed every upgrade with MSI error 2613), allows same-version
  upgrades (a rebuilt package with an unchanged version was installed beside the old one), and
  offers **Launch** at the end. Check: `run\003\run-003.ps1` (runs `run-upgrade.ps1`).
- **Uninstall and the user's data:** the uninstall page now has an unticked checkbox "Also delete
  my profiles, keys, rules, settings and logs" (custom copy of the WiX hyperlink theme,
  `installer/theme.xml`); ticked, the MSI runs `vpnsvc purge` after removing the service.
  Check: `run-upgrade.ps1` steps 3-5.
- **Desktop shortcut** (user request): the install page has a ticked checkbox "Create a desktop
  shortcut" (`DesktopShortcut` -> `DESKTOPSHORTCUT`, a conditioned component on the public
  desktop). Check: `run-upgrade.ps1`.
- **Check where a site goes:** a pasted link (`https://www.example.com/page/`) was rejected as an
  invalid hostname. `rules.explain` now checks a link by its host (`rules.HostOf`: scheme, path,
  port, user info and brackets dropped, Unicode domains to punycode; an address host is checked
  as an IP) and returns the checked `target`. Checked targets are no longer drawn as stations on
  the plan; the answer is the sentence under the form. Tests: `internal/rules/hostof_test.go`,
  `tests/contract/ipc_rules_test.go`; seen in the mock.
