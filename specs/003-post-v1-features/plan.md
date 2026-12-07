# Implementation Plan: Post-v1 Features

**Branch**: `master` (no feature branch; folder `003-post-v1-features`) | **Date**: 2026-12-04 | **Spec**: [spec.md](spec.md)

**Input**: Feature specification from `specs/003-post-v1-features/spec.md`

## Summary

Eleven independent stories on top of client 0.2.11, later joined by US12 (bypassed applications fall back to IPv4) and US13 (on-demand OpenVPN adapter); US4 lost its QR part (T144). The GUI side (tray, redesign, Russian, clipboard import, update check) lives in `cmd/vpnui` and `frontend/`; the service side (presets, failover, latency, backup, proxy protocols, subscriptions, MTU) lives in `internal/` behind new typed IPC methods. No story changes the routing engine except User Story 10, which uses the existing `engine.Exit.Outbound` path that `singbox.Compile` already supports. Each story starts with `/speckit-clarify` for its open points (listed under Decisions) and ends with a lab run where it touches the network.

## Technical Context

**Language/Version**: Go 1.26 (service, GUI backend), TypeScript 5.9 + React 19 (GUI)

**Primary Dependencies**: as 002, plus:

| Dependency | Role | Licence | Maintenance | Status |
|------------|------|---------|-------------|--------|
| `golang.org/x/crypto/argon2` (already indirect, becomes direct) | Backup key derivation (US9) | BSD-3-Clause | Go team | known |
| Wails v3 `pkg/services/notifications` (in the existing wails module; pulls `git.sr.ht/~jackmordaunt/go-toast/v2`, MIT) | Windows notifications (US1) | MIT | Wails | checked in T002 (2026-12-05): spike `spikes/s6-notify` showed a toast from an unpackaged exe; it reached the Action Center history for its AppUserModelID |
| sing-box 1.14.4 (pinned, unchanged) | VLESS/VMess/Trojan/SS outbounds (US10) | GPL-3.0-or-later, separate process | unchanged | known |

No other additions. AES-256-GCM comes from the standard library.

**Storage**: `%ProgramData%\Splitway` (unchanged layout). Documents gain fields (settings, profiles, rule lists, see spec Key Entities); `schemaVersion` bumps where a field changes meaning. New document `subscriptions`; subscription URLs in the DPAPI secret store.

**Testing**: `go test ./...` (unit, contract, integration with the fake engine); `npm run typecheck`; lab VM runs per story under `tests/lab/` (see memory "Lab VM workflow").

**Target Platform**: Windows 11 x64.

**Performance Goals**: spec SC-001..SC-008.

**Constraints**: GUI unprivileged; service validates every request; no network calls the user did not configure (Constitution VI); test-first for parsing, rule and filter planning (Constitution IV).

## Decisions (resolve open points with `/speckit-clarify` before the story starts)

- **D1 Tray (US1)**: tray logic is a pure function `trayModel(link, status, profiles, lang) -> menu model` in `cmd/vpnui/tray.go`, rendered by a thin Wails adapter; the VPN service in `cmd/vpnui/service.go` already receives every service event and keeps a status cache for it. Icons: four states x light/dark PNG in `cmd/vpnui/icons/`. "Last profile" = `Settings.LastProfileID`. Notifications (T002): Wails `notifications` service, no tray-balloon fallback. It registers an AppUserModelID and a COM activator (`HKCU\Software\Classes\AppUserModelId\<app name>`, `HKCU\Software\Classes\CLSID\{guid}`) on first start, so a click on a toast can start `vpnui.exe` with an argument; the GUI ignores unknown arguments. The toast icon comes from the exe's icon resource 3, which `tools/mkicon` already writes.
- **D2 Redesign (US2)**: run the `impeccable` skill on `frontend/`; it produces the direction, a comp, the build, and `DESIGN.md` at the repository root. Behaviour and `api.ts` stay unchanged. Done before US3 so string length is designed in.
- **D3 Russian (US3)**: no i18n library. `frontend/src/i18n.ts` holds `en` and `ru: Record<keyof typeof en, string>`, so `tsc` fails on a missing key (FR-005). Tray and notification strings in `cmd/vpnui/i18n.go` with a Go test that both maps have the same keys. Service messages stay English; the GUI maps known codes.
- **D4 QR/clipboard (US4)**: QR import removed 2026-12-07 (T144, with the gozxing dependency); clipboard text via the Wails clipboard API; "looks like a profile" = starts with `vpn://`, or contains `[Interface]`, or a `client`/`remote` line; the dismissed content is remembered as a SHA-256 in memory only.
- **D5 Presets (US5)**: files `rules/presets/<id>.txt` with a header (`# id:`, `# name:`, `# mode:`, `# version:`, `# source:`), embedded with `go:embed` in package `internal/rules/presets`. Apply = remove rules whose `source` equals the preset id, add the preset's rules with `source` set, skip duplicates of user rules, validate the list (MaxRules 5000). Initial presets: `ru-direct` (Russian services by domain), `ru-ip` (Russian IPv4 ranges, aggregated), `blocked-in-ru` (for whitelist). Decision after T052 (2026-12-06): `ru-ip` has 8,698 prefixes, so the limit splits: `MaxRules` 5,000 counts the user's own rules (no `source`), `MaxListRules` 20,000 caps the whole list with preset rules. Measured with 20,000 rules: `BuildPlan` 3 ms, rule-set write 6 ms (541 KB file), sing-box loads and matches it in under 0.35 s; a browsing check in the lab was dropped by the user (T056). Preset files live in `rules/presets` (package `presets`); headers may add `# name-ru:` and `# description-ru:`. Generator: `tools/presets` (Go) from public sources named in each header. Optional updates: GUI fetches `rules/presets/index.json` and changed files from `https://raw.githubusercontent.com/<owner>/<repo>/master/`, the service validates and stores them in `%ProgramData%\Splitway\presets\`, newer than the embedded version wins.
- **D6 Update check (US6)**: in the GUI (`cmd/vpnui/update.go`), `GET https://api.github.com/repos/<owner>/<repo>/releases/latest`, tag `vX.Y.Z` compared with `clientVersion` by semver; constant `releaseRepo` empty = feature off (the repository has no remote yet, open point). Choice and skipped version stored in service settings.
- **D7 MTU (US7)**: pure `awg.TunnelMTU(linkMTU int, endpointIPv6 bool) int` = linkMTU - 80/60, clamped 1280-1420; link MTU from the interface that routes to the endpoint (`GetBestInterfaceEx` + `GetIpInterfaceEntry`), read in `Prepare`; explicit `MTU` wins.
- **D8 DHCP permit (US7)**: add `AppPath: C:\Windows\System32\svchost.exe` to both DHCP permits in `wfp.Plan` (the DHCP client runs in svchost; narrowing to the Dhcp service SID is a later step if `wf` supports it).
- **D9 Latency and failover (US8)**: `profile.latency` IPC method, real delay through a throwaway sing-box for proxy profiles and the connected profile, ICMP echo via `IcmpSendEcho2`/`Icmp6SendEcho2` from the service for the others, 3 probes, 1 s timeout each, all profiles in parallel (changed by T146). `wfp.Input.ProbeTargets` adds permits for ICMP echo to the profiles' server addresses only, from any program: echo requests sent with IcmpSendEcho2 did not match an application condition (FR-017, T084; leak test covers it). Failover lives in `session.Manager.run`: after the third failed attempt of the current profile, if it has `failoverProfileId`, continue the loop with that profile; a visited set stops cycles (spec US8 scenario 5).
- **D10 Backup (US9)**: service methods `backup.export {password}` -> base64 file content and `backup.import {content, password, mode}`; format in `contracts/backup-format.md` (written in T0xx). Argon2id t=3, m=64 MiB, p=4; AES-256-GCM, 12-byte nonce; header authenticated as AAD. IPC limit is 8 MiB (`ipc.MaxMessageSize`); the export refuses beyond 6 MiB with a clear message.
- **D11 Proxy protocols (US10)**: `internal/profile/sharelink.go` (pure, golden tests in `tests/testdata/sharelinks/`), adapter `internal/engine/singbox/proxy.go` that returns `engine.Exit{Outbound, DNS, ServerIPs}` with no process and no adapter; `wiring.go` maps the four protocols to it. The kill switch gets only sing-box as sidecar (empty engine sidecar is skipped, not a duplicate). Probe: exit DNS 1.1.1.1 through the outbound.
- **D12 Subscriptions (US11)**: package `internal/subscription` (fetch, decode base64 or plain, parse headers `profile-title` (plain or `base64:`), `profile-update-interval`, `subscription-userinfo`), HTTP client in the service with 15 s timeout and 1 MiB body limit, User-Agent `Splitway/<version>` (open point: some panels need a Happ-like UA). Refresh scheduler in the service, only for subscriptions the user added.

## Constitution Check

| Principle | How this feature complies | Status |
|-----------|---------------------------|--------|
| I. Proven cores, no custom crypto | Proxy protocols run in sing-box; backup uses AES-GCM (stdlib) and Argon2id (x/crypto), no own primitives | PASS |
| II. Adapter boundary | Proxy protocols are one adapter in `internal/engine/singbox`; the GUI only adds protocol labels | PASS |
| III. Fail-closed, protocol-independent | Failover keeps the kill switch across the switch; presets use the existing rule pipeline | PASS |
| IV. Test-first | Share links, presets, backup format, MTU formula, `wfp.Plan` changes, tray model, failover: tests first | PASS |
| V. Least privilege | Clipboard import and the update check stay in the GUI; the service takes only typed requests (no URLs from the GUI except a subscription URL the user typed, validated as https) | PASS |
| VI. Privacy, no unasked network calls | Update check, preset updates and subscriptions are opt-in; latency runs only on click | PASS |
| VII. Simplicity | No i18n or state library; presets reuse the rule format; no new dependency for QR (removed in T144) | PASS |

## Project Structure

### Documentation (this feature)

```text
specs/003-post-v1-features/
├── spec.md
├── plan.md
├── tasks.md
└── contracts/            # written by the tasks that need them
    ├── ipc-additions.md  # new IPC methods and events
    ├── backup-format.md
    └── sharelinks.md
```

### Source Code (touched or added)

```text
cmd/vpnui/            tray.go, i18n.go, clipboard.go, update.go, notify.go (+ tests); main.go, service.go changed
cmd/vpnsvc/           wiring.go (proxy adapter, presets, backup, subscriptions)
frontend/src/         i18n.ts, styles.css, App.tsx, api.ts, views/* (redesign, language, clipboard, presets, latency, backup, subscriptions)
internal/rules/       rule.go (Rule.Source), presets/ (embed + apply)
internal/policy/      repo.go (apply preset)
internal/session/     manager.go (failover), latency.go
internal/engine/awg/  mtu.go
internal/engine/singbox/ proxy.go
internal/platform/windows/ icmp.go, wfp/plan.go (DHCP app, ProbeTargets), dcodriver.go
internal/profile/     sharelink.go, profile.go (new fields)
internal/backup/      new package
internal/subscription/ new package
internal/ipc/         handlers_presets.go, handlers_backup.go, handlers_subscription.go, handlers_profile.go
internal/store/       settings.go (new fields)
rules/presets/        *.txt, index.json
tools/presets/        generator
tools/check.ps1       typecheck, -Race
tests/contract/       one file per new IPC area
tests/lab/            run-tray.ps1 (manual checklist), run-mtu.ps1, run-failover.ps1, run-proxy.ps1, run-subscription.ps1, run-speed.ps1 (exists)
```

**Structure Decision**: unchanged repository layout; two new internal packages (`backup`, `subscription`) because neither fits an existing package's responsibility.

## Complexity Tracking

| Violation | Why needed | Simpler alternative rejected because |
|-----------|------------|--------------------------------------|
| Extra kill-switch permit for ICMP echo to known profile servers (US8; any program, see D9) | Latency of other servers while connected | Measuring only while disconnected hides the number exactly when the user wants to switch |
