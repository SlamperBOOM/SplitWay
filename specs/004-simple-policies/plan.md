# Implementation Plan: Simple Policies and an Always-Reachable Local Network

**Branch**: `master` (no feature branch; folder `004-simple-policies`) | **Date**: 2026-12-08 | **Spec**: [spec.md](spec.md)

**Input**: Feature specification from `specs/004-simple-policies/spec.md`

## Summary

Service-side change behind the tab redesign. `policy.Policy` loses the mode `off`, the second list and `AllowLocalNetwork`; it gets one `ListID`. A profile with an empty `PolicyID` routes everything through the VPN. The local network bypass becomes unconditional in `singbox.Compile` and `wfp.Plan`, with three cut-outs: the exit's DNS servers (exists today), the tunnel's own subnets (new `engine.Exit.Subnets`) and, in whitelist mode, the plan's prefixes. Stored documents move to schema version 2 with a one-time conversion; the backup format moves to version 2 and refuses version 1. The GUI is out of scope here and follows in [ui-task.md](ui-task.md).

## Technical Context

**Language/Version**: Go 1.26 (service, GUI backend), TypeScript 5.9 + React 19 (GUI, not changed here)

**Primary Dependencies**: unchanged (`go4.org/netipx` for prefix sets, sing-box 1.14.4 pinned).

**Storage**: `%ProgramData%\Splitway`; `policies` and `rulelists` documents go from `schemaVersion` 1 to 2; `profiles` keeps version 1 (an empty `policyId` was already representable).

**Testing**: `go test ./...` (unit, `tests/contract`, `tests/integration` with the fake engine); lab VM run `tests/lab/run-004.ps1` for the leak test (Constitution, Development Workflow).

**Target Platform**: Windows 11 x64.

**Constraints**: test-first for the plan, the sing-box compiler, `wfp.Plan` and the conversion (Constitution IV); fail-closed (Constitution III): a policy that cannot be read fails the connect, it never silently becomes "no policy", except an ID that does not exist (edge case in spec).

## Decisions

- **D1 Data shape**: `policy.Policy{ID, Name, Mode rules.Mode, ListID string}` with JSON `id`, `name`, `mode`, `listId`. `Validate` accepts only `rules.Blacklist` and `rules.Whitelist`. `rules.Mode` keeps `Off` for plans and matching.
- **D2 No policy**: `policy.None` is the zero-ID value `Policy{Mode: rules.Off}`. `Repo.Get("")` and `Repo.Get(unknown ID)` for a profile return `None`; the unknown case logs a warning in the session. `Repo.Get` called by `policy.get` IPC with an unknown ID still answers `NOT_FOUND`: the fallback lives in a new `Repo.ForProfile(id)` used by the session and the explainer.
- **D3 Ownership**: `SavePolicy` with an empty ID creates the policy and its empty list named after it. `SavePolicy` for an existing policy ignores a changed `ListID` and renames the list when the policy's name changes. `DeletePolicy` removes the policy and its list. `InUse` returns the names of the profiles that use it.
- **D4 Local bypass**: `singbox.Compile` always builds the bypass from `localRanges`, then removes `Exit.DNS`, `Exit.Subnets`, and in whitelist mode every `Plan.Prefixes` entry. `wfp.Plan` always permits the local ranges; the `AllowLocalNetwork` input disappears. A whitelisted private range enters the TUN by routing; the WFP permit only matters for traffic that leaves directly.
- **D5 Tunnel subnets**: AmneziaWG: `Settings.Address` masked (`awg.Prepare`). OpenVPN: `windows.AdapterPrefixes(DCOAdapter)` read in `openvpn.Start` after the adapter has its address. Proxy exits and the fake engine: none.
- **D6 Conversion (v1 to v2)**: in `policy.Repo`, a version-1 `policies` document is converted on first load under the repo lock: blacklist or whitelist policy keeps its ID, name and mode, `ListID` = its active list; a list already taken by an earlier policy is copied under a new ID; mode-off policies are dropped; lists no policy owns are dropped. Rule lists are saved first, then policies (a policy never points at a missing list). After the conversion, `cmd/vpnsvc` calls `profile.Repo.ClearUnknownPolicies(exists)`, which empties `PolicyID` on profiles whose policy does not exist.
- **D7 Default policy**: `Repo.EnsureDefault` and `profile.Repo.DefaultPolicy` are deleted; import and subscription sync set `PolicyID: ""`.
- **D8 Reconnect key**: `session.policyKey` drops `allowLocal`; it keeps policy ID, mode and kill switch.
- **D9 Backup**: `internal/backup` `version = 2`; `Open` returns a new `ErrOlder` for `e.Version < version`; the IPC maps it to `BAD_REQUEST` with the spec's message. `Restore` validates `Policy.ListID` against the restored lists and accepts profiles with an empty policy.
- **D10 GUI bridge**: `cmd/vpnui/service.go` `CreatePolicy(name, mode)` replaces `CreatePolicy(name, shareFrom)`; `SetProfilePolicy` accepts an empty ID. `frontend/` changes belong to [ui-task.md](ui-task.md).

## IPC changes (contract)

| Method | Before | After |
|--------|--------|-------|
| `policy.save` | `{id?, name, mode: off\|blacklist\|whitelist, blacklistListId, whitelistListId, allowLocalNetwork}` | `{id?, name, mode: blacklist\|whitelist}`; returns the policy with `listId`. Create makes the list; `listId` in the request is ignored |
| `policy.list`, `policy.get` | old shape | `{id, name, mode, listId}` |
| `policy.delete` | refuses with "the policy is used by a profile" | refuses with "the policy is used by: <profile names>" |
| `profile.update` | `policyId` required when present | `policyId: ""` clears the policy |
| `rules.explain` | needs the profile's policy | answers for "no policy" too (FR-012) |
| `backup.import` | version 1 | version 2; version 1 is refused (FR-011) |

`rules.list.get`, `rules.list.save`, `rules.import`, `rules.export`, `rules.presets.*` are unchanged; they take the policy's `listId`.

## Project Structure (files this feature touches)

```text
internal/policy/          policy.go, plan.go, repo.go, explain.go, convert.go (new), testdata/v1/ (new)
internal/profile/         import.go, subscription.go, profile repo sweep
internal/session/         manager.go
internal/engine/          adapter.go (Exit.Subnets), awg/adapter.go, openvpn/adapter.go
internal/engine/singbox/  compile.go
internal/platform/windows/ adapters.go (AdapterPrefixes), wfp/plan.go
internal/backup/          backup.go, restore.go
internal/ipc/             handlers_policy.go, handlers_profile.go, handlers_backup.go
cmd/vpnsvc/               main.go
cmd/vpnui/                service.go
spikes/s4-wfp/            main.go (drop the -local flag)
docs/                     user-guide.md
tests/contract/, tests/integration/, tests/lab/run-004.ps1
```
