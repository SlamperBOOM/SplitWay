# Tasks: Bulk Domain Import and Policy Sharing

**Input**: [spec.md](spec.md), [plan.md](plan.md), [quickstart.md](quickstart.md)

**Format**: `[ID] [P?] [Story]`. `[P]` marks tasks that can run concurrently once their listed prerequisites are complete.

## Phase 1 — Setup

The existing Go, Windows lab and Wails tooling covers both stories.

- [X] T001 Confirm the baseline commands in `.github/workflows/installer.yml` and `frontend/package.json` for the targeted Go tests, vet, lint and frontend type-check.

## Phase 2 — Foundational

Both stories reuse the current policy store and authenticated IPC. The sharing-specific repository work belongs to US2.

- [X] T002 Trace the existing import, list refresh and active-session update from `frontend/src/views/Rules.tsx` through `internal/ipc/handlers_rules.go` to `cmd/vpnsvc/main.go` so US1 uses the existing entry points and callback.

## Phase 3 — US1: Import comma-separated domains (P1, MVP)

**Goal**: Paste or open mixed text containing comma-separated domains and receive a separate rule for every valid hostname.

**Independent test**: Paste the six domains in the spec into an empty policy and check the six distinct rules. Run the bulk text scenarios in [quickstart.md](quickstart.md).

### Tests first

- [X] T003 [P] [US1] Add failing cases in `internal/rules/textformat_test.go` for six domains on one row, CRLF and mixed rows, normalization and duplicate counts, empty slots, wildcard entries, original line and entry positions, list limits, a shared comment containing commas and an application path containing commas.
- [X] T004 [P] [US1] Add failing IPC coverage in `tests/contract/ipc_rules_test.go` for append and replace of a comma-separated row, persisted rules, bad-entry coordinates and the existing change notification.

### Implementation

- [X] T005 [US1] Extend `ImportText` in `internal/rules/textformat.go` to split eligible rows, reuse the rule parser and existing limit and deduplication logic, and serialize optional one-based `errors[].entry`. Keep `ParseLine` and legacy text export behavior.
- [X] T006 [P] [US1] Add the optional entry field to the existing import-result type in `frontend/src/api.ts` and add a paste action and line-and-entry messages for English and Russian in `frontend/src/i18n.ts`.
- [X] T007 [US1] Add paste-and-append under the existing rule-file menu in `frontend/src/views/Rules.tsx`, sharing busy state, error reporting and result display with file import. Use the existing refresh flow in `frontend/src/views/Policy.tsx` and make the bulk flow exercisable in `frontend/src/dev/wails-mock.ts`.

## Phase 4 — US2: Share a policy file (P2)

**Goal**: Export one portable policy and import it as a new independent policy.

**Independent test**: Export the mixed whitelist in the spec, confirm one app omission and import the file twice into a clean store. Run the offline preset snapshot and invalid-file checks in [quickstart.md](quickstart.md).

### Tests first

- [X] T008 [P] [US2] Add failing codec cases in `internal/policy/share_test.go` for mode, order, comments, an offline preset snapshot above the own-rule limit, omitted application rules, duplicate normalization, empty lists and rejection of app entries, unknown fields, wrong version, invalid values and oversized documents.
- [X] T009 [P] [US2] Add failing integration cases in `internal/policy/repo_test.go` and `tests/contract/ipc_policy_test.go` for new IDs, same-name copies, an unchanged active-policy callback count, validation before mutation, and restoration of the previous lists document when publication fails in the repository.

### Implementation

- [X] T010 [US2] Implement the share codec in `internal/policy/share.go` with the v1 envelope and field projection in the plan. Enforce the 4 MiB bound, 1–64 character name, blacklist or whitelist mode, allowed rule kinds, normalized uniqueness, source ID syntax, 5,000 own-rule limit and 20,000 total-rule limit. Return the number of omitted apps from export.
- [X] T011 [US2] Add share export and import operations in `internal/policy/repo.go`. Use a consistent policy/list snapshot, validate before persistence, create both IDs, and restore the old list document if publishing the new policy fails.
- [X] T012 [US2] Register `policy.export` and `policy.import` in `internal/ipc/handlers_policy.go`. Carry the JSON document as an embedded value, apply existing policy error mapping and check the IPC envelope limit. Import leaves profile references and the active session untouched.
- [X] T013 [US2] Add Wails bridge calls and file dialogs in `cmd/vpnui/service.go` and `cmd/vpnui/i18n.go`. Bound reads, sanitize the suggested Windows filename, apply the `.splitway-policy` filter, and return cancellation distinctly.
- [X] T014 [US2] Add the Wails types and calls, mock responses, and English and Russian messages in `frontend/src/api.ts`, `frontend/src/dev/wails-mock.ts` and `frontend/src/i18n.ts`. Depend on T013 for the bridge signatures and T007 if delivered after US1.
- [X] T015 [US2] Add import in the empty and populated Policies views and export for the selected policy in `frontend/src/views/Policy.tsx`. Confirm app omissions before the save dialog, follow existing focus and error handling, and select the imported policy after reload.

## Phase 5 — Documentation and verification

- [X] T016 [P] Explain paste, file append and replace, policy sharing, skipped app rules, and assigning an imported policy in `docs/user-guide.md` and `docs/user-guide.ru.md` after the UI actions are available.
- [X] T017 [P] Run the targeted tests and Go suite, vet, lint and frontend type-check using the commands verified in T001 and `frontend/package.json`. Check the Windows GUI for correct reporting and cancellation using `specs/007-policy-sharing/quickstart.md`.
- [X] T018 [P] Run the Windows lab routing scenarios in [quickstart.md](quickstart.md) and record the observed direct and VPN exits for both stories. The feature owner accepted the HTTPS exit checks. Packet capture is outside feature acceptance.

## Dependencies and parallel work

- T001 → T002 → tests for either story. US1 and US2 have independent backend entry points and can be verified separately. Within US1, T003 and T004 can run in parallel. Afterward T005 and T006 can run in parallel before T007.
- Within US2, T008 and T009 can run in parallel. Then follow T010 → T011 → T012 → T013 → T014 → T015. If both stories are in progress, coordinate edits to the shared frontend API, mock, translations and Policies view. US2 can ship independently of the paste action.
- After the relevant implementation is complete, documentation, automated verification and the lab checks can proceed independently.

## Implementation strategy

1. Ship US1 as the MVP through the existing import flow, with both paste and file input.
2. Ship US2 as a complete export/import pair with a portable round trip and explicit acknowledgment of omitted application rules.
