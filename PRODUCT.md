# Product

<!-- impeccable:product-schema 1 -->

## Platform

web

The GUI is a web UI (React + Vite) inside a Wails v3 desktop window on Windows 11 only. It is not a native WinUI app, but it lives next to native Windows chrome: the tray, toast notifications, the Windows light/dark setting, and display scaling.

## Users

The developer and their family and friends, using the developer's own AmneziaWG and OpenVPN servers. Most are Russian-speaking. Some are not technical: the developer imports their profiles and sets up their rules, and they mostly connect, disconnect, and check that the VPN is working. The developer is the power user who edits rule sets, tests targets, and reads logs.

## Product Purpose

A Windows 11 VPN client that connects to the user's own servers and decides, per domain, IP/CIDR range, or application, which traffic goes through the VPN and which goes directly (split tunneling, blacklist or whitelist per profile). Success: the right traffic takes the right path, nothing leaks when something fails, and day to day the client needs almost no attention.

## Positioning

Four things together, which neighbours such as Amnezia VPN, Hiddify, Happ, and v2rayN do not combine:

- Precise split tunneling as the core of the product: domains (by resolved IPs), CIDRs, and applications (every executable in the app's folder), blacklist and whitelist kept separately, most specific rule wins, and a "test a target" tool that shows which rule matched.
- Fail-closed: if the policy cannot be applied or verified, the client never reports "Connected". Kill switch on by default, no DNS or IPv6 leaks, and the network is restored cleanly after a crash.
- Quiet and simple: runs in the tray, optional start with Windows and connect on start, automatic reconnect, few clicks per day.
- Private: no telemetry and no network calls except those the user configured; keys and passwords are stored with DPAPI and never shown in the window or logs.

## Operating Context

- Two parts: a privileged Windows service does all networking; the unprivileged window talks to it over local IPC. If the service is stopped, the window says so and offers "Start service" instead of Connect.
- Profiles come from `.conf` files (AmneziaWG/WireGuard), Amnezia `vpn://` links, `.ovpn` files, or pasted text. Planned: QR images and one-click clipboard import.
- Session states: Disconnected, Connecting, Connected, Reconnecting (with attempt count), Failed (with a reason the user can read).
- Typical use: the window stays closed; the tray icon shows the state. The window opens for import, rules, settings, and diagnosis.
- Rule sets are long text lists (hundreds of entries), imported and exported as text, with invalid lines reported by line number.

## Capabilities and Constraints

- Shipped (v1, features 001 and 002): AmneziaWG 3.1 and OpenVPN; per-profile mode and rule set; kill switch per profile; reconnect with growing pauses; live rule edits without reconnect; explain/test target; settings (start with Windows, connect on start); log export; self-contained installer.
- Current GUI views: Status, Profiles, Policy (mode and rule set per profile), Rules, Settings, in one scrolling page (`frontend/src/`).
- Backlog (`specs/003-post-v1-features/`): tray with state icon and notifications, this redesign, Russian UI, QR/clipboard import, rule presets, server latency and opt-in failover, opt-in update check, settings backup, proxy protocols (VLESS/VMess/Trojan/Shadowsocks), Happ subscriptions.
- Only one profile is connected at a time. Multiple simultaneous exits are not wanted.
- The redesign must not change behaviour: every v1 action stays reachable.
- Protocol-specific UI is not allowed outside a profile's own details (constitution II): adding a protocol must not need GUI changes elsewhere.
- Terminology: profile, rule set, mode (blacklist / whitelist), rule, target, kill switch, service.

## Brand Commitments

None. "CustomVPNClient" is a working name; there is no logo or icon yet. Both may be designed.

## Evidence on Hand

- `docs/user-guide.md`: user-facing description of every feature.
- `specs/001-vpn-split-tunnel-client/`, `specs/002-self-contained-engines/`, `specs/003-post-v1-features/`: specs, decisions, and lab results.
- No testimonials, user counts, reviews, or benchmarks exist. Do not invent them.

## Product Principles

1. The state is never ambiguous. The user can always tell whether traffic is protected, what path it takes, and why.
2. Safe by default. Failure shows as blocked or disconnected, never as a quiet leak; risky choices are visible and deliberate.
3. Out of the way. Daily use is the tray and one click; the window is for setup and diagnosis.
4. Power without exposure. Long rule lists and diagnostics are available to the developer, without confusing family members who only connect.
5. Nothing leaves the machine unless the user asked for it.

## Accessibility & Inclusion

- WCAG 2.2 AA contrast in light and dark mode; the theme follows the Windows setting.
- Full keyboard use with visible focus; works with a screen reader.
- Layout holds at 100% and 150% display scaling.
- Russian and English UI (default: Windows display language); Russian strings can be up to 40% longer and must not break layout or truncate without a tooltip.
