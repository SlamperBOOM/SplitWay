# Contract: backup file `.splitway-backup` (feature 003, User Story 9)

One UTF-8 JSON object on one line, made by the service (`backup.export`) and read by it
(`backup.import`). The GUI only saves and opens it as text.

**Changed by feature 004** (simple policies): format version 2. A policy has one list
(`{id, name, mode, listId}`, mode `blacklist` or `whitelist`), a profile's `policyId` may be empty,
and version-1 files are refused with "This backup is from an older version of Splitway and cannot
be restored." (`BAD_REQUEST`).

## Envelope

```json
{"format":"cvpn-backup","version":2,
 "kdf":{"name":"argon2id","t":3,"mKiB":65536,"p":4,"salt":"<base64, 16 bytes>"},
 "check":"<base64, 16 bytes>","nonce":"<base64, 12 bytes>","ciphertext":"<base64>",
 "sha256":"<64 hex digits>"}
```

| Field | Meaning |
|-------|---------|
| `format` | always `cvpn-backup` |
| `version` | `2`. A higher value is a file from a newer client: refused with "made by a newer version"; a lower one is refused as older (004) |
| `kdf` | Argon2id parameters and the random salt. Accepted ranges on import: `t` 1-10, `mKiB` 8192-1048576, `p` 1-16 |
| `check` | first 16 bytes of HMAC-SHA-256(key2, `"cvpn-backup check"`); tells a wrong password from a damaged file |
| `nonce` | random 12-byte AES-GCM nonce |
| `ciphertext` | AES-256-GCM of the payload under key1, with the header as additional data |
| `sha256` | SHA-256 (hex) of the envelope serialised with `sha256` empty: catches accidental damage anywhere, so a changed salt or check is reported as damage, not as a wrong password |

All base64 is standard with padding and decoded strictly. Unknown fields make the file damaged.

**Keys**: `Argon2id(password, salt, t, mKiB, p)` gives 64 bytes: key1 (bytes 0-31) for AES-256-GCM,
key2 (bytes 32-63) for `check`. The password has at least 10 characters (Unicode code points).

**Additional data**: the envelope serialised with `ciphertext` and `sha256` empty (so `format`,
`version`, `kdf`, `check` and `nonce` are authenticated).

**Open order**: parse (fail: damaged) → `format` and `sha256` (damaged) → `version` > 2 (newer)
or < 2 (older) → base64 and KDF ranges (damaged) → derive keys → `check` (wrong password) →
AES-GCM open (damaged).

## Payload (plaintext JSON)

```json
{"createdAt":"<RFC 3339>","clientVersion":"0.3.0",
 "profiles":[{"profile":{...stored profile, secretRef dropped...},"secrets":{"PrivateKey":"..."}}],
 "policies":[...stored policies...],"lists":[...stored rule lists...],
 "settings":{...stored settings...}}
```

Secrets travel only inside the ciphertext. The file is refused beyond 6 MiB (`BACKUP_TOO_LARGE`),
below the 8 MiB IPC message limit.

## Import

Everything is validated before anything changes (FR-020): each profile (protocol known, name
valid, settings readable for its protocol, a server, the protocol's required secrets) and each
rule list (`List.Validate`); a policy must name a list of the backup, and a profile with a policy must name a policy of the backup (an empty `policyId` is allowed). Any failure changes
nothing and gives `PROFILE_INVALID` or `RULE_INVALID` with the item's name, or `BACKUP_DAMAGED` when a
policy or profile names a list or policy the backup does not hold. A file from a newer format gives
`BACKUP_NEWER`.

Subscriptions are not in a backup: restored profiles lose their `subscriptionId` and become
ordinary profiles.

- **merge**: everything gets new ids; policy, list and backup-profile links follow; a profile or
  policy name that already exists gets " (2)", " (3)", ...; settings stay as they are.
- **replace**: the session is disconnected, every profile, policy and list is removed and the
  backup's are stored with their own ids. Settings are restored except the ones that belong to
  this computer (`startWithWindows`, `keepRunning`, `updateCheck`, `presetUpdates`, `lastUpdateCheck`, `skippedVersion`).

Result: `{profiles, policies, lists}`, the counts stored.
