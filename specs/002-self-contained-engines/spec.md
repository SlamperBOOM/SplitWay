# Feature Specification: Self-Contained Engines

**Feature Branch**: `master` (single-developer project, no feature branch; spec folder `002-self-contained-engines`)

**Created**: 2026-11-29

**Status**: Draft

**Input**: User description: "Self-contained engines (option A, from tasks.md "Deferred after v1" in specs/001-vpn-split-tunnel-client). The client must not install OpenVPN or AmneziaWG as separate programs. AmneziaWG: embed amneziawg-go (MIT) in vpnsvc with a private wintun.dll, replacing amneziawg.exe /installtunnelservice (the engine owns the tunnel lifecycle and the 3.1 obfuscation fields). OpenVPN: ship a private openvpn.exe and its DLLs under engines\openvpn\ (still a separate process, GPL-2: publish or offer the matching source), and install the ovpn-dco driver from our installer (check the driver's licence and leave it in place on uninstall if another OpenVPN uses it). Then the installer drops the engine MSIs, engines.lock pins the private files, recovery and the lab scripts follow, and US1-US5 rerun in the VM for both exits. A single process is not a goal: no mature Go OpenVPN exists, and linking OpenVPN or sing-box would put our binary under the GPL. This changes research R3 and R4 of feature 001."

## Context

Feature 001 shipped a client whose installer also installs the official OpenVPN and AmneziaWG programs, each with its own Start menu entry, Apps entry, tray icon or service, and update cycle. The client only borrows their engine files. Users see three products where they asked for one, can break the client by uninstalling or upgrading "the other" program, and keep those programs after removing the client. This feature makes the client carry everything it needs for both protocols, privately, so it installs and uninstalls as a single product. The user-facing behaviour of feature 001 (connecting, split tunneling, kill switch, reconnect, recovery) does not change.

## User Scenarios & Testing *(mandatory)*

### User Story 1 - One product on a clean machine (Priority: P1)

A user runs the client installer on a Windows 11 machine that has never had OpenVPN or AmneziaWG. After installation, only one new program appears (in Apps, the Start menu, and the tray). The user imports an AmneziaWG 3.1 profile and an OpenVPN profile and connects with each.

**Why this priority**: This is the whole point of the feature. Without it nothing else here has value.

**Independent Test**: On a clean VM, install, then check that Apps lists only the client, no OpenVPN or AmneziaWG program folders, services, or Start menu entries exist, and that both protocols connect and route traffic through the VPN.

**Acceptance Scenarios**:

1. **Given** a clean Windows 11 machine, **When** the user runs the installer, **Then** installation finishes with one consent prompt and Apps lists only the client.
2. **Given** the client installed on a clean machine, **When** the user connects an AmneziaWG 3.1 profile, **Then** the state reaches "Connected" and the public IP becomes the server's IP.
3. **Given** the client installed on a clean machine, **When** the user connects an OpenVPN profile, **Then** the state reaches "Connected" and the public IP becomes the server's IP.
4. **Given** the client installed, **When** the user looks for separately installed VPN programs (Apps, Start menu, services, tray), **Then** there are none besides the client.

---

### User Story 2 - Upgrade from the previous version (Priority: P2)

A user who has version 0.1.x (installed together with the official OpenVPN and AmneziaWG programs) installs the new version. Profiles, rules, policies, and settings stay. The client now uses its own engines. The separately installed OpenVPN and AmneziaWG programs are left untouched, because the user may use them for other things.

**Why this priority**: Existing installs must keep working after the update; losing profiles or breaking another program the user relies on would be worse than the problem this feature solves.

**Independent Test**: In a VM with 0.1.3 and both official programs installed, install the new version, then confirm that all profiles connect, rules still apply, and the official programs still start and are still listed in Apps.

**Acceptance Scenarios**:

1. **Given** 0.1.x with profiles and rules, **When** the user installs the new version, **Then** all profiles, rule lists, policies, and settings are present and each profile connects.
2. **Given** the official OpenVPN or AmneziaWG program installed, **When** the client connects or disconnects, **Then** it does not start, stop, change, or depend on that program.
3. **Given** the upgrade is done, **When** the user uninstalls the official OpenVPN or AmneziaWG program, **Then** the client still connects with both protocols.

---

### User Story 3 - Everything else behaves exactly as before (Priority: P2)

Every behaviour shipped in feature 001 works the same with the new engines, for both exits: blacklist and whitelist split tunneling, the kill switch during drops, automatic reconnect, recovery after a crashed service, rule edits while connected, start with Windows, and log export without secrets.

**Why this priority**: The change replaces the foundation under every feature; a silent regression in the kill switch or recovery would be a security failure.

**Independent Test**: Rerun the feature 001 lab suite (US1-US5 and the quickstart checks) in the VM against the new build for both an AmneziaWG and an OpenVPN profile, with zero failures.

**Acceptance Scenarios**:

1. **Given** each exit, **When** the feature 001 lab suite runs, **Then** every check passes with the same results as on 0.1.3.
2. **Given** a connection with the kill switch on, **When** the client's service is killed, **Then** no traffic leaks, and the next service start removes every leftover tunnel adapter, route, filter, and engine process.
3. **Given** a connection, **When** the user disconnects, **Then** no tunnel adapter, route, or engine process remains.

---

### User Story 4 - Clean removal (Priority: P3)

A user uninstalls the client. Every file, service, adapter, and driver the client added is removed, except a driver that another installed program also uses. Profile data stays, as in feature 001.

**Why this priority**: A single product must also leave as a single product, but removal is less frequent than install and use.

**Independent Test**: On a clean VM, install, connect both protocols, uninstall, then check for leftover program files, services, adapters, and drivers. Repeat on a VM where the official OpenVPN program is also installed and confirm it still connects after the client is removed.

**Acceptance Scenarios**:

1. **Given** the client installed on a machine with no other OpenVPN program, **When** the user uninstalls it, **Then** no client program files, services, network adapters, or drivers remain.
2. **Given** the official OpenVPN program also installed, **When** the user uninstalls the client, **Then** the official OpenVPN program still connects.
3. **Given** the client uninstalled, **When** the user reinstalls it, **Then** the previous profiles are available again.

---

### Edge Cases

- The official AmneziaWG or OpenVPN program has its own tunnel up when the client connects: the client must not take over, rename, or remove that program's adapter, and must report a clear error only if the two cannot run side by side.
- The network driver the OpenVPN exit needs is already present from another program, possibly in a newer or older version: the client uses a compatible one, does not downgrade it, and does not remove it on uninstall.
- The driver cannot be installed (blocked by policy or by the user declining): installation fails with a message naming the cause, or OpenVPN profiles show a clear error while AmneziaWG still works. See FR-006.
- An engine file under the install folder is modified or replaced after installation: the client refuses to start that engine and names the file, as in feature 001.
- The service crashes while an AmneziaWG tunnel is up and the tunnel lives inside the service: the adapter must vanish or be removed at the next start, and the kill switch must keep blocking meanwhile.
- A leftover AmneziaWG tunnel service from 0.1.x exists after upgrade (from a crash before the upgrade): the new version removes it once and never creates such a service again.
- Two tunnels of the same protocol from different programs use the same adapter name: the client's adapters use names that cannot collide with the official programs.

## Requirements *(mandatory)*

### Functional Requirements

- **FR-001**: The installer MUST NOT install the official OpenVPN or AmneziaWG programs, and MUST NOT add Apps entries, Start menu entries, tray icons, or services for them.
- **FR-002**: The client MUST connect AmneziaWG 3.1 profiles (all fields of a real 3.1 export, including the obfuscation fields and ranges recorded in feature 001 research R3) and OpenVPN profiles using only engine files installed with the client.
- **FR-003**: The client MUST NOT use, start, stop, modify, or depend on any separately installed OpenVPN or AmneziaWG program, even when one is present.
- **FR-004**: Every engine file the client runs or loads MUST be pinned to a version and checksum at build time and verified before each use, as in feature 001 (FR on engine integrity, research R10).
- **FR-005**: The client MUST give its tunnel adapters names that do not collide with the official OpenVPN or AmneziaWG programs, and MUST NOT change or remove adapters it did not create.
- **FR-006**: If a system driver is required for a protocol, the installer MUST install it, MUST NOT replace a newer version already present, and MUST leave it in place on uninstall when another installed program uses it. If the driver cannot be installed, the installer MUST stop with a message naming the cause.
- **FR-007**: Upgrading from 0.1.x MUST keep all profiles, secrets, rule lists, policies, and settings, MUST leave the official OpenVPN and AmneziaWG programs installed, and MUST remove any leftover tunnel service or adapter the previous version created.
- **FR-008**: Disconnect, service restart after a crash, and the manual repair command MUST remove every tunnel adapter, route, filter, and engine process the client created, for both exits (extends feature 001 FR-018).
- **FR-009**: All feature 001 functional requirements MUST still hold for both exits.
- **FR-010**: Uninstall MUST remove all client program files, engine files, services, and adapters; it MUST keep the profile data folder (as in feature 001) and follow FR-006 for drivers.
- **FR-011**: The client MUST ship the licence texts of every bundled engine and component, and for each copyleft component MUST include either its matching source or a written offer that tells the user where to get it, without any network call by the client.
- **FR-012**: Logs MUST show which engine version is in use for each connection and MUST NOT contain secrets (feature 001 FR-019, FR-020).

### Key Entities

- **Bundled engine**: an engine shipped inside the client install folder; attributes: protocol, version, licence, list of files with checksums, whether it runs as its own process or inside the service.
- **System driver**: a kernel driver a bundled engine needs; attributes: name, version, publisher, whether the client installed it, whether another program uses it.
- **Engine lock**: the pinned list of bundled engines and their file checksums, checked at build and before each use.

## Success Criteria *(mandatory)*

### Measurable Outcomes

- **SC-001**: After installing on a clean machine, exactly one new entry appears in Apps and none of the official OpenVPN or AmneziaWG programs, services, or Start menu entries exist.
- **SC-002**: The feature 001 lab suite (US1-US5 and quickstart V1-V15) passes with zero failures for both exits on the new build.
- **SC-003**: Connecting still takes no more than 10 seconds on a healthy server for both protocols (feature 001 SC-007), measured in the lab.
- **SC-004**: An upgrade from 0.1.3 keeps 100% of profiles, rules, and settings, and the official programs installed before the upgrade still start afterwards.
- **SC-005**: After uninstall on a clean machine, zero client files, services, adapters, or drivers remain; on a machine with the official OpenVPN program, that program still connects.
- **SC-006**: A fresh install from start to "Connected" takes under 2 minutes for a first-time user (feature 001 SC-001), with one consent prompt.

## Assumptions

- Windows 11 x64 only, as in feature 001.
- The AmneziaWG engine runs inside the client's own privileged service, using the MIT-licensed userspace core and a privately shipped virtual adapter driver library; this is still a proven, maintained core (Constitution I), not custom protocol code.
- The OpenVPN engine stays a separate process shipped in the client's install folder, because no maintained OpenVPN implementation exists that could be embedded, and linking GPL code into the client would change the client's licence.
- sing-box stays as it is (already bundled privately in feature 001).
- The OpenVPN exit keeps using the data channel offload driver validated in feature 001 research R4; the official OpenVPN 2.7 installer provides the driver package, and its licence permits redistribution (to be confirmed in planning; if not, the plan must pick an alternative).
- The written source offer for GPL components points to the exact upstream source release of each pinned version; the project publishes no source mirror of its own unless the licence requires it.
- An upgraded machine keeps the official programs the old installer added; the client does not offer to remove them (the user can do so from Apps).
- Profiles, rules, and settings formats do not change, so no data migration is needed.
- Validation happens in the existing lab VM workflow; the user runs bundles there and the agent reads the results.
