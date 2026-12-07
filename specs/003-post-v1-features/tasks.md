---

description: "Task list for feature 003: post-v1 features"
---

# Tasks: Post-v1 Features

**Input**: Design documents from `specs/003-post-v1-features/`

**Prerequisites**: [plan.md](plan.md), [spec.md](spec.md); `contracts/` and `quickstart.md` are created by T003 and T004

**Tests**: Required by Constitution Principle IV for share-link, preset and backup parsing, rule changes, filter planning (`wfp.Plan`), the MTU formula, the tray model and failover: write them first and see them fail. Lab runs in the VM are the acceptance tests for stories that touch the network.

**Organization**: One phase per user story, in priority order. Stories are independent except US3 after US2 (same files), US11 after US10. Before starting a story, run `/speckit-clarify` on it; the open points are in plan.md "Decisions".

## Format: `[ID] [P?] [Story] Description`

- **[P]**: Can run in parallel (different files, no dependencies)
- **[Story]**: US1-US14 from spec.md (US12-US14 added 2026-12-05; their spec entries are T119 and T148; US14 was folded into US13 on 2026-12-07)
- Paths are relative to the repository root. Lab bundles go to `D:\Projects\Vibecoded\CustomVPNClient-lab\run\<name>\`; the user runs them in VM `CVPN-Lab` and the agent reads `CustomVPNClient-lab\results\`. Never copy lab configs, real IPs or keys into the repo; tests use 203.0.113.x, 198.51.100.x, 192.0.2.x and fake keys.

---

## Phase 1: Setup

**Purpose**: Dependency checks and the shared documents every story writes into.

- [X] T001 [P] Check `github.com/makiuchi-d/gozxing` (licence Apache-2.0, latest tag date, pure Go, decodes a QR from a 12-megapixel JPEG in under 2 s on this machine) with a throwaway test in `spikes/s5-qr/main_test.go`; record the result in the dependency table of `specs/003-post-v1-features/plan.md`, or name a replacement there
  - *Status:* gozxing v0.1.1 is MIT (not Apache-2.0), pure Go; decodes a 384-byte config from a 4000x3000 JPEG in 0.46 s; recorded in plan.md
- [X] T002 [P] Check that Wails v3 `pkg/services/notifications` shows a Windows toast for the unpackaged `vpnui.exe` (no MSIX identity) with a throwaway app in `spikes/s6-notify/main.go`; record in plan.md Decision D1 whether US1 uses it or falls back to the tray balloon
  - *Status:* toast from an unpackaged exe reached the Action Center history (spikes/s6-notify/run-s6.ps1); US1 uses the Wails service, recorded in plan.md D1
- [X] T003 [P] Write `specs/003-post-v1-features/contracts/ipc-additions.md`: new settings fields (`muteNotifications` bool default false, `language` "system"|"en"|"ru", `updateCheck` "unset"|"on"|"off", `skippedVersion` semver string or empty, `lastUpdateCheck` RFC 3339, `presetUpdates` bool default false); methods `rules.presets.list`, `rules.presets.apply`, `rules.presets.update`, `profile.latency`, `backup.export`, `backup.import`, `subscription.add|list|refresh|delete`; `profile.update` gains `failoverProfileId`; events `session.failover {from,to}` and `subscription.updated`; error codes `PRESET_INVALID`, `BACKUP_PASSWORD`, `BACKUP_DAMAGED`, `BACKUP_TOO_LARGE`, `SUBSCRIPTION_FETCH_FAILED`
- [X] T004 [P] Create `specs/003-post-v1-features/quickstart.md` with one validation row per story (Q1 tray .. Q11 subscriptions, taken from each story's Independent Test) and an empty "Results" section

---

## Phase 2: Foundational (blocks all stories)

**Purpose**: Settings fields and a status cache in the GUI backend that several stories share.

- [X] T005 Write failing tests in `internal/store/settings_test.go`: a stored v1 settings document loads with the new fields at their defaults (`muteNotifications` false, `language` "system", `updateCheck` "unset", `presetUpdates` false); unknown `language` or `updateCheck` values are rejected by validation
- [X] T006 Add the fields to `store.Settings` in `internal/store/settings.go` (keep `settingsVersion` 1: every field is optional with a zero-value default) and a `Validate` method until T005 passes
- [X] T007 Write failing contract tests in `tests/contract/ipc_settings_test.go` for `settings.set` with each new field (omitted field keeps its value, bad enum gives `BAD_REQUEST`), then extend `SettingsParams` and the handler in `internal/ipc/handlers_settings.go` until they pass
- [X] T008 Mirror the new settings fields in `frontend/src/api.ts` (`Settings` type) and in `cmd/vpnui/service.go` (`SetSettings` passes them through)
  - *Status:* SetSettings already passes ipc.SettingsParams through, so only api.ts changed
- [X] T009 Add a status cache to the `VPN` service in `cmd/vpnui/service.go`: keep the latest `Link`, `session.Status`, profile list and settings, update them from the events already received in `loop` (`session.state`, `session.traffic`, `service.link`) and after profile and settings calls, and call registered `onChange` listeners; test in `cmd/vpnui/service_test.go` that a `session.state` event updates the cache and notifies a listener once
  - *Status:* cmd/vpnui/cache.go: Snapshot, OnChange, event, refresh; traffic updates do not call listeners

**Checkpoint**: settings and GUI status cache ready; stories can start.

---

## Phase 3: User Story 1 - Control the VPN from the tray (Priority: P1) 🎯 MVP

**Goal**: State icon, full tray menu, notifications.

**Independent Test**: quickstart Q1: with the window hidden, connect, switch profile and disconnect from the tray; simulate an outage and watch icon and notifications.

### Tests for User Story 1

- [X] T010 [P] [US1] Write failing tests in `cmd/vpnui/tray_test.go` for a pure `trayModel(link Link, st session.Status, profiles []profile.Profile, lastProfileID string, lang string) TrayModel`: icon per state (Disconnected, Connecting, Connected, Reconnecting, Failed, service down); tooltip "<state> - <profile name>"; items: state line (disabled), "Connect <last profile>" when disconnected and a last profile exists, "Disconnect" when connecting/connected/reconnecting, "Cancel reconnect" only when Reconnecting, "Profiles" submenu with the current profile checked, "Open", "Quit"; service down shows "Service not reachable" and "Start service" and no Connect
  - *Status:* trayModel takes []ipc.ProfileInfo (what the cache holds) and no lang yet: T036 adds it
- [X] T011 [P] [US1] Write failing tests in `cmd/vpnui/notify_test.go` for a pure `notification(prev, next StateEvent, killSwitch bool, muted bool) (Note, bool)`: Connected→Reconnecting gives "connection lost" (with "traffic is blocked until the VPN is back" when the kill switch is on); Reconnecting→Connected gives "connection restored"; →Failed gives "connect failed" with the error message; repeated Reconnecting attempts give nothing; muted gives nothing; user-initiated Disconnect gives nothing
  - *Status:* notification takes session.Status (prev, next) from the cache

### Implementation for User Story 1

- [X] T012 [P] [US1] Draw tray icons for the five states plus "service down", light and dark variants, 32x32 PNG, in `cmd/vpnui/icons/` with an `embed.go` exposing them; replace the `wails/pkg/icons` default icons
  - *Status:* done ahead of US1, with deviations: multi-size ICO (16-32 px) instead of one 32x32 PNG, one tile drawing for both taskbar themes instead of light/dark variants, five looks (go, wait, blocked, off, down) that T013 maps the six states onto; sources and generator in `tools/mkicon`, files embedded by `cmd/vpnui/tray.go`. The app icon (exe, shortcut, installer) came with it. `tray.go` already switches icon and tooltip on `session.state`; T009/T013/T014 replace that wiring with the status cache and `trayModel`, and the tooltip still lacks the profile name (FR-001)
- [X] T013 [US1] Implement `trayModel` in `cmd/vpnui/tray.go` until T010 passes
- [X] T014 [US1] Render the model in `cmd/vpnui/main.go`: build the Wails menu from `TrayModel`, rebuild it and call `SetIcon`/`SetDarkModeIcon`/`SetTooltip` from a status-cache listener (T009); wire items to `VPN.Connect`, `Disconnect`, `CancelReconnect`, `StartService`, window show, and profile switching (Connect of the chosen profile)
- [X] T015 [US1] Implement the Quit question in `cmd/vpnui/main.go`: when the state is not Disconnected, a dialog offers "Disconnect and quit", "Keep VPN running" (quits the GUI only) and "Cancel"
  - *Status:* Wails question dialog; its custom buttons need TaskDialog, so tools/mkicon now writes a Common Controls v6 manifest into the syso. Replaced by T117 (no question; a setting decides)
- [X] T016 [US1] Implement `notification` in `cmd/vpnui/notify.go` until T011 passes and show notes through the mechanism chosen in T002 from a status-cache listener; read `muteNotifications` from the cached settings
- [X] T017 [US1] Add the "Show notifications" switch (inverse of `muteNotifications`) to `frontend/src/views/Settings.tsx`
- [X] T018 [US1] Write `tests/lab/run-tray.ps1`: installs nothing, connects a profile over the pipe, blocks the engine binary in Windows Firewall for 30 s (as `tests/lab/run-us5.ps1` does), unblocks, disconnects, and prints a checklist of what the tester must see (icon colours, two notifications, menu items per state) with prompts to type y/n into the results file; bundle it into `CustomVPNClient-lab\run\tray\`
  - *Status:* bundle CustomVPNClient-lab\run\tray; needs 0.3.0 installed (run\upgrade first)
- [X] T019 [US1] Run Q1 in the VM with the user, fix defects, record results in `specs/003-post-v1-features/quickstart.md`
  - *Status:* run\003 (run-upgrade, run-tray, reboot part) passed 2026-12-06 after three fixes (MSI error 2613, Quit read a stale keepRunning, a lab check); results in quickstart.md "Q1 and the installer fixes". Switching profiles from the tray checked by the user by hand
- [X] T020 [P] [US1] Document the tray menu, notifications and the Quit choice in `docs/user-guide.md`
- [X] T117 [US1] Setting "Keep VPN running after Quit" (`keepRunning`, default off; added 2026-12-05 at the user's request): `store.Settings.KeepRunning`; `settings.set` changes the service start type first (automatic on, manual off) and the service applies the stored value at start; `vpnsvc install` sets a service DACL that lets interactive users start and stop it; vpnui starts the service when it opens and, with the setting off, stops it on Quit (no question); "Start service" in the tray works without UAC (falls back to it on access denied); switch in Settings > Startup; contract, user guide and run-tray.ps1 updated
  - *Status:* tests TestIPCSettingsKeepRunning, TestServiceDACL; VM check in run\tray (T019)
- [X] T142 [US1] Service-down state with progress (added 2026-12-06: the user saw only a bare "Start service" button and could not tell whether anything happened): while the GUI starts the service itself (at launch with `keepRunning` off) and for up to 30 s after a click on "Start service" (window banner or tray), show "Starting the VPN service..." with a spinner instead of the button, in `frontend/src/App.tsx` and as a disabled tray item; then the error if the service is still down. The button shows only when the service stays down (stopped from outside, start failed). Carry the starting flag in the status cache (`cmd/vpnui/cache.go`, `Link`) with a test in `cmd/vpnui/service_test.go`; mock state in `frontend/src/dev/wails-mock.ts`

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
- [X] T031 [US2] Verify: `npm run typecheck` and `npm run build` in `frontend/`, then screenshot every screen in light/dark at 100%/150% with the `run` skill; record in `specs/003-post-v1-features/quickstart.md`
  - *Status:* typecheck and build pass; every screen, Status with its speed chart included, captured light/dark at 100%/150% and 700 px against the mock (`.impeccable/review/`); recorded as Q2 in `quickstart.md`. Still open: one pass in the installed app on real hardware at 150%

**Checkpoint**: new design in place; later GUI work follows `DESIGN.md`.

---

## Phase 5: User Story 3 - Russian interface (Priority: P2)

**Goal**: English and Russian everywhere, default from Windows.

**Independent Test**: quickstart Q3: Russian selected, every screen, tray menu, a failed connect and a notification show no English except names, codes and paths.

- [X] T032 [US3] Create `frontend/src/i18n.ts`: `en` table with every literal string from `frontend/src/App.tsx` and `frontend/src/views/*.tsx`, `ru: Record<keyof typeof en, string>` (so `tsc` fails on a missing key, FR-005), `t(key, vars?)`, and a `useLang()` hook that resolves "system" from `navigator.language`
- [X] T033 [US3] Replace the literals in `frontend/src/App.tsx` and `frontend/src/views/*.tsx` with `t()` calls
- [X] T034 [US3] Fill the `ru` table in `frontend/src/i18n.ts` (natural Russian, VPN terms as Russian users know them: «раздельное туннелирование», «kill switch» kept in Latin)
- [X] T035 [US3] Map known error codes to translated texts in `frontend/src/i18n.ts` and use it in `message()` in `frontend/src/api.ts`: codes from `internal/ipc/envelope.go` (`BAD_REQUEST` .. `INTERNAL`), `internal/session/manager.go` (`POLICY_APPLY_FAILED`, `VERIFY_FAILED`, `WHITELIST_EMPTY`) and T003's new codes; unknown codes show the service message
- [X] T036 [US3] Write a failing test in `cmd/vpnui/i18n_test.go` that the `en` and `ru` maps have the same keys and no empty values, then implement `cmd/vpnui/i18n.go` (tray and notification strings; "system" from `GetUserDefaultUILanguage`) and use it in `cmd/vpnui/tray.go` and `cmd/vpnui/notify.go`
- [X] T037 [US3] Add the language selector to `frontend/src/views/Settings.tsx`; on save the window re-renders and the tray rebuilds through the status-cache listener (T009)
- [X] T038 [US3] Run Q3 and record results in `specs/003-post-v1-features/quickstart.md`
  - *Status:* passed in the installed app, checked by the user 2026-12-06 (quickstart.md Q3)

---

## Phase 6: User Story 4 - Import from a QR code or the clipboard (Priority: P2)

**Goal**: QR image import and a clipboard offer; `vpn://` and paste import already exist.

**Independent Test**: quickstart Q4: import from a PNG with a QR of a `vpn://` link; snip a QR shown on screen with Win+Shift+S and paste it on Profiles; copy a `.conf` and accept the clipboard banner.

### Tests for User Story 4

- [X] T039 [P] [US4] Write failing tests in `cmd/vpnui/qr_test.go`: QR images generated in the test with the gozxing writer (fake-key AWG config and a fake `vpn://` link) decode to the exact text from PNG and JPEG; a blank image gives "no QR code found"; a file over 10 MB is refused before decoding; a 4000x3000 image decodes in under 2 s (SC-002)
- [X] T040 [P] [US4] Write failing tests in `cmd/vpnui/clipboard_test.go` for `looksLikeProfile(text string) bool`: true for `vpn://…`, text with `[Interface]`, text with a `client` line and a `remote` line; false for empty, non-UTF-8, over 1 MiB, ordinary prose, and share links of unsupported protocols

- [X] T115 [P] [US4] Write failing tests in `cmd/vpnui/qrclip_test.go` for `imageFromDIB(b []byte) (image.Image, error)`: a 32-bit BITMAPV5HEADER (BI_BITFIELDS) and a 24-bit BITMAPINFOHEADER (BI_RGB, bottom-up, row padding) built in the test from a gozxing QR decode to the same text; a top-down (negative height) bitmap works; truncated data, unsupported bit depths and a picture over 10 MB give an error, never a panic (added 2026-12-05: user request "paste a QR from the clipboard")

### Implementation for User Story 4

- [X] T041 [US4] Implement `decodeQRFile(path string) (string, error)` in `cmd/vpnui/qr.go` until T039 passes, and `VPN.ImportQR()` that opens a native file dialog filtered to PNG/JPEG and passes the decoded text to `ImportProfile`
- [X] T042 [US4] Implement `looksLikeProfile` in `cmd/vpnui/clipboard.go` until T040 passes, plus `VPN.ClipboardOffer() (bool, error)` (reads clipboard text, skips content whose SHA-256 was dismissed, kept in memory only), `VPN.DismissClipboard()` and `VPN.ImportClipboard()`
- [X] T116 [US4] Implement `imageFromDIB` and `VPN.PasteQR() (profile.Profile, error)` in `cmd/vpnui/qrclip.go` until T115 passes: read `CF_DIBV5`, else `CF_DIB`, with `OpenClipboard`/`GetClipboardData`/`GlobalLock` (the Wails clipboard API is text only), decode with the code from T041; "no picture on the clipboard" when there is none
- [X] T043 [US4] Add "Import from QR image", "Paste QR image" (also Ctrl+V on Profiles when the clipboard holds a picture and focus is not in a text field, T116) and "Import from clipboard" to the import area of `frontend/src/views/Profiles.tsx`, and a dismissible offer banner in `frontend/src/App.tsx` checked on window focus; bindings in `frontend/src/api.ts`; strings through `t()` if US3 shipped
  - *Status (T039-T043, T115, T116):* `cmd/vpnui/qr.go` (size and pixel caps before decoding), `clipboard.go`, `qrclip.go` (24/32-bit DIB, V4/V5 headers, BI_RGB and BI_BITFIELDS); Ctrl+V outside a text field tries a QR picture first, then a profile copied as text; error codes `QR_NOT_FOUND`, `IMAGE_TOO_LARGE`, `IMAGE_UNREADABLE`, `NO_PICTURE`, `NO_PROFILE_TEXT`, `CLIPBOARD_BUSY` translated in `i18n.ts`. Checked in the mock; found on the way: gozxing failed to decode a test link made of one short string repeated, so the tests use a varied fake link. User guide updated
- [X] T044 [US4] Run Q4 (no VM needed; include a Win+Shift+S snip), record in `specs/003-post-v1-features/quickstart.md`, document in `docs/user-guide.md`
  - *Status:* NOT run by the user; accepted as done on the user's decision 2026-12-06. Unit tests and the mock cover it; a real Win+Shift+S snip is unchecked (quickstart.md Q4)

---

## Phase 7: User Story 5 - Ready-made rule presets (Priority: P2)

**Goal**: Presets in the repository, embedded in the service, applied in one step, optional updates.

**Independent Test**: quickstart Q5: apply `ru-direct` to a blacklist, connect, a listed Russian site shows the own address, another site the VPN address.

### Tests for User Story 5

- [X] T045 [P] [US5] Write failing tests in `internal/rules/rule_test.go`: `Rule.Source` round-trips through JSON with `omitempty`; `Key()` ignores `Source` (a preset rule and a user rule with the same value are duplicates); `List.Validate` still enforces `MaxRules` (5000) over user and preset rules together
  - *Status:* limits split after T052 (plan D5): `MaxRules` 5000 counts own rules, `MaxListRules` 20000 the whole list; tests cover both
- [X] T046 [P] [US5] Write failing tests in `internal/rules/preset_test.go`: header parsing requires `# id:`, `# name:`, `# mode:` (blacklist|whitelist), `# version:` (YYYY-MM-DD), `# source:`; a preset with an invalid rule line is rejected with the line number; `ApplyPreset(list, preset)` removes rules whose `Source` is the preset id, adds the preset's rules with `Source` set, skips rules whose key matches a user rule, and returns an error with the list unchanged when the result would exceed 5000 rules; every embedded preset in `rules/presets` parses
  - *Status:* over-limit check uses `MaxListRules` (20000); headers also take `name-ru`, `description-ru`
- [X] T047 [P] [US5] Write failing tests in `tools/presets/main_test.go`: RIPE delegated-stats lines for country RU produce IPv4 prefixes; adjacent and contained prefixes aggregate (netipx); output is sorted and stable; `index.json` lists id, version and SHA-256 per file

### Implementation for User Story 5

- [X] T048 [US5] Add `Source string \`json:"source,omitempty"\`` to `rules.Rule` in `internal/rules/rule.go` until T045 passes; make `rules.ExportText` in `internal/rules/textformat.go` export preset rules like user rules (the source is not exported; documented)
- [X] T049 [US5] Implement preset parsing and `ApplyPreset` in `internal/rules/preset.go` until T046 passes
- [X] T050 [US5] Write curated sources `tools/presets/src/ru-direct.txt` (Russian banks, government services, marketplaces, mail, maps, media; `*.ru`, `*.su`, `*.xn--p1ai` wildcards) and `tools/presets/src/blocked-in-ru.txt` (services blocked or slowed in Russia, with their CDN domains); ask the user to review both lists
  - *Status:* both lists written and reviewed by the user 2026-12-06: fine as they are
- [X] T051 [US5] Implement the generator `tools/presets/main.go` until T047 passes: downloads RIPE `delegated-ripencc-extended-latest` (run by a developer, never by the client), writes `rules/presets/ru-direct.txt`, `rules/presets/ru-ip.txt`, `rules/presets/blocked-in-ru.txt` with headers and `rules/presets/index.json`; add `rules/presets/embed.go` (package `presets`, `//go:embed *.txt index.json`)
- [X] T052 [US5] Run the generator; if `ru-ip.txt` has more than 4,000 rules, measure a 20,000-rule list (rule-set compile time in `internal/engine/singbox/ruleset.go` benchmark, and browsing in the lab) against spec SC-003 and record the decision on the limit in plan.md D5; change `MaxRules` handling only if the measurement allows it
  - *Status:* `ru-ip` = 8698 prefixes. 20000 rules: BuildPlan 3 ms, rule-set write 6 ms (541 KB), sing-box load+match < 0.35 s. Decision in plan.md D5; the lab browsing check was dropped with T056
- [X] T053 [US5] Write failing contract tests in `tests/contract/ipc_presets_test.go` for `rules.presets.list` (id, name, description, mode, version, rule count) and `rules.presets.apply {listId, presetId}` (adds, re-apply replaces, over limit gives `RULE_INVALID` and no change, a connected session receives `policy.applied`), then implement `internal/ipc/handlers_presets.go` and register it in `cmd/vpnsvc/wiring.go` (calls `Manager.PolicyChanged` after save)
  - *Status:* registered in `cmd/vpnsvc/main.go` next to the other routers; result is `{list, added, skipped, removed}`
- [X] T054 [US5] Add the preset picker to `frontend/src/views/Rules.tsx` (name, description, mode hint, rule count, version; a warning when the mode hint differs from the list's mode) and show preset rules grouped and collapsed with a badge and "Remove preset"; bindings in `cmd/vpnui/service.go` and `frontend/src/api.ts`
  - *Status:* picker and folded preset groups live in the Rules tab (`frontend/src/views/Rules.tsx` `PresetTools`, groups in `Policy.tsx`); checked in the mock in Russian
- [ ] T055 [US5] Optional updates: write failing tests in `internal/rules/preset_test.go` that an update older than or equal to the embedded version, or with an invalid line, is rejected; implement `rules.presets.update {presetId, content}` in `internal/ipc/handlers_presets.go` storing accepted files in `%ProgramData%\CustomVPNClient\presets\`; implement the fetch in `cmd/vpnui/presets_update.go` (only when `presetUpdates` is on; `rules/presets/index.json` and changed files from the raw GitHub URL of `releaseRepo`, see T061) and an offer in `frontend/src/views/Rules.tsx` that re-applies only after confirmation
  - *Status:* service side done (`Catalog.Update`, `rules.presets.update`, contract tests). GUI fetch and offer wait for T061 (`releaseRepo`)
- [X] T056 [US5] Write `tests/lab/run-presets.ps1` (blacklist with `ru-direct`: a listed site shows the own address, another the VPN address; applying while connected takes effect without reconnect), bundle to `CustomVPNClient-lab\run\presets\`, run Q5 with the user and record results
  - *Status:* dropped by the user 2026-12-06; no lab script, not run (quickstart.md Q5)
- [X] T057 [P] [US5] Document presets, their sources and the shared-IP limit in `docs/user-guide.md`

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

- [X] T063 [P] [US7] Write failing tests in `internal/engine/awg/mtu_test.go` for `TunnelMTU(linkMTU int, endpointIPv6 bool) int`: (1500, false)→1420, (1500, true)→1420, (1492, true)→1412, (1492, false)→1420, (1400, false)→1340, (1300, true)→1280, (0, any)→1420 (unknown link)
- [X] T064 [P] [US7] Write a failing test in `internal/platform/windows/wfp/plan_test.go` that both DHCP permits carry `AppPath` `C:\Windows\System32\svchost.exe`
- [X] T065 [P] [US7] Write failing tests in `internal/platform/windows/dcodriver_test.go` for the upgrade decision: a recorded client-owned package different from the newly added one is deleted after the add; a shared one (002 FR-006) is kept; the record then names the new package

### Implementation for User Story 7

- [X] T066 [US7] Implement `TunnelMTU` in `internal/engine/awg/mtu.go` until T063 passes; add a link-MTU lookup for the interface that routes to an address (`GetBestInterfaceEx` + `GetIpInterfaceEntry`) in `internal/platform/windows/adapters.go`; use both in `internal/engine/awg/adapter.go` `Prepare` when the profile has no `MTU`, and log the chosen value
- [X] T067 [US7] Add the `AppPath` to the DHCP permits in `internal/platform/windows/wfp/plan.go` until T064 passes
- [X] T068 [US7] Implement the cleanup in `InstallDcoDriver` in `internal/platform/windows/dcodriver.go` (`pnputil /delete-driver <old oem inf>` without `/force`) until T065 passes
- [X] T069 [US7] Extend `tools/check.ps1`: run `npm run typecheck` in `frontend/`; add a `-Race` switch running `go test -race ./internal/session/... ./internal/ipc/... ./tests/contract/... ./tests/integration/...` that fails with an install hint when `gcc` is missing (MinGW-w64, e.g. `winget install BrechtSanders.WinLibs.POSIX.UCRT`)
  - *Status:* Done 2026-12-07: typecheck step and `-Race` (stops with the MinGW hint when `gcc` is missing).
- [X] T070 [US7] After the user installs MinGW-w64, run `tools/check.ps1 -Race`, fix every reported race in the packages it names, and record the run in `specs/003-post-v1-features/quickstart.md`
  - *Status:* Open 2026-12-07: `gcc` is not installed on this machine; `tools/check.ps1 -Race` stops with the install hint.
  - *Status:* Done 2026-12-07: WinLibs gcc 16.2 installed for the run and removed after it. One race found, in the test fake only: tests read the fake data plane's `starts` and `config` without its lock while the manager wrote them (`TestModeChangeReconnects`); reads now go through locked accessors in `internal/session/manager_test.go`. `check.ps1 -Race` passes; `go test -race -count=3` on the four packages and one `go test -race ./...` pass.
- [X] T071 [P] [US7] Repository hygiene: fold the open points of `HANDOFF.md` into `specs/003-post-v1-features/quickstart.md` and delete `HANDOFF.md`; add an installer and release section to `README.md`; stamp `frontend/package.json` `version` from `installer/build.ps1` or set it to `0.0.0` with a comment that `-Version` is authoritative
  - *Status:* Done 2026-12-07: open points folded into quickstart.md "Open points from HANDOFF.md"; `HANDOFF.md` (git-ignored) deleted; README "Installer and release"; `frontend/package.json` at `0.0.0`, README says `-Version` is authoritative (JSON has no comments).
- [X] T072 [US7] Write `tests/lab/run-mtu.ps1`: sets the VM NIC MTU to 1492 with `netsh interface ipv4 set subinterface`, imports a copy of the lab AmneziaWG config without its `MTU` line (copy stays in the lab folder), connects, downloads 50 MB from `speed.cloudflare.com` 5 times, checks a TLS handshake to a large site, restores the MTU in `finally`; bundle to `CustomVPNClient-lab\run\mtu\`, run Q7, record results
  - *Status:* Script written 2026-12-07 (`tests/lab/run-mtu.ps1`, decodes the Amnezia vpn:// export in PowerShell when there is no .conf; also checks `ipconfig /renew` under the kill switch for T067); bundle `run\us7-13` (0.3.3), VM run pending.
  - *Status:* VM run 2026-12-07 21:30 stopped on a script bug (fixed, decoder checked locally on the lab export); rerun `run-mtu.ps1` pending.
  - *Status:* Rerun 2026-12-07 22:19 passed, 0 failures: NIC at 1492, the service logged linkMtu 1492 and mtu 1420, tunnel NlMtu 1420, 5 of 5 downloads of 50 MB, TLS to three large sites, `ipconfig /renew` under the kill switch (T067) and still Connected.
- [X] T073 [US7] Run `tests/lab/run-speed.ps1` (bundle `CustomVPNClient-lab\run\speed\`) for both protocols; record throughput and latency in `specs/003-post-v1-features/quickstart.md`; from the openvpn log timestamps, find what the ~2.9 s first-request delay after a server comes back waits for and record it (fix only if cheap)
  - *Status:* Bundled 2026-12-07 in `run\us7-13`; `run-adapter.ps1` also logs the first request after a reconnect and the openvpn log lines; VM run pending.
  - *Status:* Done 2026-12-07: speeds and the 3.0 s delay recorded in quickstart Q7/Q13 (the wait is after Connected, not in OpenVPN; not fixed).
- [X] T074 [P] [US7] Check upstream `tailscale/wf` for an aligned `Alloc`; if fixed, drop `third_party/wf` and the `replace` in `go.mod`, run `go test ./...` and the US5 lab run of feature 001 (`tests/lab/run-us5.ps1`); otherwise record the check date in `go.mod`'s comment
  - *Status:* Checked 2026-12-07: upstream main unchanged since 2024-02-14 (`go list -m @latest`); recorded in go.mod.

---

## Phase 10: User Story 8 - Server latency and opt-in failover (Priority: P3)

**Goal**: Latency per profile, per-profile backup after 3 failed attempts.

**Independent Test**: quickstart Q8: three profiles, measure; backup set, primary blocked, switch within 15 s after the third failed attempt.

### Tests for User Story 8

- [X] T075 [P] [US8] Write failing tests in `internal/platform/windows/wfp/plan_test.go` for `Input.ProbeTargets []netip.Addr`: each target gets an ICMP echo-request permit (protocol 1 type 8 for IPv4, protocol 58 type 128 for IPv6) limited to the `vpnsvc.exe` path; no permits when empty; no change to other filters
- [X] T076 [P] [US8] Write failing tests in `internal/session/latency_test.go` with a fake pinger: median of 3 probes; all lost gives "no answer"; profiles measured in parallel with a 5 s overall cap; server addresses taken from AmneziaWG `Endpoint` and OpenVPN `remote` (domains resolved, first address used)
- [X] T077 [P] [US8] Write failing tests in `internal/session/failover_test.go` with the fake engine: no backup keeps v1 retries; with a backup, the third consecutive failed attempt connects the backup, kill-switch filters are never removed in between (fake `FilterManager` records calls), `session.failover {from,to}` is published; a cycle A→B→A stops switching and keeps retrying the last profile with the v1 back-off; a deleted backup is ignored and reported once as a warning

### Implementation for User Story 8

- [X] T078 [US8] Add ICMP type matching to `windows.Filter` in `internal/platform/windows/platform.go`, map it in `internal/platform/windows/wfp/apply.go`, and implement `ProbeTargets` in `internal/platform/windows/wfp/plan.go` until T075 passes
- [X] T079 [US8] Implement `Ping(ctx, addr, timeout)` with `IcmpSendEcho2`/`Icmp6SendEcho2` in `internal/platform/windows/icmp.go`, with a test against 127.0.0.1 in `internal/platform/windows/icmp_test.go`
- [X] T080 [US8] Implement latency measurement in `internal/session/latency.go` until T076 passes; pass every profile's server addresses as `ProbeTargets` to `wfp.Plan` in `internal/session/manager.go` `connect`
- [X] T081 [US8] Write failing contract tests in `tests/contract/ipc_profile_session_test.go` for `profile.latency` (result per profile id: `rttMs` or `noAnswer`) and for `profile.update` with `failoverProfileId` (not itself, must exist, empty clears), then implement them in `internal/ipc/handlers_profile.go` and add `FailoverProfileID` to `internal/profile/profile.go`
- [X] T082 [US8] Implement failover in the `run` loop of `internal/session/manager.go` until T077 passes (the profile id becomes loop state; `Status.ProfileID` follows it)
- [X] T083 [US8] GUI: latency column, "Check latency" and "Connect fastest" in `frontend/src/views/Profiles.tsx`; "Backup profile" select per profile (default none); handle `session.failover` in `frontend/src/App.tsx`; failover notification in `cmd/vpnui/notify.go`; bindings in `cmd/vpnui/service.go` and `frontend/src/api.ts`
  - *Status (T075-T083):* `windows.Filter.ICMPType` (WFP ICMP type = local port field); `wfp.Input.ProbeTargets` + `ProbeApp`; `windows.Ping` (IcmpSendEcho2/Icmp6SendEcho2, tested on 127.0.0.1 and ::1); `session.Manager.Latency` and probe targets (all profiles, unique, 2 s bound in connect); failover in `run` (3 failed attempts, `tried` set per outage stops cycles, missing backup warned once as `FAILOVER_PROFILE_MISSING`); deleting a profile clears links to it; `profile.latency` via `ipc.RegisterLatency`. GUI: "Check latency", "Connect fastest", latency in each row, "Backup" select, failover banner, failover toast (`failoverNote`: profile changes while Reconnecting). Checked in the mock. Unverified until T084: whether WFP attributes IcmpSendEcho traffic to vpnsvc.exe, and whether probes to other servers leave through the tunnel while connected
- [X] T084 [US8] Write `tests/lab/run-failover.ps1` (two lab profiles; firewall-block the primary's engine as `run-us5.ps1` does; expect `session.failover` and Connected on the backup within SC-006; leak attempt bound to the physical address stays blocked during the switch; ICMP to a non-server address stays blocked), bundle to `CustomVPNClient-lab\run\failover\`, run Q8 and record results
  - *Status:* VM runs 2026-12-06 and 2026-12-07 (`run\us8-11`): 0 failures. Failover after the third failed attempt, the backup Connected 10.2 s after the switch (SC-006), the physical NIC blocked throughout, ping.exe ICMP blocked. The "no answer" defect of the first two runs (latency of the server routed outside the tunnel) is fixed by T146 and passed on 0.3.2: every profile that answered disconnected answers connected, the connected one through its tunnel

---

## Phase 11: User Story 9 - Backup and transfer of settings (Priority: P3)

**Goal**: One password-protected file with profiles, keys, policies, lists and settings.

**Independent Test**: quickstart Q9: export, uninstall, reinstall, import; all profiles connect, all lists match (SC-007).

### Tests for User Story 9

- [X] T085 [US9] Write `specs/003-post-v1-features/contracts/backup-format.md`: JSON envelope `{format: "cvpn-backup", version: 1, kdf: {name: "argon2id", t: 3, mKiB: 65536, p: 4, salt}, nonce, ciphertext}` (base64 fields), header bytes as AES-GCM additional data, plaintext JSON `{createdAt, clientVersion, profiles[] (with secrets), policies[], lists[], settings}`, password at least 10 characters, size limit 6 MiB
- [X] T086 [P] [US9] Write failing tests in `internal/backup/backup_test.go`: seal/open round trip; wrong password gives `BACKUP_PASSWORD`; one changed byte anywhere gives `BACKUP_DAMAGED`; `version` 2 gives "made by a newer version"; a 9-character password is refused; golden file with fixed salt and nonce
- [X] T087 [P] [US9] Write failing tests in `internal/backup/restore_test.go` with in-memory repos: merge adds everything, clashing profile and policy names get " (2)", policy and list ids are remapped and profile links follow; replace removes existing items first; one invalid profile (fails `profile.Parse` re-validation) or list (fails `List.Validate`) changes nothing

### Implementation for User Story 9

- [X] T088 [US9] Make `golang.org/x/crypto` a direct dependency in `go.mod` and implement `Seal`/`Open` in `internal/backup/backup.go` until T086 passes
- [X] T089 [US9] Implement collect and restore over `profile.Repo`, `policy.Repo`, `store.Secrets` and `store.SettingsRepo` in `internal/backup/restore.go` until T087 passes (build the whole new state, validate, then save)
- [X] T090 [US9] Write failing contract tests in `tests/contract/ipc_backup_test.go` for `backup.export {password}` and `backup.import {content, password, mode}` (replace disconnects the session first; over 6 MiB gives `BACKUP_TOO_LARGE`), then implement `internal/ipc/handlers_backup.go` and register it in `cmd/vpnsvc/wiring.go`
- [X] T091 [US9] Add a Backup section to `frontend/src/views/Settings.tsx`: export (password twice, save as `.cvpnbackup` via `SaveTextFile`), import (open file, password, merge/replace with a confirmation for replace); bindings in `cmd/vpnui/service.go` and `frontend/src/api.ts`
  - *Status (T085-T091):* `internal/backup` (Seal/Open with a key-check value and an envelope SHA-256 so a wrong password and damage are told apart; golden file; Collect/Restore validating everything before writing, secrets first, undo on failure); `profile.Validate` re-checks stored profiles; repos gained `ReplaceAll`/`Lists`; new code `BACKUP_NEWER`; replace keeps this computer's `startWithWindows`, `keepRunning`, `lastUpdateCheck`. The GUI never sees the file content: `ExportBackup`/`PickBackup`/`ImportBackup` in `cmd/vpnui/service.go` save and read it. Settings > Backup checked in the mock (en, ru); `tests/lab/run-backup.ps1` written for T092
- [X] T092 [US9] Write `tests/lab/run-backup.ps1` (export over the pipe, uninstall and reinstall with `CustomVPNClientSetup.exe`, import, connect each profile, compare lists), run Q9 and record results; check SC-008 of 001 (no plain-text keys) on the backup file
  - *Status:* VM run 2026-12-06 23:00 (`run\us8-11`, 0.3.1): 0 failures. The backup holds no key from the lab configs in plain text (001 SC-008); after uninstall with data and reinstall, a restore in replace mode gives identical profiles, policies and rule lists (SC-007), and the wrong password is refused. The first run aborted on a script bug (empty `failoverProfileId` as a hashtable key), fixed

---

## Phase 12: User Story 10 - Proxy protocols (Priority: P3)

**Goal**: VLESS, VMess, Trojan, Shadowsocks share links as sing-box outbounds.

**Independent Test**: quickstart Q10: one link per protocol connects, shows the server's IP, follows one blacklist rule, passes the 001 leak test.

### Tests for User Story 10

- [X] T093 [US10] Write `specs/003-post-v1-features/contracts/sharelinks.md`: accepted query parameters per scheme, mapping to sing-box 1.14 outbound fields, which values are secrets (uuid, password), name from the URL fragment, and the rejected list (xhttp, kcp, quic transports; `ssr://`, `hysteria2://`, `tuic://`; unknown flow values)
- [X] T094 [P] [US10] Add golden fixtures in `tests/testdata/sharelinks/` (one input `.txt` and expected settings `.json` per case: VLESS reality/tcp, VLESS tls/ws, VLESS grpc, VMess base64 JSON ws, Trojan tcp, Shadowsocks SIP002 2022-blake3, legacy `ss://` base64, plus rejected cases) using fake UUIDs, keys and 203.0.113.x
- [X] T095 [US10] Write failing tests in `internal/profile/sharelink_test.go` driven by T094 and update `internal/profile/import_test.go`: the four schemes are no longer rejected as "not supported in this version"; `ssr://`, `hysteria2://`, `tuic://` still are; secrets never appear in `Settings`
- [X] T096 [P] [US10] Write failing tests in `internal/engine/singbox/proxy_test.go`: the adapter's `Start` returns an `engine.Exit` with `Outbound` tagged `vpn` and the expected fields per protocol, resolved `ServerIPs`, `DNS` 1.1.1.1, no `Interface`; extend `internal/engine/singbox/compile_test.go` with a golden full config for a proxy exit in blacklist mode

### Implementation for User Story 10

- [X] T097 [US10] Implement `internal/profile/sharelink.go` and `ProxySettings` in `internal/profile/profile.go` until T095 passes; route the four schemes to it in `Parse` in `internal/profile/import.go`
- [X] T098 [US10] Implement the proxy adapter in `internal/engine/singbox/proxy.go` until T096 passes (no process; `Events` reports state only; traffic counters stay 0 and the GUI hides them for proxy profiles)
- [X] T099 [US10] Map the four protocols to the proxy adapter in `cmd/vpnsvc/wiring.go` `forProfile`, with an empty `Sidecar`; in `internal/session/manager.go` skip empty sidecar paths before `wfp.Plan`; add an integration case in `tests/integration/connect_test.go` that a proxy exit connects through the fake data plane and passes `Probe.Check`
- [X] T100 [US10] Extend the `Protocol` union and protocol labels in `frontend/src/api.ts` and the import hint in `frontend/src/views/Profiles.tsx` (no other GUI change, Constitution II)
  - *Status (T093-T100):* `contracts/sharelinks.md`; parser `internal/profile/sharelink.go` with 11 valid and 20 rejected samples in `tests/testdata/sharelinks/` (Reality defaults to the chrome fingerprint; Shadowsocks accepts AEAD and 2022 methods only, with 2022 key lengths checked; httpupgrade is rejected as not in FR-021). Adapter `singbox.Proxy` resolves the server (IPv4 first), dials the IP and keeps the name for TLS and the Host header; `Compile` takes an outbound exit and asks 1.1.1.1 over TCP through it; every sample's outbound is in `tests/testdata/golden/singbox/proxy-*.json` and passes `sing-box check` of the pinned 1.14.4. The manager skips the exit route, the pre-connect exit probe and the empty sidecar for proxy exits; `TestServiceProxyExit` covers the connect with the kill switch. The clipboard offer now also takes one proxy link. GUI: protocol labels, import hint, traffic counters and chart hidden for proxy profiles. Not covered: a proxy server that dies mid-session is not seen until traffic fails (no adapter events); the user id or password is in `sing-box.json` in the service work folder while connected
- [X] T101 [US10] Write `tests/lab/run-proxy.ps1` (imports the links from `CustomVPNClient-lab\proxy-links.txt` supplied by the user; per link: connect, exit address differs, blacklist rule for one domain goes direct, kill-switch leak attempt blocked, engine kill → reconnect), bundle to `CustomVPNClient-lab\run\proxy\`, run Q10 and record results
  - *Status:* VM run 2026-12-06 23:00: 0 failures with one VLESS Reality link from the user's provider: Connected with the kill switch in 1.3 s (SC-008), tunneled traffic leaves through the proxy, a blacklisted domain goes direct, the physical NIC is blocked, and after sing-box is killed the session is back in 1.5 s. VMess, Trojan and Shadowsocks are covered by goldens and `sing-box check` only (no live server)

---

## Phase 13: User Story 11 - Happ subscriptions (Priority: P3)

**Goal**: Subscription URL → profiles, info headers, scheduled refresh. Depends on US10.

**Independent Test**: quickstart Q11: four links (one unsupported) give three profiles and one reported link; a changed subscription updates profiles in place.

### Tests for User Story 11

- [X] T102 [P] [US11] Write failing tests in `internal/subscription/parse_test.go`: body as base64 (std and URL, padded or not) or plain lines; `profile-title` plain and `base64:`-prefixed; `profile-update-interval` in hours (default 24, minimum 1); `subscription-userinfo` `upload=..; download=..; total=..; expire=..`; unsupported links reported with the parser's reason; `happ://crypt` rejected with "encrypted Happ links are not supported"; body over 1 MiB rejected
- [X] T103 [P] [US11] Write failing tests in `internal/subscription/sync_test.go`: profiles matched by protocol, server, port and SHA-256 of the user id/password; a match keeps name edits, policy and kill switch and takes the new settings; new links add profiles; missing links remove profiles, except the connected one, which is removed after disconnect
- [X] T104 [P] [US11] Write failing tests in `internal/subscription/fetch_test.go` with `httptest`: only `https://` accepted; 15 s timeout; non-200 gives `SUBSCRIPTION_FETCH_FAILED` with the status; User-Agent `CustomVPNClient/<version>`

### Implementation for User Story 11

- [X] T105 [US11] Implement `internal/subscription/parse.go`, `sync.go` and `fetch.go` until T102-T104 pass; store subscriptions in a `subscriptions` document via `internal/store/store.go` and URLs in `store.Secrets`; add `SubscriptionID` to `internal/profile/profile.go`
- [X] T106 [US11] Add the refresh scheduler for user-added subscriptions in `cmd/vpnsvc/wiring.go` (per-subscription interval, retry after 1 h on failure, no requests when there are no subscriptions)
- [X] T107 [US11] Write failing contract tests in `tests/contract/ipc_subscription_test.go` for `subscription.add|list|refresh|delete` and the `subscription.updated` event, then implement `internal/ipc/handlers_subscription.go`
- [X] T108 [US11] Add a Subscriptions section to `frontend/src/views/Profiles.tsx` (title, used/total traffic, expiry, last refresh, rejected links with reasons, refresh, delete with "also delete its profiles"); bindings in `cmd/vpnui/service.go` and `frontend/src/api.ts`
  - *Status (T102-T108):* package `internal/subscription`: `Parse` (base64 or plain body, `#` lines and lines without `://` skipped, rejected links named by their fragment or line number, never shown whole; a body with no link at all is refused, so Clash and sing-box formats give a clear error), `Fetch` (https only, also after redirects; errors never quote the URL), `Service` (add, list, refresh, delete, `Due`, `Reap`; subscriptions in the `subscriptions` document, URLs in the secret store). Matching key: protocol, server:port and SHA-256 over the secrets; the stored name is kept on update (so a renamed profile keeps its name, and a provider's rename does not show). `profile.Repo.ApplySubscription` stores a refresh in one save. A connected profile that left the list is kept in `pendingRemoval` and removed when the session reports Disconnected; a refresh does not reconnect a connected profile. Delete with profiles keeps the connected one as an ordinary profile. Scheduler: first check a minute after the service starts, then every minute; a failure is retried after an hour. Backup restore drops `subscriptionId` (subscriptions are not in a backup). GUI: `Subscriptions` section under the import sheet on Profiles (checked in the mock, en and ru); the GUI's single pipe connection waits up to 15 s while a subscription is fetched
- [X] T109 [US11] Write `tests/lab/run-subscription.ps1` against the user's test subscription URL (kept in the lab folder), run Q11 and record results
  - *Status:* VM run 2026-12-07 00:56: add (title, 12 h interval, traffic, expiry, one VLESS profile, http refused), URL hidden from `subscription.list`, connect and tunnel, refresh keeping ids, policy and kill switch, refresh while connected keeping the session, delete with profiles (none linked, subscription gone, 1 of 1 profiles deleted): all done. The last check was reported FAIL only because the script counted a one-item list with PowerShell 5.1 (`.Count` of a lone object is empty); fixed. Earlier runs aborted on script bugs and once on a VPN left on at the host (the script now checks for it)

---

## Phase 14: User Story 12 - Bypassed applications fall back to IPv4 (Priority: P2)

**Goal**: An application rule in blacklist mode works on a profile whose exit has IPv6 while the physical network has none. Added 2026-12-05 at the user's request: Spotify lost its connection with an app rule (`C:\Users\...\AppData\Roaming\Spotify\SpotifyLauncher.exe`) but worked with domain rules; League of Legends worked with an app rule. Cause: names are resolved by the Windows DNS client, not by the application, so a bypassed application gets AAAA answers from the VPN resolver; its IPv6 connection is accepted by the TUN and then fails on the physical network, so the application never falls back to IPv4. Domain rules already get A records only (`internal/engine/singbox/dns.go`).

**Independent Test**: quickstart Q12: OpenVPN profile with an IPv6 exit, blacklist with an app rule for a copy of `curl.exe`; `curl -6` to a dual-stack site fails within 2 s, plain `curl` to the same site succeeds and shows the own address.

### Specification and finished work

- [X] T118 [US12] Accept the quoted path that Explorer's "Copy as path" produces for an app rule: `normalizeAppPath` in `internal/rules/normalize.go` trims surrounding `"` (Windows file names never contain them); test case in `internal/rules/rule_test.go` (added 2026-12-05 at the user's request)
  - *Status:* unit tests pass; text import uses the same function
- [X] T119 [US12] Add User Story 12 (bypassed applications use IPv4 only; whole-folder scope reminder; quoted paths) with its functional requirements to `specs/003-post-v1-features/spec.md` and row Q12 to `specs/003-post-v1-features/quickstart.md`
  - *Status:* Done 2026-12-07: US12 with FR-028/FR-029 in spec.md, row Q12 in quickstart.md.

### Tests for User Story 12

- [X] T120 [P] [US12] Write failing tests in `internal/engine/singbox/route_blacklist_test.go`: blacklist plan with one app rule and an exit with `HasIPv6` gives the route rule `{"action": "reject", "ip_version": 6, "rule_set": ["cvpn-apps"]}` after `hijack-dns` and before the `bypass` route rule; `RuleSetFiles` returns `cvpn-apps.json` holding only the `process_path_regex` items (same regex as `appRegex`); no reject rule when the exit has no IPv6 (all IPv6 is already rejected), in whitelist mode, or in mode off; an IPv6 CIDR rule (`2001:db8::/32`) stays in `cvpn-route` and is still bypassed, not rejected; a plan without app rules still writes an empty `cvpn-apps.json` so a live edit only rewrites files; add a golden case `ovpn-blacklist-ipv6-app` in `internal/engine/singbox/compile_test.go`
  - *Status:* Done 2026-12-07: `TestBlacklistAppsIPv4Only`, `TestAppsRuleSetContent` in `route_blacklist_test.go`; `TestCompileStructure` tells the global IPv6 reject from the app one. No separate `ovpn-blacklist-ipv6-app` golden: the existing `ovpn-blacklist-ipv6` case compiles the corpus, which has app rules, so its golden now carries the rule; new golden `blacklist-corpus.cvpn-apps.json`.

### Implementation for User Story 12

- [X] T121 [US12] Implement until T120 passes: `AppSetTag = "cvpn-apps"` in `internal/engine/singbox/ruleset.go` (written by `RuleSetFiles`, deleted by `RemoveRuleSets`); in `internal/engine/singbox/route.go` `listRoute` gains the reject rule for blacklist mode when the exit has IPv6 (pass `x.HasIPv6` from `Compile` in `internal/engine/singbox/compile.go`); confirm in the pinned sing-box docs that `reject` with the default method answers TCP with RST and UDP with ICMP unreachable, so the application falls back at once; regenerate goldens with `go test ./internal/engine/singbox/ -update` and check `TestCompileAcceptedBySingBox` still passes
  - *Status:* Done 2026-12-07, with two changes against the plan above, from the pinned sing-box docs: the rule sits first, before `sniff` (a TUN connection rejected after sniffing was already accepted and is only closed, so the app would not fall back), and carries `no_drop: true` (otherwise sing-box drops instead of resetting after 50 rejects in 30 s, which brings the hang back). `cvpn-apps` is written in every list mode and referenced only in blacklist on an IPv6 exit. `TestCompileAcceptedBySingBox` and `TestRuleSetsMatchInSingBox` pass with the pinned 1.14.4.
- [X] T122 *(runs inside T157)* [US12] Lab: extend `tests/lab/run-us2.ps1` (app rule targets are copies of `curl.exe` under `C:\cvpn-us2`) with an IPv6 case on the OpenVPN lab profile: `curl.exe -6` to a dual-stack site fails within 2 s (4 s since T157: Windows resends a reset SYN), plain `curl.exe` succeeds and shows the own address, other traffic still shows the VPN address; bundle to `CustomVPNClient-lab\run\us2\`, run Q12, record results; then ask the user to retry Spotify with the app rule instead of domain rules
  - *Status:* Script done 2026-12-07: `run-us2.ps1` checks, when the exit answers IPv6, that `appcurl.exe -6` fails within 2 s and plain `appcurl.exe` to ifconfig.me shows the own address. Bundled with installer 0.3.4 in `run\release` (runs inside `run-t106.ps1`, T113); VM run and the Spotify retry pending.
- [X] T123 [P] [US12] Document app rules in `docs/user-guide.md`: a rule covers the exe's whole folder and subfolders (except under `C:\Windows` and first-level folders), quoted paths are accepted, bypassed applications use IPv4 only, and traffic a program sends through Windows services (`svchost.exe`: Store, BITS) is not matched by its exe rule
  - *Status:* Done 2026-12-07 in `docs/user-guide.md` (Rule kinds, IPv6) and `docs/user-guide.ru.md`.

**Checkpoint**: app rules in blacklist mode work on IPv6 exits; shippable in a 0.3.x patch.

---

## Phase 15: User Story 13 - The OpenVPN adapter exists only while connected (Priority: P2)

**Goal**: Nothing of the client stays in Network Connections while no VPN is connected. Everything is always installed (no protocol choice in the installer); the ovpn-dco driver is installed but creates no device, and `CustomVPNClient-OpenVPN` is created when an OpenVPN profile connects and deleted when the session ends, like the AmneziaWG and rules adapters. Added 2026-12-05 as "choose protocols at install"; changed 2026-12-07 by the user's decision: install everything, create the OpenVPN adapter on demand. The install checkboxes (T125-T134) and the self-heal notice of US14 (T135-T141) are dropped: a missing adapter is now the normal state.

**Independent Test**: quickstart Q13: after install or upgrade no `CustomVPNClient-OpenVPN` (and no `cvpn-ovpn`) exists; connecting an OpenVPN profile creates it and connects (connect time recorded against 0.3.2); disconnecting removes it; a service crash while connected leaves no adapter after the service restarts; with the driver package removed, connect fails with `DRIVER_MISSING` and a Repair hint.

### Specification and finished work

- [X] T124 [US13] Give the adapters names that say which program they belong to (added 2026-12-05 at the user's request): `CustomVPNClient-Rules` (sing-box TUN, `singbox.TunName`), `CustomVPNClient-OpenVPN` (`openvpn.DCOAdapter`), `CustomVPNClient-AmneziaWG` (`awg.TunnelName`); the 0.1.x service name `AmneziaWGTunnel$cvpn-awg` stays literal in `cmd/vpnsvc/wiring.go`; `vpnsvc install` deletes the pre-0.3.0 adapter `cvpn-ovpn` (`openvpn.OldDCOAdapter`), because a major upgrade skips the old uninstall; goldens, lab scripts, `docs/user-guide.md` and the `.wxs` comment updated
  - *Status:* unit tests pass; not yet run in the VM (`tests/lab/run-upgrade.ps1` must show no `cvpn-ovpn` after upgrade, covered by T134)
- [X] T125 *(dropped 2026-12-07: replaced by the on-demand adapter, T148-T154)* [US13] Add User Story 13 with functional requirements to `specs/003-post-v1-features/spec.md` and row Q13 to `specs/003-post-v1-features/quickstart.md`; run `/speckit-clarify` on: OpenVPN checked or unchecked on a fresh install; whether AmneziaWG can be unchecked at all (it installs nothing permanent); what an upgrade from 0.2.x selects (proposal: OpenVPN on, since it was installed)
  - *Decided 2026-12-05:* OpenVPN unchecked on a fresh install; AmneziaWG can be unchecked (its profiles then show "not installed" like OpenVPN's). Proposed, not yet confirmed: Install stays disabled until at least one protocol is checked. Upgrade from 0.2.x: no special handling, the app has no users yet; without a stored choice the bundle shows the fresh-install defaults
- [X] T126 *(dropped 2026-12-07: replaced by the on-demand adapter, T148-T154)* [US13] Write `specs/003-post-v1-features/contracts/installer-protocols.md`: Burn variable `SupportOpenVPN` (numeric, `bal:Overridable`), MSI property `OPENVPN`, registry values `HKLM\Software\CustomVPNClient\Installer` `OpenVPN` and `AmneziaWG` (DWORD 0/1, with MSI properties `OPENVPN` and `AMNEZIAWG`, written by the MSI, read by the bundle on Modify/upgrade and by the service), `vpnsvc install --openvpn=0|1`, the `protocols` field and the error code `PROTOCOL_NOT_INSTALLED`; add the IPC parts to `specs/003-post-v1-features/contracts/ipc-additions.md`

### Tests for User Story 13

- [X] T127 *(dropped 2026-12-07: replaced by the on-demand adapter, T148-T154)* [P] [US13] Write failing tests in `cmd/vpnsvc/install_test.go` for a pure decision function `openVPNSteps(want, driverInstalled, adapterPresent, oldAdapterPresent, otherDcoAdapters bool) []string`: want on gives install driver, delete `cvpn-ovpn` if present, create `CustomVPNClient-OpenVPN` if missing; want off with the adapter present gives delete adapter, then remove driver only when no other ovpn-dco adapter exists (002 FR-006); want off with nothing installed gives no steps
- [X] T128 *(dropped 2026-12-07: replaced by the on-demand adapter, T148-T154)* [P] [US13] Write failing contract tests in `tests/contract/` (new file `ipc_protocols_test.go`): the service reports the installed protocols (`["awg"]`, `["openvpn"]` or `["awg","openvpn"]`); `session.connect` with a profile whose protocol is not installed (OpenVPN or AmneziaWG) fails with `PROTOCOL_NOT_INSTALLED` and starts no engine

### Implementation for User Story 13

- [X] T129 *(dropped 2026-12-07: replaced by the on-demand adapter, T148-T154)* [US13] Implement `vpnsvc install --openvpn=0|1` until T127 passes: flag parsing in `cmd/vpnsvc/main.go`; `install` in `cmd/vpnsvc/install.go` runs the steps from `openVPNSteps`; move the adapter and driver removal out of `uninstall` into one function used by both
- [X] T130 *(dropped 2026-12-07: replaced by the on-demand adapter, T148-T154)* [US13] Installer: in `installer/Bundle.wxs` add variables `SupportOpenVPN` (default 0) and `SupportAmneziaWG` (default 1), a `util:RegistrySearch` that presets it from the registry value on Modify and upgrade, and `MsiProperty OPENVPN`; in `installer/theme.xml` add "AmneziaWG" and "OpenVPN" checkboxes with an explanation to the Install and Modify pages (text: OpenVPN needs the ovpn-dco network driver and a permanent network adapter "CustomVPNClient-OpenVPN"; it is listed in Network Connections and carries traffic only while an OpenVPN profile is connected; AmneziaWG and the rules adapter "CustomVPNClient-Rules" appear only while connected), and an "Apply changes" button on Modify that runs Repair; in `installer/CustomVPNClient.wxs` pass `install --openvpn=[OPENVPN]`, run `InstallService` also on repair (`NOT Installed OR REINSTALL`; install is idempotent), and write the registry value; check the layout at 100% and 150% scaling
- [X] T131 *(dropped 2026-12-07: replaced by the on-demand adapter, T148-T154)* [US13] Service: read the registry value in `cmd/vpnsvc/wiring.go`; the OpenVPN and AmneziaWG engines fail with `PROTOCOL_NOT_INSTALLED` (new code in `internal/engine/adapter.go`) when their value is 0; report `protocols` through IPC (`internal/ipc/`) until T128 passes
- [X] T132 *(dropped 2026-12-07: replaced by the on-demand adapter, T148-T154)* [US13] GUI: `protocols` and the error code in `frontend/src/api.ts`; on `frontend/src/views/Profiles.tsx` a profile whose protocol is not installed shows "OpenVPN is not installed" (or "AmneziaWG ...") with Connect disabled and the hint "Add it in Windows Settings > Apps > CustomVPNClient > Modify" (import stays allowed); the tray menu in `cmd/vpnui/tray.go` disables such profiles; strings through `t()` if US3 shipped
- [X] T133 *(dropped 2026-12-07: replaced by the on-demand adapter, T148-T154)* [P] [US13] Add a "Network adapters" section to `docs/user-guide.md`: what each of the three adapters is, when it exists, why the OpenVPN adapter is permanent (ovpn-dco adapters are devices created with `tapctl`, while Wintun adapters vanish with the process that made them), that it is safe to ignore, and how to add or remove OpenVPN with Modify
- [X] T134 *(dropped 2026-12-07: replaced by the on-demand adapter, T148-T154)* [US13] Lab: extend `tests/lab/run-installer.ps1` with (a) fresh install with `SupportOpenVPN=0`: no ovpn-dco driver package, no `CustomVPNClient-OpenVPN`, OpenVPN connect gives `PROTOCOL_NOT_INSTALLED`, AmneziaWG connects; (b) Modify to 1: adapter and driver present, OpenVPN connects; (c) Modify back to 0: adapter and driver gone; and `tests/lab/run-upgrade.ps1` with: after the upgrade `cvpn-ovpn` is gone; screenshots of the Install and Modify pages; bundle to `CustomVPNClient-lab\run\installer\`, run Q13, record results

### On-demand adapter (decided 2026-12-07)

- [X] T148 [US13] Add User Story 13 ("The OpenVPN adapter exists only while connected") with its functional requirements to `specs/003-post-v1-features/spec.md`: everything always installed, the driver installed without a device, the adapter created at connect and deleted when the session ends (not between reconnect attempts), deleted by recovery after a crash and by install on upgrade, `DRIVER_MISSING` when the driver package is gone; proxy protocols need nothing installed; record the dropped install choice and US14; row Q13 in `quickstart.md`
- [X] T149 [P] [US13] Write failing tests: `internal/session/manager_test.go` - an engine implementing a new optional `engine.Releaser` (`Release(ctx) error`, in `internal/engine/adapter.go`) is released once when the session ends (user disconnect, failed connect, auth rejected, switch to another profile), never between reconnect attempts, and once per engine on failover; `internal/engine/openvpn/adapter_test.go` - `Release` runs `tapctl delete CustomVPNClient-OpenVPN` only when the adapter is present and waits (bounded, 15 s) until `tapctl list` no longer shows it; `ensureAdapter` waits (bounded) until the created adapter is listed
- [X] T150 [US13] Implement until T149 passes: `engine.Releaser`; the manager keeps the last engine and calls `Release` from the session's end path; `openvpn.Adapter.Release`; log the adapter create and delete with their durations
- [X] T151 [US13] `vpnsvc install` in `cmd/vpnsvc/install.go` installs the ovpn-dco driver but creates no adapter, and deletes `CustomVPNClient-OpenVPN` and `cvpn-ovpn` when present (upgrade from 0.3.x and older); service start recovery (`RemoveStale` in `cmd/vpnsvc/`) deletes a left-over `CustomVPNClient-OpenVPN` when no session runs; uninstall keeps deleting the adapter and the driver as today; tests for the pure step decisions in `cmd/vpnsvc/install_test.go`
  - *Status:* Done 2026-12-07: install deletes the adapters before adding the driver (so an upgrade can remove the old package, T068); the MSI now runs `vpnsvc install` on Repair too (`NOT Installed OR REINSTALL`), so the DRIVER_MISSING hint works.
- [X] T152 [US13] Driver check (from dropped T138/T140): `DcoDriverInstalled(inf string) bool` in `internal/platform/windows/dcodriver.go` built on `findPublishedDriver` over `%windir%\INF` (content comparison, no localized `pnputil` output); the OpenVPN adapter fails with new code `DRIVER_MISSING` before `tapctl create` when it is false; `frontend/src/i18n.ts` and `cmd/vpnui/notify.go` map it to "The OpenVPN driver is missing. Repair the installation in Windows Settings > Apps > CustomVPNClient." (en, ru); tests with a temp INF folder
- [X] T153 [P] [US13] Add a "Network adapters" section to `docs/user-guide.md`: the three adapters (`CustomVPNClient-Rules`, `CustomVPNClient-AmneziaWG`, `CustomVPNClient-OpenVPN`) appear only while connected; the ovpn-dco driver stays installed and is removed with the program; proxy protocols need nothing extra; update the adapter line of the installer text if it mentions a permanent adapter
- [X] T154 [US13] Lab: extend `tests/lab/run-installer.ps1` (after install or upgrade: no `CustomVPNClient-OpenVPN`, no `cvpn-ovpn`, the ovpn-dco driver package present) and write `tests/lab/run-adapter.ps1` (OpenVPN connect creates the adapter, time to Connected over 5 connects compared with the 0.3.2 baseline from `failover`/`us1` logs; disconnect removes it; reconnect after a server block keeps it between attempts; kill `vpnsvc.exe` while connected, after the service restarts no adapter is left; driver package removed with `pnputil /delete-driver` gives `DRIVER_MISSING`, Repair restores it); bundle to `CustomVPNClient-lab\run\adapter\`, run Q13, record results
  - *Status:* Script written 2026-12-07 (`tests/lab/run-adapter.ps1`, `run-installer.ps1` checks); bundle `run\us7-13` with installer 0.3.3, orchestrator `run-us7-13.ps1`; VM run pending.
  - *Status:* VM run 2026-12-07 21:30: everything passed except the driver check, which the script skipped on a stale shared record; skip rule fixed, rerun `run-adapter.ps1` pending.
  - *Status:* Rerun 2026-12-07 22:15 passed, 0 failures, including the driver check: with the package deleted, connect fails with `DRIVER_MISSING` and creates no adapter; `setup /repair` puts the package back and OpenVPN connects.

**Checkpoint**: nothing of the client stays in Network Connections while no VPN is connected.

---

## Phase 16: User Story 14 - OpenVPN adapter restored on connect, with a notice (Priority: P2)

**Dropped 2026-12-07** (folded into US13: the adapter is created on every connect, so its reappearance needs no notice; the driver check moved to T152). **Goal**: If the user deletes `CustomVPNClient-OpenVPN` (or it was never created), connecting creates it again and tells the user why it reappeared. If the ovpn-dco driver itself is gone, connecting fails with an error that points to Modify or Repair. Added 2026-12-05 at the user's request. `ensureAdapter` in `internal/engine/openvpn/adapter.go` already recreates a missing adapter, silently.

**Independent Test**: quickstart Q14: delete the adapter, connect an OpenVPN profile: it connects, the adapter is back, a notification explains it; remove the driver package: connect fails with `DRIVER_MISSING` and the repair hint; Repair restores both.

### Specification

- [X] T135 *(dropped 2026-12-07: replaced by the on-demand adapter, T148-T154)* [US14] Add User Story 14 with functional requirements to `specs/003-post-v1-features/spec.md` and row Q14 to `specs/003-post-v1-features/quickstart.md`; run `/speckit-clarify` on whether the notice shows when notifications are muted
  - *Decided 2026-12-05:* no; with `muteNotifications` on, the recreation is only logged and shown inline on Status

### Tests for User Story 14

- [X] T136 *(dropped 2026-12-07: replaced by the on-demand adapter, T148-T154)* [P] [US14] Write failing tests in `internal/engine/openvpn/adapter_test.go`: adapter missing gives `tapctl create`, a wait until `tapctl list` shows it (bounded, 15 s like `cmd/vpnsvc/install.go`) and a "recreated" result from `Start`; adapter present gives no create and no notice; driver missing (fake `DriverInstalled` returns false) gives engine error `DRIVER_MISSING` whose message names Modify/Repair, and `tapctl` is never called
- [X] T137 *(dropped 2026-12-07: replaced by the on-demand adapter, T148-T154)* [P] [US14] Write failing tests in `cmd/vpnui/notify_test.go` for the notice: an `ADAPTER_RECREATED` notice gives the notification "Network adapter restored" with the body naming `CustomVPNClient-OpenVPN` and why OpenVPN needs it; behaviour with `muteNotifications` as decided in T135; and a contract test in `tests/contract/` that the `session.notice` event reaches an IPC subscriber

### Implementation for User Story 14

- [X] T138 *(dropped 2026-12-07: replaced by the on-demand adapter, T148-T154)* [US14] Driver check: `DcoDriverInstalled(inf string) bool` in `internal/platform/windows/dcodriver.go` built on `findPublishedDriver` over `%windir%\INF` (content comparison, no localized `pnputil` output); `DRIVER_MISSING` in `internal/engine/adapter.go`; the OpenVPN `Adapter` gets `DriverInstalled func() bool` wired in `cmd/vpnsvc/wiring.go`; `ensureAdapter` waits for the new adapter; until T136 passes
- [X] T139 *(dropped 2026-12-07: replaced by the on-demand adapter, T148-T154)* [US14] Notice path: the OpenVPN adapter reports the recreation to the session manager (`internal/session/manager.go`), which logs it and emits the IPC event `session.notice {code: "ADAPTER_RECREATED", adapter}`; register the event in `internal/ipc/` and document it in `specs/003-post-v1-features/contracts/ipc-additions.md`
- [X] T140 *(dropped 2026-12-07: replaced by the on-demand adapter, T148-T154)* [US14] GUI: `cmd/vpnui/notify.go` shows the notice until T137 passes; `frontend/src/views/Status.tsx` shows the same text inline once, and maps `DRIVER_MISSING` to "The OpenVPN driver is missing. Repair the installation: Windows Settings > Apps > CustomVPNClient > Modify > Repair"; types in `frontend/src/api.ts`; strings through `t()` if US3 shipped
- [X] T141 *(dropped 2026-12-07: replaced by the on-demand adapter, T148-T154)* [US14] Lab: write `tests/lab/run-adapter.ps1`: delete `CustomVPNClient-OpenVPN` with the installed `tapctl.exe delete`, connect the OpenVPN lab profile, check the adapter is back, the notice is in `vpnsvc.log` and the toast is in the Action Center history; then delete the adapter and the driver package (`pnputil /delete-driver oemNN.inf /uninstall /force`), connect, check `DRIVER_MISSING`; run Repair and connect again; bundle to `CustomVPNClient-lab\run\adapter\`, run Q14, record results

**Checkpoint**: a deleted adapter never breaks OpenVPN silently.

---

## Phase 17: Polish and cross-cutting

- [X] T110 [P] Update `docs/user-guide.md` for every shipped story and, if US3 shipped, add `docs/user-guide.ru.md`
  - *Status:* Done 2026-12-07: English guide checked against every shipped story (intro with proxy protocols, stale 0.1 note removed, US12 text); `docs/user-guide.ru.md` added (button names from `i18n.ts`); hint strings now name `hy2://`.
- [X] T111 [P] Update the feature list and requirements in `README.md`
  - *Status:* Done 2026-12-07: README rewritten for the public repository (features, requirements, install, how it works, build, release, licence).
- [X] T112 Mark the corresponding bullets in `specs/001-vpn-split-tunnel-client/tasks.md` "Deferred after v1" as moved to this feature (one line each)
  - *Status:* Done 2026-12-07: four bullets marked as moved to 003.
- [X] T113 *(replaced by T157)* Build the installer with `installer/build.ps1 -Version 0.3.x`, run the full regression `tests/lab/run-t106.ps1` in the VM, and record results in `specs/003-post-v1-features/quickstart.md`
  - *Status:* Installer 0.3.4 built 2026-12-07 and bundled with the lab scripts in `CustomVPNClient-lab\run\release` (orchestrator `run-t106.ps1`, which also runs Q12 in `run-us2.ps1`); VM run pending.
- [X] T114 Run `/speckit-analyze` on this feature and `tools/check.ps1` before each release (without `-Race`: the user decided 2026-12-07 not to install gcc for releases; T070 ran it once)
  - *Status:* Done for 0.3.4 (2026-12-07): `tools/check.ps1` passed (now also checks the licence notices); `/speckit-analyze` found no critical issue, only stale wording in plan.md and spec.md (QR leftovers, D9 ICMP permit, Settings entity) and the `-Race` line under Implementation Strategy.

- [X] T155 Licences for the public repository (added 2026-12-07 at the user's request: the repository goes public). The client is GPL-3.0-or-later (user's decision), with a GPL-3.0 section 7 permission to combine it with the proprietary `wintun.dll`; `LICENSE` at the root; `tools/notices` writes `licenses/THIRD-PARTY-NOTICES.txt` from the Go modules linked into both executables (GOOS=windows), the Go standard library and the bundled npm packages, and `tools/check.ps1` fails when it is stale; the three single-module licence files it replaces are gone; `licenses/README.txt` and `SOURCE-OFFER.txt` cover the client's own source; `build-installer.bat` installs the WiX Util extension the build needs
  - *Status:* Done 2026-12-07. The git history was scanned for the lab servers' addresses, keys, proxy links and the subscription URL: none found (only public resolvers). Open for the user: the project name (the user wants a better one before publishing), the repository URL (`releaseRepo`, T061), and the author e-mail in the commit metadata
- [X] T156 Rename the client to Splitway (user decision 2026-12-07; the old name read as dull). Everything the user or Windows sees: product, window and tray, service `Splitway`, pipe `\\.\pipe\Splitway`, `%ProgramFiles%\Splitway`, `%ProgramData%\Splitway`, adapters `Splitway-Rules`, `Splitway-AmneziaWG`, `Splitway-OpenVPN`, registry keys, logon entry, toast app id, `SplitwaySetup.exe`, `installer/Splitway.wxs` and `.ico`, User-Agent `Splitway/<version>`, backup files `.splitway-backup`; the Go module becomes `splitway`. New upgrade codes for the MSI and the bundle, and a launch condition that stops setup while CustomVPNClient (old upgrade code) is installed, so the two never run side by side. Kept: executable names `vpnsvc.exe`/`vpnui.exe`, WFP provider and sublayer GUIDs, internal `cvpn-*` rule-set and file names, the backup format id (old `.cvpnbackup` files still open, the open dialog lists them). Earlier entries in this file and in quickstart.md keep the old names as history
  - *Status:* Done in code 2026-12-07: `go test ./...`, lint, typecheck pass; checked in the VM by T157 (the block, removing CustomVPNClient, installing Splitway)
- [X] T157 Final lab check `tests/lab/run-final.ps1` (user request 2026-12-07): one orchestrator over every lab run (T106 runs V1-V13 with Q12, US13 adapter, US7 MTU, US8 failover, US10 proxy, US11 subscription, US9 backup, V14/V15) plus the rename checks (setup refuses while CustomVPNClient is installed; its removal leaves no service, adapter, logon entry or files) and a new `tests/lab/run-idle.ps1` for SC-004 (no endpoint of the client's processes, WebView2 included, other than loopback while idle; 20 minutes instead of 24 hours); bundle `CustomVPNClient-lab\run\final`, run, record results in quickstart.md. Replaces T113 and T122 as the release run
  - *Status:* Done 2026-12-08: two full runs, then a targeted rerun with 0.4.2, all passed; the fixes they led to (Q12 limit, WebView2 background networking, subscription keep-alive, Wintun create retry, DNS cache flush) and the results are in quickstart.md (Final). The user checked V12 (on a real machine) and Q1; Q2 found no theme setting (the app follows Windows), wanted with the design work

---

## Phase 18: User requests after the US8-US11 lab run (added 2026-12-06)

- [ ] T143 [US2] Redesign the Profiles tab (with the impeccable skill, as in US2) in `frontend/src/views/Profiles.tsx`, `frontend/src/views/Subscriptions.tsx` and `frontend/src/styles.css`. Problems the user found: subscriptions sit in a separate list under the profiles, and a profile row has Connect but no Disconnect. Done when: the connected (or connecting) profile's row offers Disconnect (Cancel while connecting) and the other rows offer Connect; subscription profiles are grouped under their subscription's header (title, traffic, expiry, last update, refresh and delete), with ordinary profiles in their own group; import, latency and the backup-profile choice (US8) stay reachable; strings through `t()` in en and ru; checked in the dev mock in both languages with no console errors
- [X] T144 [US4] Remove QR import (the user's call: QR codes are a phone workflow). Delete `cmd/vpnui/qr.go`, `qr_test.go`, `qrclip.go`, `qrclip_test.go`, the `ImportQR`/`PasteQR` bindings, the "Import from QR image" and "Paste QR image" buttons and the picture path of Ctrl+V in `Profiles.tsx`, the QR error codes and strings in `i18n.ts`, the mock methods, and the gozxing dependency (`go mod tidy`). Keep text import from the clipboard and the clipboard offer banner. Mark US4 scenarios 1, 2 and 5, FR-007 and SC-002 as removed in `spec.md`, drop gozxing from the dependency table in `plan.md`, and update `docs/user-guide.md` and quickstart Q4
- [X] T145 [US10] Support Hysteria2 share links (`hysteria2://` and `hy2://`) as a sing-box `hysteria2` outbound, the same way as the other proxy protocols. Move them from the rejected list to the accepted schemes in `contracts/sharelinks.md`: password (secret), `sni`, `insecure`, `alpn`, `obfs=salamander` with `obfs-password` (secret); port ranges (`mport`) and unknown `obfs` values are rejected with a clear message. Add `profile.Hysteria2` (`IsProxy`, `protocolLabel` in `api.ts`), valid and invalid samples with goldens in `tests/testdata/sharelinks/`, outbound goldens accepted by `sing-box check`, subscription support (US11 takes it automatically), and a Hysteria2 line in `<lab>/proxy-links.txt` for `run-proxy.ps1`. Hysteria v1 (`hysteria://`) stays rejected unless the user asks for it
  - *Status:* Done in code 2026-12-07: parser, outbound, goldens accepted by `sing-box check`, subscriptions take it. `pinSHA256` is rejected too (sing-box pins the public key, not the certificate hash). The live line in `<lab>\proxy-links.txt` must come from the user (no Hysteria2 server in the lab yet).
  - *Status:* Live check 2026-12-07: the user connected a Hysteria2 link on their own server, works.
- [X] T146 [US8] Measure real delay instead of ping (user request 2026-12-06: ping does not show the delay of a proxy connection; Happ desktop publishes no source, so done like Xray and sing-box clients): `singbox.Tester` starts a throwaway pinned sing-box with the targets as outbounds and its Clash API on loopback behind a random secret, and asks one URL test each (`www.gstatic.com/generate_204`, 3 s); proxy profiles are tested through their outbound bound to the physical adapter (`windows.DefaultInterface`), the connected profile through its tunnel adapter, AmneziaWG and OpenVPN profiles not connected keep ICMP (shown as "ping N ms"); `profile.latency` results gain `via`; the ICMP probe permit loses its `vpnsvc.exe` condition (T084 defect). Tests: `internal/engine/singbox/urltest_test.go` (config, a run of the pinned binary against a local server), `internal/session/latency_test.go` (`TestLatencyRealDelay`), `wfp/plan_test.go`; FR-017, ipc-additions and the user guide updated. Lab: `run-failover.ps1` now expects the connected profile to answer through the tunnel and every profile to answer. Passed in the VM on 0.3.2 (2026-12-07): disconnected the proxy profiles measured about 130 ms via proxy and the AmneziaWG/OpenVPN ones about 48 ms by ping; connected, the connected profile 244 ms through its tunnel, the proxies the same about 130 ms (so not through the tunnel), and the server routed outside the tunnel answered ping
- [X] T147 [US8] Remove "Connect fastest" (user request 2026-12-06: it compared ping of AmneziaWG/OpenVPN with the real delay of proxies): button, `connectFastest` and its strings in `Profiles.tsx` and `i18n.ts`; US8 scenario 2 marked removed in `spec.md`, quickstart Q8 and the user guide updated

---

## Dependencies and Execution Order

### Phase dependencies

- Phase 1 (Setup): none; T001 gates US4, T002 gates US1 notifications, T003 gates every story that adds IPC
- Phase 2 (Foundational): after Phase 1; blocks every story
- Phases 3-16: after Phase 2, in any order except the story dependencies below
- Phase 17: after the stories you ship

### User story dependencies

- **US1 Tray**: Phase 2 only. MVP
- **US2 Redesign**: Phase 2 only; best before US3-US11 so their screens are built in the new style
- **US3 Russian**: after US2 (same frontend files); tray strings after US1
- **US4 QR/clipboard**: Phase 2 and T001
- **US5 Presets**: Phase 2; the optional update (T055) needs T061 (`releaseRepo`)
- **US6 Update check**: Phase 2; shipping needs T061 (user creates the GitHub repository)
- **US7 Reliability**: none
- **US8 Latency/failover**: Phase 2; failover notification uses T016 if US1 shipped
- **US9 Backup**: Phase 2
- **US10 Proxy protocols**: Phase 2; lab run needs proxy links from the user
- **US11 Subscriptions**: after US10; lab run needs a test subscription from the user
- **US12 App rules on IPv6 exits**: none; lab run needs the OpenVPN lab profile with an IPv6 exit
- **US13 On-demand OpenVPN adapter**: no dependency on other stories; US14 dropped (folded into US13)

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

# US12-US13 tests: different packages
T120 route_blacklist_test.go | T149 manager_test.go + openvpn adapter_test.go

# Across stories (different files): US4, US7 and US9 can run in parallel after Phase 2; US12 and US13 can run in parallel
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

5. US12 app rules on IPv6 exits and US13 on-demand OpenVPN adapter: next 0.3.x patch

Each release: `tools/check.ps1` (without `-Race`, see T114), installer build, the final lab check `tests/lab/run-final.ps1` in the VM (T157).

### Blocked on the user

- T019 and every lab run: running bundles in the VM
- T021: approving the design direction
- T050: reviewing the preset domain lists
- T061: creating the GitHub repository and the release process
- T101, T109: proxy links and a test subscription
- T122, T154: lab runs; T122 also retrying Spotify with an app rule
