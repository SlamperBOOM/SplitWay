# Feature Specification: Simple Policies and an Always-Reachable Local Network

**Feature Branch**: `master` (single-developer project, no feature branch; spec folder `004-simple-policies`)

**Created**: 2026-12-08

**Status**: Implemented except the lab runs (T043, T044), which need the lab VM and the developer's machine; the GUI follows in ui-task.md

**Input**: Decisions from the tab redesign session on 2026-12-08 (`.impeccable/mocks/tabs/choices.md`): "A policy should define exactly one type, blacklist or whitelist, and one set of rules. One policy can be used by several profiles." "Remove the local network option: local network devices and localhost are always reachable whatever the settings." "Everything through the VPN is a profile with no policy." "Private addresses go directly, except the tunnel's own subnet and its DNS server, and a range a whitelist names explicitly."

## Context

Today a profile points at a policy, a policy has a mode (off, blacklist, whitelist), a local network option and two rule lists (one per mode), and a rule list can be shared by several policies. The redesign found this three-layer model too hard to explain: the Rules screen needed a profile picker, a policy picker, an "used by" line and a "list shared with" note at once.

This feature simplifies the model in the service. The GUI follows in a separate task, [ui-task.md](ui-task.md), applied with the impeccable skill.

There are no users besides the developer (memory "No users yet"). Stored data on the developer's machine and the lab VM is converted once; nothing else needs compatibility.

## User Scenarios & Testing *(mandatory)*

### User Story 1 - A policy is one type and one list (Priority: P1)

The developer creates a policy "Banks and government" as a blacklist with 128 rules and gives it to two profiles. Another profile has no policy, so everything goes through the VPN. Changing the policy's type from blacklist to whitelist keeps its rules and changes what they mean.

**Why this priority**: Every later change (GUI, local network handling) builds on the new shape of the data.

**Independent Test**: Through IPC only, create two policies, assign one to two profiles, leave a third profile without a policy, connect each profile with the fake engine, and check the routing plan; delete a policy that no profile uses.

**Acceptance Scenarios**:

1. **Given** a new policy, **When** it is saved, **Then** it has a name, a type (blacklist or whitelist) and exactly one rule list that belongs to it alone.
2. **Given** a policy used by two profiles, **When** a rule is added to it, **Then** both profiles apply the rule live without reconnecting (as FR-011 of 001).
3. **Given** a profile without a policy, **When** it connects, **Then** all traffic goes through the VPN except the local network (User Story 2).
4. **Given** a newly imported profile or a profile from a subscription, **When** it is created, **Then** it has no policy.
5. **Given** a connected profile, **When** its policy's type changes, **Then** the session reconnects with the new type and the same rules.
6. **Given** a policy that a profile uses, **When** the user deletes it, **Then** the service refuses with a message that names the profiles; a policy no profile uses is deleted together with its rule list.
7. **Given** a profile, **When** its policy is cleared, **Then** the session reconnects with everything through the VPN.

---

### User Story 2 - The local network is always reachable (Priority: P1)

While connected, the printer, the NAS, the router and other devices on private addresses stay reachable on every profile, with or without a policy, with or without the kill switch. There is no option for it. The exceptions are the tunnel's own subnet and its DNS server, which stay inside the tunnel, and a private range that a whitelist names explicitly, which goes through the VPN.

**Why this priority**: The option was off in some profiles by accident and made printers disappear; the GUI redesign removed it.

**Independent Test**: In the lab VM, connect an AmneziaWG profile with the kill switch on and no policy; reach a host on the LAN and the exit's DNS server; then add a whitelist that names a private range served behind the VPN and check that range goes through the tunnel.

**Acceptance Scenarios**:

1. **Given** any connected profile, **When** a program contacts an address in `10.0.0.0/8`, `172.16.0.0/12`, `192.168.0.0/16`, `169.254.0.0/16`, `224.0.0.0/4`, `255.255.255.255/32`, `fe80::/10`, `fc00::/7` or `ff00::/8`, **Then** the traffic goes directly and the kill switch permits it.
2. **Given** an exit whose DNS server or tunnel address lies in a private range (Amnezia `172.29.172.254`, OpenVPN `10.8.0.1`), **When** the session is up, **Then** traffic to that DNS server and to the tunnel's own subnet goes through the tunnel.
3. **Given** a whitelist that names `10.20.0.0/16` or an address inside a private range, **When** the session is up, **Then** traffic to it goes through the VPN.
4. **Given** a blacklist that names a private range, **When** the session is up, **Then** nothing changes: the range already goes directly.
5. **Given** loopback traffic (`127.0.0.0/8`, `::1`), **When** any session is up, **Then** it is never routed or blocked (unchanged).

---

### User Story 3 - Existing data and backups (Priority: P2)

The developer upgrades the test machine and the lab VM. Policies and rule lists are converted once; profiles keep working. A backup made before the upgrade is refused with a clear message.

**Why this priority**: Only two machines have data, but losing the developer's rules would cost hours.

**Independent Test**: Put version-1 `policies` and `rulelists` documents (testdata) in a store, start the repo, and compare the converted documents with the expected ones; restore a backup of the old format and see the refusal.

**Acceptance Scenarios**:

1. **Given** a version-1 policy in blacklist or whitelist mode, **When** the service starts, **Then** it becomes a policy of that type with its active list; the other list is dropped.
2. **Given** a version-1 policy in mode off, **When** the service starts, **Then** every profile that used it has no policy afterwards and the policy is removed with its lists.
3. **Given** a rule list two version-1 policies shared, **When** they are converted, **Then** each policy gets its own copy.
4. **Given** a backup file in the old format, **When** the user restores it, **Then** the service refuses with "This backup is from an older version of Splitway and cannot be restored."

### Edge Cases

- A profile points at a policy ID that no longer exists (hand-edited store): it connects as "no policy" and the service logs a warning.
- A whitelist with no rules: as today, the session warns that nothing uses the VPN.
- A whitelist names `0.0.0.0/0` or a range larger than a private range: only the private part matters for this exception; the rest follows the whitelist as today.
- The exit is a proxy outbound (VLESS and others): it has no tunnel subnet; only its DNS exception applies.
- Two policies with the same name: allowed, as today (names are labels).

## Requirements *(mandatory)*

### Functional Requirements

- **FR-001**: A policy MUST have a name (1-64 characters), a mode `blacklist` or `whitelist` (the GUI calls it the type), and one rule list ID. Mode `off` MUST NOT be accepted for a policy.
- **FR-002**: A rule list MUST belong to exactly one policy. Creating a policy creates its empty list; deleting a policy deletes its list.
- **FR-003**: A profile's policy ID MAY be empty. An empty or unknown policy ID MUST route everything through the VPN (plan mode off).
- **FR-004**: Import and subscription sync MUST create profiles with an empty policy ID. The service MUST NOT create a "Default" policy any more.
- **FR-005**: Deleting a policy that a profile uses MUST be refused with `BAD_REQUEST` and a message naming the profiles.
- **FR-006**: The local network ranges listed in User Story 2 MUST always bypass the tunnel and MUST always be permitted by the kill switch. The `allowLocalNetwork` field MUST be removed from policies, plans, the kill-switch input and IPC.
- **FR-007**: The exit's DNS servers and the tunnel's own subnets MUST be cut out of the local bypass, so they stay in the tunnel. AmneziaWG takes the subnets from `[Interface] Address`; OpenVPN from the addresses on its adapter after connect; proxy exits have none.
- **FR-008**: In whitelist mode, the parts of the local ranges that the plan's prefixes cover MUST be cut out of the local bypass, so they go through the VPN.
- **FR-009**: A change of a profile's policy, or of the type of the policy it uses, MUST reconnect a connected session; rule edits MUST still apply live.
- **FR-010**: The `policies` and `rulelists` documents MUST move to schema version 2. Version-1 documents MUST be converted once as in User Story 3 and saved as version 2.
- **FR-011**: The backup format version MUST increase; restoring an older backup MUST be refused with the message in User Story 3, scenario 4.
- **FR-012**: `rules.explain` MUST answer for a profile without a policy: every target goes through the VPN, except local addresses, which go directly.

### Key Entities

- **Policy**: `id`, `name`, `mode` (`blacklist` | `whitelist`; shown as "type" in the GUI), `listId`. Used by zero or more profiles.
- **Rule list**: unchanged fields (`id`, `name`, `rules`), now owned by exactly one policy; its name follows the policy's name.
- **Profile**: `policyId` may be empty (no policy: everything through the VPN).
- **Exit** (engine): gains `Subnets`, the tunnel's own address prefixes.

## Success Criteria *(mandatory)*

- **SC-001**: A profile without a policy and with the kill switch on reaches a LAN printer or NAS in the lab VM.
- **SC-002**: The lab leak test (quickstart.md) shows no direct traffic outside the local ranges, the server addresses and the blacklist for any profile.
- **SC-003**: The developer's existing policies and rules survive the upgrade unchanged in meaning, except mode-off policies, which become "no policy".
- **SC-004**: `go vet ./...`, the linter and `go test ./...` pass; the tests for the plan, the sing-box compiler, the kill-switch plan and the conversion were written first and seen failing.

## Assumptions

- The GUI is changed in [ui-task.md](ui-task.md) after this feature; until then `frontend/` does not type-check against the new IPC shapes.
- Presets keep working on a rule list ID; their mode hint (blacklist presets, whitelist presets) is compared with the policy's type in the GUI.
- Loopback stays as today: the kill switch permits it and it never enters the TUN.
