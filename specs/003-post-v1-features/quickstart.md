# Quickstart: validating the post-v1 features

One row per user story, taken from each story's Independent Test in [spec.md](spec.md). Record each run under Results with the date, the build, where it ran (mock, lab VM, real machine) and what was seen.

| ID | Story | Validation |
|----|-------|------------|
| Q1 | US1 Tray | With two profiles imported and the window hidden, connect, switch profile and disconnect using only the tray; simulate a server outage and observe the icon and notifications; Quit with "Keep VPN running after Quit" on (VPN stays) and off (service stops, opening the app starts it without UAC). |
| Q2 | US2 Redesign | Walk through every screen in light and dark mode at 100% and 150% scaling; every action from v1 is still reachable, and `DESIGN.md` describes the shipped system. |
| Q3 | US3 Russian | Switch the language to Russian, walk through every screen, the tray menu, a failed connect and a notification; no English text remains except names, codes and paths. |
| Q4 | US4 QR and clipboard | Import a profile from a PNG with a QR of a `vpn://` link; snip a QR shown on screen with Win+Shift+S and paste it on Profiles; then copy a `.conf` text and accept the clipboard offer. |
| Q5 | US5 Rule presets | Apply the "Russian sites directly" preset to the blacklist of a profile, connect, and confirm a listed Russian site shows the own address while another site shows the VPN address. |
| Q6 | US6 Update notifications | With a fake release feed returning a newer version, see the offer, skip it, restart, see nothing; change the feed to an even newer version, see the offer again. |
| Q7 | US7 Reliability | In the lab VM, set the NIC MTU to 1492 and connect an AmneziaWG profile without an `MTU` line; a 50 MB download and a TLS handshake to a large site succeed. |
| Q8 | US8 Latency and failover | With three profiles, measure latency; set a backup for one profile, block its server, and see the client switch after the threshold. |
| Q9 | US9 Backup and transfer | Export with a password, uninstall, reinstall, import with the password; every profile connects and every rule list matches. |
| Q10 | US10 Proxy protocols | Import one link per protocol (VLESS with Reality, VMess over ws, Trojan, Shadowsocks 2022), connect each, confirm the public IP and one blacklist rule. |
| Q11 | US11 Happ subscriptions | Add a test subscription with four links (one unsupported), see three profiles and one reported link; change the subscription content and refresh; profiles update and keep their policies. |

## Results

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
