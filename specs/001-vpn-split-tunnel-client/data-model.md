# Data Model: VPN Client with Split Tunneling

Persistence: versioned JSON in `%ProgramData%\CustomVPNClient\` (`schemaVersion` in every file). Secrets live apart as encrypted blobs referenced by ID.

## Profile

| Field | Type | Rules |
|-------|------|-------|
| `id` | UUID | Immutable, generated on import |
| `name` | string | 1-64 chars, unique (case-insensitive) |
| `protocol` | enum | `amneziawg`, `openvpn`, `vless`, `vmess`, `trojan`, `shadowsocks`; v1 accepts only `amneziawg` and `openvpn`, the others are reserved |
| `settings` | object | Protocol-specific, validated by that protocol's importer (see [contracts/profile-import.md](contracts/profile-import.md)); contains no secrets |
| `secretRef` | string? | ID of encrypted blob (private key, password, UUID, token) |
| `policyId` | UUID | Routing Policy used by this profile; one policy may serve several profiles |
| `killSwitch` | bool | Default `true` (FR-016) |
| `createdAt`, `updatedAt` | timestamp | |

Relations: Profile N:1 Routing Policy. Deleting a profile deletes its secret blob, never its policy.

## Routing Policy

| Field | Type | Rules |
|-------|------|-------|
| `id` | UUID | |
| `name` | string | 1-64 chars |
| `mode` | enum | `off`, `blacklist`, `whitelist` (FR-005) |
| `blacklistListId` | UUID | Rule List used in blacklist mode |
| `whitelistListId` | UUID | Rule List used in whitelist mode (FR-010: each mode keeps its own list) |
| `allowLocalNetwork` | bool | Default `true` (FR-021) |

Validation: switching `mode` never deletes either list. Whitelist mode with an empty list is allowed but yields a warning (User Story 3, scenario 2).

## Rule List

| Field | Type | Rules |
|-------|------|-------|
| `id` | UUID | |
| `name` | string | 1-64 chars |
| `rules` | Rule[] | 0-5,000 entries (SC-005); no two equal normalized rules |

## Rule

| Field | Type | Rules |
|-------|------|-------|
| `kind` | enum | `domain`, `domainWildcard`, `ip`, `cidr`, `app` |
| `value` | string | Normalized on save: lowercase domain without trailing dot; IP canonical form; CIDR with masked host bits; app as absolute Windows path |
| `comment` | string | 0-200 chars |

Validation per kind:
- `domain`: valid hostname (RFC 1123), no wildcard.
- `domainWildcard`: `*.` prefix plus a valid hostname; matches any subdomain but not the apex.
- `ip`: IPv4 or IPv6 literal.
- `cidr`: IPv4 prefix 0-32 or IPv6 prefix 0-128; `/0` is rejected (use mode `off`).
- `app`: absolute path ending `.exe`; matches every executable in that file's folder and its subfolders (FR-008a as amended 2026-11-11), case-insensitively. Compiled to a sing-box `process_path_regex` anchored on the folder. Exception: an executable in a drive root, directly in a top-level folder, or under `X:\Windows\` matches only itself (`process_path`).

**Precedence** (FR-009), most specific first: `app` > `ip` > `domain` > `domainWildcard` (longer suffix wins) > `cidr` (longer prefix wins). The result always reports the winning rule. Within one list all rules share one action determined by mode (blacklist: bypass; whitelist: tunnel), so precedence matters only for explanation and for the evaluator's deterministic choice of "which rule matched".

## Settings (global)

| Field | Type | Default |
|-------|------|---------|
| `startWithWindows` | bool | `false` (FR-024) |
| `connectOnStart` | bool | `false` (FR-024) |
| `lastProfileId` | UUID? | none |
| `logLevel` | enum | `info` |

## Connection Session (runtime, not persisted except last error)

| Field | Type | Notes |
|-------|------|-------|
| `profileId` | UUID | |
| `state` | enum | See state machine |
| `startedAt` | timestamp | |
| `bytesUp`, `bytesDown` | uint64 | Live totals (FR-004) |
| `lastError` | {code, message}? | Message never contains secrets |
| `attempt` | int | Reconnect attempt counter |

### State machine

```text
Disconnected --connect--> Connecting --policy applied + probe ok--> Connected
Connecting --error/timeout--> Failed --error event published, automatic--> Disconnected
Connected --unexpected drop / network change--> Reconnecting
Reconnecting --success--> Connected
Reconnecting --credentials rejected--> Failed
Reconnecting --user cancel--> Disconnected
Connected --disconnect--> Disconnected
Connecting --disconnect--> Disconnected      (user abort; also a new connect, FR-022)
Reconnecting --disconnect--> Disconnected
```

Rules:
- `Failed` is transient: the service publishes the error (kept in `lastError`) and moves to `Disconnected` at once; the GUI keeps showing `lastError` until the user dismisses it.
- Reconnect pauses grow from 1 s and are capped at 60 s (FR-023); only a rejected-credentials error ends `Reconnecting` by itself.
- `Connected` is entered only after policy filters are installed and a verification probe confirms a tunneled and a bypassed destination use the expected path (FR-017).
- While `Reconnecting`, kill-switch filters stay installed when `killSwitch` is true; when false, filters are removed and direct routing is restored, state still shows `Reconnecting` (FR-023, User Story 5).
- Only one session exists at a time (FR-022); `connect` during another session first runs `disconnect`.
- On crash or exit, startup recovery removes stale filters and adapters (FR-018).
