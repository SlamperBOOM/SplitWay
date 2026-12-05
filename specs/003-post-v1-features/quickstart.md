# Quickstart: validating the post-v1 features

One row per user story, taken from each story's Independent Test in [spec.md](spec.md). Record each run under Results with the date, the build, where it ran (mock, lab VM, real machine) and what was seen.

| ID | Story | Validation |
|----|-------|------------|
| Q1 | US1 Tray | With two profiles imported and the window hidden, connect, switch profile and disconnect using only the tray; simulate a server outage and observe the icon and notifications. |
| Q2 | US2 Redesign | Walk through every screen in light and dark mode at 100% and 150% scaling; every action from v1 is still reachable, and `DESIGN.md` describes the shipped system. |
| Q3 | US3 Russian | Switch the language to Russian, walk through every screen, the tray menu, a failed connect and a notification; no English text remains except names, codes and paths. |
| Q4 | US4 QR and clipboard | Import a profile from a PNG with a QR of a `vpn://` link, then copy a `.conf` text and accept the clipboard offer. |
| Q5 | US5 Rule presets | Apply the "Russian sites directly" preset to the blacklist of a profile, connect, and confirm a listed Russian site shows the own address while another site shows the VPN address. |
| Q6 | US6 Update notifications | With a fake release feed returning a newer version, see the offer, skip it, restart, see nothing; change the feed to an even newer version, see the offer again. |
| Q7 | US7 Reliability | In the lab VM, set the NIC MTU to 1492 and connect an AmneziaWG profile without an `MTU` line; a 50 MB download and a TLS handshake to a large site succeed. |
| Q8 | US8 Latency and failover | With three profiles, measure latency, connect the fastest; set a backup for one profile, block its server, and see the client switch after the threshold. |
| Q9 | US9 Backup and transfer | Export with a password, uninstall, reinstall, import with the password; every profile connects and every rule list matches. |
| Q10 | US10 Proxy protocols | Import one link per protocol (VLESS with Reality, VMess over ws, Trojan, Shadowsocks 2022), connect each, confirm the public IP and one blacklist rule. |
| Q11 | US11 Happ subscriptions | Add a test subscription with four links (one unsupported), see three profiles and one reported link; change the subscription content and refresh; profiles update and keep their policies. |

## Results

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
