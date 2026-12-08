---

description: "Task list for feature 004: simple policies and an always-reachable local network"
---

# Tasks: Simple Policies and an Always-Reachable Local Network

**Input**: Design documents from `specs/004-simple-policies/`

**Prerequisites**: [plan.md](plan.md), [spec.md](spec.md); `quickstart.md` is created by T002. The GUI part is a separate task: [ui-task.md](ui-task.md), applied with the impeccable skill after this list.

**Tests**: Required by Constitution Principle IV for policy validation, the routing plan, the sing-box compiler, `wfp.Plan` and the data conversion: write them first and see them fail. The lab run in Phase 6 is the leak test the Development Workflow requires for routing changes.

**Organization**: Phase 2 changes the shape of `policy.Policy` and keeps the build green; then one phase per user story. US1 and US2 are independent after Phase 2; US3 needs US1 (it converts into the new ownership rules).

## Format: `[ID] [P?] [Story] Description`

- **[P]**: Can run in parallel (different files, no dependencies)
- **[Story]**: US1-US3 from spec.md
- Paths are relative to the repository root. Tests use 203.0.113.x, 198.51.100.x, 192.0.2.x and fake keys; never copy lab configs, real IPs or keys into the repo.
- `frontend/` is not touched here; it stops type-checking after T008 until ui-task.md is done.

---

## Phase 1: Setup

**Purpose**: Fixtures and the lab scenario every later phase uses.

- [ ] T001 [P] Add version-1 fixtures in `internal/policy/testdata/v1/`: `policies.json` and `rulelists.json` in the store envelope format (`schemaVersion: 1`) with four policies: "Banks" (blacklist, lists b1/w1), "Work" (whitelist, lists b2/w2), "Default" (off, lists b3/w3), "Shared" (blacklist, lists b1/w4, so b1 is shared with "Banks"); and `profiles.json` with profiles on "Banks", "Work", "Default" and on a policy ID that does not exist. Add `expected-v2/` with the documents the conversion must produce (spec US3, plan D6)
- [ ] T002 [P] Write `specs/004-simple-policies/quickstart.md` with lab scenarios: Q1 a profile without a policy and the kill switch on reaches a LAN host and the exit's DNS server (SC-001); Q2 a whitelist naming a private range behind the VPN sends it through the tunnel (spec US2 scenario 3); Q3 leak test: with each of no policy / blacklist / whitelist, no direct packet leaves outside the local ranges, the server addresses and the blacklist (SC-002); Q4 upgrade of a client with version-1 data keeps the rules (SC-003)

---

## Phase 2: Foundational (Blocking Prerequisites)

**Purpose**: The new `Policy` shape compiles everywhere. Behaviour stays as close to today as the new shape allows; the local network stays allowed for every policy until US2 removes the field.

**CRITICAL**: No user story work can begin until this phase is complete.

- [ ] T003 [P] Rewrite `internal/policy/policy_test.go` first and see it fail: `Validate` accepts mode `blacklist` and `whitelist` only (`off` and `""` are rejected with `policy mode must be "blacklist" or "whitelist"`), requires a non-empty `ListID` (`policy needs a rule list`), keeps the name rule "1-64 characters"; `None` has mode `rules.Off` and an empty ID; `ActiveListID` returns `ListID`, or `""` for `None`
- [ ] T004 Change `internal/policy/policy.go`: `Policy{ID, Name, Mode rules.Mode, ListID string}` with JSON tags `id`, `name`, `mode`, `listId`; delete `BlacklistListID`, `WhitelistListID`, `AllowLocalNetwork` and `New`; add `var None = Policy{Mode: rules.Off}`; `Validate` and `ActiveListID` as in T003 (plan D1, D2)
- [ ] T005 Change `internal/policy/plan.go`: `BuildPlan` sets `AllowLocalNetwork: true` for every policy (bridge until T027 deletes the field); update `internal/policy/plan_test.go` and `internal/policy/assign_test.go` to the new `Policy` shape
- [ ] T006 Change `internal/policy/repo.go` to the new shape without new behaviour yet: `SavePolicy` checks that `ListID` exists; `DeletePolicy` drops lists no policy's `ListID` uses; `EnsureDefault` builds `Policy{Name: "Default", Mode: rules.Blacklist, ListID: <new empty list>}` (deleted in T014); update `internal/policy/repo_test.go` and `internal/policy/explain_test.go` to compile
- [ ] T007 Change `internal/backup/restore.go`: validate and remap `p.ListID` instead of the two list IDs; update `internal/backup/restore_test.go` and `internal/backup/testdata/` fixtures to the new policy shape
- [ ] T008 Change `cmd/vpnui/service.go`: `CreatePolicy(name string, mode rules.Mode)` creates the list `name` via `SaveRuleList` and saves `Policy{Name: name, Mode: mode, ListID: list.ID}`; delete the `shareFrom` path; update `cmd/vpnui/service_test.go`
- [ ] T009 Change `internal/session/manager.go`: `keyOf` reads `pol.AllowLocalNetwork` nowhere (pass `true` to `wfp.Input.AllowLocalNetwork` until T030); update `internal/session/manager_test.go` (`policy.New` calls become `policy.Policy{ID: "pol", Name: "Default", Mode: rules.Blacklist, ListID: "b"}`) and `spikes/s4-wfp/main.go` if it stops compiling
- [ ] T010 Update `tests/contract/ipc_policy_test.go`, `tests/contract/ipc_rules_test.go`, `tests/contract/ipc_presets_test.go`, `tests/contract/ipc_backup_test.go`, `tests/contract/ipc_profile_session_test.go`, `tests/contract/ipc_subscription_test.go` and `tests/integration/connect_test.go` to the new shape; run `go vet ./...` and `go test ./...` until green

**Checkpoint**: `go test ./...` passes with the new `Policy` shape; mode `off` no longer exists for policies.

---

## Phase 3: User Story 1 - A policy is one type and one list (Priority: P1) MVP

**Goal**: Policies own one list; profiles may have no policy; import and subscriptions create profiles without one; deleting a used policy names its profiles.

**Independent Test**: Through IPC with the fake engine (spec US1 Independent Test): create two policies, give one to two profiles, leave a third without a policy, connect each and check the plan; delete an unused policy and see its list gone.

### Tests for User Story 1 (write first, see them fail)

- [ ] T011 [P] [US1] In `internal/policy/repo_test.go`: `SavePolicy` with an empty ID creates the policy and an empty list named like it and returns `ListID`; saving an existing policy with another `ListID` keeps the old one; renaming a policy renames its list; `DeletePolicy` removes the policy and its list; `DeletePolicy` on a used policy fails with `the policy is used by: Home — Amsterdam, Provider NL — Amsterdam` (names from `InUse`); `ForProfile("")` and `ForProfile("missing")` return `None` (the second also reports `found == false`); `ForProfile` on a store read error returns the error
- [ ] T012 [P] [US1] In `internal/profile/import_test.go`: an imported profile has `PolicyID == ""`; `Update` with `PolicyID: &""` clears the policy; `Update` with an unknown ID still fails with `policy <id> does not exist`. In `internal/subscription/sync_test.go`: profiles a sync creates have `PolicyID == ""`; a refresh keeps a policy the user set
- [ ] T013 [P] [US1] In `internal/session/manager_test.go`: a profile without a policy connects with plan mode `off`; a profile on an unknown policy ID connects with mode `off` and logs a warning; changing a connected profile's policy, or the mode of its policy, reconnects; adding a rule applies live without reconnect (`policy.applied` event). In `internal/policy/explain_test.go`: `Explain(None, nil, target, res)` returns action "vpn" for a public address and "direct" for `192.168.1.10`

### Implementation for User Story 1

- [ ] T014 [US1] In `internal/policy/repo.go`: `SavePolicy` creates the list on create and ignores a changed `ListID` on update, renaming the list when the name changes (plan D3); `DeletePolicy` deletes the policy's list; `InUse` becomes `func(policyID string) ([]string, error)` returning profile names, and the refusal message is `the policy is used by: <names joined by ", ">`; add `ForProfile(id string) (p Policy, found bool, err error)`; delete `EnsureDefault`
- [ ] T015 [US1] In `internal/profile/import.go`: delete the `DefaultPolicy` field and its call; new profiles get `PolicyID: ""`; `Update` accepts `PolicyID == ""` (delete the `policyId is required` check) and still checks a non-empty ID with `PolicyExists`
- [ ] T016 [US1] In `internal/profile/subscription.go`: delete the `DefaultPolicy` call; new subscription profiles get `PolicyID: ""`; a refresh keeps each existing profile's `PolicyID` (unchanged rule from 003)
- [ ] T017 [US1] In `internal/session/manager.go`: `Deps.Policies` becomes `func(id string) (policy.Policy, bool, error)`; on `found == false` with a non-empty ID log `profile points at a missing policy; routing everything through the VPN` once per connect and use `policy.None`; `keyOf` keeps policy ID, mode and kill switch (plan D8); `warnEmptyWhitelist` unchanged
- [ ] T018 [US1] In `internal/policy/explain.go`: `Explainer.PolicyOf` uses the same fallback as T017, so a profile without a policy is explained with `None` (FR-012). Add `var LocalRanges = []netip.Prefix{...}` in a new `internal/policy/local.go` (the nine ranges of spec US2 scenario 1) and make `Explain` answer "direct" with no matched rule for an IP target, or a domain whose resolved addresses are all inside `LocalRanges`, unless the policy is a whitelist whose list covers the address (then the normal match decides). T028 and T029 switch the sing-box and WFP range lists to this one source
- [ ] T019 [US1] In `cmd/vpnsvc/main.go`: drop `DefaultPolicy: policies.EnsureDefault`; `policies.InUse` returns the names of profiles with that `PolicyID`; session `Policies` and explainer `PolicyOf` call `policies.ForProfile`
- [ ] T020 [US1] In `internal/ipc/handlers_policy.go`: `policy.save` documents and passes the new shape (`listId` ignored on create); the delete refusal keeps `BAD_REQUEST` with the names; in `internal/ipc/handlers_profile.go` document that `policyId: ""` clears the policy. Extend `tests/contract/ipc_policy_test.go` and `tests/contract/ipc_profile_session_test.go` for create-with-list, rename-renames-list, delete-used-refused-with-names, and clearing a profile's policy
- [ ] T021 [US1] In `cmd/vpnui/service.go`: `SetProfilePolicy(profileID, "")` clears the policy (send `PolicyID: &""`); add a comment that an empty ID means everything through the VPN; add `DeletePolicy(id string) error` calling `policy.delete` (the Rules screen of ui-task.md deletes policies, the GUI could not before); cover both in `cmd/vpnui/service_test.go`

**Checkpoint**: US1 works over IPC with the fake engine; `go test ./...` passes.

---

## Phase 4: User Story 2 - The local network is always reachable (Priority: P1)

**Goal**: No local network option; private ranges always bypass and are always permitted, except the exit's DNS, the tunnel's subnets and whitelisted private ranges.

**Independent Test**: spec US2 Independent Test (lab Q1, Q2) after the unit tests below pass.

### Tests for User Story 2 (write first, see them fail)

- [ ] T022 [P] [US2] In `internal/engine/singbox/compile_test.go` (and `route_blacklist_test.go`, `route_whitelist_test.go`, `dns_test.go`, `proxy_test.go` where they set the field): the route exclusion always contains the local ranges for modes off, blacklist and whitelist; it never contains an `Exit.DNS` address (`10.8.0.1`, `172.29.172.254`) nor any address of `Exit.Subnets` (`10.8.0.0/24`); in whitelist mode a plan prefix `10.20.0.0/16` or `192.168.5.7/32` is not excluded (it goes through the TUN), and in blacklist mode the same prefix is still excluded
- [ ] T023 [P] [US2] In `internal/platform/windows/wfp/plan_test.go`: `Plan` always emits the `permit local <prefix>` filters for every v4 and v6 local range, with no input field controlling it; the rest of the filter set is unchanged (sidecars, loopback, DHCP, TUN, probes, block-all)
- [ ] T024 [P] [US2] In `internal/engine/awg/adapter_test.go`: `Prepare` returns `Exit.Subnets` equal to the masked `[Interface] Address` prefixes (`10.8.0.2/24` gives `10.8.0.0/24`; an IPv6 address gives its masked prefix). In `internal/platform/windows/adapters_test.go`: `AdapterPrefixes` on an unknown alias returns an error and no prefixes
- [ ] T025 [P] [US2] In `internal/session/manager_test.go`: the `wfp.Input` and `singbox.Input` a connect builds carry no local network switch and pass `Exit.Subnets` through; `internal/policy/plan_test.go`: `Plan` has no `AllowLocalNetwork` field (compile-level: delete the assertions that used it)

### Implementation for User Story 2

- [ ] T026 [US2] In `internal/engine/adapter.go`: add `Subnets []netip.Prefix // the tunnel's own address prefixes: they stay in the tunnel (004 FR-007)` to `Exit`
- [ ] T027 [US2] In `internal/policy/plan.go`: delete `Plan.AllowLocalNetwork` (and the T005 bridge)
- [ ] T028 [US2] In `internal/engine/singbox/compile.go`: delete `localRanges` and build the local bypass unconditionally from `policy.LocalRanges` (T018); remove `x.DNS`, every `x.Subnets` prefix and, when `in.Plan.Mode == rules.Whitelist`, every `in.Plan.Prefixes` entry from the set before it becomes route exclusions (plan D4); update the comment to cite 004 FR-006..FR-008
- [ ] T029 [US2] In `internal/platform/windows/wfp/plan.go`: delete `Input.AllowLocalNetwork`, `localV4` and `localV6`, and always emit one local permit per `policy.LocalRanges` prefix (v4 or v6 by family; check `wfp` may import `internal/policy` without a cycle, else move `LocalRanges` to `internal/rules`); update the package and `Plan` comments; drop the `-local` flag in `spikes/s4-wfp/main.go`
- [ ] T030 [US2] In `internal/session/manager.go`: stop setting `AllowLocalNetwork` on `wfp.Input`; nothing else reads it
- [ ] T031 [US2] In `internal/engine/awg/adapter.go`: set `x.Subnets` from `s.Address` (each prefix `.Masked()`) in `Prepare` (plan D5)
- [ ] T032 [US2] In `internal/platform/windows/adapters.go`: add `AdapterPrefixes(alias string) ([]netip.Prefix, error)` that reads the adapter's unicast addresses (`GetAdaptersAddresses`, `OnLinkPrefixLength`) and returns them masked; reuse `sockaddrIP`
- [ ] T033 [US2] In `internal/engine/openvpn/adapter.go`: in `Start`, after the adapter is up, set `a.exit.Subnets` from `windows.AdapterPrefixes(DCOAdapter)`; on error log a warning and leave it empty (the DNS cut-out still applies), do not fail the connect
- [ ] T034 [US2] Delete every remaining `AllowLocalNetwork` / `allowLocalNetwork` reference in Go code (`git grep -n -i allowlocalnetwork -- '*.go'` must be empty); run `go vet ./...` and `go test ./...`

**Checkpoint**: unit tests prove the bypass and its three cut-outs; ready for the lab run.

---

## Phase 5: User Story 3 - Existing data and backups (Priority: P2)

**Goal**: The developer's machine and the lab VM keep their rules across the upgrade; old backups are refused clearly.

**Independent Test**: spec US3 Independent Test with the T001 fixtures.

### Tests for User Story 3 (write first, see them fail)

- [ ] T035 [P] [US3] Add `internal/policy/convert_test.go`: loading the T001 `v1` documents through `Repo` produces exactly `expected-v2` ("Banks" keeps b1, "Work" keeps w2, "Shared" gets a copy of b1 under a new ID, "Default" is gone, lists b2/b3/w1/w3/w4 are gone); the converted documents are saved with `schemaVersion: 2`; a second load does not convert again; a version-3 document fails with the store's unsupported-version error
- [ ] T036 [P] [US3] In `internal/profile` tests (new `internal/profile/sweep_test.go`): `ClearUnknownPolicies(exists)` empties `PolicyID` on profiles whose policy does not exist, leaves the others, and saves only when something changed
- [ ] T037 [P] [US3] In `internal/backup/backup_test.go`: a version-1 envelope fails `Open` with `ErrOlder`; a version-3 envelope still fails with `ErrNewer`; a round trip of version 2 restores a profile with an empty policy. In `tests/contract/ipc_backup_test.go`: `backup.import` of a version-1 file answers `BAD_REQUEST` with `This backup is from an older version of Splitway and cannot be restored.`

### Implementation for User Story 3

- [ ] T038 [US3] Add `internal/policy/convert.go`: `convertV1(raw policies, raw lists) ([]Policy, []rules.List)` with the D6 rules; in `repo.go` set `docVersion = 2` and, when `Store.Load` reports version 1 (read the version from the envelope), decode into a private `policyV1` type, convert, save lists then policies as version 2, all under `r.mu`
- [ ] T039 [US3] Add `ClearUnknownPolicies(exists func(string) bool) (int, error)` to the profile repo in `internal/profile/import.go` (next to `Update`); in `cmd/vpnsvc/main.go` call it once at startup after the policy repo has loaded, and log the count when it is not zero
- [ ] T040 [US3] In `internal/backup/backup.go`: `version = 2`; add `ErrOlder = errors.New("This backup is from an older version of Splitway and cannot be restored.")`; `Open` returns it for `e.Version < version`; in `internal/ipc/handlers_backup.go` map `ErrOlder` to `BAD_REQUEST` with its message; in `internal/backup/restore.go` accept profiles with an empty `PolicyID` and check every policy's `ListID` is in the payload; update `specs/003-post-v1-features/contracts/backup-format.md` (version 2, policy shape) with a line that 004 changed it

**Checkpoint**: the developer's data converts once; `go test ./...` passes.

---

## Phase 6: Polish & Cross-Cutting Concerns

- [ ] T041 [P] Update `docs/user-guide.md`: "Split tunneling" describes a policy as a type plus one list, "no policy" as everything through the VPN, and policies shared by several profiles; replace the "Local network" section with the always-reachable rule and its exceptions; delete mentions of the local network option and of lists shared between policies; mention that a mode change of a policy, or a profile's policy change, reconnects
- [ ] T042 [P] Add `tests/lab/run-004.ps1` for quickstart Q1-Q3 in the house style of `tests/lab/run-backup.ps1` (own-address-vs-server precheck first, results to `<lab>\results\004-<time>.txt`, diagnostics in `finally`, configs read from the lab folder only, never copied); build the bundle into `D:\Projects\Vibecoded\CustomVPNClient-lab\run\004\` with `SplitwaySetup.exe` next to it
- [ ] T043 Ask the user to run `run-004.ps1` in VM `CVPN-Lab` (host VPN off); read the results file; record PASS/FAIL per scenario in `specs/004-simple-policies/quickstart.md`
- [ ] T044 Run quickstart Q4 on the developer's own data: install the build over the current client, check that every profile keeps its rules (mode-off profiles now have no policy) and that the service log shows the conversion once; record the result under Q4 in `specs/004-simple-policies/quickstart.md`
- [ ] T045 Final gate: `go vet ./...`, the project's linter, `go test -race ./...`; `git grep -n -i "allowLocalNetwork\|blacklistListId\|whitelistListId\|EnsureDefault\|DefaultPolicy"` lists only `frontend/` (left for ui-task.md) and specs of features 001-003

---

## Dependencies & Execution Order

### Phase Dependencies

- **Setup (Phase 1)**: none; T001 and T002 run in parallel.
- **Foundational (Phase 2)**: after Setup; T003 before T004; T004 blocks T005-T010; T005-T009 touch different files and can run in parallel once T004 is in; T010 last.
- **US1 (Phase 3)** and **US2 (Phase 4)**: both after Phase 2, independent of each other, except that T028 and T029 need `policy.LocalRanges` from T018, and that both edit `internal/session/manager.go` (T017 and T030) and `internal/policy/plan.go`-adjacent tests: do T017 before T030 if both run at once.
- **US3 (Phase 5)**: after US1 (the conversion targets US1's ownership rules and `ForProfile`).
- **Polish (Phase 6)**: T041 and T042 after US2; T043 after T042; T044 after US3; T045 last.
- **ui-task.md**: after T045; until then `frontend/` does not type-check.

### Within Each User Story

- Tests first, seen failing; then models (`policy`), then repos and services, then IPC and wiring in `cmd/`.

### Parallel Opportunities

- Phase 1: T001, T002.
- Phase 2: T005, T006, T007, T008, T009 after T004.
- US1 tests: T011, T012, T013. US2 tests: T022, T023, T024, T025. US3 tests: T035, T036, T037.
- US1 and US2 phases can run side by side (different packages apart from `manager.go`).
- US2 implementation: T031 and T032 in parallel; T033 after T032.

## Parallel Example: User Story 2

```text
Task: "T022 sing-box exclusion tests in internal/engine/singbox/compile_test.go"
Task: "T023 always-on local permits in internal/platform/windows/wfp/plan_test.go"
Task: "T024 Exit.Subnets from [Interface] Address in internal/engine/awg/adapter_test.go"
```

## Implementation Strategy

### MVP First (User Story 1)

1. Phase 1 and Phase 2: the new shape compiles and the suite is green.
2. Phase 3 (US1): policies own one list; profiles can have none.
3. Stop and validate over IPC with the fake engine.

### Incremental Delivery

1. US1, then US2 with its unit tests, then US3 before installing on the developer's machine (the conversion must exist before real data meets the new code).
2. Lab run (T042, T043) and own-machine check (T044).
3. Then the GUI: [ui-task.md](ui-task.md) with `/impeccable`.
