---

description: "Task list for feature 003: post-v1 features"
---

# Tasks: Post-v1 Features

**Input**: Design documents from `specs/003-post-v1-features/`

**Prerequisites**: [plan.md](plan.md), [spec.md](spec.md); `contracts/` and `quickstart.md` are created by T003 and T004

**Tests**: Required by Constitution Principle IV for share-link, preset and backup parsing, rule changes, filter planning (`wfp.Plan`), the MTU formula, the tray model and failover: write them first and see them fail. Lab runs in the VM are the acceptance tests for stories that touch the network.

**Organization**: One phase per user story, in priority order. Stories are independent except US3 after US2 (same files) and US11 after US10. Before starting a story, run `/speckit-clarify` on it; the open points are in plan.md "Decisions".

## Format: `[ID] [P?] [Story] Description`

- **[P]**: Can run in parallel (different files, no dependencies)
- **[Story]**: US1-US11 from spec.md
- Paths are relative to the repository root. Lab bundles go to `D:\Projects\Vibecoded\CustomVPNClient-lab\run\<name>\`; the user runs them in VM `CVPN-Lab` and the agent reads `CustomVPNClient-lab\results\`. Never copy lab configs, real IPs or keys into the repo; tests use 203.0.113.x, 198.51.100.x, 192.0.2.x and fake keys.

---

## Phase 1: Setup

**Purpose**: Dependency checks and the shared documents every story writes into.

- [ ] T001 [P] Check `github.com/makiuchi-d/gozxing` (licence Apache-2.0, latest tag date, pure Go, decodes a QR from a 12-megapixel JPEG in under 2 s on this machine) with a throwaway test in `spikes/s5-qr/main_test.go`; record the result in the dependency table of `specs/003-post-v1-features/plan.md`, or name a replacement there
- [ ] T002 [P] Check that Wails v3 `pkg/services/notifications` shows a Windows toast for the unpackaged `vpnui.exe` (no MSIX identity) with a throwaway app in `spikes/s6-notify/main.go`; record in plan.md Decision D1 whether US1 uses it or falls back to the tray balloon
- [ ] T003 [P] Write `specs/003-post-v1-features/contracts/ipc-additions.md`: new settings fields (`muteNotifications` bool default false, `language` "system"|"en"|"ru", `updateCheck` "unset"|"on"|"off", `skippedVersion` semver string or empty, `lastUpdateCheck` RFC 3339, `presetUpdates` bool default false); methods `rules.presets.list`, `rules.presets.apply`, `rules.presets.update`, `profile.latency`, `backup.export`, `backup.import`, `subscription.add|list|refresh|delete`; `profile.update` gains `failoverProfileId`; events `session.failover {from,to}` and `subscription.updated`; error codes `PRESET_INVALID`, `BACKUP_PASSWORD`, `BACKUP_DAMAGED`, `BACKUP_TOO_LARGE`, `SUBSCRIPTION_FETCH_FAILED`
- [ ] T004 [P] Create `specs/003-post-v1-features/quickstart.md` with one validation row per story (Q1 tray .. Q11 subscriptions, taken from each story's Independent Test) and an empty "Results" section

---

## Phase 2: Foundational (blocks all stories)

**Purpose**: Settings fields and a status cache in the GUI backend that several stories share.

- [ ] T005 Write failing tests in `internal/store/settings_test.go`: a stored v1 settings document loads with the new fields at their defaults (`muteNotifications` false, `language` "system", `updateCheck` "unset", `presetUpdates` false); unknown `language` or `updateCheck` values are rejected by validation
- [ ] T006 Add the fields to `store.Settings` in `internal/store/settings.go` (keep `settingsVersion` 1: every field is optional with a zero-value default) and a `Validate` method until T005 passes
- [ ] T007 Write failing contract tests in `tests/contract/ipc_settings_test.go` for `settings.set` with each new field (omitted field keeps its value, bad enum gives `BAD_REQUEST`), then extend `SettingsParams` and the handler in `internal/ipc/handlers_settings.go` until they pass
- [ ] T008 Mirror the new settings fields in `frontend/src/api.ts` (`Settings` type) and in `cmd/vpnui/service.go` (`SetSettings` passes them through)
- [ ] T009 Add a status cache to the `VPN` service in `cmd/vpnui/service.go`: keep the latest `Link`, `session.Status`, profile list and settings, update them from the events already received in `loop` (`session.state`, `session.traffic`, `service.link`) and after profile and settings calls, and call registered `onChange` listeners; test in `cmd/vpnui/service_test.go` that a `session.state` event updates the cache and notifies a listener once

**Checkpoint**: settings and GUI status cache ready; stories can start.

---

## Phase 3: User Story 1 - Control the VPN from the tray (Priority: P1) 🎯 MVP

**Goal**: State icon, full tray menu, notifications.

**Independent Test**: quickstart Q1: with the window hidden, connect, switch profile and disconnect from the tray; simulate an outage and watch icon and notifications.

### Tests for User Story 1

- [ ] T010 [P] [US1] Write failing tests in `cmd/vpnui/tray_test.go` for a pure `trayModel(link Link, st session.Status, profiles []profile.Profile, lastProfileID string, lang string) TrayModel`: icon per state (Disconnected, Connecting, Connected, Reconnecting, Failed, service down); tooltip "<state> - <profile name>"; items: state line (disabled), "Connect <last profile>" when disconnected and a last profile exists, "Disconnect" when connecting/connected/reconnecting, "Cancel reconnect" only when Reconnecting, "Profiles" submenu with the current profile checked, "Open", "Quit"; service down shows "Service not reachable" and "Start service" and no Connect
- [ ] T011 [P] [US1] Write failing tests in `cmd/vpnui/notify_test.go` for a pure `notification(prev, next StateEvent, killSwitch bool, muted bool) (Note, bool)`: Connected→Reconnecting gives "connection lost" (with "traffic is blocked until the VPN is back" when the kill switch is on); Reconnecting→Connected gives "connection restored"; →Failed gives "connect failed" with the error message; repeated Reconnecting attempts give nothing; muted gives nothing; user-initiated Disconnect gives nothing

### Implementation for User Story 1

- [X] T012 [P] [US1] Draw tray icons for the five states plus "service down", light and dark variants, 32x32 PNG, in `cmd/vpnui/icons/` with an `embed.go` exposing them; replace the `wails/pkg/icons` default icons
  - *Status:* done ahead of US1, with deviations: multi-size ICO (16-32 px) instead of one 32x32 PNG, one tile drawing for both taskbar themes instead of light/dark variants, five looks (go, wait, blocked, off, down) that T013 maps the six states onto; sources and generator in `tools/mkicon`, files embedded by `cmd/vpnui/tray.go`. The app icon (exe, shortcut, installer) came with it. `tray.go` already switches icon and tooltip on `session.state`; T009/T013/T014 replace that wiring with the status cache and `trayModel`, and the tooltip still lacks the profile name (FR-001)
- [ ] T013 [US1] Implement `trayModel` in `cmd/vpnui/tray.go` until T010 passes
- [ ] T014 [US1] Render the model in `cmd/vpnui/main.go`: build the Wails menu from `TrayModel`, rebuild it and call `SetIcon`/`SetDarkModeIcon`/`SetTooltip` from a status-cache listener (T009); wire items to `VPN.Connect`, `Disconnect`, `CancelReconnect`, `StartService`, window show, and profile switching (Connect of the chosen profile)
- [ ] T015 [US1] Implement the Quit question in `cmd/vpnui/main.go`: when the state is not Disconnected, a dialog offers "Disconnect and quit", "Keep VPN running" (quits the GUI only) and "Cancel"
- [ ] T016 [US1] Implement `notification` in `cmd/vpnui/notify.go` until T011 passes and show notes through the mechanism chosen in T002 from a status-cache listener; read `muteNotifications` from the cached settings
- [ ] T017 [US1] Add the "Show notifications" switch (inverse of `muteNotifications`) to `frontend/src/views/Settings.tsx`
- [ ] T018 [US1] Write `tests/lab/run-tray.ps1`: installs nothing, connects a profile over the pipe, blocks the engine binary in Windows Firewall for 30 s (as `tests/lab/run-us5.ps1` does), unblocks, disconnects, and prints a checklist of what the tester must see (icon colours, two notifications, menu items per state) with prompts to type y/n into the results file; bundle it into `CustomVPNClient-lab\run\tray\`
- [ ] T019 [US1] Run Q1 in the VM with the user, fix defects, record results in `specs/003-post-v1-features/quickstart.md`
- [ ] T020 [P] [US1] Document the tray menu, notifications and the Quit choice in `docs/user-guide.md`

**Checkpoint**: tray works on its own; shippable as 0.3.0.

---

## Phase 4: User Story 2 - Redesigned interface (Priority: P1)

**Goal**: Coherent design system built with the impeccable skill, behaviour unchanged.

**Independent Test**: quickstart Q2: every screen in light and dark at 100% and 150% scaling; every v1 action works; `DESIGN.md` matches the build.

- [X] T021 [US2] Run the `impeccable` skill on `frontend/` with this brief: Windows 11 desktop utility, privacy tool, Segoe UI Variable, light and dark following Windows, Russian strings up to 40% longer than English, screens Status, Profiles, Policy/Rules, Settings, plus the banners in `frontend/src/App.tsx`; get the direction and a comp approved by the user before building
  - *Status:* direction Track Plan C and comp approved; PRODUCT.md, surface brief `.impeccable/surfaces/frontend-src-views-status-tsx.md`
- [X] T022 [US2] Replace the tokens in `frontend/src/styles.css` (colour, type scale, spacing, radius, elevation, focus ring) with the approved direction; check every text/background pair for WCAG 2.2 AA in both themes
  - *Status:* tokens replaced; WCAG 2.2 AA checked for every text token pair in both themes (lowest: stop on ground 4.87 light); `--rule` hairlines are decorative dividers, controls use `--idle` (3.5:1)
- [X] T023 [US2] Rebuild the shell in `frontend/src/App.tsx`: navigation, service-link banner, error banner, reconnect banner, warnings (`WHITELIST_EMPTY`), keeping every handler and `api.ts` call as is
  - *Status:* top tabs (WAI-ARIA), service banner, error and warning banners; every handler and `api.ts` call kept
- [X] T024 [P] [US2] Restyle `frontend/src/views/Status.tsx` (state as the main element, profile, traffic, uptime, connect/disconnect)
  - *Status:* Track Plan Status screen with stations, check form and summary row
- [X] T025 [P] [US2] Restyle `frontend/src/views/Profiles.tsx` (list, per-profile actions, import area)
  - *Status:* subgrid rows (lamp, name with protocol · server, mode and rule count, kill switch, Connect/Rename/Delete), inline rename and delete confirm, file and paste import; `profile.list` now returns `server` (Go `Profile.Server()`)
- [X] T026 [P] [US2] Restyle `frontend/src/views/Policy.tsx` and `frontend/src/views/Rules.tsx` (mode switch, rule table, import/export, "Test a target")
  - *Status:* live mode plan (`ModePlan.tsx`) beside numbered levers, fixed apply-note slot, rule table with search, sticky tools/add row/header, inline replace confirm; "Test a target" removed from Rules (user decision) and replaced by a link to Status
- [X] T027 [P] [US2] Restyle `frontend/src/views/Settings.tsx`
  - *Status:* Startup and Diagnostics groups, each setting with a one-line hint
- [X] T028 [US2] Accessibility pass over `frontend/src/App.tsx` and `frontend/src/views/*.tsx`: tab order, visible focus, labels on icon buttons, `aria-live` for state changes, `prefers-reduced-motion`
  - *Status:* App shell and Status done (tabs pattern, visible focus, aria-live, keyboard stations, sr-only plan text, reduced motion); setup screens done too (mode levers as a radiogroup with arrow keys, rule-list tabs with roving tabindex, switches with `role=switch`, per-row control names, apply notes in one `role=status` slot); checked by keyboard in the mock, not with a screen reader
- [X] T029 [US2] Run the `impeccable-finish-reviewer` agent against the approved comp and fix its material findings in `frontend/src/`
  - *Status:* verdict ship for the shell and Status; for the setup screens, verdict ship after one fix round (8 findings fixed); captures in `.impeccable/review/`
- [X] T030 [US2] Record the shipped system in `DESIGN.md` at the repository root with the `impeccable-documenter` agent
  - *Status:* written for the shell, Status and the icons; extended for Profiles, Rules and Settings (setup head, mode plan and levers, apply-note slot, switch, rule table, profile rows, inline confirmations, empty states)
- [ ] T031 [US2] Verify: `npm run typecheck` and `npm run build` in `frontend/`, then screenshot every screen in light/dark at 100%/150% with the `run` skill; record in `specs/003-post-v1-features/quickstart.md`
  - *Status:* typecheck and build pass; Status captured light/dark at 100% (mock) and 150% (`.impeccable/review/scale150-*.png`); setup screens captured light/dark at 100%/150% and 700 px, with every state, by Edge headless against the mock (`.impeccable/review/`); open: a run in the real app, and quickstart.md (T004)

**Checkpoint**: new design in place; later GUI work follows `DESIGN.md`.

---

## Phase 5: User Story 3 - Russian interface (Priority: P2)

**Goal**: English and Russian everywhere, default from Windows.

**Independent Test**: quickstart Q3: Russian selected, every screen, tray menu, a failed connect and a notification show no English except names, codes and paths.

- [ ] T032 [US3] Create `frontend/src/i18n.ts`: `en` table with every literal string from `frontend/src/App.tsx` and `frontend/src/views/*.tsx`, `ru: Record<keyof typeof en, string>` (so `tsc` fails on a missing key, FR-005), `t(key, vars?)`, and a `useLang()` hook that resolves "system" from `navigator.language`
- [ ] T033 [US3] Replace the literals in `frontend/src/App.tsx` and `frontend/src/views/*.tsx` with `t()` calls
- [ ] T034 [US3] Fill the `ru` table in `frontend/src/i18n.ts` (natural Russian, VPN terms as Russian users know them: «раздельное туннелирование», «kill switch» kept in Latin)
- [ ] T035 [US3] Map known error codes to translated texts in `frontend/src/i18n.ts` and use it in `message()` in `frontend/src/api.ts`: codes from `internal/ipc/envelope.go` (`BAD_REQUEST` .. `INTERNAL`), `internal/session/manager.go` (`POLICY_APPLY_FAILED`, `VERIFY_FAILED`, `WHITELIST_EMPTY`) and T003's new codes; unknown codes show the service message
- [ ] T036 [US3] Write a failing test in `cmd/vpnui/i18n_test.go` that the `en` and `ru` maps have the same keys and no empty values, then implement `cmd/vpnui/i18n.go` (tray and notification strings; "system" from `GetUserDefaultUILanguage`) and use it in `cmd/vpnui/tray.go` and `cmd/vpnui/notify.go`
- [ ] T037 [US3] Add the language selector to `frontend/src/views/Settings.tsx`; on save the window re-renders and the tray rebuilds through the status-cache listener (T009)
- [ ] T038 [US3] Run Q3 and record results in `specs/003-post-v1-features/quickstart.md`

---

## Phase 6: User Story 4 - Import from a QR code or the clipboard (Priority: P2)

**Goal**: QR image import and a clipboard offer; `vpn://` and paste import already exist.

**Independent Test**: quickstart Q4: import from a PNG with a QR of a `vpn://` link; copy a `.conf` and accept the clipboard banner.

### Tests for User Story 4

- [ ] T039 [P] [US4] Write failing tests in `cmd/vpnui/qr_test.go`: QR images generated in the test with the gozxing writer (fake-key AWG config and a fake `vpn://` link) decode to the exact text from PNG and JPEG; a blank image gives "no QR code found"; a file over 10 MB is refused before decoding; a 4000x3000 image decodes in under 2 s (SC-002)
- [ ] T040 [P] [US4] Write failing tests in `cmd/vpnui/clipboard_test.go` for `looksLikeProfile(text string) bool`: true for `vpn://…`, text with `[Interface]`, text with a `client` line and a `remote` line; false for empty, non-UTF-8, over 1 MiB, ordinary prose, and share links of unsupported protocols

### Implementation for User Story 4

- [ ] T041 [US4] Implement `decodeQRFile(path string) (string, error)` in `cmd/vpnui/qr.go` until T039 passes, and `VPN.ImportQR()` that opens a native file dialog filtered to PNG/JPEG and passes the decoded text to `ImportProfile`
- [ ] T042 [US4] Implement `looksLikeProfile` in `cmd/vpnui/clipboard.go` until T040 passes, plus `VPN.ClipboardOffer() (bool, error)` (reads clipboard text, skips content whose SHA-256 was dismissed, kept in memory only), `VPN.DismissClipboard()` and `VPN.ImportClipboard()`
- [ ] T043 [US4] Add "Import from QR image" and "Import from clipboard" to the import area of `frontend/src/views/Profiles.tsx`, and a dismissible offer banner in `frontend/src/App.tsx` checked on window focus; bindings in `frontend/src/api.ts`; strings through `t()` if US3 shipped
- [ ] T044 [US4] Run Q4 (no VM needed), record in `specs/003-post-v1-features/quickstart.md`, document in `docs/user-guide.md`

---

## Phase 7: User Story 5 - Ready-made rule presets (Priority: P2)

**Goal**: Presets in the repository, embedded in the service, applied in one step, optional updates.

**Independent Test**: quickstart Q5: apply `ru-direct` to a blacklist, connect, a listed Russian site shows the own address, another site the VPN address.

### Tests for User Story 5

- [ ] T045 [P] [US5] Write failing tests in `internal/rules/rule_test.go`: `Rule.Source` round-trips through JSON with `omitempty`; `Key()` ignores `Source` (a preset rule and a user rule with the same value are duplicates); `List.Validate` still enforces `MaxRules` (5000) over user and preset rules together
- [ ] T046 [P] [US5] Write failing tests in `internal/rules/preset_test.go`: header parsing requires `# id:`, `# name:`, `# mode:` (blacklist|whitelist), `# version:` (YYYY-MM-DD), `# source:`; a preset with an invalid rule line is rejected with the line number; `ApplyPreset(list, preset)` removes rules whose `Source` is the preset id, adds the preset's rules with `Source` set, skips rules whose key matches a user rule, and returns an error with the list unchanged when the result would exceed 5000 rules; every embedded preset in `rules/presets` parses
- [ ] T047 [P] [US5] Write failing tests in `tools/presets/main_test.go`: RIPE delegated-stats lines for country RU produce IPv4 prefixes; adjacent and contained prefixes aggregate (netipx); output is sorted and stable; `index.json` lists id, version and SHA-256 per file

### Implementation for User Story 5

- [ ] T048 [US5] Add `Source string \`json:"source,omitempty"\`` to `rules.Rule` in `internal/rules/rule.go` until T045 passes; make `rules.ExportText` in `internal/rules/textformat.go` export preset rules like user rules (the source is not exported; documented)
- [ ] T049 [US5] Implement preset parsing and `ApplyPreset` in `internal/rules/preset.go` until T046 passes
- [ ] T050 [US5] Write curated sources `tools/presets/src/ru-direct.txt` (Russian banks, government services, marketplaces, mail, maps, media; `*.ru`, `*.su`, `*.xn--p1ai` wildcards) and `tools/presets/src/blocked-in-ru.txt` (services blocked or slowed in Russia, with their CDN domains); ask the user to review both lists
- [ ] T051 [US5] Implement the generator `tools/presets/main.go` until T047 passes: downloads RIPE `delegated-ripencc-extended-latest` (run by a developer, never by the client), writes `rules/presets/ru-direct.txt`, `rules/presets/ru-ip.txt`, `rules/presets/blocked-in-ru.txt` with headers and `rules/presets/index.json`; add `rules/presets/embed.go` (package `presets`, `//go:embed *.txt index.json`)
- [ ] T052 [US5] Run the generator; if `ru-ip.txt` has more than 4,000 rules, measure a 20,000-rule list (rule-set compile time in `internal/engine/singbox/ruleset.go` benchmark, and browsing in the lab) against spec SC-003 and record the decision on the limit in plan.md D5; change `MaxRules` handling only if the measurement allows it
- [ ] T053 [US5] Write failing contract tests in `tests/contract/ipc_presets_test.go` for `rules.presets.list` (id, name, description, mode, version, rule count) and `rules.presets.apply {listId, presetId}` (adds, re-apply replaces, over limit gives `RULE_INVALID` and no change, a connected session receives `policy.applied`), then implement `internal/ipc/handlers_presets.go` and register it in `cmd/vpnsvc/wiring.go` (calls `Manager.PolicyChanged` after save)
- [ ] T054 [US5] Add the preset picker to `frontend/src/views/Rules.tsx` (name, description, mode hint, rule count, version; a warning when the mode hint differs from the list's mode) and show preset rules grouped and collapsed with a badge and "Remove preset"; bindings in `cmd/vpnui/service.go` and `frontend/src/api.ts`
- [ ] T055 [US5] Optional updates: write failing tests in `internal/rules/preset_test.go` that an update older than or equal to the embedded version, or with an invalid line, is rejected; implement `rules.presets.update {presetId, content}` in `internal/ipc/handlers_presets.go` storing accepted files in `%ProgramData%\CustomVPNClient\presets\`; implement the fetch in `cmd/vpnui/presets_update.go` (only when `presetUpdates` is on; `rules/presets/index.json` and changed files from the raw GitHub URL of `releaseRepo`, see T061) and an offer in `frontend/src/views/Rules.tsx` that re-applies only after confirmation
- [ ] T056 [US5] Write `tests/lab/run-presets.ps1` (blacklist with `ru-direct`: a listed site shows the own address, another the VPN address; applying while connected takes effect without reconnect), bundle to `CustomVPNClient-lab\run\presets\`, run Q5 with the user and record results
- [ ] T057 [P] [US5] Document presets, their sources and the shared-IP limit in `docs/user-guide.md`

---

## Phase 8: User Story 6 - Update notifications (Priority: P2)

**Goal**: Opt-in daily check of GitHub Releases with "Skip this version".

**Independent Test**: quickstart Q6 with an `httptest` feed and a manual run against the real repository.

- [ ] T058 [US6] Write failing tests in `cmd/vpnui/update_test.go` with an `httptest` server: semver comparison of tags `vX.Y.Z`; drafts and pre-releases ignored; offer only if latest > installed and latest > `skippedVersion`; no request when `updateCheck` is not "on" or the last check is under 24 h old; HTTP errors and rate limits give no offer and no error shown
- [ ] T059 [US6] Implement `cmd/vpnui/update.go` until T058 passes: constant `releaseRepo` ("owner/name", empty = feature off), check at GUI start and every 24 h, store `lastUpdateCheck`, emit `update.available {version, url}` to the frontend and one notification (T016)
- [ ] T060 [US6] In `frontend/src/App.tsx` ask once when `updateCheck` is "unset" (Yes/No saved to settings); show the offer banner with "Download" (opens the release `html_url` in the browser), "Skip this version" (saves `skippedVersion`) and "Later"; add the switch to `frontend/src/views/Settings.tsx`
- [ ] T061 [US6] Blocked on the user: create the GitHub repository and release tags `v<Version>` from `installer/build.ps1` output; then set `releaseRepo` in `cmd/vpnui/update.go` and describe the release step in `README.md`
- [ ] T062 [US6] Run Q6 and record results in `specs/003-post-v1-features/quickstart.md`

---

## Phase 9: User Story 7 - Reliability follow-ups (Priority: P2)

**Goal**: MTU on small links, tighter DHCP permit, race detector, driver store cleanup, merge gate, measurements.

**Independent Test**: quickstart Q7: VM NIC MTU 1492, AmneziaWG profile without `MTU`, 50 MB download 5 of 5 times; `tools/check.ps1 -Race` passes.

### Tests for User Story 7

- [ ] T063 [P] [US7] Write failing tests in `internal/engine/awg/mtu_test.go` for `TunnelMTU(linkMTU int, endpointIPv6 bool) int`: (1500, false)→1420, (1500, true)→1420, (1492, true)→1412, (1492, false)→1420, (1400, false)→1340, (1300, true)→1280, (0, any)→1420 (unknown link)
- [ ] T064 [P] [US7] Write a failing test in `internal/platform/windows/wfp/plan_test.go` that both DHCP permits carry `AppPath` `C:\Windows\System32\svchost.exe`
- [ ] T065 [P] [US7] Write failing tests in `internal/platform/windows/dcodriver_test.go` for the upgrade decision: a recorded client-owned package different from the newly added one is deleted after the add; a shared one (002 FR-006) is kept; the record then names the new package

### Implementation for User Story 7

- [ ] T066 [US7] Implement `TunnelMTU` in `internal/engine/awg/mtu.go` until T063 passes; add a link-MTU lookup for the interface that routes to an address (`GetBestInterfaceEx` + `GetIpInterfaceEntry`) in `internal/platform/windows/adapters.go`; use both in `internal/engine/awg/adapter.go` `Prepare` when the profile has no `MTU`, and log the chosen value
- [ ] T067 [US7] Add the `AppPath` to the DHCP permits in `internal/platform/windows/wfp/plan.go` until T064 passes
- [ ] T068 [US7] Implement the cleanup in `InstallDcoDriver` in `internal/platform/windows/dcodriver.go` (`pnputil /delete-driver <old oem inf>` without `/force`) until T065 passes
- [ ] T069 [US7] Extend `tools/check.ps1`: run `npm run typecheck` in `frontend/`; add a `-Race` switch running `go test -race ./internal/session/... ./internal/ipc/... ./tests/contract/... ./tests/integration/...` that fails with an install hint when `gcc` is missing (MinGW-w64, e.g. `winget install BrechtSanders.WinLibs.POSIX.UCRT`)
- [ ] T070 [US7] After the user installs MinGW-w64, run `tools/check.ps1 -Race`, fix every reported race in the packages it names, and record the run in `specs/003-post-v1-features/quickstart.md`
- [ ] T071 [P] [US7] Repository hygiene: fold the open points of `HANDOFF.md` into `specs/003-post-v1-features/quickstart.md` and delete `HANDOFF.md`; add an installer and release section to `README.md`; stamp `frontend/package.json` `version` from `installer/build.ps1` or set it to `0.0.0` with a comment that `-Version` is authoritative
- [ ] T072 [US7] Write `tests/lab/run-mtu.ps1`: sets the VM NIC MTU to 1492 with `netsh interface ipv4 set subinterface`, imports a copy of the lab AmneziaWG config without its `MTU` line (copy stays in the lab folder), connects, downloads 50 MB from `speed.cloudflare.com` 5 times, checks a TLS handshake to a large site, restores the MTU in `finally`; bundle to `CustomVPNClient-lab\run\mtu\`, run Q7, record results
- [ ] T073 [US7] Run `tests/lab/run-speed.ps1` (bundle `CustomVPNClient-lab\run\speed\`) for both protocols; record throughput and latency in `specs/003-post-v1-features/quickstart.md`; from the openvpn log timestamps, find what the ~2.9 s first-request delay after a server comes back waits for and record it (fix only if cheap)
- [ ] T074 [P] [US7] Check upstream `tailscale/wf` for an aligned `Alloc`; if fixed, drop `third_party/wf` and the `replace` in `go.mod`, run `go test ./...` and the US5 lab run of feature 001 (`tests/lab/run-us5.ps1`); otherwise record the check date in `go.mod`'s comment

---

## Phase 10: User Story 8 - Server latency and opt-in failover (Priority: P3)

**Goal**: Latency per profile, connect fastest, per-profile backup after 3 failed attempts.

**Independent Test**: quickstart Q8: three profiles, measure, connect fastest; backup set, primary blocked, switch within 15 s after the third failed attempt.

### Tests for User Story 8

- [ ] T075 [P] [US8] Write failing tests in `internal/platform/windows/wfp/plan_test.go` for `Input.ProbeTargets []netip.Addr`: each target gets an ICMP echo-request permit (protocol 1 type 8 for IPv4, protocol 58 type 128 for IPv6) limited to the `vpnsvc.exe` path; no permits when empty; no change to other filters
- [ ] T076 [P] [US8] Write failing tests in `internal/session/latency_test.go` with a fake pinger: median of 3 probes; all lost gives "no answer"; profiles measured in parallel with a 5 s overall cap; server addresses taken from AmneziaWG `Endpoint` and OpenVPN `remote` (domains resolved, first address used)
- [ ] T077 [P] [US8] Write failing tests in `internal/session/failover_test.go` with the fake engine: no backup keeps v1 retries; with a backup, the third consecutive failed attempt connects the backup, kill-switch filters are never removed in between (fake `FilterManager` records calls), `session.failover {from,to}` is published; a cycle A→B→A stops switching and keeps retrying the last profile with the v1 back-off; a deleted backup is ignored and reported once as a warning

### Implementation for User Story 8

- [ ] T078 [US8] Add ICMP type matching to `windows.Filter` in `internal/platform/windows/platform.go`, map it in `internal/platform/windows/wfp/apply.go`, and implement `ProbeTargets` in `internal/platform/windows/wfp/plan.go` until T075 passes
- [ ] T079 [US8] Implement `Ping(ctx, addr, timeout)` with `IcmpSendEcho2`/`Icmp6SendEcho2` in `internal/platform/windows/icmp.go`, with a test against 127.0.0.1 in `internal/platform/windows/icmp_test.go`
- [ ] T080 [US8] Implement latency measurement in `internal/session/latency.go` until T076 passes; pass every profile's server addresses as `ProbeTargets` to `wfp.Plan` in `internal/session/manager.go` `connect`
- [ ] T081 [US8] Write failing contract tests in `tests/contract/ipc_profile_session_test.go` for `profile.latency` (result per profile id: `rttMs` or `noAnswer`) and for `profile.update` with `failoverProfileId` (not itself, must exist, empty clears), then implement them in `internal/ipc/handlers_profile.go` and add `FailoverProfileID` to `internal/profile/profile.go`
- [ ] T082 [US8] Implement failover in the `run` loop of `internal/session/manager.go` until T077 passes (the profile id becomes loop state; `Status.ProfileID` follows it)
- [ ] T083 [US8] GUI: latency column, "Check latency" and "Connect fastest" in `frontend/src/views/Profiles.tsx`; "Backup profile" select per profile (default none); handle `session.failover` in `frontend/src/App.tsx`; failover notification in `cmd/vpnui/notify.go`; bindings in `cmd/vpnui/service.go` and `frontend/src/api.ts`
- [ ] T084 [US8] Write `tests/lab/run-failover.ps1` (two lab profiles; firewall-block the primary's engine as `run-us5.ps1` does; expect `session.failover` and Connected on the backup within SC-006; leak attempt bound to the physical address stays blocked during the switch; ICMP to a non-server address stays blocked), bundle to `CustomVPNClient-lab\run\failover\`, run Q8 and record results

---

## Phase 11: User Story 9 - Backup and transfer of settings (Priority: P3)

**Goal**: One password-protected file with profiles, keys, policies, lists and settings.

**Independent Test**: quickstart Q9: export, uninstall, reinstall, import; all profiles connect, all lists match (SC-007).

### Tests for User Story 9

- [ ] T085 [US9] Write `specs/003-post-v1-features/contracts/backup-format.md`: JSON envelope `{format: "cvpn-backup", version: 1, kdf: {name: "argon2id", t: 3, mKiB: 65536, p: 4, salt}, nonce, ciphertext}` (base64 fields), header bytes as AES-GCM additional data, plaintext JSON `{createdAt, clientVersion, profiles[] (with secrets), policies[], lists[], settings}`, password at least 10 characters, size limit 6 MiB
- [ ] T086 [P] [US9] Write failing tests in `internal/backup/backup_test.go`: seal/open round trip; wrong password gives `BACKUP_PASSWORD`; one changed byte anywhere gives `BACKUP_DAMAGED`; `version` 2 gives "made by a newer version"; a 9-character password is refused; golden file with fixed salt and nonce
- [ ] T087 [P] [US9] Write failing tests in `internal/backup/restore_test.go` with in-memory repos: merge adds everything, clashing profile and policy names get " (2)", policy and list ids are remapped and profile links follow; replace removes existing items first; one invalid profile (fails `profile.Parse` re-validation) or list (fails `List.Validate`) changes nothing

### Implementation for User Story 9

- [ ] T088 [US9] Make `golang.org/x/crypto` a direct dependency in `go.mod` and implement `Seal`/`Open` in `internal/backup/backup.go` until T086 passes
- [ ] T089 [US9] Implement collect and restore over `profile.Repo`, `policy.Repo`, `store.Secrets` and `store.SettingsRepo` in `internal/backup/restore.go` until T087 passes (build the whole new state, validate, then save)
- [ ] T090 [US9] Write failing contract tests in `tests/contract/ipc_backup_test.go` for `backup.export {password}` and `backup.import {content, password, mode}` (replace disconnects the session first; over 6 MiB gives `BACKUP_TOO_LARGE`), then implement `internal/ipc/handlers_backup.go` and register it in `cmd/vpnsvc/wiring.go`
- [ ] T091 [US9] Add a Backup section to `frontend/src/views/Settings.tsx`: export (password twice, save as `.cvpnbackup` via `SaveTextFile`), import (open file, password, merge/replace with a confirmation for replace); bindings in `cmd/vpnui/service.go` and `frontend/src/api.ts`
- [ ] T092 [US9] Write `tests/lab/run-backup.ps1` (export over the pipe, uninstall and reinstall with `CustomVPNClientSetup.exe`, import, connect each profile, compare lists), run Q9 and record results; check SC-008 of 001 (no plain-text keys) on the backup file

---

## Phase 12: User Story 10 - Proxy protocols (Priority: P3)

**Goal**: VLESS, VMess, Trojan, Shadowsocks share links as sing-box outbounds.

**Independent Test**: quickstart Q10: one link per protocol connects, shows the server's IP, follows one blacklist rule, passes the 001 leak test.

### Tests for User Story 10

- [ ] T093 [US10] Write `specs/003-post-v1-features/contracts/sharelinks.md`: accepted query parameters per scheme, mapping to sing-box 1.14 outbound fields, which values are secrets (uuid, password), name from the URL fragment, and the rejected list (xhttp, kcp, quic transports; `ssr://`, `hysteria2://`, `tuic://`; unknown flow values)
- [ ] T094 [P] [US10] Add golden fixtures in `tests/testdata/sharelinks/` (one input `.txt` and expected settings `.json` per case: VLESS reality/tcp, VLESS tls/ws, VLESS grpc, VMess base64 JSON ws, Trojan tcp, Shadowsocks SIP002 2022-blake3, legacy `ss://` base64, plus rejected cases) using fake UUIDs, keys and 203.0.113.x
- [ ] T095 [US10] Write failing tests in `internal/profile/sharelink_test.go` driven by T094 and update `internal/profile/import_test.go`: the four schemes are no longer rejected as "not supported in this version"; `ssr://`, `hysteria2://`, `tuic://` still are; secrets never appear in `Settings`
- [ ] T096 [P] [US10] Write failing tests in `internal/engine/singbox/proxy_test.go`: the adapter's `Start` returns an `engine.Exit` with `Outbound` tagged `vpn` and the expected fields per protocol, resolved `ServerIPs`, `DNS` 1.1.1.1, no `Interface`; extend `internal/engine/singbox/compile_test.go` with a golden full config for a proxy exit in blacklist mode

### Implementation for User Story 10

- [ ] T097 [US10] Implement `internal/profile/sharelink.go` and `ProxySettings` in `internal/profile/profile.go` until T095 passes; route the four schemes to it in `Parse` in `internal/profile/import.go`
- [ ] T098 [US10] Implement the proxy adapter in `internal/engine/singbox/proxy.go` until T096 passes (no process; `Events` reports state only; traffic counters stay 0 and the GUI hides them for proxy profiles)
- [ ] T099 [US10] Map the four protocols to the proxy adapter in `cmd/vpnsvc/wiring.go` `forProfile`, with an empty `Sidecar`; in `internal/session/manager.go` skip empty sidecar paths before `wfp.Plan`; add an integration case in `tests/integration/connect_test.go` that a proxy exit connects through the fake data plane and passes `Probe.Check`
- [ ] T100 [US10] Extend the `Protocol` union and protocol labels in `frontend/src/api.ts` and the import hint in `frontend/src/views/Profiles.tsx` (no other GUI change, Constitution II)
- [ ] T101 [US10] Write `tests/lab/run-proxy.ps1` (imports the links from `CustomVPNClient-lab\proxy-links.txt` supplied by the user; per link: connect, exit address differs, blacklist rule for one domain goes direct, kill-switch leak attempt blocked, engine kill → reconnect), bundle to `CustomVPNClient-lab\run\proxy\`, run Q10 and record results

---

## Phase 13: User Story 11 - Happ subscriptions (Priority: P3)

**Goal**: Subscription URL → profiles, info headers, scheduled refresh. Depends on US10.

**Independent Test**: quickstart Q11: four links (one unsupported) give three profiles and one reported link; a changed subscription updates profiles in place.

### Tests for User Story 11

- [ ] T102 [P] [US11] Write failing tests in `internal/subscription/parse_test.go`: body as base64 (std and URL, padded or not) or plain lines; `profile-title` plain and `base64:`-prefixed; `profile-update-interval` in hours (default 24, minimum 1); `subscription-userinfo` `upload=..; download=..; total=..; expire=..`; unsupported links reported with the parser's reason; `happ://crypt` rejected with "encrypted Happ links are not supported"; body over 1 MiB rejected
- [ ] T103 [P] [US11] Write failing tests in `internal/subscription/sync_test.go`: profiles matched by protocol, server, port and SHA-256 of the user id/password; a match keeps name edits, policy and kill switch and takes the new settings; new links add profiles; missing links remove profiles, except the connected one, which is removed after disconnect
- [ ] T104 [P] [US11] Write failing tests in `internal/subscription/fetch_test.go` with `httptest`: only `https://` accepted; 15 s timeout; non-200 gives `SUBSCRIPTION_FETCH_FAILED` with the status; User-Agent `CustomVPNClient/<version>`

### Implementation for User Story 11

- [ ] T105 [US11] Implement `internal/subscription/parse.go`, `sync.go` and `fetch.go` until T102-T104 pass; store subscriptions in a `subscriptions` document via `internal/store/store.go` and URLs in `store.Secrets`; add `SubscriptionID` to `internal/profile/profile.go`
- [ ] T106 [US11] Add the refresh scheduler for user-added subscriptions in `cmd/vpnsvc/wiring.go` (per-subscription interval, retry after 1 h on failure, no requests when there are no subscriptions)
- [ ] T107 [US11] Write failing contract tests in `tests/contract/ipc_subscription_test.go` for `subscription.add|list|refresh|delete` and the `subscription.updated` event, then implement `internal/ipc/handlers_subscription.go`
- [ ] T108 [US11] Add a Subscriptions section to `frontend/src/views/Profiles.tsx` (title, used/total traffic, expiry, last refresh, rejected links with reasons, refresh, delete with "also delete its profiles"); bindings in `cmd/vpnui/service.go` and `frontend/src/api.ts`
- [ ] T109 [US11] Write `tests/lab/run-subscription.ps1` against the user's test subscription URL (kept in the lab folder), run Q11 and record results

---

## Phase 14: Polish and cross-cutting

- [ ] T110 [P] Update `docs/user-guide.md` for every shipped story and, if US3 shipped, add `docs/user-guide.ru.md`
- [ ] T111 [P] Update the feature list and requirements in `README.md`
- [ ] T112 Mark the corresponding bullets in `specs/001-vpn-split-tunnel-client/tasks.md` "Deferred after v1" as moved to this feature (one line each)
- [ ] T113 Build the installer with `installer/build.ps1 -Version 0.3.x`, run the full regression `tests/lab/run-t106.ps1` in the VM, and record results in `specs/003-post-v1-features/quickstart.md`
- [ ] T114 Run `/speckit-analyze` on this feature and `tools/check.ps1` (with `-Race`) before each release

---

## Dependencies and Execution Order

### Phase dependencies

- Phase 1 (Setup): none; T001 gates US4, T002 gates US1 notifications, T003 gates every story that adds IPC
- Phase 2 (Foundational): after Phase 1; blocks every story
- Phases 3-13: after Phase 2, in any order except the story dependencies below
- Phase 14: after the stories you ship

### User story dependencies

- **US1 Tray**: Phase 2 only. MVP
- **US2 Redesign**: Phase 2 only; best before US3-US11 so their screens are built in the new style
- **US3 Russian**: after US2 (same frontend files); tray strings after US1
- **US4 QR/clipboard**: Phase 2 and T001
- **US5 Presets**: Phase 2; the optional update (T055) needs T061 (`releaseRepo`)
- **US6 Update check**: Phase 2; shipping needs T061 (user creates the GitHub repository)
- **US7 Reliability**: none; T070 needs MinGW-w64 installed by the user
- **US8 Latency/failover**: Phase 2; failover notification uses T016 if US1 shipped
- **US9 Backup**: Phase 2
- **US10 Proxy protocols**: Phase 2; lab run needs proxy links from the user
- **US11 Subscriptions**: after US10; lab run needs a test subscription from the user

### Within each story

Tests (where listed) first and failing, then models and parsing, then service and IPC, then GUI, then the lab run.

## Parallel Examples

```text
# Setup: all four at once
T001 gozxing check | T002 notifications check | T003 IPC contract | T004 quickstart

# US1: tests and icons together, then model and notifications
T010 tray_test.go | T011 notify_test.go | T012 icons

# US2: after the shell (T023), the four view restyles together
T024 Status.tsx | T025 Profiles.tsx | T026 Policy.tsx + Rules.tsx | T027 Settings.tsx

# US5: three test files together
T045 rule_test.go | T046 preset_test.go | T047 tools/presets test

# US7: independent tests and fixes
T063 mtu_test.go | T064 plan_test.go DHCP | T065 dcodriver_test.go | T071 hygiene | T074 wf upstream

# US8, US9, US10 tests: different packages
T075 + T076 + T077 | T086 + T087 | T094 + T096

# Across stories (different files): US4, US7 and US9 can run in parallel after Phase 2
```

## Implementation Strategy

### MVP first

1. Phase 1 and Phase 2
2. Phase 3 (US1 tray), validate Q1 in the VM, release 0.3.0

### Incremental delivery

1. US2 redesign, then US3 Russian: release 0.4.0
2. US4 QR/clipboard, US5 presets, US6 update check, US7 reliability: release 0.5.0
3. US8 latency/failover, US9 backup: release 0.6.0
4. US10 proxy protocols, then US11 subscriptions: release 0.7.0

Each release: `tools/check.ps1 -Race`, installer build, `run-t106.ps1` regression in the VM.

### Blocked on the user

- T019 and every lab run: running bundles in the VM
- T021: approving the design direction
- T050: reviewing the preset domain lists
- T061: creating the GitHub repository and the release process
- T070: installing MinGW-w64
- T101, T109: proxy links and a test subscription
