---

description: "Task list for VPN Client with Split Tunneling"
---

# Tasks: VPN Client with Split Tunneling

**Input**: Design documents from `/specs/001-vpn-split-tunnel-client/`

**Prerequisites**: plan.md, spec.md, research.md, data-model.md, contracts/, quickstart.md

**Tests**: INCLUDED. The constitution (Principle IV, NON-NEGOTIABLE) requires tests written and observed failing before implementation of rule matching, conflict resolution, profile/config import and validation, and platform route/filter planning. Test tasks come first in each phase.

**Organization**: Grouped by user story so each can be implemented and tested alone. Phase 2 contains four research spikes; their results can change later tasks, see T012.

## Format: `[ID] [P?] [Story] Description`

- **[P]**: Can run in parallel (different files, no dependency on an unfinished task)
- **[Story]**: US1-US5, matching spec.md
- **[S-1]**: Task depends on the outcome of spike S-1 (AmneziaWG 3.1); drop or adapt if S-1 fails
- Paths are relative to the repository root, per plan.md structure
- IDs with a letter suffix (for example T007a) were added after analysis to avoid renumbering; execute them in the position shown

## Path Conventions

Single Go module: `cmd/` (vpnsvc service, vpnui GUI), `internal/`, `frontend/`, `engines/`, `tests/`. Only `internal/platform/windows` touches OS state, always behind interfaces.

---

## Phase 1: Setup

- [X] T001 Create Go module `customvpnclient` with `go 1.26` in go.mod, a `.gitignore` covering `engines/bin/`, `frontend/node_modules/`, `frontend/dist/`, `*.exe`, and a `README.md` with build and test commands from quickstart.md
- [X] T002 [P] Create the directory skeleton from plan.md (`cmd/vpnsvc`, `cmd/vpnui`, `internal/{rules,policy,profile,engine/{singbox,openvpn,awg},platform/windows,session,ipc,logging,store}`, `tests/{contract,integration,leak,testdata}`) with a `doc.go` in each Go package stating its single responsibility
- [X] T003 [P] Add `.golangci.yml` and `tools/check.ps1` that runs `go vet ./...`, `golangci-lint run`, and `go test ./...`; this is the merge gate from the constitution
- [X] T004 [P] Create `engines/engines.lock` (JSON: name, version, url, sha256, license) listing sing-box, OpenVPN 2.7.x, and AmneziaWG components; fill versions and hashes from the upstream release pages, mark AmneziaWG entries `"provisional": true` until T012
- [X] T005 Implement `tools/fetchengines/main.go`: download each `engines.lock` entry into `engines/bin/<name>/`, verify SHA-256, fail on mismatch, skip files already verified
- [X] T006 [P] Initialize the Wails v3 app: `frontend/` (TypeScript web UI scaffold) and `cmd/vpnui/main.go` opening an empty window with a system tray icon
- [X] T007 [P] Create `tests/testdata/{profiles/valid,profiles/invalid,rules,golden}/` with `.gitkeep` files
- [X] T007a Provision the test lab (documented in `docs/test-lab.md`, no secrets in the repo): a Windows 11 VM with a snapshot, a probe server returning the caller's source IP and reachable both directly and through the VPN, and one test server per v1 protocol (AmneziaWG 3.1 and OpenVPN; the proxy protocols are deferred). The user supplies client configs for existing servers instead of new servers, stored outside the repo in `CustomVPNClient-lab\`. Spikes T008-T011, T053, and all leak tests need it. This task needs the user: servers and VM access cannot be created by the agent
- [X] T007b Verify every dependency row marked "verify" in plan.md (licence and maintenance: go-winio, the WFP binding, OpenVPN) and replace any that fail; record the result in the plan.md dependency table (constitution: dependency licence and maintenance status stated in the plan)

---

## Phase 2: Foundational (blocks all user stories)

### Spikes (run first, in order; record results in research.md)

- [X] T008 Spike S-1: handshake a real AmneziaWG 3.1 server using (a) the Amnezia sing-box fork `awg` endpoint and (b) `amneziawg-windows` with routes disabled; harness in `spikes/s1-amneziawg/`; write the working version/tag and exact config into research.md section R3
- [X] T009 Spike S-2: with sing-box TUN and a `process_path` rule on a test app that spawns a child process, confirm the child follows the rule (FR-008a); edit a local `rule_set` file and measure time until the new rule takes effect (target <= 5 s, SC-004); harness in `spikes/s2-singbox-rules/`; record in research.md R1
- [X] T010 Spike S-3: start `openvpn.exe` with `--route-nopull` and `--pull-filter ignore redirect-gateway` under win-dco, then send traffic through a sing-box `direct` outbound with `bind_interface` set to the OpenVPN adapter; if it fails retry with `--windows-driver tap-windows6`; harness in `spikes/s3-openvpn/`; record in research.md R4
- [X] T011 Spike S-4: install WFP filters that permit only the sidecar executables (by application ID), loopback, and DHCP on the physical interface and block the rest; confirm sing-box direct traffic and OpenVPN traffic still pass, and that filters survive sleep/wake; harness in `spikes/s4-wfp/`; record in research.md R5
- [X] T012 Spike gate: update plan.md, research.md, `engines/engines.lock` (clear `provisional`), and spec.md Assumptions from T008-T011 results. If S-1 failed, move AmneziaWG out of v1 in spec.md and mark all `[S-1]` tasks removed. If S-3 or S-4 failed, record the chosen fallback before continuing

### Core infrastructure

- [X] T013 [P] Write failing tests in `internal/logging/logger_test.go`: log lines must never contain private keys, passwords, tokens, or full rule/destination lists (FR-019, Constitution VI); include key-shaped strings and `vless://` links
- [X] T014 Implement redacting structured logger in `internal/logging/logger.go` (rotating file in `%ProgramData%\CustomVPNClient\logs\`, levels from Settings `logLevel`: `info` default)
- [X] T015 [P] Define the adapter contract in `internal/engine/adapter.go` exactly as in contracts/engine-adapter.md (`Adapter`, `Exit`, `Event`, typed errors `AUTH_FAILED`, `SERVER_UNREACHABLE`, `ENGINE_START_FAILED`)
- [X] T016 [P] Build the fake engine executable `tests/fakeengine/main.go` with modes: start-ok, fail-auth, hang, exit-unexpectedly, ignore-termination
- [X] T017 [P] Write the adapter contract suite in `tests/contract/adapter_test.go` asserting rules 1-3 of contracts/engine-adapter.md (typed start errors and no leftovers, idempotent `Stop` within 5 s, `StateChanged{Up}` only when usable) against a registry of adapters (fake engine first)
- [X] T018 [P] Write failing envelope tests in `internal/ipc/envelope_test.go`: reject unknown method, unknown field, wrong type, payload over 8 MiB, incompatible `v` (contracts/ipc-api.md)
- [X] T019 Implement IPC envelope, schema validation, named-pipe server (`\\.\pipe\CustomVPNClient`, ACL: interactive users and Administrators only), and client in `internal/ipc/{envelope,server,client}.go`, plus the `hello` method
- [X] T020 [P] Write failing tests in `internal/store/store_test.go`: atomic write, `schemaVersion` present, unknown future version rejected, corrupt file keeps previous version
- [X] T021 Implement the versioned JSON store in `internal/store/store.go` under `%ProgramData%\CustomVPNClient\`
- [X] T022 [P] Write failing tests then implement machine-scope DPAPI secret store in `internal/platform/windows/dpapi.go` and `internal/store/secrets.go`: blobs in `secrets\` with SYSTEM/Administrators-only ACL, API takes and returns opaque `secretRef` IDs, secrets never serialized into profiles (FR-019)
- [X] T023 [P] Write failing state-machine tests in `internal/session/state_test.go` covering every transition in data-model.md (Disconnected, Connecting, Connected, Reconnecting, Failed) and rejecting illegal ones
- [X] T024 Implement the state machine in `internal/session/state.go`
- [X] T025 [P] Define platform interfaces `FilterManager`, `AdapterManager`, `DNSManager`, `NetWatcher` in `internal/platform/windows/platform.go` with in-memory fakes in `internal/platform/windows/fake/` so session and planner logic is tested without administrator rights (Constitution IV)
- [X] T026 [P] Write failing tests then implement sidecar integrity check in `internal/engine/verify.go`: re-hash a binary against `engines/engines.lock` before every launch, refuse on mismatch
- [X] T027 Implement Windows service host in `internal/platform/windows/service.go` and `cmd/vpnsvc/main.go`: install, uninstall, run, `--repair` flag (stub that calls recovery from T025 interfaces), start the IPC server, load the store
- [X] T028 Implement startup recovery in `internal/session/recovery.go`: on service start remove stale WFP filters, leftover TUN/OpenVPN adapters, and restore snapshot DNS/route state (FR-018); unit test with the fakes from T025

**Checkpoint**: service starts, answers `hello`, stores data, passes the adapter contract against the fake engine. Foundation ready.

---

## Phase 3: User Story 1 - Connect to a VPN with an imported profile (Priority: P1) MVP

**Goal**: Import a profile (AmneziaWG and OpenVPN in v1), connect with all traffic tunneled (policy mode `off`), see state and traffic, disconnect and get normal routing back.

**Independent Test**: quickstart V1 and V2: import one profile per protocol, connect, probe server shows VPN IP; disconnect restores the original IP; malformed imports are rejected with specific errors and store nothing.

### Tests for User Story 1 (write first, must fail)

- [X] T029 [P] [US1] Write golden import tests in `internal/profile/import_test.go` using `tests/testdata/profiles/valid/` (one sample per protocol and transport variant) and `tests/testdata/profiles/invalid/` (at least five per protocol, including OpenVPN `up`, `down`, `route-up`, `tls-verify`, `auth-user-pass-verify`, `plugin`, `script-security 2`, AmneziaWG `Jmin >= Jmax`, a `vless://` link rejected with `protocol not supported in this version`, port outside 1-65535); assert specific error messages from contracts/profile-import.md and that nothing is stored on error (FR-002); add OpenVPN allow-list cases: every directive outside the allow-list is rejected (including `log`, `log-append`, `writepid`, `status`, `config`, `dev-node`, `ip-win32`, `ca ca.crt` with a file path), accepted-but-ignored directives (`redirect-gateway`, `route`, `dhcp-option`) never appear in the output config
- [X] T030 [P] [US1] Write IPC contract tests for `profile.list`, `profile.import`, `profile.update`, `profile.delete`, `session.connect`, `session.disconnect`, `session.status` and the `session.state` and `session.traffic` events in `tests/contract/ipc_profile_session_test.go`
- [X] T031 [P] [US1] Write golden-config tests in `internal/engine/singbox/compile_test.go`: TUN inbound with strict route, exit by `bind_interface` for both OpenVPN and AmneziaWG (T012), mode `off`, server IPs set to bypass the tunnel, and with `allowLocalNetwork` (default `true`) private ranges excluded from the tunnel even in mode `off` (FR-021)
- [X] T032 [P] [US1] Write tests in `internal/engine/openvpn/args_test.go`: command line contains `--route-nopull`, `--pull-filter ignore redirect-gateway`, management interface bound to `127.0.0.1`, no secrets in arguments, forbidden directives rejected
- [X] T033 [P] [US1] [S-1] Write tests in `internal/engine/awg/compile_test.go` for the AmneziaWG exit (the amneziawg-windows `.conf` the adapter writes: `Table = off`, AllowedIPs `0.0.0.0/0`, no `DNS`, all 3.1 keys from S-1) including range checks Jc 1-128 and `0 <= Jmin < Jmax < 1280`
- [X] T034 [P] [US1] Write session tests in `internal/session/manager_test.go` using the fake engine and platform fakes: connect success, `AUTH_FAILED` and `SERVER_UNREACHABLE` end in `Failed` then `Disconnected` (US1 scenario 5), disconnect restores snapshot (FR-018), a second `connect` first disconnects the first (FR-022), `Connected` entered only after the verification probe passes (FR-017)

### Implementation for User Story 1

- [X] T035 [US1] Implement Profile in `internal/profile/profile.go` with constraints verbatim from data-model.md: `name` "1-64 chars, unique (case-insensitive)"; `protocol` enum `amneziawg`, `openvpn`, `vless`, `vmess`, `trojan`, `shadowsocks` (v1 accepts only `amneziawg` and `openvpn`, the others are reserved); `settings` "Protocol-specific, validated by that protocol's importer ... contains no secrets"; `secretRef` optional; `killSwitch` default `true`; `policyId` required (a default policy with mode `off` is created on first import)
- [X] T036 [P] [US1] Implement AmneziaWG/WireGuard `.conf` importer in `internal/profile/awg.go` per contracts/profile-import.md (plain WireGuard accepted and flagged "no obfuscation")
- [X] T037 [P] [US1] Implement `.ovpn` importer in `internal/profile/openvpn.go`: inline `<ca>`, `<cert>`, `<key>`, `<tls-auth>`/`<tls-crypt>`, username/password; apply the directive **allow-list** from contracts/profile-import.md (reject everything else with `line N: unsupported directive "X"`, reject file-path forms of `ca`, `cert`, `key`, `tls-auth`, `tls-crypt` with `file references are not allowed; embed the content inline`, drop accepted-but-ignored directives)
- [X] T039 [US1] Implement format detection, 1 MiB size limit, unique-name suffixing, secret split into the DPAPI store, and persistence in `internal/profile/import.go`
- [X] T040 [US1] Implement `profile.*` IPC handlers in `internal/ipc/handlers_profile.go` (errors `PROFILE_INVALID`, `PROFILE_DUPLICATE_NAME`, `NOT_FOUND`; delete removes the profile's secret blob, never its policy)
- [X] T041 [US1] Implement the sing-box config compiler in `internal/engine/singbox/compile.go` (mode `off`: all traffic to the exit; always bypass `Exit.ServerIPs`; bypass private ranges when `allowLocalNetwork` is `true`, FR-021)
- [X] T042 [US1] Implement the sing-box supervisor in `internal/engine/singbox/process.go`: write config with restrictive ACL, verify hash (T026), start pinned binary, read traffic counters, stop within 5 s then force-kill
- [X] T044 [US1] Implement the OpenVPN adapter in `internal/engine/openvpn/adapter.go`: launch `openvpn.exe`, management-interface client for state and byte counts, map auth and connect failures to typed errors (kind `Interface`)
- [X] T045 [US1] [S-1] Implement the AmneziaWG adapter in `internal/engine/awg/adapter.go`: write the tunnel `.conf` (ACL SYSTEM/Administrators), `amneziawg.exe /installtunnelservice` and `/uninstalltunnelservice`, exit kind `Interface`, byte counters from adapter statistics (`awg.exe show` fails with `protocol error`, S-1)
- [X] T046 [US1] Implement network-state handling in `internal/platform/windows/netstate.go` (as built 2026-11-12: system DNS is not changed, sing-box `strict_route` blocks DNS around the TUN, research R1, checked by V8; only the exit route below is managed) and use it from the session manager (FR-018); include adding and removing the metric-9000 default route on the exit adapter, and recovery removes any such route left on an exit adapter (S-4 left one on the OpenVPN DCO adapter after a killed `openvpn.exe`)
- [X] T047 [US1] Implement the verification probe in `internal/session/probe.go`: DNS query to `Exit.DNS` through the TUN and a direct TCP connect to `Exit.ServerIPs` via the physical interface; makes no calls to third-party hosts (Constitution VI)
- [X] T048 [US1] Implement the session manager in `internal/session/manager.go` (single session, connect and disconnect orchestration, traffic totals, `lastError` without secrets, state events)
- [X] T049 [US1] Implement `session.*` IPC handlers and `session.state` / `session.traffic` events (1 per second while connected) in `internal/ipc/handlers_session.go`
- [X] T050 [US1] GUI backend bindings in `cmd/vpnui/service.go`: IPC client connection, reconnect to service, event forwarding to the frontend; when the service is stopped or missing, report that state (and `INSUFFICIENT_RIGHTS`) to the frontend, which hides Connect and offers "Start service"
- [X] T051 [US1] GUI views in `frontend/src/views/Profiles.tsx` and `frontend/src/views/Status.tsx`: import (paste link or choose file), profile list with name and protocol, rename, edit, and delete a profile (FR-003), Connect/Disconnect, state, live traffic, error banner that keeps `lastError` until dismissed
- [X] T052 [US1] Integration test `tests/integration/connect_test.go`: service plus fake engine plus fakes, covering connect, failure, disconnect, and recovery after a killed service; assert connect time budget of 10 s on the fake engine and log the measured time per protocol (SC-007)
- [X] T053 [US1] Run quickstart V1 and V2 on a VM with real servers per protocol; fix defects; record results in research.md

**Checkpoint**: MVP. Full-tunnel VPN client for AmneziaWG and OpenVPN works and is independently testable.

---

## Phase 4: User Story 2 - Blacklist mode (Priority: P1)

**Goal**: With mode `blacklist`, listed domains, IPs, CIDRs, and applications bypass the VPN; everything else tunnels; edits apply live.

**Independent Test**: quickstart V3 and V5.

### Tests for User Story 2 (write first, must fail)

- [X] T054 [P] [US2] Write rule parsing and normalization tests in `internal/rules/rule_test.go` for every kind: `domain` "valid hostname (RFC 1123), no wildcard"; `domainWildcard` "`*.` prefix plus a valid hostname; matches any subdomain but not the apex"; `ip` "IPv4 or IPv6 literal"; `cidr` "IPv4 prefix 0-32 or IPv6 prefix 0-128; `/0` is rejected"; `app` "absolute path ending `.exe`"; normalization: lowercase domain without trailing dot, canonical IP, CIDR with masked host bits
- [X] T055 [P] [US2] Write precedence tests in `internal/rules/match_test.go` and a shared corpus `tests/testdata/rules/corpus.json`: order `app` > `ip` > `domain` > `domainWildcard` (longer suffix wins) > `cidr` (longer prefix wins); result always names the winning rule (FR-009)
- [X] T056 [P] [US2] Write golden policy-compile tests in `internal/engine/singbox/route_blacklist_test.go`: listed apps via `process_path`, IPs/CIDRs via rule-set, domains via resolved-IP rule-set, server IPs always bypass, local network per `allowLocalNetwork` (default `true`, FR-021)
- [X] T057 [P] [US2] Write resolver tests in `internal/policy/resolve_test.go`: domain to IP set, refresh on TTL expiry, wildcard addresses learned from observed DNS answers, removal of stale addresses (FR-013a); the resolver output is the immutable `Resolutions` snapshot (domain to IPs) consumed by the evaluator. Done 2026-11-28 with one change: wildcard addresses are learned by sing-box itself (DNS `reverse_mapping` plus `domain_suffix` items in the rule-set), so the resolver only looks up exact domains; the wildcard path is asserted in `dns_test.go` and `route_blacklist_test.go` (research R12).
- [X] T058 [P] [US2] Write DNS-split compile tests in `internal/engine/singbox/dns_test.go`: bypassed domains use the local resolver, tunneled domains use `Exit.DNS` (FR-014)
- [X] T059 [P] [US2] Write live-edit tests in `internal/policy/apply_test.go`: rule change rewrites the rule-set file and emits `policy.applied` with `durationMs`; other flows untouched (FR-011). Done 2026-11-28 in `internal/session/apply_test.go`: the live apply runs in the session manager, which owns the rule-set files.
- [X] T060 [P] [US2] Write IPC contract tests for `policy.*` and `rules.list.*` in `tests/contract/ipc_policy_test.go`

### Implementation for User Story 2

- [X] T061 [US2] Implement Rule, Rule List, and Routing Policy types in `internal/rules/rule.go` and `internal/policy/policy.go` with data-model constraints: list "0-5,000 entries", "no two equal normalized rules", `comment` "0-200 chars", policy `mode` `off`/`blacklist`/`whitelist`, separate `blacklistListId` and `whitelistListId`, `allowLocalNetwork` default `true`
- [X] T062 [US2] Implement parsing and normalization in `internal/rules/normalize.go`
- [X] T063 [US2] Implement the pure evaluator in `internal/rules/match.go` (no I/O; takes a list, mode, a target, and an immutable `Resolutions` snapshot so domain rules match by resolved IP without a lookup; returns action and winning rule)
- [X] T064 [US2] Implement the engine-neutral routing plan in `internal/policy/plan.go` (list plus mode plus exit plus options to a plan the engine compilers consume)
- [X] T065 [US2] Extend the sing-box compiler for blacklist routing in `internal/engine/singbox/route.go`, including application rules compiled as a folder-subtree `process_path_regex` (FR-008a as amended 2026-11-11 after S-2)
- [X] T066 [US2] Implement the domain resolver in `internal/policy/resolve.go` using the local resolver for bypass-class names and observed DNS answers for wildcards
- [X] T067 [US2] Implement rule-set file writing, file-watch hot apply, and the `policy.applied` event in `internal/engine/singbox/ruleset.go`
- [X] T068 [US2] Implement DNS-split compile in `internal/engine/singbox/dns.go` (FR-014)
- [X] T069 [US2] Implement `policy.*` and `rules.list.*` IPC handlers in `internal/ipc/handlers_policy.go`
- [X] T070 [US2] GUI policy editor in `frontend/src/views/Policy.tsx`: mode selector, rule list editor per kind, executable picker for `app` rules, per-mode list, warning icon on an `app` rule whose path no longer exists
- [X] T071 [US2] Add blacklist cases to the leak harness in `tests/leak/blacklist_test.go` (domain, CIDR, app; listed and unlisted probes), and for each blacklist entry of `tests/testdata/rules/corpus.json` assert the observed path equals the evaluator's action. Lab script `tests/lab/run-us2.ps1` written 2026-11-28 (PowerShell, not a Go test binary: Defender quarantines small unsigned Go executables in the VM); it probes a listed domain, wildcard, CIDR, app, an app in the same folder subtree, and unlisted targets. The corpus agreement uses the pinned sing-box `rule-set match` in `TestRuleSetsMatchInSingBox` because corpus targets are documentation addresses that cannot be reached in the VM. VM run passed 2026-11-29.
- [X] T072 [US2] Run quickstart V3 and V5; fix defects; record results. First run 2026-11-29: AmneziaWG all pass; OpenVPN failed a listed domain over IPv6 (fixed: bypassed names resolve A-only), rerun 2026-11-29 13:26 passed with 0 failures; results in research.md R12.

**Checkpoint**: blacklist split tunneling works with live edits, independently of US3-US5.

---

## Phase 5: User Story 3 - Whitelist mode (Priority: P1)

**Goal**: With mode `whitelist`, only listed targets use the VPN; all else goes direct.

**Independent Test**: quickstart V4.

### Tests for User Story 3 (write first, must fail)

- [X] T073 [P] [US3] Write golden whitelist-compile tests in `internal/engine/singbox/route_whitelist_test.go`: listed apps/IPs/CIDRs/domains to the exit, default route direct, server IPs bypass, local network per option
- [X] T074 [P] [US3] Write tests in `internal/policy/policy_test.go`: switching mode never deletes either list (FR-010); empty whitelist yields warning `WHITELIST_EMPTY` and no tunneling Done 2026-11-29: the mode-switch and empty-plan tests are in `policy_test.go`; the `WHITELIST_EMPTY` event is asserted in `internal/session/apply_test.go`, where the session emits it.
- [X] T075 [P] [US3] Extend the shared evaluator corpus `tests/testdata/rules/corpus.json` with whitelist cases, run through `rules.Match` (expected action) and the compiler (golden JSON per case); live agreement of the compiled config with the evaluator is asserted in the VM harness (T071, T079), see plan.md Complexity Tracking

### Implementation for User Story 3

- [X] T076 [US3] Implement whitelist routing in `internal/engine/singbox/route.go` and plan generation in `internal/policy/plan.go`
- [X] T077 [US3] Emit `warning` events with code `WHITELIST_EMPTY` from `internal/session/manager.go` on connect with an empty whitelist
- [X] T078 [US3] GUI: mode switch preserves each mode's list and shows the empty-whitelist warning in `frontend/src/views/Policy.tsx`
- [X] T079 [US3] Add whitelist cases to `tests/leak/whitelist_test.go`, including the corpus check (observed path equals the evaluator's action for every whitelist entry of `corpus.json`); run quickstart V4; record results Lab script `tests/lab/run-us3.ps1` and bundle `run\us3` built 2026-11-29; First VM run 2026-11-29: all whitelist checks pass; AmneziaWG reconnect after a mode switch failed (fixed: AWG Stop waits for its adapter to disappear), rerun 2026-11-29 13:52 passed with 0 failures; results in research.md R13.

**Checkpoint**: both split-tunnel modes work.

---

## Phase 6: User Story 4 - Manage rules and per-profile policies (Priority: P2)

**Goal**: Bulk import/export of rule lists, explain tool, per-profile policy assignment with shared lists.

**Independent Test**: quickstart V6 and V7.

### Tests for User Story 4 (write first, must fail)

- [X] T080 [P] [US4] Write text-format tests in `internal/rules/textformat_test.go` over `tests/testdata/rules/*.txt`: every valid kind, each invalid case with expected line number and message (`invalid CIDR prefix`, `relative path not allowed`, `wildcard must start with "*."`, `hostname too long`), `# comment` capture, duplicate skipping, export then import round trip, 5,000 lines in under 5 s (SC-005)
- [X] T081 [P] [US4] Write explain tests in `internal/policy/explain_test.go`: domain result lists resolved IPs and `sharedIPWarning`, winning rule reported, application target supported (FR-013)
- [X] T082 [P] [US4] Write tests for two profiles with different policies and a rule list shared by both profiles in `internal/policy/assign_test.go`
- [X] T083 [P] [US4] Write IPC contract tests for `rules.import`, `rules.export`, `rules.explain` in `tests/contract/ipc_rules_test.go`

### Implementation for User Story 4

- [X] T084 [US4] Implement text import and export in `internal/rules/textformat.go` per contracts/rules-text-format.md (append and replace modes, results `{added, skipped, errors:[{line,message}]}`)
- [X] T085 [US4] Implement `rules.import` and `rules.export` handlers in `internal/ipc/handlers_rules.go`
- [X] T086 [US4] Implement explain in `internal/policy/explain.go` and the `rules.explain` handler (shared-IP detection by comparing resolved addresses against other rules' domains and a reverse lookup count)
- [X] T087 [US4] Implement policy assignment and list reuse: `profile.update policyId`, a profile switch connects with its own mode and list in `internal/session/manager.go`
- [X] T088 [US4] GUI: import/export dialog with error list, "Test a target" panel, policy picker per profile in `frontend/src/views/Rules.tsx` and `frontend/src/views/Profiles.tsx`
  - 2026-11-29: the policy picker sits in the split-tunneling view (`Policy.tsx`) next to the rules it governs, not in `Profiles.tsx`; it can create a policy with new lists or one sharing the current lists. The explain shared-IP check compares the target's addresses with the other known domains' addresses only; no reverse lookups.
- [X] T089 [US4] Run quickstart V6 and V7; fix defects; record results

**Checkpoint**: rule management scales to long lists and several profiles.

---

## Phase 7: User Story 5 - Stay safe on failure (Priority: P2)

**Goal**: No silent leaks on drop, crash, or policy failure; automatic reconnect; IPv6 contained.

**Independent Test**: quickstart V9-V13.

### Tests for User Story 5 (write first, must fail)

- [X] T090 [P] [US5] Write pure WFP planner tests in `internal/platform/windows/wfp/plan_test.go`: on the physical interface permit only sidecar executables (application ID), loopback, DHCP, local network when `allowLocalNetwork`; block everything else; block IPv6 for non-sidecar processes when `Exit.HasIPv6` is false (FR-015, FR-016)
- [X] T091 [P] [US5] Write session tests in `internal/session/reconnect_test.go`: unexpected drop enters `Reconnecting` with growing pauses, kill switch on keeps filters during attempts and off removes them (FR-023), `session.cancelReconnect` ends in `Disconnected`, network change triggers reconnect, pauses grow from 1 s and never exceed 60 s, a rejected-credentials error ends in `Failed` without further retries (FR-023)
- [X] T092 [P] [US5] Write recovery tests in `internal/session/recovery_test.go`: crash with filters installed, restart removes them and restores network state (FR-018, SC-006)
- [X] T093 [P] [US5] Write test that `Connected` is never reported when filter installation or the probe fails (FR-017) in `internal/session/manager_test.go`

### Implementation for User Story 5

- [X] T094 [US5] Implement the pure WFP planner in `internal/platform/windows/wfp/plan.go`
- [X] T095 [US5] Implement filter apply and remove through a Go WFP binding in `internal/platform/windows/wfp/apply.go` with its own provider and sublayer so cleanup removes only this app's filters
- [X] T096 [US5] Implement the network-change and power-event watcher in `internal/platform/windows/netwatch.go` (adapter switch, sleep and wake)
- [X] T097 [US5] Implement reconnect in `internal/session/reconnect.go` (pauses grow from 1 s, capped at 60 s; `AUTH_FAILED` during reconnect enters `Failed` and stops) and cancel; wire kill-switch on/off behavior per profile (default on) and the `session.cancelReconnect` handler
- [X] T098 [US5] Complete `vpnsvc --repair` in `cmd/vpnsvc/main.go` using recovery from T028 and the real WFP/adapter managers
- [X] T099 [US5] GUI: Reconnecting state, cancel button, per-profile kill-switch toggle, local-network toggle, and warnings in `frontend/src/views/Status.tsx` and `frontend/src/views/Settings.tsx`
- [X] T100 [US5] Leak harness cases in `tests/leak/failsafe_test.go` (V10 kill switch on, V11 off, V12 reconnect, V13 crash recovery, V9 IPv6) with packet capture on the physical interface
  - 2026-11-29: written as the VM script `tests/lab/run-us5.ps1` (same pipe-client pattern as run-us1..3) instead of a Go test; the leak check is a request bound to the physical NIC plus "never the own address" for tunneled targets, not a packet capture. V9 IPv6 is covered by run-us2/us3. Run 4 on 2026-11-29 passed with 0 failures (research.md R14).
- [X] T101 [US5] Run quickstart V8-V13 on a VM; fix defects; record results

**Checkpoint**: failure modes are safe; all five stories pass.

---

## Phase 8: Polish and Cross-Cutting

- [X] T102 [P] Write tests then implement settings `startWithWindows` and `connectOnStart` (both default `false`) in `internal/store/settings.go` and `internal/platform/windows/autostart.go`; connect last profile at start when enabled (FR-024); handlers `settings.get`/`settings.set`, and the two toggles in `frontend/src/views/Settings.tsx`
- [X] T103 [P] Implement `logs.export` (redacted) in `internal/ipc/handlers_logs.go` and a GUI button; add a test that greps profile storage and exported logs after a full integration run for key and password patterns (FR-019, FR-020, SC-008)
- [X] T104 [P] Write user docs `docs/user-guide.md` including the documented limitation that domain rules work by resolved IPs and other sites sharing an address may follow the same rule (spec Assumptions), the kill-switch behavior, and the local network option, plus the limits that domain rules do not cover encrypted DNS inside an application or hard-coded IP addresses, and that open connections are not reset when a rule changes
- [X] T105 Build the installer in `installer/` that installs verified engine binaries and the service, and adds the GUI shortcut; verify hashes against `engines.lock` at build
- [X] T106 Run the full quickstart V1-V15, measure SC-001, SC-004, SC-005, SC-007, and record results in `specs/001-vpn-split-tunnel-client/quickstart.md` notes Lab orchestrator `tests/lab/run-t106.ps1` (bundle `run\t106`) written 2026-11-29: runs every lab script against the installed build, adds V8 (pktmon DNS capture) and V9 in `run-dns.ps1`, ends with a crash and reboot for V13 and V15; V12 sleep/wake and SC-001 stay manual. VM run 2026-11-29 22:23/22:51: 0 failures; V12 sleep/wake and SC-001 checked by hand; results in quickstart.md "T106 results".
- [X] T107 Run `tools/check.ps1`, `go test -race ./...`, and the leak suite (the `tests/lab` scripts, see quickstart.md; the `tests/leak/*_test.go` files named in T071, T079, T100 became those scripts); fix remaining findings; confirm no constitution principle is violated Done 2026-11-29: `tools/check.ps1` passes (vet, golangci-lint 0 issues, all tests) and frontend `tsc` is clean; the lab scripts passed in T106. **Gap, accepted by the user:** `go test -race` was not run: the race detector on Windows needs cgo with a MinGW gcc, and the machine has only MSVC; install one (for example WinLibs) and run it before a release. Constitution check: no violation found; the one gap, WiX missing from the plan dependency table, is fixed there.

---

## Deferred after v1 (not part of this task list)

Removed from v1 scope by the user on 2026-11-08; keep the adapter boundary so they can be added without touching routing or the GUI.

- Share-link importers `vless://`, `vmess://` (base64 JSON), `trojan://`, `ss://` (legacy and SIP002) in `internal/profile/sharelink.go`, with golden tests per contracts/profile-import.md
  - *Moved to feature 003 (US10, T093-T101).*
- Proxy-protocol adapter in `internal/engine/singbox/adapter.go` (kind `Outbound`) compiling VLESS (Reality, ws, grpc), VMess, Trojan, and Shadowsocks outbounds, with config-compile tests
  - *Moved to feature 003 (US10, T096-T099).*
- Test servers or links for those protocols in the test lab
  - *Moved to feature 003 (T101: links from the user in the lab folder).*
- Happ subscriptions (requested by the user 2026-11-28; needs the proxy protocols above, plan as its own Spec Kit feature): import a plain subscription URL (HTTP GET returning base64 or plain share links), read the `profile-title`, `profile-update-interval`, and `subscription-userinfo` headers, create one profile per link, refresh on the interval through the service (the only network call besides the VPN, configured by the user), and report transports sing-box cannot run (for example Xray-only XHTTP) per link instead of failing the whole list. Out of scope: encrypted `happ://crypt*` links and encrypted subscription bodies, which exist to hide the URL from the user and can only be opened with Happ's private keys; Happ routing profiles (`happ://routing/...`) may map to rule lists later.
  - *Moved to feature 003 (US11, T102-T109).*
- Self-contained engines, option A: moved to its own feature, [specs/002-self-contained-engines](../002-self-contained-engines/spec.md) (started 2026-11-29). Original note: (requested by the user 2026-11-29; start after T106/T107 pass, plan as its own Spec Kit feature since it changes research R3 and R4): the client must not install OpenVPN or AmneziaWG as separate programs. AmneziaWG: embed `amneziawg-go` (MIT) in `vpnsvc` with a private `wintun.dll`, replacing `amneziawg.exe /installtunnelservice` (the engine owns the tunnel lifecycle and the 3.1 obfuscation fields). OpenVPN: ship a private `openvpn.exe` and its DLLs under `engines\openvpn\` (still a separate process, GPL-2: publish or offer the matching source), and install the ovpn-dco driver from our installer (check the driver's licence and leave it in place on uninstall if another OpenVPN uses it). Then the installer drops the engine MSIs, `engines.lock` pins the private files, recovery and the lab scripts follow, and US1-US5 rerun in the VM for both exits. A single process is not a goal: no mature Go OpenVPN exists, and linking OpenVPN or sing-box would put our binary under the GPL.

---

## Dependencies and Execution Order

### Phase dependencies

- Phase 1 (Setup): none
- Phase 2 (Foundational): after Phase 1 including T007a (test lab) and T007b (dependency check); **blocks everything below**. Spikes T008-T011 run first, then gate T012, then T013-T028
- Phases 3-7: after Phase 2 and T012
- Phase 8: after the stories you ship

### User story dependencies

- **US1**: after Phase 2 only. This is the MVP
- **US2**: after US1 (needs a working data plane and session manager); introduces the shared `rules` and `policy` packages
- **US3**: after US2 (extends the same compiler and plan)
- **US4**: after US2 (needs rule types); independent of US3
- **US5**: after US1; WFP planner tests (T090) can start in parallel with US2-US4 since they depend only on the T025 interfaces

### Within each story

- Tests first, must fail before implementation
- Types and parsers, then compilers, then adapters and handlers, then GUI, then leak or integration run

### Parallel opportunities

- Phase 1: T002, T003, T004, T006, T007 together
- Phase 2 after T012: T013, T015, T016, T018, T020, T022, T023, T025, T026 together
- US1 tests T029-T034 together; importers T036-T038 together
- US2 tests T054-T060 together
- US4 tests T080-T083 together; US4 can run in parallel with US3
- US5 tests T090-T093 together

### Parallel example: User Story 1 tests

```text
T029 internal/profile/import_test.go
T030 tests/contract/ipc_profile_session_test.go
T031 internal/engine/singbox/compile_test.go
T032 internal/engine/openvpn/args_test.go
T034 internal/session/manager_test.go
```

---

## Implementation Strategy

### MVP first (User Story 1 only)

1. Phase 1, then Phase 2 including all four spikes and the T012 gate
2. Phase 3 (US1)
3. **Stop and validate** with quickstart V1 and V2 before adding split tunneling

### Incremental delivery

1. US1: full-tunnel client for all protocols
2. US2: blacklist, then US3: whitelist (both P1, the core differentiator)
3. US5 before shipping to anyone else: kill switch and crash recovery are safety features, not polish
4. US4: bulk rules and explain tool
5. Phase 8: autostart, logs, docs, installer

### Risk handling

- A failed spike changes the plan, so do T008-T012 before writing feature code that depends on them
- S-1 failing removes AmneziaWG from v1; tasks marked `[S-1]` are dropped and spec.md Assumptions are amended
- Keep tests that touch routes or filters in a VM; unit tests must never need administrator rights
