# Feature Specification: VPN Client with Split Tunneling

**Feature Branch**: `001-vpn-split-tunnel-client`

**Created**: 2026-11-08

**Status**: Draft

**Input**: User description: "A VPN client that works with existing VPN protocols (AmneziaWG, OpenVPN, VLESS/VMess/Trojan/Shadowsocks) and supports split tunneling with both whitelist and blacklist modes."

## Clarifications

### Session 2026-11-08

- Q: Can domain rules be applied by the IP addresses a domain resolves to (so other sites on the same IP follow the same rule)? → A: Yes, by resolved IPs for all protocols; the shared-IP side effect is documented and shown in the test tool.
- Q: Should kill switch be on by default for new profiles? → A: Yes, on by default; the user can turn it off per profile.
- Q: Should an application rule cover processes the application launches? → A: Yes, the rule covers the application's whole process tree.
- Q: Should the client reconnect by itself after a drop or network change? → A: Yes, automatically with growing pauses between attempts; the kill switch stays active meanwhile.
- Q: Should the client start with Windows and connect the last profile on its own? → A: Optional settings "start with Windows" and "connect on start", both off by default.

### Session 2026-11-11

- Q: Spike S-2 showed the data plane cannot follow a process tree (it matches the process that owns each connection). How should an application rule cover processes the application launches? → A: The rule covers every executable in the application's folder and its subfolders (launchers, helpers, crash reporters shipped with it). Processes started from elsewhere, such as system tools, are not covered. Supersedes the 2026-11-08 "whole process tree" answer.

## User Scenarios & Testing *(mandatory)*

### User Story 1 - Connect to a VPN with an imported profile (Priority: P1)

A user imports a connection profile from a file or a share link, picks it from a list, and connects. All traffic goes through the VPN. The user sees the connection state and can disconnect at any time.

**Why this priority**: Without a working connection nothing else has value. This is the minimum viable product.

**Independent Test**: Import one profile of each supported protocol, connect, confirm the public IP seen by an external service changes to the server's IP, then disconnect and confirm it returns to the original.

**Acceptance Scenarios**:

1. **Given** a valid AmneziaWG or OpenVPN profile, **When** the user imports it, **Then** it appears in the profile list with its name and protocol.
2. **Given** an imported profile, **When** the user clicks Connect, **Then** the state changes to "Connecting" and then "Connected", and all traffic uses the VPN.
3. **Given** an active connection, **When** the user clicks Disconnect, **Then** normal routing is fully restored.
4. **Given** an invalid or unsupported profile file, **When** the user imports it, **Then** the client rejects it with a message that names the problem and stores nothing.
5. **Given** the server is unreachable or rejects credentials, **When** the user connects, **Then** the client shows a clear failure reason and returns to "Disconnected".

---

### User Story 2 - Blacklist mode: exclude chosen targets from the VPN (Priority: P1)

A user keeps the VPN on for everything except selected targets (domains, IP ranges, applications), which go directly to the internet. Example: banking site and a local game bypass the VPN.

**Why this priority**: This is the core differentiator of the product and the most common split-tunnel use.

**Independent Test**: Connect with blacklist mode and one domain and one application listed. Confirm traffic to the listed domain and from the listed application exits through the direct connection, and all other traffic exits through the VPN.

**Acceptance Scenarios**:

1. **Given** blacklist mode with domain `example.com`, **When** the user visits it while connected, **Then** the visible public IP is the user's own, and other sites show the VPN IP.
2. **Given** blacklist mode with an application listed, **When** that application makes connections, **Then** they bypass the VPN while other applications use it.
3. **Given** blacklist mode with a CIDR range listed, **When** traffic goes to an address in that range, **Then** it bypasses the VPN.
4. **Given** a connected session, **When** the user edits the list, **Then** the change applies without a full reconnect.

---

### User Story 3 - Whitelist mode: tunnel only chosen targets (Priority: P1)

A user sends only selected targets through the VPN (domains, IP ranges, applications) and everything else uses the direct connection. Example: only a streaming service and one browser use the VPN.

**Why this priority**: Equal in importance to blacklist mode; the request explicitly requires both.

**Independent Test**: Connect with whitelist mode and one domain and one application listed. Confirm only listed traffic shows the VPN IP and all other traffic shows the user's own IP.

**Acceptance Scenarios**:

1. **Given** whitelist mode with domain `example.com`, **When** the user visits it, **Then** it shows the VPN IP and other sites show the user's own IP.
2. **Given** whitelist mode with an empty list, **When** the user connects, **Then** no traffic uses the VPN and the client warns that the list is empty.
3. **Given** whitelist mode, **When** the user switches to blacklist mode, **Then** the list for each mode is kept separately and the new mode takes effect.

---

### User Story 4 - Manage rules and per-profile policies (Priority: P2)

A user creates named rule sets, assigns a mode and rule set to each profile, imports and exports rule lists as text, and sees which rule matched a given target.

**Why this priority**: Makes split tunneling practical for long lists and several profiles, but the basic modes work without it.

**Independent Test**: Create a rule set of 500 entries by text import, assign it to a profile, and use the "test a target" tool to confirm the expected rule matches.

**Acceptance Scenarios**:

1. **Given** a text list with domains, CIDRs, and application paths, **When** imported, **Then** valid entries are added and invalid lines are reported with line numbers.
2. **Given** overlapping rules (a wildcard domain and a more specific domain), **When** a target is checked, **Then** the most specific rule wins and the result shows which rule matched.
3. **Given** two profiles with different policies, **When** the user switches profiles, **Then** each connects with its own mode and rule set.

---

### User Story 5 - Stay safe on failure (Priority: P2)

If the VPN drops or the routing policy cannot be applied, the user's traffic does not leak silently. A kill-switch setting decides whether traffic that should be tunneled is blocked or the client disconnects cleanly.

**Why this priority**: A leak under failure defeats the product's purpose, but it matters after the happy path works.

**Independent Test**: Connect, kill the server connection, and confirm tunneled-class traffic is blocked (kill switch on) or normal routing is restored with a notice (kill switch off), while bypassed traffic keeps working.

**Acceptance Scenarios**:

1. **Given** kill switch on and a dropped VPN, **When** traffic that should be tunneled is sent, **Then** it is blocked, and bypassed targets still work.
2. **Given** kill switch off and a dropped VPN, **When** the drop is detected, **Then** the client shows "Disconnected" and restores direct routing.
3. **Given** the client crashes or is closed while connected, **When** it exits, **Then** it leaves the system's network settings in a clean, working state.

---

### Edge Cases

- A domain in a rule resolves to several or changing IP addresses; rules MUST still apply after DNS changes.
- Name lookups for bypassed domains MUST NOT leak through the VPN's DNS, and tunneled domains MUST NOT use the local DNS.
- A target matches both a blacklist and whitelist rule across modes: only the active mode applies.
- The VPN server's own address is listed in the bypass list; the client must still reach the server.
- Local network access (printers, LAN) while connected; default is reachable, user can change it.
- An application is listed by path but is moved, updated, or has several processes.
- The user changes network (Wi-Fi to Ethernet, sleep and wake) while connected.
- IPv6 traffic when the server does not carry IPv6: it MUST NOT leak outside the policy.
- Two profiles connected at once is not allowed; connecting a second one disconnects the first.
- Missing administrator rights or a stopped background service when the user clicks Connect.

## Requirements *(mandatory)*

### Functional Requirements

- **FR-001**: The system MUST let users import connection profiles from files for AmneziaWG and OpenVPN. (VLESS, VMess, Trojan, and Shadowsocks share links are deferred to a later version.)
- **FR-002**: The system MUST validate a profile on import and reject invalid ones with a specific error without storing them.
- **FR-003**: Users MUST be able to list, rename, edit, delete, connect, and disconnect profiles.
- **FR-004**: The system MUST show connection state (Disconnected, Connecting, Connected, Reconnecting, Failed), current profile, and live traffic totals.
- **FR-005**: The system MUST support a split-tunnel policy per profile with three states: off (all traffic tunneled), blacklist, and whitelist.
- **FR-006**: In blacklist mode, targets matching a rule MUST bypass the VPN and all other traffic MUST use it.
- **FR-007**: In whitelist mode, only targets matching a rule MUST use the VPN and all other traffic MUST bypass it.
- **FR-008**: A rule target MUST be one of: exact domain, wildcard domain, single IP address, CIDR range, or application.
- **FR-008a**: An application rule MUST apply to the named executable and to every executable located in the same folder or its subfolders, so processes the application starts from its own install folder follow the rule. Processes it starts from other locations (for example system tools) are not covered; the GUI states this next to application rules. Exception: when the executable sits in a drive root, directly in a top-level folder (such as `C:\Program Files` or `C:\Games`), or anywhere under the Windows folder, the rule matches that executable only, so one rule can never cover a whole shared folder.
- **FR-009**: The system MUST resolve rule precedence deterministically: the most specific match wins, and the matching rule MUST be inspectable by the user. All rules in one list share one action (set by the mode), so precedence decides which rule is reported as the match, not the action.
- **FR-010**: Each mode MUST keep its own rule list, and switching modes MUST NOT delete either list.
- **FR-011**: Users MUST be able to edit rules while connected, and changes MUST apply without a full reconnect.
- **FR-012**: The system MUST support importing and exporting rule lists as plain text, and report invalid lines with their line number.
- **FR-013**: The system MUST provide a "test a target" tool showing whether a domain, IP, or application would be tunneled or bypassed, and why. For a domain it MUST show the resolved addresses and warn when a matching address is shared with other domains.
- **FR-013a**: Domain rules MUST be applied by the IP addresses the domain resolves to, identically for every supported protocol, and MUST be refreshed when resolution changes.
- **FR-014**: The system MUST keep DNS lookups consistent with policy: bypassed targets use the local resolver, tunneled targets use the VPN resolver.
- **FR-015**: The system MUST prevent IPv6 traffic from bypassing the policy when the active profile does not carry IPv6.
- **FR-016**: The system MUST offer a per-profile kill-switch setting that blocks traffic which should be tunneled when the VPN drops. It MUST be on by default for new profiles.
- **FR-017**: The system MUST NOT show "Connected" unless the policy was applied and verified.
- **FR-018**: The system MUST restore the original network configuration on disconnect, crash, or exit.
- **FR-019**: The system MUST keep credentials and keys in protected storage and MUST NOT write them to logs.
- **FR-020**: The system MUST provide readable logs and a way to export them for troubleshooting, without secrets.
- **FR-021**: The system MUST allow the user to choose whether the local network stays reachable while connected.
- **FR-022**: The system MUST allow only one active connection at a time.
- **FR-023**: After an unexpected drop or a network change (adapter switch, sleep and wake), the system MUST reconnect automatically with growing pauses between attempts and show "Reconnecting". The kill-switch policy MUST stay active during attempts. The user MUST be able to cancel reconnecting. The pause between attempts MUST NOT exceed 60 seconds. If the server rejects the credentials during reconnecting, the system MUST stop retrying and enter "Failed" with the reason.
- **FR-024**: The system MUST offer two settings, "start with Windows" and "connect on start", both off by default. When "connect on start" is on, the system MUST connect the last used profile at startup.

### Key Entities

- **Profile**: A saved connection to one VPN server. Has name, protocol, protocol settings, credentials reference, and an assigned routing policy.
- **Routing Policy**: Mode (off, blacklist, whitelist), the rule list for each mode, and the local network and kill-switch options.
- **Rule**: One target (domain, wildcard domain, IP, CIDR, or application) plus a comment. Belongs to one rule list.
- **Rule List**: A named collection of rules, reusable across profiles, importable and exportable as text.
- **Connection Session**: One run of a connection. Has state, start time, traffic totals, and last error.

## Success Criteria *(mandatory)*

### Measurable Outcomes

- **SC-001**: A first-time user can import a profile and reach "Connected" in under 2 minutes.
- **SC-002**: In blacklist and whitelist test runs, 100% of probe requests to listed and unlisted targets exit through the correct path (direct or VPN).
- **SC-003**: After a VPN drop with the kill switch on, zero packets from tunneled-class traffic reach the direct connection in the leak test.
- **SC-004**: A rule edit while connected takes effect within 5 seconds with no dropped connection to unaffected targets.
- **SC-005**: A rule list of 5,000 entries imports in under 5 seconds and does not noticeably slow normal browsing.
- **SC-006**: After disconnect, crash, or forced close, normal internet access works without manual repair in 100% of test runs.
- **SC-007**: Connecting takes no more than 10 seconds on a healthy server for every supported protocol.
- **SC-008**: Scanning logs and profile storage after a full test run finds no plain-text credentials or private keys.

## Assumptions

- v1 targets Windows 11 on x64 only; other platforms are out of scope.
- v1 supports AmneziaWG and OpenVPN only. VLESS, VMess, Trojan, and Shadowsocks are deferred to a later version; the engine adapter boundary keeps them addable without changes to routing or the GUI. Any requirement that says "every supported protocol" means these two in v1.
- The user has administrator rights to install the client's background service once.
- Users bring their own servers or subscriptions; the product does not sell or host VPN service.
- The AmneziaWG version to support is "3.1" as given by the user; spike S-1 (2026-11-11) confirmed a real 3.1 server works through amneziawg-windows 3.1.0, which v1 uses as the AmneziaWG engine.
- A rule change applies to new connections; connections already open when the rule changes are not reset.
- Domain rules do not cover traffic that bypasses system DNS (encrypted DNS inside an application, hard-coded IP addresses); this limit is documented for users.
- An application rule whose executable path no longer exists stays in the list and the GUI shows a warning on it.
- If the background service is stopped or missing, the GUI shows that state with a way to start it and does not offer Connect.
- Supported protocols run through existing engines; the product does not invent a new protocol.
- Rule targets by application are matched by executable path; matching by process signature is a later improvement.
- An application rule covers its folder, not its process tree (Session 2026-11-11). Two applications installed in the same folder therefore share each other's rules; this is documented for users.
- Domain rules work by resolved IP addresses; other sites sharing an address (for example behind one CDN) may follow the same rule. This limit is documented for users.
- Local network stays reachable by default.
- No telemetry, accounts, or cloud sync in v1.
- Subscription URLs that auto-refresh profile lists are out of scope for v1; manual import only.
- UI language for v1 is English and Russian is a possible later addition.
