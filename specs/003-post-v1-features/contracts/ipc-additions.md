# Contract: IPC additions for feature 003

Extends [001 ipc-api.md](../../001-vpn-split-tunnel-client/contracts/ipc-api.md): same pipe,
envelope, protocol version `1` and rules (the service validates every request and rejects
unknown fields with `BAD_REQUEST`). Every addition is optional for an older GUI: new result
fields can be ignored, new methods are only called by a GUI that knows them.

## Settings fields

`settings.get` returns them; `settings.set` takes any subset, and an omitted field keeps its
value. `settingsVersion` stays `1`: a document stored by 0.2.x loads with the defaults below.

| Field | Type | Default | Values | Story |
|-------|------|---------|--------|-------|
| `muteNotifications` | bool | `false` | | US1 |
| `language` | string | `"system"` | `"system"`, `"en"`, `"ru"` | US3 |
| `updateCheck` | string | `"unset"` | `"unset"` (not asked yet), `"on"`, `"off"` | US6 |
| `skippedVersion` | string | `""` | empty or semver `X.Y.Z` | US6 |
| `lastUpdateCheck` | string | `""` | empty or RFC 3339 time | US6 |
| `presetUpdates` | bool | `false` | | US5 |
| `keepRunning` | bool | `false` | | US1 |

A value outside the list gives `BAD_REQUEST` and changes nothing. `lastProfileId` stays the
service's to record (001).

`keepRunning` changes the service's start type before it is saved: automatic when on, manual
(on demand) when off; a failure gives `INTERNAL` and saves nothing. The service also applies
the stored value at every start. The GUI reads it on Quit: off stops the service (it
disconnects first), on leaves it. `vpnsvc install` gives interactive users start and stop
rights on the service, so the GUI starts and stops it without a UAC prompt.

## Methods

| Method | Params | Result | Story |
|--------|--------|--------|-------|
| `rules.presets.list` | none | `[{id, name, nameRu?, description, descriptionRu?, mode: "blacklist"\|"whitelist", version: "YYYY-MM-DD", source, ruleCount}]` | US5 |
| `rules.presets.apply` | `{listId, presetId}` | `{list, added, skipped, removed}`: the saved list and what changed; a connected session gets `policy.applied` | US5 |
| `rules.presets.update` | `{presetId, content}` | `{version}`; refused unless newer than the embedded or stored version and every line is valid | US5 |
| `profile.latency` | none | `{results: {<profileId>: {rttMs, via} \| {noAnswer: true, via}}}` within 5 s; `via` is `proxy` (a request through the proxy outbound from the physical network), `tunnel` (a request through the connected tunnel) or `icmp` (ping to the server) | US8 |
| `profile.update` | gains `failoverProfileId` (empty clears; not the profile itself; must exist) | `{profile}` | US8 |
| `backup.export` | `{password}` (at least 10 characters; shorter gives `BAD_REQUEST`) | `{content}` (the `.splitway-backup` file, see backup-format.md) | US9 |
| `backup.import` | `{content, password, mode: "merge"\|"replace"}` | `{profiles, policies, lists}` counts added; replace disconnects first | US9 |
| `subscription.add` | `{url}` (https only) | `{subscription}` after the first fetch | US11 |
| `subscription.list` | none | `[subscription]` (no URL: it is a secret) | US11 |
| `subscription.refresh` | `{id}` | `{subscription}` | US11 |
| `subscription.delete` | `{id, deleteProfiles}` | `{}` | US11 |

A subscription is `{id, title, intervalHours, lastFetch, lastAttempt, lastError?, usage: {upload,
download, total, expire?}, rejected?: [{name, reason}], pendingRemoval?, profileIds?}`; `expire`
is Unix seconds, the other dates RFC 3339. A bad URL (not https, `happ://crypt…`) gives
`BAD_REQUEST`; an unknown id `NOT_FOUND`. Profiles carry `subscriptionId`.

`rules.explain` (001) also accepts a whole link as a `domain` target and checks its host; the
result gains `target`, the value that was checked (feature 003 fix, 2026-12-05).

## Events

| Event | Data | Story |
|-------|------|-------|
| `session.failover` | `{from, to}` profile ids | US8 |
| `subscription.updated` | `{id}`: after add, refresh (also a failed one: `lastError` changed), delete and every scheduled refresh | US11 |

## Error codes

| Code | Meaning |
|------|---------|
| `PRESET_INVALID` | a preset file or update failed to parse, or is not newer |
| `BACKUP_PASSWORD` | wrong backup password |
| `BACKUP_DAMAGED` | the file was changed or truncated (authentication failed), or its content is inconsistent |
| `BACKUP_NEWER` | the file was made by a newer client (format version above 1) |
| `BACKUP_TOO_LARGE` | the backup would exceed 6 MiB |
| `DRIVER_MISSING` | session error (US13): the ovpn-dco driver package is not in the driver store; the message points to Repair in Windows Settings > Apps |
| `SUBSCRIPTION_FETCH_FAILED` | the subscription URL could not be fetched or decoded; the message says why (HTTP status, timeout, over 1 MiB, no links) and never holds the URL |

Applying a preset that would exceed the list limit (20,000 rules with preset rules; the user's own
rules stay limited to 5,000, plan D5) gives `RULE_INVALID` (001) and changes nothing. A rule a
preset added carries `source: "<presetId>"` in `rules.list.get`; `rules.list.save` keeps it.

## Contract tests

One file per area in `tests/contract/`: `ipc_settings_test.go` (new fields), `ipc_presets_test.go`,
`ipc_profile_session_test.go` (latency, failover), `ipc_backup_test.go`, `ipc_subscription_test.go`.
