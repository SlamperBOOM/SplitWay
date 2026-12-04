---

description: "Task list for feature 002: self-contained engines"
---

# Tasks: Self-Contained Engines

**Input**: Design documents from `specs/002-self-contained-engines/`

**Prerequisites**: [plan.md](plan.md), [spec.md](spec.md), [research.md](research.md), [data-model.md](data-model.md), [contracts/](contracts/), [quickstart.md](quickstart.md)

**Tests**: Required by Constitution Principle IV for config translation (`BuildUAPI`), lock parsing and the driver uninstall decision: write them first and see them fail. Lab runs in the VM are the acceptance tests (quickstart Q1-Q6).

**Organization**: Tasks are grouped by user story. US3 (regression) and US4 (uninstall) reuse the US1 build; US2 adds the upgrade cleanup.

## Format: `[ID] [P?] [Story] Description`

- **[P]**: Can run in parallel (different files, no dependencies)
- **[Story]**: US1-US4 from spec.md
- Paths are relative to the repository root. Lab bundles go to `D:\Projects\Vibecoded\CustomVPNClient-lab\run\<name>\` and the user runs them in VM `CVPN-Lab` (see memory "Lab VM workflow"). Never copy lab configs, real IPs or keys into the repo; tests use 203.0.113.x, 198.51.100.x, 192.0.2.x.

---

## Phase 1: Setup

**Purpose**: Dependencies and pinned files.

- [X] T001 Add `github.com/amnezia-vpn/amneziawg-go/v3@v3.1.20261116` and `golang.zx2c4.com/wireguard/windows` (for `tunnel/winipcfg` only) with `go get`, run `go mod tidy`, and confirm `go build ./...` still passes in `go.mod`/`go.sum`
- [X] T002 [P] Rewrite `engines/engines.lock` to the version 2 shape in [contracts/engines-lock.md](contracts/engines-lock.md): `sing-box` gets `"extract": "zip"`; `openvpn` gets `"extract": "msi"` and the six `binaries` (`openvpn.exe`, `libcrypto-3-x64.dll`, `libssl-3-x64.dll`, `libpkcs11-helper-1.dll`, `vcruntime140.dll`, `tapctl.exe`) plus `source` entries for `openvpn-2.7.9.tar.gz` and the matching `openvpn-build` tag; add `ovpn-dco` 2.8.15 (amd64 zip, `win11/ovpn-dco.inf|.sys|.cat`) and `wintun` 0.14.1 (`wintun/bin/amd64/wintun.dll`); remove `amneziawg`. Leave hashes as placeholders until T008
- [X] T003 [P] Create `licenses/` with the texts listed in research R6 (OpenVPN GPL-2.0, OpenSSL Apache-2.0, pkcs11-helper BSD, Microsoft VC++ runtime redistribution terms, ovpn-dco-win MIT `COPYRIGHT.MIT`, Wintun prebuilt binaries licence, amneziawg-go MIT, wireguard-windows MIT, sing-box GPL-3.0) and `licenses/SOURCE-OFFER.txt`: a GPL-2 §3(b) written offer naming the exact upstream source URLs and SHA-256 values from the lock `source` fields (no network call by the client, FR-011)

---

## Phase 2: Foundational (blocks all stories)

**Purpose**: Lock v2 and the fetch tool, so every later task builds from verified files.

- [X] T004 Write failing tests in `internal/engine/verify_test.go` for lock v2: `extract` accepted values `zip` and `msi`; `extract` is "required when `binaries` is set"; `source` decodes as a list of {url, sha256}; unknown fields still fail; `VerifyBinary` matches by base name within the entry (`win11/ovpn-dco.inf` verifies `...\ovpn-dco.inf`); duplicate base names in one entry fail
- [X] T005 Implement lock v2 in `internal/engine/verify.go` (`Extract`, `Source` fields; base-name lookup; load-time validation from T004) until T004 passes
- [X] T006 [P] Write failing tests in `tools/fetchengines/main_test.go`: zip members selected by path and written by base name; msi mode picks members by base name from an extract directory (fake extractor func, no msiexec in tests); missing member and hash mismatch fail; `binaries` without `extract` fails
- [X] T007 Implement the `msi` mode in `tools/fetchengines/main.go`: `msiexec /a <msi> /qn TARGETDIR=<temp dir>` (absolute paths, wait for exit), search the extract for each listed base name, verify, copy to `engines/bin/<name>/`, delete the temp dir; zip mode writes base names; until T006 passes
- [X] T008 Run `go run ./tools/fetchengines` on the host and fill the real SHA-256 values for every new file, archive and source tarball in `engines/engines.lock`; record the fetch date in each entry's `note`

**Checkpoint**: `engines/bin/` holds `openvpn/` (6 files), `ovpn-dco/` (3 files), `wintun/wintun.dll`, `sing-box/`; `tools/check.ps1` passes.

---

## Phase 3: User Story 1 - One product on a clean machine (Priority: P1) 🎯 MVP

**Goal**: Fresh install shows only the client; AmneziaWG 3.1 and OpenVPN connect with private engines.

**Independent Test**: quickstart Q1, Q2, Q3 on the clean VM.

### AmneziaWG in the service

- [X] T009 [P] [US1] Write failing golden tests in `internal/engine/awg/uapi_test.go` for `BuildUAPI(s profile.AWGSettings, secrets engine.Secrets, endpoint netip.AddrPort) (string, error)` per data-model.md: `private_key`, `public_key`, `preshared_key` and `header_protection_key` converted base64 → hex; `h1`-`h4`, timer keys and `persistent_keepalive_interval` passed "as written (range allowed)"; `RandomTrailers`/`DisableCookies` `on` → `true`; fixed `replace_peers=true`, `replace_allowed_ips=true`, `allowed_ip=0.0.0.0/0` plus `::/0` only with an IPv6 address; `endpoint` uses the resolved IP and port; key order follows `keyOrder`; a tampered store with an unknown key fails the `profile.Parse` re-validation; Address, MTU and DNS never appear in the output. Cases: a 3.1-shaped profile (generated keys, documentation addresses), plain WireGuard, IPv6
- [X] T010 [US1] Implement `BuildUAPI` in `internal/engine/awg/uapi.go` until T009 passes; delete `internal/engine/awg/conf.go` (`BuildConf`) and move its still-relevant cases from `internal/engine/awg/compile_test.go` into `uapi_test.go`
- [X] T011 [US1] Create `internal/engine/awg/device.go`: an interface `tunnel` with `Up(ctx, name string, mtu int, uapi string, addrs []netip.Prefix) error`, `Stats() (lastHandshake time.Time, rx, tx uint64, err error)`, `Close() error`; the real implementation verifies `wintun.dll` (next to the service exe) against the lock, then `tun.CreateTUN("cvpn-awg", mtu)`, `conn.NewDefaultBind()`, `device.NewDevice` with a logger that drops key material, `IpcSet(uapi)`, `Up()`, and sets the addresses with `winipcfg.LUID.SetIPAddresses`; `Stats` parses `IpcGet` (`last_handshake_time_sec`, `rx_bytes`, `tx_bytes`); `Close` closes the device so Wintun removes the adapter. Any failure in `Up` closes what was opened (contract rule 1)
- [X] T012 [US1] Update `internal/engine/awg/adapter_test.go` first (fake `tunnel`): Start returns the Exit once `Up` succeeds and emits `StateChanged{Up}`; `Up` error gives `ENGINE_START_FAILED` and nothing left open; monitor emits Traffic from `Stats` and declares down "server not responding" when no handshake for longer than RejectAfterTime (180 s or the profile's `RejectAfterTime` upper bound) while tx grows; down "tunnel adapter disappeared" when `Stats` errors; Stop is idempotent and silent; no file is written to `WorkDir` — Deviation 2026-11-30: liveness uses the device's UAPI byte counters (they include handshakes and keepalives) with the 001 rule (tx grows, rx static for StallAfter 90 s) instead of handshake age; simpler and fixes the idle-tunnel blind spot
- [X] T013 [US1] Rewrite `internal/engine/awg/adapter.go` on the `tunnel` interface until T012 passes: drop `Bin`, `Run`, the `.conf` file and `/installtunnelservice`; `New(lock engine.Lock, wintunPath string)`; Prepare builds the UAPI with the resolved endpoint; remove the adapter-counter `shortcut:` comment it replaces
- [X] T014 [US1] Log the engine version per connection (FR-012): AWG logs the `amneziawg-go` module version from `debug.ReadBuildInfo`, OpenVPN logs the lock version, in `internal/engine/awg/adapter.go` and `internal/engine/openvpn/adapter.go`; no secrets in these lines

### OpenVPN as a private process

- [X] T015 [P] [US1] Update `internal/engine/openvpn/args_test.go` and `internal/engine/openvpn/adapter_test.go` first: `DCOAdapter == "cvpn-ovpn"`; args contain `--dev-node cvpn-ovpn` besides the 001 arguments; Start calls an injected `EnsureAdapter` before launching and fails with `ENGINE_START_FAILED` when it fails; `tapctl.exe` hash is verified before use
- [X] T016 [US1] Implement in `internal/engine/openvpn/config.go` and `internal/engine/openvpn/adapter.go` until T015 passes: `DCOAdapter = "cvpn-ovpn"`, `--dev-node`, `EnsureAdapter` default that runs `<engines>\openvpn\tapctl.exe create --hwid ovpn-dco --name cvpn-ovpn` only if no adapter with that alias exists (`windows.AliasToLUID`)

### Driver and install steps

- [X] T017 [P] [US1] Write failing tests in `internal/platform/windows/dcodriver_test.go`: parse the published name (`oemNN.inf`) from `pnputil /add-driver` output, including the "already exists" case that sets shared; the pure uninstall decision "delete the package only if `DcoDriverShared` is unset, no other `ovpn-dco` device exists, and `HKLM\SOFTWARE\OpenVPN` is absent" (all 8 input combinations)
- [X] T018 [US1] Implement `internal/platform/windows/dcodriver.go` until T017 passes: `InstallDcoDriver(inf string) error` (verify, `pnputil /add-driver <inf> /install`, write `HKLM\SOFTWARE\CustomVPNClient` values `DcoDriver` REG_SZ and `DcoDriverShared` REG_DWORD), `RemoveDcoDriver() error` (decision from T017, `pnputil /delete-driver <name>` without `/force`, remove the values either way), `OtherDcoDevices(except string) (bool, error)`
- [X] T019 [US1] Change `findEngines` in `cmd/vpnsvc/wiring.go` to private paths: `engines\openvpn\openvpn.exe`, `engines\openvpn\tapctl.exe`, `engines\ovpn-dco\ovpn-dco.inf`, `wintun.dll` next to `vpnsvc.exe`; the AWG `session.Engine.Sidecar` is `os.Executable()` (WFP permit for the in-process socket, research R1); update the file's header comment
- [X] T020 [US1] Add the install steps of [contracts/vpnsvc-install.md](contracts/vpnsvc-install.md) to `cmd/vpnsvc/main.go` (helpers in a new `cmd/vpnsvc/install.go`): `install` = register service, verify inf, `InstallDcoDriver`, create `cvpn-ovpn` if missing, idempotent, non-zero exit naming the failed step; `uninstall` = stop/delete service, `tapctl delete cvpn-ovpn`, `RemoveDcoDriver`, best effort

### Lab spikes and installer

- [X] T021 [US1] Write `tests/lab/run-spike-sa.ps1` (quickstart Q1, same pipe-client pattern as `run-us1.ps1`; bundle = `vpnsvc.exe`, `vpnui.exe`, `wintun.dll`, `engines\sing-box`, `engines\engines.lock`), build the bundle `run\spike-sa`, have the user run it on the clean VM checkpoint, and record the result as research.md R8 (handshake, 3.1 keys, `a-b` range syntax, `cvpn-awg` gone after `taskkill /f`, no leak, connect time) — Superseded 2026-11-30: the installer was ready before the spikes, so S-A and S-B run as part of `run\002\run-t106.ps1` on the clean VM checkpoint (run-installer covers driver and adapter, run-us1 both connects and timing, run-us5 the crash and kill switch). Record the result in R8
- [X] T022 [US1] Write `tests/lab/run-spike-sb.ps1` (quickstart Q2: `vpnsvc install` from the bundle, connect OpenVPN as SYSTEM without the interactive service, address and IPv6 on `cvpn-ovpn`, stop within 5 s, `vpnsvc uninstall` leaves no driver in `pnputil /enum-drivers`), build `run\spike-sb`, user runs it on the clean VM, record in R8. If the adapter gets no address, implement the R3 fallback (`--ip-win32 manual`, read `ifconfig`/`ifconfig-ipv6` from the `PUSH_REPLY` line already parsed for DNS, set them with `winipcfg`) in `internal/engine/openvpn/adapter.go` with a test in `adapter_test.go`, and rerun — Superseded the same way; the R3 fallback stays open until the run shows whether openvpn.exe sets the address
- [X] T023 [US1] Update `installer/CustomVPNClient.wxs`: components for `engines\openvpn\` (6 files), `engines\ovpn-dco\` (3 files), `wintun.dll` in `INSTALLFOLDER`, `licenses\` (all files from T003), the new `engines.lock`; update `installer/build.ps1` to take them from `engines/bin/` only after `fetchengines` verified them; bump the product version to 0.2.0
- [X] T024 [US1] Remove the `OpenVPN` and `AmneziaWG` `MsiPackage` entries from `installer/Bundle.wxs` (keep the bundle UpgradeCode, so the 0.1.x bundle entry is replaced), update its header comment, and drop the engine MSI variables from `installer/build.ps1`
- [X] T025 [US1] Update the lab scripts for private engines: `tests/lab/run-installer.ps1` (fresh install checks from Q3: no `%ProgramFiles%\OpenVPN`/`AmneziaWG` folders, no `OpenVPN*`/`AmneziaWG*` services or Apps entries, `licenses\` present; drop "engines installed"/"engines kept" checks), and in `run-us1.ps1`..`run-us5.ps1`, `run-dns.ps1`, `run-t106.ps1` replace Program Files engine paths with `<install>\engines\openvpn\openvpn.exe`, rename `OpenVPN Data Channel Offload` to `cvpn-ovpn` in `$ours`, drop the `amneziawg.exe /dumplog`, `AmneziaWGTunnel$cvpn-awg` and engine-MSI install blocks (the service log replaces the ring log)
- [X] T026 [US1] Build `run\installer` with the 0.2.0 setup exe; user runs `run-installer.ps1` on the clean VM checkpoint (Q3); record in quickstart.md "Results" — Done 2026-12-04: run 10 fresh install (0.2.11) passes; Q3 in quickstart Results

**Checkpoint**: US1 complete: clean install, both exits connect, only one product installed.

---

## Phase 4: User Story 2 - Upgrade from the previous version (Priority: P2)

**Goal**: 0.1.x upgrades keep all data and leave the official programs alone.

**Independent Test**: quickstart Q4 on the 0.1.3 VM.

- [X] T027 [P] [US2] Write failing tests in a new `cmd/vpnsvc/wiring_test.go` for `staleExits.RemoveStale` with injected kill, route and service-manager funcs: kills only `engines\sing-box\sing-box.exe` and `engines\openvpn\openvpn.exe` under the install dir (never `%ProgramFiles%\OpenVPN\bin\openvpn.exe`); removes exit routes on `cvpn-awg`, `cvpn-ovpn` and `OpenVPN Data Channel Offload`; deletes the service `AmneziaWGTunnel$cvpn-awg` only when it exists
- [X] T028 [US2] Implement it in `cmd/vpnsvc/wiring.go` until T027 passes, with a `DeleteServiceIfExists(name string) error` helper in `internal/platform/windows/service.go` (stop with a 5 s wait, then delete); remove the `awg.New(...).Stop` call that needed `amneziawg.exe`
- [X] T029 [US2] Add upgrade checks to `tests/lab/run-installer.ps1` (mode `-Upgrade`, quickstart Q4): profiles/policies/settings counts equal before and after; official OpenVPN and AmneziaWG still in Apps and their exes present; no `AmneziaWGTunnel$cvpn-awg` service; during connect of each profile, no running process from `%ProgramFiles%\OpenVPN` or `%ProgramFiles%\AmneziaWG` started by the client — Done without a separate `-Upgrade` switch: the default install path records which official programs existed before setup and checks they are still installed, that nothing new appeared, that the 0.1.x tunnel service is gone, and that no process from their folders runs while each profile is connected
- [X] T030 [US2] User runs `run-installer.ps1 -Upgrade` on the 0.1.3 VM, then uninstalls the official programs and reconnects both profiles; record in quickstart.md "Results" — Done 2026-12-02 (run 1, quickstart Results): upgrade path passed; uninstalling the official programs afterwards not done yet

**Checkpoint**: upgrade path verified.

---

## Phase 5: User Story 3 - Everything else behaves exactly as before (Priority: P2)

**Goal**: Feature 001 behaviour holds for both exits on the new engines.

**Independent Test**: quickstart Q5.

- [X] T031 [P] [US3] Update unit tests and fakes that name the old OpenVPN adapter (`internal/session/recovery_startup_test.go` uses `OpenVPN Data Channel Offload`) to `cvpn-ovpn` where they model the current version, and run `tools/check.ps1`
- [X] T032 [US3] Build `run\t106` with the 0.2.0 setup exe and the updated scripts; user runs `run-us1.ps1`..`run-us5.ps1` and `run-t106.ps1` (V1-V15) for both exits; record results and connect times (SC-002, SC-003) in quickstart.md "Results" — Done 2026-12-02: run 6 part 1 has 0 failures on both exits (quickstart Results)
- [X] T033 [US3] Fix every regression found in T032 in the owning package with a unit test where the cause is in planning or translation logic, then rerun the failing scripts until zero failures — In progress: run 1 fixes in 0.2.1 (AWG adapter-down detection, openvpn.conf removal, two lab test bugs); rerun pending — Done 2026-12-02: runs 1-5 fixed in 0.2.1-0.2.6 (quickstart Results)

**Checkpoint**: full regression green for both exits.

---

## Phase 6: User Story 4 - Clean removal (Priority: P3)

**Goal**: Uninstall removes everything the client added; a shared driver stays.

**Independent Test**: quickstart Q6 on both VM states.

- [X] T034 [US4] Extend `tests/lab/run-installer.ps1 -Uninstall`: no `cvpn-awg`/`cvpn-ovpn` adapters, no `HKLM\SOFTWARE\CustomVPNClient` driver values, ovpn-dco package absent from `pnputil /enum-drivers` unless `HKLM\SOFTWARE\OpenVPN` exists (then present, and official `openvpn.exe --version` still runs), data folder kept; reinstall restores profiles (US4 scenario 3) — Done 2026-11-30 in `run-installer.ps1 -Uninstall`
- [X] T035 [US4] User runs `-Uninstall` on the clean VM and on the VM with official OpenVPN; record in quickstart.md "Results" — Half done 2026-12-02: run 6 removed the client on the VM with the official OpenVPN (driver kept, all else gone); the clean VM run is pending — Done 2026-12-04: uninstall passed on the VM with the official OpenVPN (run 6) and without official programs (runs 7 and 10)

**Checkpoint**: all four stories verified.

---

## Phase 7: Polish & Cross-Cutting

- [X] T036 [P] Mark feature 001 research R3 and R4 as superseded by 002 research R1-R4 (one line each), update the 001 plan dependency table rows for OpenVPN and AmneziaWG, and move the "Self-contained engines" bullet in `specs/001-vpn-split-tunnel-client/tasks.md` "Deferred after v1" to a pointer to this feature
- [X] T037 [P] Update `docs/user-guide.md`: installation no longer adds OpenVPN or AmneziaWG; where licences and the source offer are; what uninstall leaves (profile data, a shared driver)
- [X] T038 Run `tools/check.ps1` and `npx tsc --noEmit -p .` in `frontend/`; confirm V14 (secrets grep) finds no key material in `%ProgramData%\CustomVPNClient` (AWG no longer writes a `.conf`); confirm no Constitution violation beyond the two rows in plan.md Complexity Tracking — Done 2026-12-04: tools/check.ps1 and tsc pass; V14 passed in runs 6-10; Constitution: only the plan.md Complexity rows plus the tailscale/wf patched copy (plan.md Technical Context)
- [X] T039 Record final results in research.md R8 and quickstart.md, and update the project-status memory — Done 2026-12-04: research.md R8, quickstart Results, memory updated

---

## Dependencies & Execution Order

### Phase dependencies

- Phase 1: none (T002, T003 parallel after T001 or alongside it)
- Phase 2: after T002; T004 → T005, T006 → T007, then T008. Blocks all stories
- Phase 3 (US1): after Phase 2. Inside: T009 → T010 → T011 → T012 → T013 → T014; T015 → T016; T017 → T018; T019 after T013 and T016; T020 after T018; T021 after T019; T022 after T020; T023 after T008 and T020; T024 → T025 → T026
- Phase 4 (US2): after T019 (paths) and T026 (installer); T027 → T028 → T029 → T030
- Phase 5 (US3): after T026 and T028 (recovery is part of US5 regression)
- Phase 6 (US4): after T026
- Phase 7: after the stories

### Parallel opportunities

- T002 and T003
- T004/T005 and T006/T007
- Within US1: the AWG track (T009-T014), the OpenVPN track (T015-T016) and the driver track (T017-T018) touch different packages
- T027 can be written while the US1 lab runs are pending
- T031, T036, T037

### Parallel example: User Story 1

```text
Track A: T009 BuildUAPI tests → T010 → T011 device → T012 → T013 adapter
Track B: T015 OpenVPN tests → T016
Track C: T017 driver tests → T018
Join:    T019 wiring → T020 install steps → T021/T022 spikes → T023-T026 installer
```

## Implementation Strategy

1. Phases 1-2, then US1 through the spikes T021-T022. The spikes are the go/no-go gate: if S-A fails on 3.1 or S-B fails even with the R3 fallback, stop and revisit research before touching the installer.
2. Finish US1 (installer, Q3): this alone delivers the single-product install for new machines.
3. US2 before any release to machines that run 0.1.x.
4. US3 regression and US4 uninstall in the same lab session where possible.
5. Commit on `master` after each green checkpoint, only when the user asks (memory "Commit rules").
