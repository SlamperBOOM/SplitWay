# Implementation Plan: Bulk Domain Import and Policy Sharing

**Spec**: [spec.md](spec.md)

## Technical Context

Splitway targets Windows 11. The privileged service and Wails bridge use Go. The frontend uses React and TypeScript. Existing policy and rule-list documents hold the imported objects without a migration. Reuse authenticated IPC, the rules normalizer, repository and file dialogs. No dependencies are required.

## Constitution Check

- **I–II**. Engines, adapters and crypto remain outside this feature.
- **III**. Text imports use the existing live rule-update flow. Policy import creates an unassigned policy. The lab verifies tunnel and bypass traffic after explicit assignment.
- **IV**. Text and policy parsing and validation are test-first.
- **V**. The GUI reads and writes user-selected files under the user's account. The service receives data over authenticated IPC and validates it before writing policy state.
- **VI**. The share schema excludes profile data and app rules. Errors and logs avoid full rule lists and file contents. Sharing is offline.
- **VII**. Reuse the text import path and existing policy storage. Use a single versioned share format.

## US1 — Text import

Extend `ImportText` in `internal/rules/textformat.go`. Keep `ParseLine` as the single-rule grammar used by existing callers, including the preset parser. For a non-`app:` row, split commas only in the portion preceding the existing whitespace-prefixed inline comment. Pass nonempty parts through the existing parser and restrict comma entries to domain or wildcard. Use the existing per-list deduplication and limit accounting. Keep `errors[].line` as the one-based input line. Add optional `errors[].entry` for the one-based comma position, including empty slots in the position count. Preserve existing file append and replace behavior and text export.

Add a paste action in `frontend/src/views/Rules.tsx` that calls the existing append API and displays the same import report as file import. Reload the selected rule list through `frontend/src/views/Policy.tsx`. Update `frontend/src/api.ts`, `frontend/src/i18n.ts` and the Wails mock for the result shape and UI.

## US2 — Policy file

The v1 file is a UTF-8 JSON object with `format: "splitway-policy"`, `version: 1`, `name`, `mode`, and `rules` (an array, including when empty). Rule fields are `kind`, `value`, optional `comment`, and optional `source`. A source is the snapshot's preset identifier in the existing form `^[a-z0-9][a-z0-9-]{0,31}$`. It is only a grouping label on import. Do not fetch a preset, resolve a path from the identifier, or replace the snapshot with the local catalogue. The UI already displays labels for sources absent from its local catalogue. Preserve source grouping to support existing lists that exceed the 5,000-own-rule limit due to presets. Share files are bounded to 4 MiB and checked against the existing IPC envelope limit.

In `internal/policy/share.go`, encode an explicit projection of one policy and its portable rules and return the omitted-app count. Strictly decode one object, reject unknown fields and extra JSON values, validate header, policy and rule types, normalize rule values and reject duplicates after normalization. Reuse the existing policy and list constraints, including 1–64 characters for the name, 5,000 own rules and 20,000 rules in total. Errors reference an invalid field or rule index without echoing file content. Export validates the generated payload against the same constraints before presenting it to the user.

In `internal/policy/repo.go`, read the policy and list together under the repository lock for export. For import, validate before writing, generate both IDs and persist the populated list before publishing its owning policy. Share the existing create path where practical. Restore the previous lists document if publishing the new policy fails. Handle a rollback failure explicitly and keep any residual list detached from published policies.

Add `policy.export {id} → {document, omittedApps}` and `policy.import {document} → Policy` in `internal/ipc/handlers_policy.go`, carrying the document as an embedded JSON value. Use existing policy error mapping. Import has no active-session change callback because the new policy has no profile associations. Import errors cannot leave an empty or partially populated policy visible.

Add the bridge in `cmd/vpnui/service.go` and dialog strings in `cmd/vpnui/i18n.go`. Use a bounded read for the selected policy file and validate its size in IPC too. Offer a filename with the policy name sanitized for Windows and a `.splitway-policy` extension. Expose open/import, prepare export and save actions so the UI can report omitted apps and confirm before the save dialog. Reuse the existing policy reload and selection flow, error banners and dialog focus management.
