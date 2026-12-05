# Contract: GUI <-> Service IPC

Transport: Windows named pipe `\\.\pipe\CustomVPNClient`. The pipe ACL grants access to the interactive user group and Administrators only. One JSON message per line (newline-delimited UTF-8), protocol version `1`.

## Envelope

```json
{ "v": 1, "id": "req-17", "method": "profile.import", "params": { } }
{ "v": 1, "id": "req-17", "result": { } }
{ "v": 1, "id": "req-17", "error": { "code": "PROFILE_INVALID", "message": "line 4: unknown key" } }
{ "v": 1, "event": "session.state", "data": { } }
```

Rules:
- The service validates every request against the schema below and rejects unknown methods and fields with `BAD_REQUEST`.
- Requests never carry file paths to execute or command lines. File import sends content, not a path the service opens on the GUI's behalf (except `rules.import`/`profile.import` with `content`).
- Errors use stable `code` strings; `message` is human-readable and never includes secrets.
- A client that connects first calls `hello`; the service answers with its version and refuses incompatible `v`.

## Methods

| Method | Params | Result | Spec |
|--------|--------|--------|------|
| `hello` | `{clientVersion}` | `{serviceVersion, protocol: 1}` | |
| `profile.list` | none | `Profile[]` (no secrets), each with `server` ("host:port" for display, feature 003) | FR-003 |
| `profile.import` | `{content, sourceName?}` | `{profile}` or error | FR-001, FR-002 |
| `profile.update` | `{id, name?, policyId?, killSwitch?, settings?}` | `{profile}` | FR-003 |
| `profile.delete` | `{id}` | `{}` | FR-003 |
| `policy.list` / `policy.get` / `policy.save` / `policy.delete` | policy object or `{id}` | policy or list | FR-005 |
| `rules.list.get` / `rules.list.save` | list object or `{id}` | list | FR-006, FR-007 |
| `rules.import` | `{listId, content, mode: "append"\|"replace"}` | `{added, skipped, errors:[{line,message}]}` | FR-012 |
| `rules.export` | `{listId}` | `{content}` | FR-012 |
| `rules.explain` | `{profileId, target:{kind, value}}` | `{action: "tunnel"\|"bypass", matchedRule?, resolvedIPs?, sharedIPWarning?}` | FR-013 |
| `session.connect` | `{profileId}` | `{}` (progress via events) | FR-004 |
| `session.disconnect` | none | `{}` | FR-004 |
| `session.cancelReconnect` | none | `{}` | FR-023 |
| `session.status` | none | `Session` | FR-004 |
| `settings.get` / `settings.set` | settings fields | settings | FR-024 |
| `logs.export` | `{}` | `{content}` (redacted) | FR-020 |

## Events (service to GUI)

| Event | Data |
|-------|------|
| `session.state` | `{state, profileId, attempt, error?}` |
| `session.traffic` | `{bytesUp, bytesDown}` once per second while connected |
| `policy.applied` | `{profileId, ruleCount, durationMs}` after a live rule edit (SC-004) |
| `warning` | `{code, message}` (e.g. `WHITELIST_EMPTY`, `LOCAL_NETWORK_BLOCKED`) |

## Error codes

`BAD_REQUEST`, `NOT_FOUND`, `PROFILE_INVALID`, `PROFILE_DUPLICATE_NAME`, `RULE_INVALID`, `ENGINE_START_FAILED`, `AUTH_FAILED`, `SERVER_UNREACHABLE`, `POLICY_APPLY_FAILED`, `VERIFY_FAILED`, `INSUFFICIENT_RIGHTS`, `INTERNAL`.

## Contract tests

`tests/contract/ipc_test.go` runs each method with a valid request, an unknown field, a wrong type, and an oversized payload (limit 8 MiB), against the real server with a fake session manager. Event ordering for connect, drop, reconnect, and cancel is asserted.
