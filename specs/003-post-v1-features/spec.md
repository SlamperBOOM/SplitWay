# Feature Specification: Post-v1 Features

**Feature Branch**: `master` (single-developer project, no feature branch; spec folder `003-post-v1-features`)

**Created**: 2026-12-04

**Status**: Implemented scope and lab results are recorded in [tasks.md](tasks.md) and [quickstart.md](quickstart.md). Release checks (US6) and optional preset downloads (T055) moved to [006 Updates](../006-updates/spec.md).

**Input**: User description: "11 features after v1: GUI redesign with impeccable, a proper tray, import from QR and clipboard, ready-made rule presets kept in the repository, server latency and an opt-in failover, update check through GitHub with 'skip this version', backup and transfer of settings, proxy protocols VLESS/VMess/Trojan/Shadowsocks, Happ subscriptions, Russian UI, and technical follow-ups from the v1 review (MTU, race detector, driver store, kill-switch DHCP filter, merge gate)."

## Context

Features 001 and 002 shipped a Windows 11 client for AmneziaWG 3.1 and OpenVPN with split tunneling, kill switch, reconnect and a self-contained installer. A review on 2026-12-04 and a discussion with the user produced this backlog. Decisions the user made in that discussion:

- Multiple simultaneous exits (different apps through different servers) are **not** wanted for now.
- Failover to a backup profile MUST be switched on by the user; it is never automatic by default.
- Update check: tell the user a new version exists and offer the download; when the user declines a version, remember it and stay quiet until the next version.
- Rule presets live in the repository and ship with the client; updating them later from the repository is optional.
- Import of Amnezia `vpn://` links and pasted configs already exists (`internal/profile/amnezia.go`, Profiles view); this feature adds one-click clipboard import (QR import was built and removed again, T144).

The client was renamed from CustomVPNClient to Splitway on 2026-12-07 (T156); names in this spec are the new ones.

Each user story is independent and ships on its own. Constitution VI applies to every story: no network calls except those the user configured, so update checks, preset updates and subscriptions are opt-in.

## User Scenarios & Testing *(mandatory)*

### User Story 1 - Control the VPN from the tray (Priority: P1)

The user keeps the window closed. The tray icon shows the connection state at a glance. From the tray menu the user connects, disconnects, cancels a reconnect, and switches profile. Windows notifications report a drop, a recovery, a failure, and the kill switch blocking traffic.

**Why this priority**: The user called it a must-have. It is the daily interaction with the client and needs no new service logic.

**Independent Test**: With two profiles imported and the window hidden, connect, switch profile, and disconnect using only the tray; simulate a server outage and observe the icon and notifications.

**Acceptance Scenarios**:

1. **Given** the client is disconnected, **When** the user opens the tray menu, **Then** it shows the state, "Connect <last profile>", a "Profiles" submenu, "Open", and "Quit".
2. **Given** the session state changes, **When** the change is published, **Then** the tray icon and tooltip show the new state (Disconnected, Connecting, Connected, Reconnecting, Failed) within 1 second.
3. **Given** a connected session, **When** the user picks another profile in the "Profiles" submenu, **Then** the client connects that profile (the old session ends first, FR-022 of 001).
4. **Given** a connected session, **When** the connection drops, **Then** a notification says the connection was lost and, if the kill switch is on, that traffic is blocked until the VPN is back; a second notification reports the recovery.
5. **Given** a connected session, **When** the user clicks "Quit", **Then** the client disconnects and stops the service, unless "Keep VPN running after Quit" is on in Settings, in which case only the GUI closes and the VPN stays up (changed 2026-12-05 at the user's request: a setting instead of a question on every Quit). With the setting off the GUI starts the service when it opens.
6. **Given** notifications are turned off in Settings, **When** the state changes, **Then** no notification appears but the icon still changes.
7. **Given** the service is not reachable, **When** the user opens the tray menu, **Then** it says so and offers "Start service" instead of Connect.

---

### User Story 2 - Redesigned interface (Priority: P1)

The GUI gets a coherent visual design made with the impeccable skill: clear hierarchy on the Status screen, consistent components, light and dark themes, keyboard and screen-reader access. Behaviour does not change.

**Why this priority**: Every later story adds screens; they should be built in the new style, not restyled twice.

**Independent Test**: Walk through every screen in light and dark mode at 100% and 150% scaling; every action from v1 is still reachable, and `DESIGN.md` describes the shipped system.

**Acceptance Scenarios**:

1. **Given** the redesigned GUI, **When** the user performs every v1 action (import, connect, edit rules, explain, settings, log export), **Then** each works as before.
2. **Given** Windows dark mode, **When** the GUI opens, **Then** all text meets WCAG 2.2 AA contrast.
3. **Given** keyboard-only use, **When** the user tabs through each screen, **Then** focus is always visible and every control is reachable.
4. **Given** Russian text (User Story 3), **When** strings are up to 40% longer than English, **Then** no layout breaks or truncates without a tooltip.

---

### User Story 3 - Russian interface (Priority: P2)

The user picks Russian or English (default: Windows display language). Every GUI string, tray string, notification and known error message appears in that language.

**Why this priority**: The main users are Russian-speaking; 001 recorded it as a later addition.

**Independent Test**: Switch the language to Russian, walk through every screen, the tray menu, a failed connect and a notification; no English text remains except names, codes and paths.

**Acceptance Scenarios**:

1. **Given** Windows display language Russian and no saved choice, **When** the GUI starts, **Then** it is in Russian.
2. **Given** the user switches the language in Settings, **When** the change is saved, **Then** the window and tray menu switch without a restart.
3. **Given** the service reports an error with a known code, **When** it is shown, **Then** the text is the translated text for that code; an unknown code shows the service message as is.

---

### User Story 4 - Import from a QR code or the clipboard (Priority: P2)

The user imports a profile from a QR code image (a screenshot or a photo saved as a file, or a picture on the clipboard, such as a Win+Shift+S snip of a QR shown on screen) or with one click from the clipboard. When the window gains focus and the clipboard holds something that looks like a profile, the client offers to import it.

**Why this priority**: Providers and the Amnezia app hand out configs as QR codes and links; paste already works, so this is a small step.

**Independent Test**: Import a profile from a PNG with a QR of a `vpn://` link, then copy a `.conf` text and accept the clipboard offer.

**Acceptance Scenarios**:

1. *(removed 2026-12-07, T144: QR codes are a phone workflow)* **Given** a PNG or JPEG with a QR code of a supported profile, **When** the user chooses "Import from QR image", **Then** the profile is imported exactly as if its text had been pasted.
2. *(removed 2026-12-07, T144: QR codes are a phone workflow)* **Given** an image without a readable QR code, **When** the user imports it, **Then** the client says no QR code was found and stores nothing.
3. **Given** the clipboard holds a `vpn://` link or a config, **When** the window gains focus, **Then** a dismissible banner offers to import it; the clipboard content is not sent to the service until the user accepts.
4. **Given** the user dismissed the banner for some clipboard content, **When** the window gains focus again with the same content, **Then** no banner appears.
5. *(removed 2026-12-07, T144: QR codes are a phone workflow)* **Given** the clipboard holds a picture with a QR code of a supported profile (added 2026-12-05 at the user's request), **When** the user presses Ctrl+V on Profiles or chooses "Paste QR image", **Then** the profile is imported as from a file; a picture without a readable QR code gives the same message as a file.

---

### User Story 5 - Ready-made rule presets (Priority: P2)

The user adds a ready-made list to a rule list in one step, for example "Russian sites and IP ranges go directly" for blacklist mode or "services blocked in Russia" for whitelist mode. Presets ship with the client and work offline. Optionally the client checks the repository for newer preset versions and offers to re-apply them.

**Why this priority**: Typing hundreds of rules by hand is the main pain of split tunneling for the target users.

**Independent Test**: Apply the "Russian sites directly" preset to the blacklist of a profile, connect, and confirm a listed Russian site shows the own address while another site shows the VPN address.

**Acceptance Scenarios**:

1. **Given** a rule list, **When** the user applies a preset, **Then** its rules are added (or replace the previous rules of the same preset) and the user's own rules stay.
2. **Given** a connected session using that list, **When** a preset is applied, **Then** the change takes effect without a reconnect (FR-011 of 001).
3. **Given** preset updates are off (default), **When** the client runs, **Then** it makes no network call for presets.
4. **Given** preset updates are on and a newer version exists, **When** the check runs, **Then** the client shows which presets changed and re-applies them only after the user confirms.
5. **Given** applying a preset would exceed the rule limit, **When** the user applies it, **Then** nothing changes and the message names the limit.

---

### User Story 6 - Update notifications (Priority: P2)

When the user has switched update checks on, the client checks GitHub Releases once a day. If a newer version exists, it shows the version and offers "Download", "Skip this version" and "Later". A skipped version is never offered again; the next newer version is.

**Why this priority**: Small, and keeps users on fixed versions without an auto-updater.

**Independent Test**: With a fake release feed returning a newer version, see the offer, skip it, restart, see nothing; change the feed to an even newer version, see the offer again.

**Acceptance Scenarios**:

1. **Given** first start after this feature, **When** the GUI opens, **Then** it asks once whether to check for updates; the answer is saved and changeable in Settings.
2. **Given** checks are on and the latest release is newer than the installed version, **When** the check runs, **Then** the offer appears in the window and as one notification.
3. **Given** the user chose "Skip this version" for X, **When** later checks find X, **Then** nothing is shown; **When** they find Y > X, **Then** Y is offered.
4. **Given** "Download", **When** clicked, **Then** the release page opens in the default browser; the client downloads and installs nothing itself.
5. **Given** the check fails (offline, rate limit), **When** it runs, **Then** nothing is shown and the next check runs as scheduled.

---

### User Story 7 - Reliability follow-ups (Priority: P2)

Technical items from the v1 review: AmneziaWG picks a safe MTU on links below 1500 (PPPoE, LTE), the kill-switch DHCP exception only admits the DHCP client, the race detector runs on the session code, an ovpn-dco upgrade removes the old driver package, the frontend typecheck is part of the merge gate, and throughput per protocol is measured and recorded.

**Why this priority**: Prevents hard-to-diagnose failures for real users on common Russian ISPs (PPPoE).

**Independent Test**: In the lab VM, set the NIC MTU to 1492 and connect an AmneziaWG profile without an `MTU` line; a 50 MB download and a TLS handshake to a large site succeed.

**Acceptance Scenarios**:

1. **Given** an AmneziaWG profile without `MTU` and a physical link MTU of 1492 with an IPv6 endpoint, **When** the user connects, **Then** the tunnel MTU is at most 1412 and large transfers do not stall.
2. **Given** a profile with an explicit `MTU`, **When** the user connects, **Then** that value is used unchanged.
3. **Given** the kill switch is active, **When** a process other than the DHCP client sends UDP from port 68 to port 67, **Then** it is blocked.
4. **Given** a client upgrade that ships a newer ovpn-dco, **When** the upgrade finishes, **Then** the driver store holds only the new client-owned package (unless another program uses the old one).
5. **Given** `tools/check.ps1`, **When** it runs, **Then** it includes `tsc --noEmit` for the frontend and, with `-Race`, `go test -race` for the session, ipc and contract packages.

---

### User Story 8 - Server latency and opt-in failover (Priority: P3)

The user sees the latency of each profile. The user can choose, per profile, a backup profile; when the primary cannot reconnect, the client switches to the backup. Failover is off until the user sets a backup.

**Why this priority**: Useful with several servers, but most users have one or two.

**Independent Test**: With three profiles, measure latency; set a backup for one profile, block its server, and see the client switch after the threshold.

**Acceptance Scenarios**:

1. **Given** profiles, **When** the user clicks "Check latency", **Then** each profile shows its round-trip time or "no answer" within 5 seconds.
2. *Removed 2026-12-06 at the user's request:* "Connect fastest" compared ping with real delay (FR-017), so it favoured AmneziaWG and OpenVPN profiles; the user connects the profile they choose.
3. **Given** a profile without a backup, **When** it cannot reconnect, **Then** it keeps retrying as in v1 (FR-023 of 001).
4. **Given** a profile with a backup, **When** it fails 3 reconnect attempts in a row, **Then** the client connects the backup, keeps the kill switch on during the switch, and notifies the user.
5. **Given** backups form a cycle, **When** every profile in it fails, **Then** the client keeps retrying the last one and never loops faster than the v1 back-off.

---

### User Story 9 - Backup and transfer of settings (Priority: P3)

The user exports profiles (with their keys), policies, rule lists and settings into one file protected by a password, and imports it on another computer or after reinstalling.

**Why this priority**: Saves re-importing everything; less frequent than daily use.

**Independent Test**: Export with a password, uninstall, reinstall, import with the password; every profile connects and every rule list matches.

**Acceptance Scenarios**:

1. **Given** the user enters a password of at least 10 characters twice, **When** exporting, **Then** one `.splitway-backup` file is saved; its keys and passwords are never readable without the password.
2. **Given** a backup and the right password, **When** importing in "merge" mode, **Then** profiles, policies and lists are added; name clashes get a " (2)" suffix and policy links stay correct.
3. **Given** "replace" mode, **When** importing, **Then** the client disconnects, removes its profiles, policies and lists, and restores the backup.
4. **Given** a wrong password or a damaged file, **When** importing, **Then** nothing changes and the message says which.

---

### User Story 10 - Proxy protocols (Priority: P3)

The user imports `vless://`, `vmess://`, `trojan://` and `ss://` share links and connects with them; split tunneling, kill switch and reconnect work as for AmneziaWG and OpenVPN.

**Why this priority**: Requested in the original description; deferred from v1. Large, and needs test servers.

**Independent Test**: Import one link per protocol (VLESS with Reality, VMess over ws, Trojan, Shadowsocks 2022), connect each, confirm the public IP and one blacklist rule.

**Acceptance Scenarios**:

1. **Given** a valid share link of a supported protocol and transport, **When** imported, **Then** the profile appears with its protocol and name (the link fragment).
2. **Given** a link with a transport sing-box cannot run (for example XHTTP), **When** imported, **Then** the client rejects it naming the transport and stores nothing.
3. **Given** a proxy profile, **When** connected, **Then** blacklist, whitelist, kill switch and reconnect behave as for the v1 protocols (001 US2-US5).

---

### User Story 11 - Happ subscriptions (Priority: P3)

The user adds a subscription URL. The client fetches it, creates one profile per link, shows the subscription title, traffic and expiry, and refreshes it on the provider's interval. Links the client cannot run are listed, not fatal.

**Why this priority**: Depends on User Story 10.

**Independent Test**: Add a test subscription with four links (one unsupported), see three profiles and one reported link; change the subscription content and refresh; profiles update and keep their policies.

**Acceptance Scenarios**:

1. **Given** a plain subscription URL, **When** added, **Then** profiles are created from its links and the title, used/total traffic and expiry from the response headers are shown.
2. **Given** a link in the subscription that cannot be run, **When** the subscription is fetched, **Then** the other links are imported and that link is reported with the reason.
3. **Given** the subscription content changed, **When** refreshed, **Then** matching profiles are updated in place (their policy and kill-switch settings stay), new links are added, removed links' profiles are removed unless connected.
4. **Given** an encrypted `happ://crypt…` link, **When** added, **Then** the client says encrypted Happ links are not supported.

---

### User Story 12 - Bypassed applications fall back to IPv4 (Priority: P2)

Added 2026-12-05 at the user's request. Spotify lost its connection with an application rule in the blacklist but worked with domain rules. Names are resolved by the Windows DNS client, not by the application, so on a profile whose exit has IPv6 a bypassed application gets AAAA answers from the VPN resolver; its IPv6 connection then goes to the physical network, which often has no IPv6, and hangs instead of falling back to IPv4.

**Why this priority**: Application rules are the only way to bypass programs whose servers change; they must work on every exit.

**Independent Test**: OpenVPN profile with an IPv6 exit, blacklist with an application rule for a copy of `curl.exe`: `curl -6` to a dual-stack site fails within 2 s, plain `curl` to the same site succeeds and shows the own address, other programs still show the VPN address.

**Acceptance Scenarios**:

1. **Given** a blacklist with an application rule and an exit with IPv6, **When** the application connects over IPv6, **Then** the connection is refused at once (TCP reset) and the application reaches the site over IPv4 directly.
2. **Given** the same blacklist, **When** another program connects over IPv6, **Then** it still goes through the VPN.
3. **Given** an exit without IPv6, whitelist mode or mode off, **When** the profile connects, **Then** nothing changes (IPv6 is already refused or tunneled as before).
4. **Given** a path copied with Explorer's "Copy as path", **When** it is added as an application rule, **Then** the surrounding quotes are removed.

---

### User Story 13 - The OpenVPN adapter exists only while connected (Priority: P2)

**Lifecycle in 1.0.0:** Setup creates the adapter and Splitway retains it across sessions.
Disconnect and service recovery clear the tunnel configuration. Uninstall removes the device.

Added 2026-12-07 at the user's request. Before, `vpnsvc install` created a permanent ovpn-dco adapter `Splitway-OpenVPN` that stayed in Network Connections all the time. Now the installer always installs everything (no protocol choice) and the adapter exists only while an OpenVPN session runs, like the AmneziaWG and rules adapters.

**Why this priority**: A permanent adapter of a VPN client in Network Connections confuses users and other software; nothing of the client should be visible while disconnected.

**Independent Test**: After install or upgrade there is no `Splitway-OpenVPN` (nor 0.1.x `cvpn-ovpn`) and the ovpn-dco driver package is in the driver store; connecting an OpenVPN profile creates the adapter, disconnecting removes it; a reconnect after a server outage keeps it between attempts; after killing `vpnsvc.exe` while connected, the restarted service leaves no adapter; with the driver package removed, connect fails with `DRIVER_MISSING` and Repair restores it.

**Acceptance Scenarios**:

1. **Given** a fresh install or an upgrade from 0.3.x, **When** setup finishes, **Then** no client adapter is in Network Connections and the ovpn-dco driver package is installed.
2. **Given** no session, **When** the user connects an OpenVPN profile, **Then** the adapter is created before `openvpn.exe` starts and the connect time stays within 001 SC-007.
3. **Given** an OpenVPN session, **When** it ends (user disconnect, failed connect, rejected password, another profile connected, failover to another profile), **Then** the adapter is deleted before the session reports Disconnected; between reconnect attempts it stays.
4. **Given** the service crashed while connected, **When** it starts again, **Then** recovery deletes the left-over adapter.
5. **Given** the driver package was removed from the driver store, **When** the user connects an OpenVPN profile, **Then** the connect fails with `DRIVER_MISSING` and the message points to Repair in Windows Settings > Apps.

Dropped with this story (2026-12-07): the install-time protocol checkboxes (old US13, T125-T134) and User Story 14 (a notice when a deleted adapter is recreated, T135-T141): the adapter is created on every connect, so its reappearance needs no notice. Proxy protocols need nothing installed.

---

### Edge Cases

- Tray: the GUI starts with `--tray` before the service is up; the tray shows "service not reachable" and updates when the link comes up.
- Clipboard offer: the clipboard holds a huge text (over 1 MiB) or binary data; no banner.
- Presets: a preset rule duplicates a user rule; the user's rule wins and the duplicate is skipped.
- Update check: GitHub returns a pre-release or a draft; ignored.
- Failover target deleted: the failover setting is cleared and the user is told.
- Backup from a newer client version with a higher format version: rejected with "made by a newer version".
- Proxy profile with a domain server address: the server's IPs are resolved before connect and always bypass the tunnel (Exit.ServerIPs).
- Subscription refresh while connected to one of its profiles: that profile is updated after disconnect, not torn down.

## Requirements *(mandatory)*

### Functional Requirements

- **FR-001** (US1): The tray icon MUST reflect the five session states and the "service not reachable" state; the tooltip MUST name the state and the profile.
- **FR-002** (US1): The tray menu MUST offer Connect/Disconnect, Cancel reconnect (only while reconnecting), a Profiles submenu that connects the chosen profile, Open, and Quit; Quit MUST stop the service (which disconnects) unless `keepRunning` is on. With `keepRunning` off the service starts on demand and the GUI starts it when it opens, without a UAC prompt; with it on the service starts with Windows.
- **FR-003** (US1): The client MUST show Windows notifications for: connection lost, connection restored, connect failed, and kill switch blocking while reconnecting; a setting "Show notifications" (default on) turns them off.
- **FR-004** (US2): The redesign MUST keep every v1 action, MUST meet WCAG 2.2 AA contrast in light and dark mode, and MUST be documented in `DESIGN.md`.
- **FR-005** (US3): Every user-visible string in the GUI and tray MUST come from a translation table with English and Russian entries; the Russian table MUST be checked for completeness at build time.
- **FR-006** (US3): Language choice is "system" (default), "en" or "ru", stored in settings; known service error codes MUST be translated in the GUI.
- **FR-007** (US4) *(removed 2026-12-07, T144: QR codes are a phone workflow)*: The GUI MUST decode QR codes from PNG and JPEG files up to 10 MB, and from a picture on the clipboard (CF_DIBV5/CF_DIB, up to 10 MB), and import the decoded text through the existing `profile.import` method.
- **FR-008** (US4): The GUI MUST offer clipboard import only for text up to 1 MiB that looks like a supported profile; it MUST NOT send clipboard content anywhere before the user accepts.
- **FR-009** (US5): Presets MUST be text files in the rule text format under `rules/presets/`, embedded in the service, each with id, name, description, recommended mode, version and source.
- **FR-010** (US5): Applying a preset MUST tag its rules with the preset id so re-applying replaces only that preset's rules; user rules MUST NOT be changed.
- **FR-011** (US5): Preset update checks MUST be off by default; when on, they MUST fetch only from the repository's raw URL and MUST validate every line before offering it.
- **FR-012** (US6): Update checks MUST be off until the user agrees; they MUST query only the GitHub Releases API of the project repository, at most once per 24 hours and at GUI start.
- **FR-013** (US6): "Skip this version" MUST store the version; offers MUST appear only for versions newer than both the installed and the skipped version; drafts and pre-releases MUST be ignored.
- **FR-014** (US7): For an AmneziaWG profile without `MTU`, the tunnel MTU MUST be the physical interface MTU minus 80 (IPv6 endpoint) or 60 (IPv4 endpoint), clamped to 1280-1420.
- **FR-015** (US7): The kill-switch DHCP permits MUST be limited to the DHCP client's process.
- **FR-016** (US7): Installing a new ovpn-dco package MUST remove the previously recorded client-owned package unless it is shared (002 FR-006 rules).
- **FR-017** (US8): Latency MUST be the real delay where the client can measure it: one HTTP request (`https://www.gstatic.com/generate_204`, handshake included) through each proxy profile's outbound, sent from the physical network, and through the connected tunnel for the connected profile, both by a throwaway pinned sing-box that listens only on loopback behind a random secret. AmneziaWG and OpenVPN profiles that are not connected get ICMP echo to their server address, 3 probes, the median, shown as ping. While the kill switch is active, sing-box already may use the physical network, and only ICMP echo to known profile server addresses MAY be permitted in addition (from any program: echo requests sent with IcmpSendEcho2 did not match an application condition). Changed 2026-12-06 at the user's request: ping does not show the delay of a proxy connection.
- **FR-018** (US8): Each profile MAY name one backup profile; failover MUST happen only after 3 consecutive failed reconnect attempts and MUST be announced by a `session.failover` event and a notification.
- **FR-019** (US9): Backup files MUST be encrypted with AES-256-GCM under a key derived by Argon2id from the user's password (minimum 10 characters) with a random salt; the format MUST be versioned.
- **FR-020** (US9): Backup import MUST validate every profile with the importer and every rule list with `List.Validate` before changing anything; any failure changes nothing.
- **FR-021** (US10): Share links MUST be parsed by a pure parser with golden tests; supported: VLESS (tcp, ws, grpc, http/2; tls, reality), VMess (base64 JSON; tcp, ws, grpc; tls), Trojan (tcp, ws, grpc; tls), Shadowsocks (SIP002 and legacy; methods sing-box supports), Hysteria2 (`hysteria2://`, `hy2://`; salamander obfuscation; added 2026-12-07, T145). Anything else MUST be rejected with the reason.
- **FR-022** (US10): Proxy profiles MUST run as a sing-box outbound inside the existing data plane (engine.Exit.Outbound); no new process.
- **FR-023** (US11): A subscription MUST store its URL in the secret store; refresh interval MUST come from `profile-update-interval` (hours, default 24, minimum 1) and MUST be user-configured (Constitution VI).
- **FR-024** (US11): Subscription profiles MUST be matched across refreshes by protocol, server, port and user id/password hash so local settings survive a refresh.
- **FR-025** (US13): Setup MUST install every engine and the ovpn-dco driver package without creating a network adapter, and MUST delete the client's OpenVPN adapters an older version left (`Splitway-OpenVPN`, `cvpn-ovpn`).
- **FR-026** (US13): The OpenVPN engine MUST create its adapter at connect and the session MUST delete it when the session ends, not between reconnect attempts; service start recovery MUST delete a left-over adapter; uninstall keeps removing the adapter and the driver (002 FR-006).
- **FR-027** (US13): When the ovpn-dco driver package is not in the driver store, an OpenVPN connect MUST fail with `DRIVER_MISSING` before running `tapctl`, with a message pointing to Repair.
- **FR-028** (US12): In blacklist mode on an exit with IPv6, IPv6 connections of programs matched by an application rule MUST be refused with a TCP reset (ICMP unreachable for UDP) before the data plane accepts them, every time, so the program falls back to IPv4; IPv6 address rules and other programs MUST stay unaffected.
- **FR-029** (US12): An application rule's path MAY be given in double quotes; the quotes MUST be removed before validation.

### Key Entities

- **Settings** (extended): `muteNotifications` (bool, default false; shown inverted as "Show notifications"), `language` ("system" | "en" | "ru"), `updateCheck` ("unset" | "on" | "off"), `skippedVersion` (string), `lastUpdateCheck` (time), `presetUpdates` (bool, default false), `keepRunning` (bool, default false).
- **Rule** (extended): `source` (preset id, empty for user rules).
- **Preset**: id, name, description, mode hint (blacklist | whitelist), version (date), source note, rules.
- **Profile** (extended): `failoverProfileId` (optional), `subscriptionId` (optional), new protocols `vless`, `vmess`, `trojan`, `shadowsocks`, `hysteria2`.
- **Backup**: format "cvpn-backup", version 1, KDF parameters, salt, nonce, ciphertext of {profiles+secrets, policies, lists, settings}.
- **Subscription**: id, title, URL (secret), interval, last fetch, user info (upload, download, total, expire), profile ids, rejected links with reasons.

## Success Criteria *(mandatory)*

- **SC-001**: Every tray action takes effect within 1 second of the click; the icon follows the state within 1 second.
- **SC-002** *(removed 2026-12-07, T144: QR codes are a phone workflow)*: A QR image import completes within 2 seconds for a 12-megapixel photo.
- **SC-003**: Applying the largest preset to a list takes under 5 seconds and keeps the 001 SC-005 browsing budget.
- **SC-004**: With update checks and preset updates off, a packet capture of a 24-hour idle run shows no traffic from the client except the VPN itself.
- **SC-005**: On a 1492-MTU link, AmneziaWG transfers 50 MB without stalls in 5 of 5 runs.
- **SC-006**: Failover connects the backup within 15 seconds after the third failed attempt.
- **SC-007**: A backup round trip (export, reinstall, import) restores 100% of profiles, policies and rules.
- **SC-008**: Each proxy protocol connects within 10 seconds (001 SC-007) and passes the 001 leak tests.

## Assumptions

- Windows 11 x64 only, as v1.
- The project's GitHub repository (owner/name) is set before User Story 6 ships; until then the update check is compiled out.
- Notifications use the Wails v3 notifications service; if it cannot show notifications for an unpackaged app, the plan falls back to tray balloon notifications.
- Preset sources are public lists whose licences allow redistribution; each preset file names its source.
- Test servers or links for the proxy protocols and a test subscription are supplied by the user, stored outside the repository.
